package menu_test

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/creative"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// inTx runs f in a transaction of a fresh synchronous world, which spawns
// the entities of the game.
func inTx(t *testing.T, f func(tx *world.Tx)) {
	t.Helper()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(f)
}

var (
	apples = func(n int) item.Stack { return item.NewStack(item.Apple{}, n) }
	stone  = func(n int) item.Stack { return item.NewStack(block.Stone{}, n) }
	cursed = item.NewStack(item.Helmet{Tier: item.ArmourTierLeather{}}, 1).WithEnchantments(item.NewEnchantment(enchantment.CurseOfBinding, 1))
)

// TestMove checks moves within the inventory: onto a stack of the same
// item and into an empty slot, and the refusals of more than the source
// holds, more than the destination takes and stacks that differ. A refused
// move changes nothing.
func TestMove(t *testing.T) {
	for _, c := range []struct {
		name           string
		from, to       item.Stack
		count          int
		ok             bool
		wantFrom, want item.Stack
	}{
		{name: "onto apples", from: apples(10), to: apples(5), count: 4, ok: true, wantFrom: apples(6), want: apples(9)},
		{name: "into an empty slot", from: apples(10), count: 3, ok: true, wantFrom: apples(7), want: apples(3)},
		{name: "all of it", from: apples(10), count: 10, ok: true, want: apples(10)},
		{name: "more than there is", from: apples(10), count: 11},
		{name: "more than fits", from: apples(10), to: apples(60), count: 5},
		{name: "onto stone", from: apples(10), to: stone(1), count: 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			inTx(t, func(tx *world.Tx) {
				b, inv := ownerBatch(tx, nil, &fakeOwner{mode: world.GameModeSurvival})
				_ = inv.Main.SetItem(0, c.from)
				_ = inv.Main.SetItem(1, c.to)
				err := b.Move(ref(inv.Main, 0, 7), ref(inv.Main, 1, 8), c.count)
				if (err == nil) != c.ok {
					t.Fatalf("Move: %v, want accepted %v", err, c.ok)
				}
				if !c.ok {
					if len(b.Changes()) != 0 || !slotOf(inv.Main, 0).Equal(c.from) || !slotOf(inv.Main, 1).Equal(c.to) {
						t.Fatalf("a refused move changed %v", b.Changes())
					}
					return
				}
				if got := slotOf(inv.Main, 0); !got.Equal(c.wantFrom) {
					t.Errorf("the source holds %v, want %v", got, c.wantFrom)
				}
				if got := slotOf(inv.Main, 1); !got.Equal(c.want) {
					t.Errorf("the destination holds %v, want %v", got, c.want)
				}
				changes := b.Changes()
				if len(changes) != 2 || changes[0].Ref.Name != 7 || changes[1].Ref.Name != 8 {
					t.Errorf("the journal holds %v, want the source then the destination", changes)
				}
			})
		})
	}
}

