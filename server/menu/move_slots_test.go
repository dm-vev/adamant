package menu_test

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/world"
)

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

func TestMoveBlocksSmelterOutputAndSwapMatchesBDS(t *testing.T) {
	inTx(t, func(tx *world.Tx) {
		pos := cube.Pos{0, 64, 0}
		tx.SetBlock(pos, block.NewFurnace(cube.North), nil)
		m := menu.OpenBlock(tx, pos, &fakeViewer{}, nil)
		b, inv := ownerBatch(tx, m, &fakeOwner{mode: world.GameModeSurvival})
		_ = inv.Main.SetItem(0, item.NewStack(item.Diamond{}, 1))
		_ = m.Inventory().SetItem(2, item.NewStack(item.IronIngot{}, 1))
		if err := b.Move(ref(inv.Main, 0, 1), ref(m.Inventory(), 2, 2), 1); err == nil {
			t.Fatal("expected moving into furnace output slot 2 to be refused")
		}
		if err := b.Swap(ref(inv.Main, 0, 1), ref(m.Inventory(), 2, 2)); err != nil {
			t.Fatalf("expected swapping with furnace output slot 2 to match BDS scenario: %v", err)
		}
	})
}
