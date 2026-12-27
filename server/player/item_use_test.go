package player

import (
	"context"
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

func TestLodestoneCompassBindRelinkAndBreak(t *testing.T) {
	t.Parallel()
	withItemUsePlayer(t, Config{}, func(tx *world.Tx, p *Player) {
		first, second := cube.Pos{1, 64, 0}, cube.Pos{2, 64, 0}
		tx.SetBlock(first, block.Lodestone{}, nil)
		tx.SetBlock(second, block.Lodestone{}, nil)
		p.SetHeldItems(item.NewStack(item.Compass{}, 2), item.Stack{})

		p.UseItemOnBlock(first, cube.FaceUp, mgl64.Vec3{})
		held, _ := p.HeldItems()
		if held.Count() != 1 || held.Item() != (item.Compass{}) {
			t.Fatalf("held stack after bind = %#v x%d, want one regular compass", held.Item(), held.Count())
		}
		slot, ok := p.Inventory().FirstFunc(func(stack item.Stack) bool {
			compass, ok := stack.Item().(item.Compass)
			return ok && compass.TrackingHandle != 0
		})
		if !ok {
			t.Fatal("linked compass was not added to inventory")
		}
		linked, err := p.Inventory().Item(slot)
		if err != nil {
			t.Fatal(err)
		}
		firstHandle := linked.Item().(item.Compass).TrackingHandle
		if pos, dim, ok := tx.World().TrackedPosition(firstHandle); !ok || pos != first || dim != 0 {
			t.Fatalf("first target = %v, %d, %v; want %v, 0, true", pos, dim, ok, first)
		}

		p.SetHeldItems(linked, item.Stack{})
		p.UseItemOnBlock(second, cube.FaceUp, mgl64.Vec3{})
		held, _ = p.HeldItems()
		secondHandle := held.Item().(item.Compass).TrackingHandle
		if held.Count() != 1 || secondHandle == 0 || secondHandle == firstHandle {
			t.Fatalf("relinked compass = %#v x%d", held.Item(), held.Count())
		}
		tx.SetBlock(second, block.Air{}, nil)
		if _, _, ok := tx.World().TrackedPosition(secondHandle); ok {
			t.Fatal("broken lodestone remained tracked")
		}
	})
}

func TestConsumableCompletesFromTicks(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name     string
		repeated bool
	}{
		{name: "missing completion packet"},
		{name: "repeated use packets", repeated: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			withItemUsePlayer(t, Config{Food: 10}, func(_ *world.Tx, p *Player) {
				p.SetHeldItems(item.NewStack(item.Apple{}, 2), item.Stack{})
				p.UseItem()
				for tick := int64(1); tick <= 33; tick++ {
					if test.repeated {
						p.UseItem()
					}
					if p.UsingItem() {
						p.tickItemUse(tick)
					}
				}

				held, _ := p.HeldItems()
				if held.Count() != 1 || p.Food() != 14 || p.UsingItem() {
					t.Fatalf("unexpected completed consumption: held=%v food=%v using=%v", held.Count(), p.Food(), p.UsingItem())
				}
				p.UseItem()
				p.UseItem()
				if held, _ = p.HeldItems(); held.Count() != 1 || p.UsingItem() {
					t.Fatalf("stale completion packets restarted consumption: held=%v using=%v", held.Count(), p.UsingItem())
				}
			})
		})
	}
}

func TestUseItemRespectsGameModeInteraction(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name string
		mode world.GameMode
		want int
	}{
		{name: "spectator", mode: world.GameModeSpectator},
		{name: "survival", mode: world.GameModeSurvival, want: 1},
		{name: "creative", mode: world.GameModeCreative, want: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			withItemUsePlayer(t, Config{GameMode: test.mode}, func(_ *world.Tx, p *Player) {
				probe := &usableProbe{}
				p.SetHeldItems(item.NewStack(probe, 1), item.Stack{})
				p.UseItem()
				if probe.uses != test.want {
					t.Fatalf("item uses = %d, want %d", probe.uses, test.want)
				}
			})
		})
	}
}