// TestMoveOntoItsOwnSlot checks that a move or a swap of a slot with
// itself is refused with ErrSameSlot and changes nothing: a slot of the
// inventory, of the armour, the off hand and the cursor, part or all of
// what it holds. A move onto its own slot took the items out of it and
// added them to what it held before: six apples became seven. BDS
// 1.26.52.3 refuses such a request (status 48), whatever the slot.
func TestMoveOntoItsOwnSlot(t *testing.T) {
	inTx(t, func(tx *world.Tx) {
		b, inv := ownerBatch(tx, nil, &fakeOwner{mode: world.GameModeSurvival})
		_ = inv.Main.SetItem(1, apples(6))
		_ = inv.OffHand.SetItem(0, item.NewStack(item.Totem{}, 1))
		inv.Armour.SetHelmet(cursed)
		_ = inv.UI.SetItem(menu.UICursor, apples(3))
		for _, c := range []struct {
			name  string
			slot  menu.Ref
			count int
		}{
			{"an apple of the inventory", ref(inv.Main, 1, 1), 1},
			{"all the apples of the inventory", ref(inv.Main, 1, 1), 6},
			{"the totem of the off hand", ref(inv.OffHand, 0, 2), 1},
			{"the cursed helmet", ref(inv.Armour.Inventory(), 0, 3), 1},
			{"an apple of the cursor", ref(inv.UI, menu.UICursor, 4), 1},
		} {
			before, _ := c.slot.Inv.Item(c.slot.Index)
			if err := b.Move(c.slot, c.slot, c.count); !errors.Is(err, menu.ErrSameSlot) {
				t.Errorf("%s moved onto its own slot: %v, want ErrSameSlot", c.name, err)
			}
			if err := b.Swap(c.slot, c.slot); !errors.Is(err, menu.ErrSameSlot) {
				t.Errorf("%s swapped with itself: %v, want ErrSameSlot", c.name, err)
			}
			if after, _ := c.slot.Inv.Item(c.slot.Index); !after.Equal(before) {
				t.Errorf("%s: the slot holds %v, held %v", c.name, after, before)
			}
		}
		if n := len(b.Changes()); n != 0 {
			t.Errorf("moves onto their own slot made %d changes", n)
		}
	})
}

// TestMoveIntoASlotThatRefuses checks the slots that take only some items,
// as the off hand of a player and the armour slots: a move, a swap or a
// move out of a bundle that would put there an item the slot does not take
// is refused with ErrSlotRefusesItem before a handler is called, and
// changes nothing. The inventory left such a slot as it was while the move
// went on: two apples moved to the off hand vanished. BDS 1.26.52.3 refuses
// such a request (status 55).
func TestMoveIntoASlotThatRefuses(t *testing.T) {
	inTx(t, func(tx *world.Tx) {
		b, inv := ownerBatch(tx, nil, &fakeOwner{mode: world.GameModeSurvival})
		// As the off hand of a player, which takes a shield but no apple.
		inv.OffHand.SlotValidatorFunc(func(s item.Stack, _ int) bool {
			_, shield := s.Item().(item.Shield)
			return s.Empty() || shield
		})
		var log []string
		inv.Main.Handle(cancelling{log: &log})
		inv.OffHand.Handle(cancelling{log: &log})
		bundle, _ := item.Bundle{}.Insert(item.NewStack(item.Bundle{}, 1), apples(3), 3)
		_ = inv.Main.SetItem(0, apples(2))
		_ = inv.Main.SetItem(1, item.NewStack(item.Shield{}, 1))
		_ = inv.Main.SetItem(2, bundle)
		offHand, leggings := ref(inv.OffHand, 0, 1), ref(inv.Armour.Inventory(), 2, 2)
		refused := func(what string, err error) {
			t.Helper()
			if !errors.Is(err, menu.ErrSlotRefusesItem) {
				t.Errorf("%s: %v, want ErrSlotRefusesItem", what, err)
			}
		}
		refused("two apples moved to the off hand", b.Move(ref(inv.Main, 0, 0), offHand, 2))
		refused("an apple moved to the slot of the leggings", b.Move(ref(inv.Main, 0, 0), leggings, 1))
		refused("an apple of the bundle moved to the off hand", b.Move(ref(inv.Main, 2, 2), offHand, 1))
		_ = inv.OffHand.SetItem(0, item.NewStack(item.Shield{}, 1))
		refused("the apples swapped with the shield of the off hand", b.Swap(ref(inv.Main, 0, 0), offHand))
		if n := len(b.Changes()); n != 0 || len(log) != 0 {
			t.Errorf("the refused moves made %d changes and called the handlers %q", n, log)
		}
		if got := slotOf(inv.Main, 0); !got.Equal(apples(2)) {
			t.Errorf("the inventory holds %v, want the two apples", got)
		}
		if got := slotOf(inv.Main, 2); !got.Equal(bundle) {
			t.Errorf("the bundle is %v after it was refused", got)
		}
		if got := slotOf(inv.Armour.Inventory(), 2); !got.Empty() {
			t.Errorf("the slot of the leggings holds %v", got)
		}
		// The shield goes in the off hand.
		_ = inv.OffHand.SetItem(0, item.Stack{})
		if err := b.Move(ref(inv.Main, 1, 0), offHand, 1); err != nil {
			t.Errorf("the shield did not move to the off hand: %v", err)
		}
		if got := slotOf(inv.OffHand, 0); got.Count() != 1 {
			t.Errorf("the off hand holds %v, want the shield", got)
		}
	})
}

