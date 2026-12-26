package menu_test

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/recipe"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/world"
)

func TestDropReturnUndroppedMergesBeforeEmptySlots(t *testing.T) {
	inTx(t, func(tx *world.Tx) {
		o := &fakeOwner{mode: world.GameModeSurvival, refuseDrops: true}
		b, inv := ownerBatch(tx, nil, o)
		_ = inv.Main.SetItem(0, apples(3))
		_ = inv.Main.SetItem(2, apples(10))
		// Slot 1 is empty. Drop all 3 from slot 0: pass 0 should merge into
		// slot 2 (existing matching stack) instead of filling empty slot 1.
		if err := b.Drop(ref(inv.Main, 0, 10), 3); err != nil {
			t.Fatal(err)
		}
		b.Commit()
		if !slotOf(inv.Main, 2).Equal(apples(13)) {
			t.Fatalf("slot 2 = %v, want 13 apples (merged in pass 0)", slotOf(inv.Main, 2))
		}
		if !slotOf(inv.Main, 1).Empty() {
			t.Fatalf("slot 1 = %v, want empty (pass 0 must not fill empty slots)", slotOf(inv.Main, 1))
		}
		if !slotOf(inv.Main, 0).Empty() {
			t.Fatalf("slot 0 = %v, want empty after merging into slot 2", slotOf(inv.Main, 0))
		}

		// With no existing matching stack, dropping all items from slot 5
		// should refill slot 5 rather than earlier empty slot 0.
		b, inv = ownerBatch(tx, nil, o)
		_ = inv.Main.SetItem(2, item.Stack{})
		_ = inv.Main.SetItem(5, apples(4))
		if err := b.Drop(ref(inv.Main, 5, 11), 4); err != nil {
			t.Fatal(err)
		}
		b.Commit()
		if !slotOf(inv.Main, 5).Equal(apples(4)) {
			t.Fatalf("slot 5 = %v, want 4 apples restored to origin slot", slotOf(inv.Main, 5))
		}
		if !slotOf(inv.Main, 0).Empty() {
			t.Fatalf("slot 0 = %v, want empty", slotOf(inv.Main, 0))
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

func TestMultiCraftMapRollbackDoesNotAllocate(t *testing.T) {
	p := &mapProvider{maps: map[int64]world.MapData{42: {ID: 42, Scale: 1, Colors: make([]byte, 128*128)}}, nextID: 42}
	w := world.Config{Provider: p, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		pos := cube.Pos{0, 64, 0}
		tx.SetBlock(pos, block.CartographyTable{}, nil)
		m := menu.OpenBlock(tx, pos, &fakeViewer{}, nil)
		b, inv := ownerBatch(tx, m, &fakeOwner{mode: world.GameModeSurvival})
		source := item.NewStack(item.FilledMap{NativeID: 42, HasNativeID: true}, 1)
		_ = inv.UI.SetItem(menu.UICartographyInput, source)
		_ = inv.UI.SetItem(menu.UICartographyAdditional, item.NewStack(block.GlassPane{}, 1))

		mc, err := b.BeginMultiCraft(multi(mapLockUUID), 1)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range mc.Inputs() {
			if err := mc.Consume(r, 1); err != nil {
				t.Fatal(err)
			}
		}
		if err := mc.Finish(func(r item.Stack) bool { return r.Equal(source) }); err != nil {
			t.Fatal(err)
		}
		b.Rollback()

		p.mu.Lock()
		nextID := p.nextID
		_, exists := p.maps[43]
		p.mu.Unlock()
		if nextID != 42 || exists {
			t.Fatalf("Rollback leaked map allocation: nextID=%d exists43=%v", nextID, exists)
		}
		if _, err := w.MapData(43); err == nil {
			t.Fatal("Rollback left staged map 43 in world")
		}
		if got := slotOf(inv.UI, menu.UICartographyInput); !got.Equal(source) {
			t.Fatalf("input slot = %v, want restored source map", got)
		}
		if got := slotOf(inv.UI, menu.UIResult); !got.Empty() {
			t.Fatalf("result slot = %v, want empty after Rollback", got)
		}
	})
}

func TestMultiCraftCartographyRecipesRequireCartographyTable(t *testing.T) {
	const (
		mapExtendCartographyUUID = "8b36268c-1829-483c-a0f1-993b7156a8f2"
		mapCloneCartographyUUID  = "442d85ed-8272-4543-a6f1-418f90ded05d"
	)
	inTx(t, func(tx *world.Tx) {
		b, _ := ownerBatch(tx, nil, &fakeOwner{mode: world.GameModeSurvival})
		for _, id := range []string{mapLockUUID, mapExtendCartographyUUID, mapCloneCartographyUUID} {
			if _, err := b.BeginMultiCraft(multi(id), 1); err == nil {
				t.Errorf("cartography recipe %s allowed in 2x2 inventory without Cartography Table", id)
			}
		}
	})
}

func TestCraftAndAutoCraftGridSizeAndShapedLayout(t *testing.T) {
	iron := item.NewStack(item.IronIngot{}, 1)
	stick := item.NewStack(item.Stick{}, 1)
	empty := item.Stack{}
	// 1x3 recipe (e.g., vertical line)
	oneByThree := recipe.NewShaped(
		[]recipe.Item{iron, iron, iron},
		item.NewStack(item.Bucket{}, 1),
		recipe.Shape{1, 3},
		"crafting_table",
	)
	// 3x1 recipe (horizontal line)
	threeByOne := recipe.NewShaped(
		[]recipe.Item{iron, iron, iron},
		item.NewStack(item.Bucket{}, 1),
		recipe.Shape{3, 1},
		"crafting_table",
	)
	// 3x3 recipe
	threeByThree := recipe.NewShaped(
		[]recipe.Item{iron, iron, iron, iron, iron, iron, iron, iron, iron},
		item.NewStack(block.Iron{}, 1),
		recipe.Shape{3, 3},
		"crafting_table",
	)
	// 5-ingredient shapeless recipe
	fiveShapeless := recipe.NewShapeless(
		[]recipe.Item{iron, iron, iron, iron, iron},
		item.NewStack(block.Iron{}, 1),
		"crafting_table",
	)
	// Asymmetric 2x2 shaped recipe (e.g., L-shape with empty slot)
	asym := recipe.NewShaped(
		[]recipe.Item{iron, empty, stick, iron},
		item.NewStack(item.Shears{}, 1),
		recipe.Shape{2, 2},
		"crafting_table",
	)

	inTx(t, func(tx *world.Tx) {
		b, inv := ownerBatch(tx, nil, &fakeOwner{mode: world.GameModeSurvival})
		for _, tc := range []struct {
			name string
			r    recipe.Recipe
		}{
			{"1x3", oneByThree},
			{"3x1", threeByOne},
			{"3x3", threeByThree},
			{"5-shapeless", fiveShapeless},
		} {
			if _, err := b.BeginAutoCraft(tc.r, 1); err == nil {
				t.Errorf("BeginAutoCraft allowed %s in 2x2 inventory", tc.name)
			}
			if err := b.Craft(tc.r, 1); err == nil {
				t.Errorf("Craft allowed %s in 2x2 inventory", tc.name)
			}
		}

		// Shaped layout mismatch in 2x2 must be refused.
		_ = inv.UI.SetItem(menu.UICraftingSmall+0, iron)
		_ = inv.UI.SetItem(menu.UICraftingSmall+1, iron)
		_ = inv.UI.SetItem(menu.UICraftingSmall+2, stick)
		_ = inv.UI.SetItem(menu.UICraftingSmall+3, empty)
		if err := b.Craft(asym, 1); err == nil {
			t.Fatal("Craft accepted wrong shaped layout for asymmetric 2x2 recipe")
		}

		// Horizontally mirrored shaped layout must be accepted.
		_ = inv.UI.SetItem(menu.UICraftingSmall+0, empty)
		_ = inv.UI.SetItem(menu.UICraftingSmall+1, iron)
		_ = inv.UI.SetItem(menu.UICraftingSmall+2, iron)
		_ = inv.UI.SetItem(menu.UICraftingSmall+3, stick)
		if err := b.Craft(asym, 1); err != nil {
			t.Fatalf("Craft refused valid mirrored shaped layout: %v", err)
		}
		if got := slotOf(inv.UI, menu.UIResult); got.Item() != (item.Shears{}) {
			t.Fatalf("result = %v, want shears", got)
		}

		// 3x3 table allows 1x3 recipe at valid column and rejects wrong shape.
		m := craftingMenu(tx)
		b, inv = ownerBatch(tx, m, &fakeOwner{mode: world.GameModeSurvival})
		_ = inv.UI.SetItem(menu.UICraftingLarge+0, iron)
		_ = inv.UI.SetItem(menu.UICraftingLarge+1, iron)
		_ = inv.UI.SetItem(menu.UICraftingLarge+2, iron)
		if err := b.Craft(oneByThree, 1); err == nil {
			t.Fatal("Craft accepted horizontal row for 1x3 vertical recipe")
		}
		_ = inv.UI.SetItem(menu.UICraftingLarge+0, empty)
		_ = inv.UI.SetItem(menu.UICraftingLarge+1, iron)
		_ = inv.UI.SetItem(menu.UICraftingLarge+2, empty)
		_ = inv.UI.SetItem(menu.UICraftingLarge+4, iron)
		_ = inv.UI.SetItem(menu.UICraftingLarge+7, iron)
		if err := b.Craft(oneByThree, 1); err != nil {
			t.Fatalf("Craft refused valid 1x3 layout in crafting table: %v", err)
		}
	})
}