func TestConsumableCancellationStopsUse(t *testing.T) {
	t.Parallel()
	withItemUsePlayer(t, Config{Food: 10}, func(_ *world.Tx, p *Player) {
		h := &cancelConsumeHandler{}
		p.h = h
		p.SetHeldItems(item.NewStack(item.Apple{}, 1), item.Stack{})
		p.UseItem()
		for tick := int64(1); tick <= 40 && p.UsingItem(); tick++ {
			p.tickItemUse(tick)
		}

		held, _ := p.HeldItems()
		if h.calls != 1 || held.Count() != 1 || p.Food() != 10 || p.UsingItem() {
			t.Fatalf("cancelled consumption changed state: calls=%v held=%v food=%v using=%v", h.calls, held.Count(), p.Food(), p.UsingItem())
		}
	})
}

func TestItemUseCancelledByHeldItemChanges(t *testing.T) {
	t.Parallel()
	t.Run("slot switch", func(t *testing.T) {
		withItemUsePlayer(t, Config{Food: 10}, func(_ *world.Tx, p *Player) {
			p.SetHeldItems(item.NewStack(item.Apple{}, 1), item.Stack{})
			_ = p.Inventory().SetItem(1, item.NewStack(item.Apple{}, 1))
			p.UseItem()
			if err := p.SetHeldSlot(1); err != nil {
				t.Fatal(err)
			}
			if p.UsingItem() {
				t.Fatal("slot switch did not cancel item use")
			}
		})
	})

	t.Run("stack state", func(t *testing.T) {
		withItemUsePlayer(t, Config{Food: 10}, func(_ *world.Tx, p *Player) {
			p.SetHeldItems(item.NewStack(item.Apple{}, 2), item.Stack{})
			p.UseItem()
			p.SetHeldItems(item.NewStack(item.Apple{}, 1), item.Stack{})
			p.tickItemUse(1)
			if p.UsingItem() {
				t.Fatal("held stack change did not cancel item use")
			}
		})
	})
}

func TestChargeableCompletesFromTicks(t *testing.T) {
	t.Parallel()
	withItemUsePlayer(t, Config{}, func(_ *world.Tx, p *Player) {
		p.SetHeldItems(item.NewStack(item.Crossbow{}, 1), item.Stack{})
		_ = p.Inventory().SetItem(1, item.NewStack(item.Arrow{}, 2))
		p.UseItem()
		for tick := int64(1); tick <= 25; tick++ {
			p.UseItem()
			p.tickItemUse(tick)
		}

		held, _ := p.HeldItems()
		crossbow := held.Item().(item.Crossbow)
		arrows, _ := p.Inventory().Item(1)
		if crossbow.Item.Empty() || arrows.Count() != 1 || p.UsingItem() {
			t.Fatalf("charge did not complete once: loaded=%v arrows=%v using=%v", !crossbow.Item.Empty(), arrows.Count(), p.UsingItem())
		}
		p.UseItem()
		p.UseItem()
		held, _ = p.HeldItems()
		if held.Item().(item.Crossbow).Item.Empty() {
			t.Fatal("stale use packet released completed crossbow")
		}
	})
}

func TestCrossbowChargeNoSlotSpam(t *testing.T) {
	t.Parallel()
	var invCalls, offHandCalls int
	var usingAfter bool
	inv := inventory.New(36, func(int, item.Stack, item.Stack) { invCalls++ })
	off := inventory.New(1, func(int, item.Stack, item.Stack) { offHandCalls++ })
	withItemUsePlayer(t, Config{Inventory: inv, OffHand: off}, func(_ *world.Tx, p *Player) {
		p.SetHeldItems(item.NewStack(item.Crossbow{}, 1), item.Stack{})
		_ = p.Inventory().SetItem(1, item.NewStack(item.Arrow{}, 2))
		p.UseItem()
		invCalls, offHandCalls = 0, 0
		for tick := int64(1); tick <= 20; tick++ {
			p.tickItemUse(tick)
		}
		usingAfter = p.UsingItem()
	})
	if invCalls != 0 || offHandCalls != 0 {
		t.Fatalf("charging ticks emitted slot callbacks before completion: inv=%d offHand=%d", invCalls, offHandCalls)
	}
	if !usingAfter {
		t.Fatal("crossbow finished charging before 20 ticks elapsed")
	}
}