// TestMoveBundles checks moves into and out of bundles: what fits goes in
// and the rest stays, a full bundle and an empty one refuse, and what comes
// out goes onto a stack of its item only. Each plays the sound of the
// bundle.
func TestMoveBundles(t *testing.T) {
	inTx(t, func(tx *world.Tx) {
		b, inv := ownerBatch(tx, nil, &fakeOwner{mode: world.GameModeSurvival})
		_ = inv.Main.SetItem(0, item.NewStack(item.Bundle{}, 1))
		_ = inv.Main.SetItem(1, apples(64))
		_ = inv.Main.SetItem(5, apples(3))
		_ = inv.Main.SetItem(2, stone(4))
		_ = inv.Main.SetItem(3, item.NewStack(item.Bundle{}, 1))
		bundle, from := ref(inv.Main, 0, 0), ref(inv.Main, 1, 1)
		if err := b.Move(ref(inv.Main, 5, 5), bundle, 3); err != nil {
			t.Fatal(err)
		}
		if err := b.Move(from, bundle, 64); err != nil {
			t.Fatal(err)
		}
		left := slotOf(inv.Main, 1)
		if left.Count() == 0 || left.Count() == 64 {
			t.Fatalf("%d apples left of 64 put in a bundle of 3: all or none went in", left.Count())
		}
		if err := b.Move(from, bundle, 1); err == nil {
			t.Error("an apple went in a full bundle")
		}
		if err := b.Move(bundle, ref(inv.Main, 2, 2), 1); err == nil {
			t.Error("an apple came out of a bundle onto stone")
		}
		if err := b.Move(bundle, from, 1); err != nil {
			t.Fatal(err)
		}
		if got := slotOf(inv.Main, 1).Count(); got != left.Count()+1 {
			t.Errorf("%d apples after one came out of the bundle onto %d", got, left.Count())
		}
		if err := b.Move(ref(inv.Main, 3, 3), from, 1); err == nil {
			t.Error("an apple came out of an empty bundle")
		}
		if err := b.Move(ref(inv.Main, 3, 3), ref(inv.Main, 4, 4), 1); err != nil {
			t.Errorf("the empty bundle did not move to an empty slot: %v", err)
		}
	})
}

