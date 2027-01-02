package player

import (
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/client/clienttest"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/event"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/world"
)

func TestCooldownClearAndExpiry(t *testing.T) {
	r := clienttest.New()
	withItemUsePlayer(t, Config{Client: r}, func(_ *world.Tx, p *Player) {
		p.SetCooldown(nil, time.Second)
		if p.HasCooldown(nil) || p.hasCooldowns.Load() {
			t.Error("nil item started a cooldown")
		}
		sword := item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1).Item()
		if n := testing.AllocsPerRun(100, func() { p.HasCooldown(sword) }); n != 0 {
			t.Errorf("empty cooldown check allocated %v times", n)
		}
		p.SetCooldown(item.Shield{}, time.Hour)
		for _, d := range []time.Duration{0, -time.Second} {
			p.SetCooldown(sword, time.Minute)
			r.Reset()
			p.SetCooldown(sword, d)
			if len(p.cooldowns) != 1 || !p.HasCooldown(item.Shield{}) || p.HasCooldown(sword) {
				t.Errorf("clearing %v left incorrect cooldowns", d)
			}
			if calls := r.CallsTo("ViewItemCooldown"); len(calls) != 1 || calls[0].Args[1] != time.Duration(0) {
				t.Errorf("clearing %v did not notify the client with zero", d)
			}
		}
		deadline := p.cooldowns["minecraft:shield"]
		p.cooldownExpire(deadline)
		if !p.cooldownActive("minecraft:shield", deadline) {
			t.Error("lost inclusive deadline")
		}
		p.cooldownExpire(deadline.Add(time.Nanosecond))
		if len(p.cooldowns) != 0 || p.hasCooldowns.Load() {
			t.Error("last expiration did not restore the empty fast path")
		}
	})
}

func TestHeldSlotChangeBoundsAndCancellation(t *testing.T) {
	r := clienttest.New()
	withItemUsePlayer(t, Config{Client: r}, func(_ *world.Tx, p *Player) {
		p.SetHeldItems(item.NewStack(item.Shield{}, 1), item.Stack{})
		p.UseItem()
		r.Reset()
		changes := 0
		sub := event.On(p.Events(), event.PriorityNormal, func(e *HeldSlotChangeEvent) {
			changes++
			e.Cancel()
		})
		if p.SetHeldSlot(-1) == nil || p.SetHeldSlot(9) == nil || p.SetHeldSlot(0) != nil || changes != 0 {
			t.Error("invalid or unchanged selection dispatched an event")
		}
		if err := p.SetHeldSlot(8); err != nil || !p.UsingItem() || changes != 1 {
			t.Errorf("cancelled switch: err=%v using=%v changes=%d", err, p.UsingItem(), changes)
		}
		if calls := r.CallsTo("SendHeldSlot"); len(calls) != 1 || calls[0].Args[0] != 0 || calls[0].Args[2] != true {
			t.Error("cancelled switch did not resync slot zero")
		}
		sub.Unsubscribe()
		if err := p.SetHeldSlot(8); err != nil || p.UsingItem() {
			t.Errorf("switch to last slot: err=%v using=%v", err, p.UsingItem())
		}
	})
	withItemUsePlayer(t, Config{Inventory: inventory.New(2, nil), HeldSlot: 2}, func(_ *world.Tx, p *Player) {
		p.SetHeldItems(item.NewStack(item.Apple{}, 1), item.Stack{})
		if s, _ := p.Inventory().Item(0); s.Empty() {
			t.Error("invalid initial selection did not fall back to slot zero")
		}
		if p.SetHeldSlot(2) == nil {
			t.Error("selected a slot missing from a custom inventory")
		}
	})
}

