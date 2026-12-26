package menu_test

import (
	"math"
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/world"
)

func TestBeaconPayTwiceAndMissingBlock(t *testing.T) {
	pos := cube.Pos{0, 64, 0}
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		beaconOfLevel(tx, pos, 4)
		m := menu.OpenBlock(tx, pos, &fakeViewer{}, nil)
		b, inv := testBatch(tx, m, nil)
		_ = inv.UI.SetItem(menu.UIBeaconPayment, item.NewStack(item.IronIngot{}, 2))
		if err := b.PayBeacon(effect.Speed, nil); err != nil {
			t.Fatal(err)
		}
		if err := b.PayBeacon(nil, effect.Regeneration); err != nil {
			t.Fatal(err)
		}
		b.Commit()
		got := tx.Block(pos).(block.Beacon)
		if got.Primary != effect.Speed || got.Secondary != effect.Regeneration {
			t.Fatalf("beacon effects = (%T, %T), want (Speed, Regeneration)", got.Primary, got.Secondary)
		}

		// Beacon removed before Commit must not be recreated.
		b, inv = testBatch(tx, m, nil)
		_ = inv.UI.SetItem(menu.UIBeaconPayment, item.NewStack(item.IronIngot{}, 1))
		if err := b.PayBeacon(effect.Haste, nil); err != nil {
			t.Fatal(err)
		}
		tx.SetBlock(pos, block.Air{}, nil)
		b.Commit()
		if _, air := tx.Block(pos).(block.Air); !air {
			t.Fatalf("removed beacon was recreated as %T", tx.Block(pos))
		}
	})
}

func TestAnvilMaxIntCostAndMissingBlock(t *testing.T) {
	pos := cube.Pos{0, 64, 0}
	w, _ := newWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		o := &stationOwner{mode: world.GameModeSurvival, level: 30}
		b, _ := stationBatch(t, tx, pos, block.Anvil{Type: block.UndamagedAnvil()}, o, map[int]item.Stack{
			menu.UIAnvilInput:    item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1).WithAnvilCost(math.MaxInt),
			menu.UIAnvilMaterial: item.NewStack(item.IronIngot{}, 1),
		})
		if err := b.Repair(name("Overflow")); err == nil {
			t.Fatal("expected max-int anvil cost to be refused as impossible, not wrap around")
		}
		if len(b.Changes()) != 0 {
			t.Fatalf("refused repair made %d changes", len(b.Changes()))
		}

		// Anvil removed before Commit must never be worn/recreated.
		for range 50 {
			o = &stationOwner{mode: world.GameModeSurvival, level: 30}
			b, _ = stationBatch(t, tx, pos, block.Anvil{Type: block.UndamagedAnvil()}, o, map[int]item.Stack{
				menu.UIAnvilInput: item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1),
			})
			if err := b.Repair(name("Blade")); err != nil {
				t.Fatal(err)
			}
			tx.SetBlock(pos, block.Air{}, nil)
			b.Commit()
			if _, air := tx.Block(pos).(block.Air); !air {
				t.Fatalf("removed anvil was recreated as %T", tx.Block(pos))
			}
		}
	})
}

func TestDropReturnUndroppedRecordsChanges(t *testing.T) {
	inTx(t, func(tx *world.Tx) {
		o := &fakeOwner{mode: world.GameModeSurvival, refuseDrops: true}
		b, inv := ownerBatch(tx, nil, o)
		_ = inv.Main.SetItem(0, apples(5))
		if err := b.Drop(ref(inv.Main, 0, 7), 3); err != nil {
			t.Fatal(err)
		}
		b.Commit()
		if !slotOf(inv.Main, 0).Equal(apples(5)) {
			t.Fatalf("slot 0 = %v, want 5 apples", slotOf(inv.Main, 0))
		}
		changes := b.Changes()
		if len(changes) < 2 {
			t.Fatalf("expected drop and restore recorded in changes, got %d", len(changes))
		}
		last := changes[len(changes)-1]
		if last.Ref.Index != 0 || !last.After.Equal(apples(5)) {
			t.Fatalf("last change = (slot %d, %v), want (slot 0, 5 apples)", last.Ref.Index, last.After)
		}
	})
}