func TestExtractFromBundleAndSelectBundleItem(t *testing.T) {
	inTx(t, func(tx *world.Tx) {
		b, inv := ownerBatch(tx, nil, &fakeOwner{mode: world.GameModeSurvival})
		bundle := item.NewStack(item.Bundle{}, 1)
		bundle, _ = item.Bundle{}.Insert(bundle, apples(3), 3)
		bundle, _ = item.Bundle{}.Insert(bundle, stone(4), 4)
		// Insert prepends, so contents are [stone(4), apples(3)].
		_ = inv.Main.SetItem(0, bundle)
		_ = inv.Main.SetItem(1, apples(62))
		_ = inv.Main.SetItem(2, item.NewStack(item.Diamond{}, 1))
		_ = inv.Main.SetItem(3, apples(64))

		bRef := ref(inv.Main, 0, 0)
		// SelectBundleItem rejects non-bundle slots.
		if err := b.SelectBundleItem(ref(inv.Main, 2, 2), 0); err == nil {
			t.Fatal("SelectBundleItem accepted a non-bundle slot")
		}
		// Select apples (index 1).
		if err := b.SelectBundleItem(bRef, 1); err != nil {
			t.Fatalf("SelectBundleItem(1): %v", err)
		}
		if got := (item.Bundle{}).Contents(slotOf(inv.Main, 0)).Selected; got != 1 {
			t.Fatalf("selected = %d, want 1", got)
		}
		// Extract into incomparable slot fails without mutating.
		if err := b.ExtractFromBundle(bRef, ref(inv.Main, 2, 2)); err == nil {
			t.Fatal("ExtractFromBundle succeeded onto incomparable diamond")
		}
		// Extract into full comparable slot fails without mutating.
		if err := b.ExtractFromBundle(bRef, ref(inv.Main, 3, 3)); err == nil {
			t.Fatal("ExtractFromBundle succeeded onto full apples stack")
		}
		if got := (item.Bundle{}).Contents(slotOf(inv.Main, 0)); len(got.Items) != 2 || got.Selected != 1 {
			t.Fatalf("failed extracts mutated bundle: %+v", got)
		}
		// Extract selected apples(3) onto apples(62): only 2 fit, 1 remains in bundle.
		if err := b.ExtractFromBundle(bRef, ref(inv.Main, 1, 1)); err != nil {
			t.Fatalf("ExtractFromBundle onto partial apples: %v", err)
		}
		if got := slotOf(inv.Main, 1); !got.Equal(apples(64)) {
			t.Fatalf("dest apples = %v, want 64", got)
		}
		// Now extract into an empty slot: no selection, so top stack (stone(4)) comes out.
		if err := b.ExtractFromBundle(bRef, ref(inv.Main, 4, 4)); err != nil {
			t.Fatalf("ExtractFromBundle into empty slot: %v", err)
		}
		if got := slotOf(inv.Main, 4); !got.Equal(stone(4)) {
			t.Fatalf("empty slot received %v, want stone(4)", got)
		}
		// Remaining stack in bundle is apples(1).
		if err := b.ExtractFromBundle(bRef, ref(inv.Main, 5, 5)); err != nil {
			t.Fatalf("ExtractFromBundle final stack: %v", err)
		}
		if got := slotOf(inv.Main, 5); !got.Equal(apples(1)) {
			t.Fatalf("final slot received %v, want apples(1)", got)
		}
		// Extracting from empty bundle fails.
		if err := b.ExtractFromBundle(bRef, ref(inv.Main, 6, 6)); err == nil {
			t.Fatal("ExtractFromBundle succeeded on empty bundle")
		}
		// Out-of-range SelectBundleItem resets selection to -1.
		_ = inv.Main.SetItem(7, bundle)
		if err := b.SelectBundleItem(ref(inv.Main, 7, 7), 99); err != nil {
			t.Fatalf("SelectBundleItem(99): %v", err)
		}
		if got := (item.Bundle{}).Contents(slotOf(inv.Main, 7)).Selected; got != -1 {
			t.Fatalf("out-of-range selected = %d, want -1", got)
		}
	})
}

// cancelling is an inventory.Handler that logs its calls and cancels those
// named in cancel, as "take 3".
type cancelling struct {
	log    *[]string
	cancel string
}

func (h cancelling) note(ctx *inventory.Context, kind string, slot int, it item.Stack) {
	key := fmt.Sprintf("%s %d", kind, slot)
	*h.log = append(*h.log, fmt.Sprintf("%s of %d", key, it.Count()))
	if key == h.cancel {
		ctx.Cancel()
	}
}
func (h cancelling) HandleTake(ctx *inventory.Context, slot int, it item.Stack) {
	h.note(ctx, "take", slot, it)
}
func (h cancelling) HandlePlace(ctx *inventory.Context, slot int, it item.Stack) {
	h.note(ctx, "place", slot, it)
}
func (h cancelling) HandleDrop(ctx *inventory.Context, slot int, it item.Stack) {
	h.note(ctx, "drop", slot, it)
}

