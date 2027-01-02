package player

import (
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/event"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

func TestItemUseRechecksHandsAfterEvent(t *testing.T) {
	withItemUsePlayer(t, Config{Food: 10}, func(_ *world.Tx, p *Player) {
		probe := &usableProbe{}
		p.SetCooldown(probe, time.Hour)
		sub := event.On(p.Events(), event.PriorityNormal, func(*ItemUseEvent) {
			p.SetHeldItems(item.NewStack(probe, 1), item.Stack{})
		})
		p.UseItem()
		sub.Unsubscribe()
		if probe.uses != 0 {
			t.Error("the event switched to an item on cooldown and used it")
		}

		p.SetHeldItems(item.NewStack(item.Apple{}, 1), item.Stack{})
		p.UseItem()
		event.On(p.Events(), event.PriorityNormal, func(e *ItemUseEvent) {
			p.SetHeldItems(item.Stack{}, item.Stack{})
			e.Cancel()
		})
		p.UseItem()
		if p.UsingItem() {
			t.Error("cancelled use left the removed apple active")
		}
	})
}

func TestItemUseShieldFallback(t *testing.T) {
	withItemUsePlayer(t, Config{Food: 10}, func(_ *world.Tx, p *Player) {
		shield := item.NewStack(item.Shield{}, 1)
		p.SetHeldItems(item.Stack{}, shield)
		p.SetCooldown(item.Shield{}, time.Hour)
		p.UseItem()
		if p.UsingItem() {
			t.Error("the off-hand fallback raised a shield on cooldown")
		}
		p.SetCooldown(item.Shield{}, 0)
		p.UseItem()
		if !p.UsingOffHand() {
			t.Fatal("the available shield was not raised")
		}
		p.SetHeldItems(item.NewStack(item.Apple{}, 1), shield)
		p.UseItem()
		if !p.UsingOffHand() {
			t.Error("a repeated packet interrupted the active shield")
		}
		p.ReleaseItem()
		p.UseItem()
		p.UseOffHandItem()
		if !p.UsingItem() || p.UsingOffHand() {
			t.Error("off-hand input interrupted the main-hand apple")
		}
	})
}

func TestItemUseEquipDoesNotAlsoRaiseShield(t *testing.T) {
	withItemUsePlayer(t, Config{}, func(_ *world.Tx, p *Player) {
		p.SetHeldItems(item.NewStack(item.TurtleShell{}, 1), item.NewStack(item.Shield{}, 1))
		p.UseItem()
		if !p.hasTurtleHelmet.Load() || p.UsingItem() {
			t.Errorf("equipping with an off-hand shield: helmet=%v using=%v", p.hasTurtleHelmet.Load(), p.UsingItem())
		}
	})
}

func TestItemConsumeEventCannotConsumeReplacement(t *testing.T) {
	for _, change := range []string{"slot", "stack", "empty"} {
		t.Run(change, func(t *testing.T) {
			withItemUsePlayer(t, Config{Food: 10}, func(_ *world.Tx, p *Player) {
				other := item.NewStack(item.Diamond{}, 2)
				p.SetHeldItems(item.NewStack(item.Apple{}, 1), item.Stack{})
				event.On(p.Events(), event.PriorityNormal, func(*ItemConsumeEvent) {
					switch change {
					case "slot":
						_ = p.Inventory().SetItem(1, other)
						_ = p.SetHeldSlot(1)
					case "stack":
						p.SetHeldItems(other, item.Stack{})
					case "empty":
						other = item.Stack{}
						p.SetHeldItems(other, item.Stack{})
					}
				})
				p.UseItem()
				p.usingTicks = 40
				p.tickItemUse(41)
				held, _ := p.HeldItems()
				if !held.Equal(other) || p.Food() != 10 || p.UsingItem() || p.itemUseRecentlyCompleted {
					t.Errorf("after replacement: count=%d food=%d using=%v completed=%v", held.Count(), p.Food(), p.UsingItem(), p.itemUseRecentlyCompleted)
				}
			})
		})
	}
}

type switchOnRelease struct {
	NopHandler
	player *Player
}

func (h switchOnRelease) HandleItemRelease(*Context, item.Stack, time.Duration) {
	_ = h.player.SetHeldSlot(1)
}

func TestItemReleaseHandlerSwitchesSlot(t *testing.T) {
	withItemUsePlayer(t, Config{}, func(_ *world.Tx, p *Player) {
		probe := &releasableProbe{}
		p.SetHeldItems(item.NewStack(probe, 1), item.Stack{})
		p.Handle(switchOnRelease{player: p})
		p.UseItem()
		p.ReleaseItem()
		if probe.releases != 0 || p.UsingItem() {
			t.Errorf("released after a slot change: releases=%d using=%v", probe.releases, p.UsingItem())
		}
	})
}

type emptyOnUseTick struct{ releasableProbe }

func (*emptyOnUseTick) UseTick(*world.Tx, item.User, item.Stack, int) item.Stack { return item.Stack{} }
func (*emptyOnUseTick) UseDurationTicks() int                                    { return 0 }

func TestItemUseTickEmptiesStack(t *testing.T) {
	withItemUsePlayer(t, Config{}, func(_ *world.Tx, p *Player) {
		p.SetHeldItems(item.NewStack(&emptyOnUseTick{}, 1), item.Stack{})
		p.UseItem()
		p.tickItemUse(1)
		held, _ := p.HeldItems()
		if !held.Empty() || p.UsingItem() || !p.usingStack.Empty() {
			t.Error("empty tick result kept an item in use")
		}
	})
}

func TestItemUseOffHandCompletion(t *testing.T) {
	withItemUsePlayer(t, Config{Food: 10}, func(_ *world.Tx, p *Player) {
		p.SetAllowAnyOffHand(true)
		main := item.NewStack(item.Shield{}, 1)
		p.SetHeldItems(main, item.NewStack(item.Apple{}, 1))
		p.UseOffHandItem()
		p.usingTicks = 40
		p.tickItemUse(41)
		held, left := p.HeldItems()
		if !held.Equal(main) || !left.Empty() || p.Food() <= 10 || p.UsingItem() {
			t.Fatal("off-hand consumption did not finish in the correct hand")
		}
		p.UseItem()
		if !p.UsingItem() || p.UsingOffHand() {
			t.Error("off-hand completion suppressed use of the main hand")
		}
	})
}

func TestItemUseOffHandCharge(t *testing.T) {
	withItemUsePlayer(t, Config{}, func(_ *world.Tx, p *Player) {
		p.SetAllowAnyOffHand(true)
		main := item.NewStack(item.Diamond{}, 1)
		p.SetHeldItems(main, item.NewStack(item.Crossbow{}, 1))
		_ = p.Inventory().SetItem(1, item.NewStack(item.Arrow{}, 2))
		p.UseOffHandItem()
		p.usingTicks = 25
		p.tickItemUse(26)
		held, left := p.HeldItems()
		bow, ok := left.Item().(item.Crossbow)
		arrows, _ := p.Inventory().Item(1)
		if !held.Equal(main) || !ok || bow.Item.Empty() || arrows.Count() != 1 || p.UsingItem() {
			t.Errorf("charged the wrong hand: main=%T off=%T loaded=%v arrows=%d", held.Item(), left.Item(), !bow.Item.Empty(), arrows.Count())
		}
	})
}

type interruptedCharge struct{ item.Crossbow }

func (interruptedCharge) ContinueCharge(r item.Releaser, _ *world.Tx, _ *item.UseContext, _ time.Duration) {
	r.ReleaseItem()
}

func TestItemUseChargeInterrupted(t *testing.T) {
	withItemUsePlayer(t, Config{}, func(_ *world.Tx, p *Player) {
		bow := item.NewStack(interruptedCharge{}, 1)
		p.SetHeldItems(bow, item.NewStack(item.Arrow{}, 1))
		p.UseItem()
		if !p.UsingItem() {
			t.Fatal("charge did not start")
		}
		p.usingTicks = 25
		p.tickItemUse(26)
		main, off := p.HeldItems()
		if p.UsingItem() || p.itemUseRecentlyCompleted || !main.Equal(bow) || off.Count() != 1 {
			t.Error("interrupted charge completed or consumed ammunition")
		}
	})
}

func TestFishingHookLifecycle(t *testing.T) {
	w := world.Config{Synchronous: true, Entities: entity.DefaultRegistry}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		p := tx.AddEntity(world.EntitySpawnOpts{}.New(Type, Config{})).(*Player)
		rod := item.NewStack(item.FishingRod{}, 1)
		p.SetHeldItems(rod, item.Stack{})
		if p.StartFishing(nil, rod) || p.StartFishing(tx, item.Stack{}) {
			t.Error("cast with no transaction or an empty rod")
		}
		if !p.StartFishing(tx, rod) || !p.IsFishing() || p.StartFishing(tx, rod) {
			t.Fatal("expected exactly one active hook")
		}
		hook := p.fishingHook
		if p.StopFishing(nil, true) != 0 || !p.IsFishing() {
			t.Error("invalid transaction lost the live hook")
		}
		e, _ := hook.Entity(tx)
		tx.RemoveEntity(e)
		if p.IsFishing() || !hook.Closed() {
			t.Error("detached hook was not retired")
		}
		for _, reel := range []bool{false, true} {
			if !p.StartFishing(tx, rod) {
				t.Fatal("failed to recast")
			}
			hook = p.fishingHook
			p.StopFishing(tx, reel)
			if p.IsFishing() || !hook.Closed() || p.StopFishing(tx, reel) != 0 {
				t.Errorf("hook survived stop, reel=%v", reel)
			}
		}
	})
}

func TestItemUseOffHandLoadedCrossbow(t *testing.T) {
	w := world.Config{Synchronous: true, Entities: entity.DefaultRegistry}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		p := tx.AddEntity(world.EntitySpawnOpts{}.New(Type, Config{})).(*Player)
		p.SetAllowAnyOffHand(true)
		main := item.NewStack(item.Diamond{}, 1)
		loaded := item.NewStack(item.Crossbow{Item: item.NewStack(item.Arrow{}, 1)}, 1)
		p.SetHeldItems(main, loaded)

		p.UseOffHandItem()

		held, off := p.HeldItems()
		if !held.Equal(main) {
			t.Errorf("firing the off-hand crossbow replaced the main-hand diamond with %T", held.Item())
		}
		bow, ok := off.Item().(item.Crossbow)
		if !ok || !bow.Item.Empty() || p.UsingItem() {
			t.Errorf("after firing: off-hand=%T loaded=%v using=%v", off.Item(), !bow.Item.Empty(), p.UsingItem())
		}
		if off.Durability() != loaded.Durability()-1 {
			t.Errorf("off-hand durability = %d, want %d", off.Durability(), loaded.Durability()-1)
		}
	})
}