func TestCrafterRollbackRestoresDisabledSlots(t *testing.T) {
	inTx(t, func(tx *world.Tx) {
		pos := cube.Pos{0, 64, 0}
		c := block.NewCrafter()
		c, ok := c.SetSlotDisabled(0, true)
		if !ok {
			t.Fatal("failed to disable crafter slot 0")
		}
		tx.SetBlock(pos, c, nil)
		m := menu.OpenBlock(tx, pos, &fakeViewer{}, nil)
		b, inv := ownerBatch(tx, m, &fakeOwner{mode: world.GameModeSurvival})
		_ = inv.Main.SetItem(0, apples(1))
		if err := b.Move(ref(inv.Main, 0, 1), ref(m.Inventory(), 0, 2), 1); err != nil {
			t.Fatal(err)
		}
		b.Rollback()
		got := tx.Block(pos).(block.Crafter)
		if got.DisabledSlots&(1<<0) == 0 {
			t.Fatalf("Rollback did not restore crafter DisabledSlots bit 0 (mask=%#x)", got.DisabledSlots)
		}
	})
}

func TestMoveRejectsInvalidSmelterAndBrewerSlots(t *testing.T) {
	inTx(t, func(tx *world.Tx) {
		pos := cube.Pos{0, 64, 0}
		tx.SetBlock(pos, block.NewFurnace(cube.North), nil)
		m := menu.OpenBlock(tx, pos, &fakeViewer{}, nil)
		b, inv := ownerBatch(tx, m, &fakeOwner{mode: world.GameModeSurvival})
		_ = inv.Main.SetItem(0, item.NewStack(item.IronIngot{}, 1))
		_ = inv.Main.SetItem(1, item.NewStack(item.Coal{}, 1))
		_ = inv.Main.SetItem(2, item.NewStack(item.Bucket{}, 1))
		if err := b.Move(ref(inv.Main, 0, 1), ref(m.Inventory(), 2, 2), 1); err == nil {
			t.Fatal("expected moving into furnace output slot 2 to be refused")
		}
		if err := b.Move(ref(inv.Main, 0, 1), ref(m.Inventory(), 1, 3), 1); err == nil {
			t.Fatal("expected moving non-fuel into furnace fuel slot 1 to be refused")
		}
		if err := b.Move(ref(inv.Main, 1, 1), ref(m.Inventory(), 1, 3), 1); err != nil {
			t.Fatalf("expected coal in furnace fuel slot 1: %v", err)
		}
		_ = m.Inventory().SetItem(1, item.Stack{})
		if err := b.Move(ref(inv.Main, 2, 1), ref(m.Inventory(), 1, 3), 1); err != nil {
			t.Fatalf("expected empty bucket in furnace fuel slot 1: %v", err)
		}
		if err := b.Swap(ref(inv.Main, 0, 1), ref(m.Inventory(), 1, 3)); err == nil {
			t.Fatal("expected swapping iron ingot into furnace fuel slot 1 to be refused")
		}

		tx.SetBlock(pos, block.NewBrewingStand(), nil)
		m = menu.OpenBlock(tx, pos, &fakeViewer{}, nil)
		b, inv = ownerBatch(tx, m, &fakeOwner{mode: world.GameModeSurvival})
		_ = inv.Main.SetItem(0, item.NewStack(block.Stone{}, 1))
		_ = inv.Main.SetItem(1, item.NewStack(item.BlazePowder{}, 1))
		_ = inv.Main.SetItem(2, item.NewStack(item.GlassBottle{}, 2))
		if err := b.Move(ref(inv.Main, 0, 1), ref(m.Inventory(), 0, 1), 1); err == nil {
			t.Fatal("expected stone in brewer ingredient slot 0 to be refused")
		}
		if err := b.Move(ref(inv.Main, 0, 1), ref(m.Inventory(), 4, 4), 1); err == nil {
			t.Fatal("expected stone in brewer fuel slot 4 to be refused")
		}
		if err := b.Move(ref(inv.Main, 1, 1), ref(m.Inventory(), 4, 4), 1); err != nil {
			t.Fatalf("expected blaze powder in brewer fuel slot 4: %v", err)
		}
		if err := b.Move(ref(inv.Main, 2, 1), ref(m.Inventory(), 1, 1), 2); err == nil {
			t.Fatal("expected 2 glass bottles in brewer potion slot 1 to be refused")
		}
		if err := b.Move(ref(inv.Main, 2, 1), ref(m.Inventory(), 1, 1), 1); err != nil {
			t.Fatalf("expected 1 glass bottle in brewer potion slot 1: %v", err)
		}
	})
}