// TestMoveAndSwapCallHandlers checks the handlers of the inventories a move
// and a swap take from and place in: the take, then the place, at the
// index of each slot with the stack moved. A take or place cancelled
// refuses the operation, and the calls after a cancel are not made.
func TestMoveAndSwapCallHandlers(t *testing.T) {
	for _, c := range []struct {
		name, cancel string
		swap, ok     bool
		want         []string
	}{
		{name: "move", ok: true, want: []string{"take 0 of 3", "place 1 of 3"}},
		{name: "move, the take cancelled", cancel: "take 0", want: []string{"take 0 of 3"}},
		{name: "move, the place cancelled", cancel: "place 1", want: []string{"take 0 of 3", "place 1 of 3"}},
		{name: "swap", swap: true, ok: true, want: []string{"take 0 of 10", "place 0 of 4", "take 1 of 4", "place 1 of 10"}},
		{name: "swap, the first take cancelled", swap: true, cancel: "take 0", want: []string{"take 0 of 10"}},
		{name: "swap, the last place cancelled", swap: true, cancel: "place 1", want: []string{"take 0 of 10", "place 0 of 4", "take 1 of 4", "place 1 of 10"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			inTx(t, func(tx *world.Tx) {
				b, inv := ownerBatch(tx, nil, &fakeOwner{mode: world.GameModeSurvival})
				var log []string
				inv.Main.Handle(cancelling{log: &log, cancel: c.cancel})
				_ = inv.Main.SetItem(0, apples(10))
				_ = inv.Main.SetItem(1, stone(4))
				var err error
				if c.swap {
					err = b.Swap(ref(inv.Main, 0, 0), ref(inv.Main, 1, 1))
				} else {
					_ = inv.Main.SetItem(1, item.Stack{})
					err = b.Move(ref(inv.Main, 0, 0), ref(inv.Main, 1, 1), 3)
				}
				if (err == nil) != c.ok {
					t.Fatalf("%v, want accepted %v", err, c.ok)
				}
				if !slices.Equal(log, c.want) {
					t.Errorf("the handler saw %q, want %q", log, c.want)
				}
				if !c.ok && len(b.Changes()) != 0 {
					t.Errorf("a cancelled operation changed %v", b.Changes())
				}
			})
		})
	}
}

// TestMoveLocks checks the locks of items: an item locked in the inventory
// moves among the slots of the player and the cursor only, an item locked
// in its slot not at all (its own slot is no move: ErrSameSlot), and
// neither is dropped or destroyed.
func TestMoveLocks(t *testing.T) {
	inTx(t, func(tx *world.Tx) {
		o := &fakeOwner{mode: world.GameModeCreative}
		b, inv := ownerBatch(tx, nil, o)
		inInventory := apples(2).WithLockMode(item.LockInInventory)
		inSlot := apples(2).WithLockMode(item.LockInSlot)
		_ = inv.Main.SetItem(0, inInventory)
		_ = inv.Main.SetItem(1, inSlot)
		cursor, grid := ref(inv.UI, menu.UICursor, 0), ref(inv.UI, menu.UICraftingLarge, 0)
		if err := b.Move(ref(inv.Main, 0, 0), grid, 1); err == nil {
			t.Error("an item locked in the inventory moved to the crafting grid")
		}
		if err := b.Move(ref(inv.Main, 0, 0), cursor, 1); err != nil {
			t.Errorf("an item locked in the inventory did not move to the cursor: %v", err)
		}
		if err := b.Move(ref(inv.Main, 0, 0), ref(inv.OffHand, 0, 0), 1); err != nil {
			t.Errorf("an item locked in the inventory did not move to the off hand: %v", err)
		}
		if err := b.Move(ref(inv.Main, 1, 0), ref(inv.Main, 2, 0), 1); err == nil {
			t.Error("an item locked in its slot moved to another")
		}
		if err := b.Swap(ref(inv.Main, 2, 0), ref(inv.Main, 1, 0)); err == nil {
			t.Error("an item locked in its slot was swapped away")
		}
		if err := b.Swap(ref(inv.Main, 1, 0), ref(inv.Main, 1, 0)); !errors.Is(err, menu.ErrSameSlot) {
			t.Errorf("an item locked in its slot swapped with itself: %v, want ErrSameSlot", err)
		}
		if err := b.Drop(ref(inv.Main, 1, 0), 1); err == nil {
			t.Error("an item locked in its slot was dropped")
		}
		if err := b.Destroy(ref(inv.Main, 1, 0), 1); err == nil {
			t.Error("an item locked in its slot was destroyed")
		}
		if err := b.Drop(cursor, 1); err == nil {
			t.Error("an item locked in the inventory was dropped from the cursor")
		}
		// Out of the slots of the player, a lock holds no more.
		_ = inv.UI.SetItem(menu.UICraftingLarge, inSlot)
		if err := b.Move(grid, ref(inv.Main, 5, 0), 1); err != nil {
			t.Errorf("an item locked in its slot of the grid did not move: %v", err)
		}
	})
}