func TestArmourEquipUseBroadcastsSound(t *testing.T) {
	t.Parallel()
	w, near := clientTestWorld(t)
	withClientPlayer(t, w, nil, func(_ *world.Tx, p *Player) {
		near.Reset()
		p.SetHeldItems(item.NewStack(item.Helmet{Tier: item.ArmourTierIron{}}, 1), item.Stack{})
		p.useContext().SwapHeldWithArmour(0)
	})

	calls := near.CallsTo("ViewSound")
	var sawEquip bool
	for _, call := range calls {
		if len(call.Args) >= 2 {
			if _, ok := call.Args[1].(sound.EquipItem); ok {
				sawEquip = true
			}
		}
	}
	if !sawEquip {
		t.Fatalf("SwapHeldWithArmour did not broadcast sound.EquipItem to viewers; got %d ViewSound calls", len(calls))
	}
}

func TestReleasableRequiresActiveUseAndReleasesOnce(t *testing.T) {
	t.Parallel()
	withItemUsePlayer(t, Config{}, func(_ *world.Tx, p *Player) {
		p.SetHeldItems(item.NewStack(item.Bow{}, 1), item.Stack{})
		_ = p.Inventory().SetItem(1, item.NewStack(item.Arrow{}, 2))
		p.ReleaseItem()
		if arrows, _ := p.Inventory().Item(1); arrows.Count() != 2 {
			t.Fatal("release without active use consumed an arrow")
		}

		probe := &releasableProbe{}
		p.SetHeldItems(item.NewStack(probe, 1), item.Stack{})
		p.UseItem()
		for tick := int64(1); tick <= 3; tick++ {
			p.tickItemUse(tick)
		}
		p.ReleaseItem()
		p.ReleaseItem()
		if probe.releases != 1 || probe.duration < 150*time.Millisecond {
			t.Fatalf("item release was not stable: releases=%v duration=%v", probe.releases, probe.duration)
		}
	})
}

type cancelConsumeHandler struct {
	NopHandler
	calls int
}

func (h *cancelConsumeHandler) HandleItemConsume(ctx *Context, _ item.Stack) {
	h.calls++
	ctx.Cancel()
}

type releasableProbe struct {
	releases int
	duration time.Duration
}

func (p *releasableProbe) Release(_ item.Releaser, _ *world.Tx, _ *item.UseContext, duration time.Duration) {
	p.releases++
	p.duration = duration
}

func (p *releasableProbe) Requirements() []item.Stack { return nil }
func (*releasableProbe) EncodeItem() (string, int16)  { return "test:releasable", 0 }

type usableProbe struct{ uses int }

func (p *usableProbe) Use(_ *world.Tx, _ item.User, _ *item.UseContext) bool {
	p.uses++
	return true
}

func (*usableProbe) EncodeItem() (string, int16) { return "test:usable", 0 }

func withItemUsePlayer(t *testing.T, cfg Config, f func(tx *world.Tx, p *Player)) {
	t.Helper()
	w := world.New()
	t.Cleanup(func() { _ = w.Close() })
	pos := mgl64.Vec3{0.5, 64, 0.5}
	cfg.Position = pos
	handle := world.EntitySpawnOpts{Position: pos, ID: uuid.New()}.New(Type, cfg)
	if err := w.Do(func(tx *world.Tx) {
		f(tx, tx.AddEntity(handle).(*Player))
	}).Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
}
