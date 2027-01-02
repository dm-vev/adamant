package entity

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/potion"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestAllayWantsToPickUp(t *testing.T) {
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	red := item.NewStack(item.Dye{Colour: item.ColourRed()}, 1)
	blue := item.NewStack(item.Dye{Colour: item.ColourBlue()}, 1)
	water := item.NewStack(item.Potion{Type: potion.Water()}, 1)
	awkward := item.NewStack(item.Potion{Type: potion.Awkward()}, 1)
	air := item.NewStack(block.Air{}, 1)
	empty := item.Stack{}
	mustDo(t, w, func(tx *world.Tx) {
		for _, tc := range []struct {
			name             string
			held, drop, slot item.Stack
			want             bool
		}{
			{"empty hand", empty, red, empty, false},
			{"empty drop", red, empty, empty, false},
			{"air in hand", air, air, empty, false},
			{"different dyes", red, blue, empty, false},
			{"same potion", water, water, empty, true},
			{"different potion metadata", water, awkward, empty, false},
			{"named drop", red, red.WithCustomName("rose"), empty, true},
			{"incompatible inventory", red, red.WithCustomName("rose"), red, false},
			{"room for one", red, red, red.Grow(62), true},
			{"full inventory", red, red, red.Grow(63), false},
		} {
			b := allayBehaviour{held: tc.held, inventory: tc.slot}
			if got := b.wantsToPickUp(tx, tc.drop); got != tc.want {
				t.Errorf("%s: wantsToPickUp = %t, want %t", tc.name, got, tc.want)
			}
		}
		if err := w.SetGameRule("mob_griefing", false); err != nil {
			t.Error(err)
		}
		b := allayBehaviour{held: red}
		if b.wantsToPickUp(tx, red) {
			t.Error("allay wanted a matching item with mob griefing disabled")
		}
	})
}

type stubOffhandUser struct {
	world.Entity
	main, off item.Stack
}

func (u *stubOffhandUser) HeldItems() (item.Stack, item.Stack) { return u.main, u.off }
func (u *stubOffhandUser) SetHeldItems(main, off item.Stack)   { u.main, u.off = main, off }
func (u *stubOffhandUser) UsingItem() bool                     { return false }
func (u *stubOffhandUser) ReleaseItem()                        {}
func (u *stubOffhandUser) UseItem()                            {}

func TestAllayAcceptItemIgnoresOffhandDupe(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		a := tx.AddEntity(NewAllay(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}})).(*allay)
		u := &stubOffhandUser{Entity: a, off: item.NewStack(item.Diamond{}, 1)}
		ctx := &item.UseContext{}
		if a.AcceptItem(u, tx, ctx) {
			t.Fatal("allay accepted offhand item when main hand was empty")
		}
		if held, _ := a.HeldItems(); !held.Empty() {
			t.Fatalf("allay should not hold a duped offhand item, got %v", held)
		}
		a.b().dancing = true
		u.off = item.NewStack(item.AmethystShard{}, 1)
		if a.AcceptItem(u, tx, ctx) {
			t.Fatal("dancing allay duplicated using offhand amethyst shard when main hand was empty")
		}
		if !a.CanDuplicate() {
			t.Fatal("allay duplication cooldown changed despite rejected offhand interaction")
		}
		// Retrieving an item with an empty main hand must still work.
		u.off = item.Stack{}
		a.setHeld(item.NewStack(item.Diamond{}, 1))
		ctx = &item.UseContext{}
		if !a.AcceptItem(u, tx, ctx) {
			t.Fatal("allay failed to return held item to empty main hand")
		}
		if held, _ := a.HeldItems(); !held.Empty() {
			t.Fatalf("allay still holds item after returning it: %v", held)
		}
		if !ctx.ReplaceHeldItem || ctx.NewItem.Empty() {
			t.Fatalf("expected retrieved item in UseContext, got %+v", ctx)
		}
	})
}

func TestAllayPickUpItemPartialNoAction(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	v := &entityEventViewer{}
	loader := world.NewLoader(2, w, v)
	t.Cleanup(func() { <-w.Exec(func(tx *world.Tx) { loader.Close(tx) }) })

	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, 65, 0.5}
		loader.Move(tx, pos)
		loader.Load(tx, 9)

		a := tx.AddEntity(NewAllay(world.EntitySpawnOpts{Position: pos})).(*allay)
		ab := a.b()
		ab.held = item.NewStack(item.Snowball{}, 1)
		ab.inventory = item.NewStack(item.Snowball{}, 15) // MaxCount is 16 -> only 1 fits.
		m := ab.ai.Mob(a.Ent, a)

		itemEnt := tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: pos}, item.NewStack(item.Snowball{}, 4)))
		v.actions = nil
		ab.pickUpItem(m, itemEnt, item.NewStack(item.Snowball{}, 4))
		for _, act := range v.actions {
			if _, ok := act.(PickedUpAction); ok {
				t.Fatal("broadcast PickedUpAction on partial pickup")
			}
		}
		if ab.inventory.Count() != 16 {
			t.Fatalf("allay inventory count = %d, want 16", ab.inventory.Count())
		}

		// Now full pickup should broadcast PickedUpAction.
		ab.inventory = item.Stack{}
		itemEnt2 := tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: pos}, item.NewStack(item.Snowball{}, 2)))
		v.actions = nil
		ab.pickUpItem(m, itemEnt2, item.NewStack(item.Snowball{}, 2))
		saw := false
		for _, act := range v.actions {
			if _, ok := act.(PickedUpAction); ok {
				saw = true
			}
		}
		if !saw {
			t.Fatal("did not broadcast PickedUpAction on full pickup")
		}
	})
}