// TestBinding checks the curse of binding: outside creative, an item of it
// does not leave its armour slot, whether moved, swapped or dropped (its own
// slot is no move: ErrSameSlot); in creative it leaves, but for a slot
// that does not take it.
func TestBinding(t *testing.T) {
	for _, mode := range []world.GameMode{world.GameModeSurvival, world.GameModeCreative} {
		inTx(t, func(tx *world.Tx) {
			b, inv := ownerBatch(tx, nil, &fakeOwner{mode: mode})
			inv.Armour.SetHelmet(cursed)
			helmet := ref(inv.Armour.Inventory(), 0, 0)
			free := mode.CreativeInventory()
			if err := b.Move(helmet, helmet, 1); !errors.Is(err, menu.ErrSameSlot) {
				t.Errorf("%T: the cursed helmet moved to its own slot: %v, want ErrSameSlot", mode, err)
			}
			if err := b.Swap(ref(inv.Main, 0, 0), helmet); (err == nil) != free {
				t.Errorf("%T: swapped off: %v", mode, err)
			}
			_ = inv.Armour.Inventory().SetItem(0, cursed)
			if err := b.Drop(helmet, 1); (err == nil) != free {
				t.Errorf("%T: dropped: %v", mode, err)
			}
			_ = inv.Armour.Inventory().SetItem(0, cursed)
			// The slot of the chestplate takes no helmet, curse or not:
			// the helmet vanished there in creative.
			if err := b.Move(helmet, ref(inv.Armour.Inventory(), 1, 0), 1); err == nil || errors.Is(err, menu.ErrSlotRefusesItem) != free {
				t.Errorf("%T: moved to the slot of the chestplate: %v", mode, err)
			}
			if err := b.Move(helmet, ref(inv.Main, 5, 0), 1); (err == nil) != free {
				t.Errorf("%T: moved to the inventory: %v", mode, err)
			}
		})
	}
}