func TestInventoryTrackingAcrossHands(t *testing.T) {
	inv, off, armour := inventory.New(36, nil), inventory.New(1, nil), inventory.NewArmour(nil)
	filled := item.NewStack(item.FilledMap{}, 1)
	_ = inv.SetItem(0, filled)
	_ = off.SetItem(0, filled)
	armour.SetHelmet(item.NewStack(item.TurtleShell{}, 1))
	withItemUsePlayer(t, Config{Inventory: inv, OffHand: off, Armour: armour}, func(_ *world.Tx, p *Player) {
		if p.carriedMaps.Load() != 2 || !p.hasTurtleHelmet.Load() {
			t.Error("initial tracking missed carried equipment")
		}
		p.SetHeldItems(filled, item.Stack{})
		if p.carriedMaps.Load() != 1 {
			t.Error("map replacement or removal counted incorrectly")
		}
		p.SetHeldItems(item.Stack{}, item.Stack{})
		p.Armour().SetHelmet(item.Stack{})
		if p.carriedMaps.Load() != 0 || p.hasTurtleHelmet.Load() {
			t.Error("stale equipment after removal")
		}
	})
}

func TestInventoryCollectAndDrop(t *testing.T) {
	withItemUsePlayer(t, Config{}, func(tx *world.Tx, p *Player) {
		if n, ok := p.Collect(item.Stack{}); ok || n != 0 {
			t.Error("accepted empty pickup")
		}
		arrows := item.NewStack(item.Arrow{}, 63)
		p.SetHeldItems(item.Stack{}, arrows)
		n, ok := p.Collect(item.NewStack(item.Arrow{}, 4))
		main, off := p.HeldItems()
		if !ok || n != 4 || off.Count() != 64 || main.Count() != 3 {
			t.Error("pickup did not fill off hand first and keep the remainder")
		}
		if p.Drop(item.Stack{}) != 0 {
			t.Error("reported an empty drop")
		}
		sub := event.On(p.Events(), event.PriorityNormal, func(e *DropEvent) { e.Cancel() })
		if p.Drop(arrows) != 0 {
			t.Error("cancelled drop reported items")
		}
		sub.Unsubscribe()
		if n := p.Drop(arrows.Grow(2)); n != 64 {
			t.Errorf("drop reported %d items for one 64-item entity", n)
		}
		drops := 0
		for e := range tx.Entities() {
			if e.H().Type() == entity.ItemType {
				drops++
			}
		}
		if drops != 1 {
			t.Errorf("spawned %d drops, want one", drops)
		}
	})
}

func TestContainerSwitchAtSamePosition(t *testing.T) {
	withItemUsePlayer(t, Config{Client: clienttest.New()}, func(tx *world.Tx, p *Player) {
		inv := inventory.New(54, nil)
		closes := 0
		p.OpenVirtualContainer(inv, menu.VirtualDoubleChest, "Test", func(*world.Tx) { closes++ }, tx)
		pos := p.Menu().Pos()
		p.OpenBlockContainer(pos, nil)
		p.OpenEntityContainer(nil, inv, entity.ContainerMinecartChest, tx)
		p.OpenEntityContainer(p, nil, entity.ContainerMinecartChest, tx)
		if closes != 0 || p.Menu().Kind() != menu.Virtual {
			t.Error("invalid open request replaced the virtual menu")
		}
		tx.SetBlock(pos, block.CraftingTable{}, nil)
		p.OpenBlockContainer(pos, tx)
		if closes != 1 || p.Menu().Kind() != menu.Crafting {
			t.Error("virtual menu at the same position prevented opening the block")
		}
		cart := tx.AddEntity(entity.DefaultRegistry.Config().MinecartChest(world.EntitySpawnOpts{Position: p.Position()}))
		cartInv := cart.(interface{ Inventory() *inventory.Inventory }).Inventory()
		p.OpenEntityContainer(cart, cartInv, entity.ContainerMinecartChest, tx)
		if p.Menu().Kind() != menu.Entity {
			t.Fatal("entity menu did not open")
		}
		pos = p.Menu().Pos()
		tx.SetBlock(pos, block.CraftingTable{}, nil)
		p.OpenBlockContainer(pos, tx)
		if p.Menu().Kind() != menu.Crafting {
			t.Error("entity menu at the same position prevented opening the block")
		}
		p.CloseMenu(false)
	})
}