// TestMoveFromFurnaceResult checks that taking from the result slot of a
// furnace drops the experience it collected at the feet of the player, once,
// and that taking from its other slots does not.
func TestMoveFromFurnaceResult(t *testing.T) {
	inTx(t, func(tx *world.Tx) {
		pos := cube.Pos{0, 64, 0}
		tx.SetBlock(pos, block.NewFurnace(cube.North).DecodeNBT(map[string]any{"StoredXPInt": int32(7)}).(world.Block), nil)
		m := menu.OpenBlock(tx, pos, &fakeViewer{}, nil)
		o := &fakeOwner{mode: world.GameModeSurvival, pos: mgl64.Vec3{3, 65, 3}}
		b, inv := ownerBatch(tx, m, o)
		_ = m.Inventory().SetItem(1, item.NewStack(item.Coal{}, 2))
		_ = m.Inventory().SetItem(2, item.NewStack(item.IronIngot{}, 3))
		orbs := func() (n, xp int) {
			for e := range tx.Entities() {
				if e.H().Type() == entity.ExperienceOrbType {
					if e.Position() != o.pos {
						t.Errorf("an orb at %v, not at the feet of the player", e.Position())
					}
					n, xp = n+1, xp+e.(*entity.Ent).Behaviour().(*entity.ExperienceOrbBehaviour).Experience()
				}
			}
			return n, xp
		}
		if err := b.Move(ref(m.Inventory(), 1, 0), ref(inv.Main, 0, 0), 1); err != nil {
			t.Fatal(err)
		}
		if n, _ := orbs(); n != 0 {
			t.Fatalf("%d orbs of the fuel taken", n)
		}
		if err := b.Move(ref(m.Inventory(), 2, 0), ref(inv.Main, 1, 0), 1); err != nil {
			t.Fatal(err)
		}
		if n, _ := orbs(); n != 0 {
			t.Fatalf("%d orbs before Commit, want 0", n)
		}
		b.Commit()
		if n, xp := orbs(); n == 0 || xp != 7 {
			t.Fatalf("%d orbs of %d experience, want the 7 the furnace collected", n, xp)
		}
		b, inv = ownerBatch(tx, m, o)
		if err := b.Swap(ref(inv.Main, 2, 0), ref(m.Inventory(), 2, 0)); err != nil {
			t.Fatal(err)
		}
		b.Commit()
		if _, xp := orbs(); xp != 7 {
			t.Errorf("%d experience after the furnace gave its 7", xp)
		}
	})
}

// TestDrop checks drops: the player drops what the handler lets it, and
// the slot keeps what it did not drop.
func TestDrop(t *testing.T) {
	inTx(t, func(tx *world.Tx) {
		o := &fakeOwner{mode: world.GameModeSurvival}
		b, inv := ownerBatch(tx, nil, o)
		_ = inv.Main.SetItem(0, apples(10))
		var log []string
		inv.Main.Handle(cancelling{log: &log, cancel: "drop 1"})
		if err := b.Drop(ref(inv.Main, 0, 5), 3); err != nil {
			t.Fatal(err)
		}
		if len(o.dropped) != 0 {
			t.Fatalf("dropped before Commit: %v", o.dropped)
		}
		b.Commit()
		if len(o.dropped) != 1 || !o.dropped[0].Equal(apples(3)) || !slotOf(inv.Main, 0).Equal(apples(7)) {
			t.Fatalf("dropped %v, %v left", o.dropped, slotOf(inv.Main, 0))
		}
		b, inv = ownerBatch(tx, nil, o)
		_ = inv.Main.SetItem(0, apples(7))
		inv.Main.Handle(cancelling{log: &log, cancel: "drop 1"})
		if err := b.Drop(ref(inv.Main, 0, 5), 8); err == nil {
			t.Error("eight apples of seven were dropped")
		}
		o.refuseDrops = true
		if err := b.Drop(ref(inv.Main, 0, 5), 2); err != nil {
			t.Fatal(err)
		}
		b.Commit()
		if !slotOf(inv.Main, 0).Equal(apples(7)) {
			t.Errorf("%v left of a drop the player did not make", slotOf(inv.Main, 0))
		}
		b, inv = ownerBatch(tx, nil, o)
		inv.Main.Handle(cancelling{log: &log, cancel: "drop 1"})
		_ = inv.Main.SetItem(1, apples(1))
		if err := b.Drop(ref(inv.Main, 1, 5), 1); err == nil {
			t.Error("a drop the handler cancelled was made")
		}
		if want := []string{"drop 0 of 3", "drop 0 of 2", "drop 1 of 1"}; !slices.Equal(log, want) {
			t.Errorf("the handler saw %q, want %q", log, want)
		}
		// Rollback must not drop the item entity and must restore the slot.
		o.refuseDrops = false
		o.dropped = nil
		b, inv = ownerBatch(tx, nil, o)
		_ = inv.Main.SetItem(0, apples(5))
		if err := b.Drop(ref(inv.Main, 0, 5), 3); err != nil {
			t.Fatal(err)
		}
		b.Rollback()
		b.Commit()
		if len(o.dropped) != 0 || !slotOf(inv.Main, 0).Equal(apples(5)) {
			t.Errorf("after rollback: dropped %v, slot 0 holds %v", o.dropped, slotOf(inv.Main, 0))
		}
	})
}

// TestDestroyAndTouch checks that only a player with the creative
// inventory destroys items, no more than there are, and that Touch
// journals a slot as it is.
func TestDestroyAndTouch(t *testing.T) {
	for _, mode := range []world.GameMode{world.GameModeSurvival, world.GameModeCreative, world.GameModeSpectator} {
		inTx(t, func(tx *world.Tx) {
			b, inv := ownerBatch(tx, nil, &fakeOwner{mode: mode})
			_ = inv.Main.SetItem(0, apples(10))
			err := b.Destroy(ref(inv.Main, 0, 0), 4)
			if (err == nil) != mode.CreativeInventory() {
				t.Fatalf("%T: Destroy: %v", mode, err)
			}
			if err == nil && !slotOf(inv.Main, 0).Equal(apples(6)) {
				t.Errorf("%T: %v left of ten apples, four destroyed", mode, slotOf(inv.Main, 0))
			}
			if mode.CreativeInventory() {
				if err := b.Destroy(ref(inv.Main, 0, 0), 7); err == nil {
					t.Errorf("%T: seven apples of six destroyed", mode)
				}
			}
		})
	}
	inTx(t, func(tx *world.Tx) {
		b, inv := ownerBatch(tx, nil, &fakeOwner{mode: world.GameModeSurvival})
		pickaxe := item.NewStack(item.Pickaxe{Tier: item.ToolTierIron}, 1).Damage(3)
		_ = inv.Main.SetItem(4, pickaxe)
		if err := b.Touch(ref(inv.Main, 4, 9)); err != nil {
			t.Fatal(err)
		}
		if c := b.Changes(); len(c) != 1 || c[0].Ref.Name != 9 || !c[0].Before.Equal(pickaxe) || !c[0].After.Equal(pickaxe) {
			t.Errorf("Touch journalled %v", c)
		}
	})
}

// TestCreateCreative checks that a creative item is made a full stack in
// the result slot, for a player with the creative inventory only, of an
// index of creative.Items().
func TestCreateCreative(t *testing.T) {
	// The server registers the creative items of the game; a test has
	// none but those it registers.
	creative.RegisterItem(creative.Item{Stack: apples(1)})
	inTx(t, func(tx *world.Tx) {
		b, inv := ownerBatch(tx, nil, &fakeOwner{mode: world.GameModeSurvival})
		if err := b.CreateCreative(0); err == nil {
			t.Error("a creative item was made in survival")
		}
		b, inv = ownerBatch(tx, nil, &fakeOwner{mode: world.GameModeCreative})
		for _, i := range []int{-1, len(creativeItems())} {
			if err := b.CreateCreative(i); err == nil {
				t.Errorf("creative item %d of %d was made", i, len(creativeItems()))
			}
		}
		i := slices.IndexFunc(creativeItems(), func(s item.Stack) bool { return s.Item() == item.Apple{} })
		if err := b.CreateCreative(i); err != nil {
			t.Fatal(err)
		}
		if got := slotOf(inv.UI, menu.UIResult); !got.Equal(apples(64)) {
			t.Errorf("the result slot holds %v, want 64 apples", got)
		}
	})
}

// creativeItems returns the stacks of the creative items.
func creativeItems() []item.Stack {
	var stacks []item.Stack
	for _, it := range creative.Items() {
		stacks = append(stacks, it.Stack)
	}
	return stacks
}
