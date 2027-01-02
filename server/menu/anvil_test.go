package menu_test

import (
	"math"
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/world"
)

type uncomparableDurableItem struct {
	id   string
	tags []string // slice field makes interface equality panic if compared directly
}

func (u uncomparableDurableItem) EncodeItem() (string, int16) { return u.id, 0 }
func (u uncomparableDurableItem) DurabilityInfo() item.DurabilityInfo {
	return item.DurabilityInfo{MaxDurability: 100, BrokenItem: func() item.Stack { return item.Stack{} }}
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

func TestAnvilUncomparableItemsAndNoOpRepairs(t *testing.T) {
	t.Run("uncomparable durable items do not panic", func(t *testing.T) {
		w, _ := newWorld(t)
		<-w.Exec(func(tx *world.Tx) {
			in := item.NewStack(uncomparableDurableItem{id: "test:blade", tags: []string{"a"}}, 1).WithDurability(50)
			mat := item.NewStack(uncomparableDurableItem{id: "test:blade", tags: []string{"b"}}, 1).WithDurability(50)
			o := &stationOwner{mode: world.GameModeSurvival, level: 30}
			b, _ := stationBatch(t, tx, cube.Pos{}, block.Anvil{Type: block.UndamagedAnvil()}, o, map[int]item.Stack{
				menu.UIAnvilInput:    in,
				menu.UIAnvilMaterial: mat,
			})
			if err := b.Repair(nil); err != nil {
				t.Fatalf("unexpected error combining uncomparable durable items: %v", err)
			}
		})
	})

	t.Run("zero action cost rejected even with prior anvil cost", func(t *testing.T) {
		w, _ := newWorld(t)
		<-w.Exec(func(tx *world.Tx) {
			in := item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1).WithAnvilCost(1)
			mat := item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1)
			o := &stationOwner{mode: world.GameModeSurvival, level: 30}
			b, inv := stationBatch(t, tx, cube.Pos{}, block.Anvil{Type: block.UndamagedAnvil()}, o, map[int]item.Stack{
				menu.UIAnvilInput:    in,
				menu.UIAnvilMaterial: mat,
			})
			if err := b.Repair(nil); err == nil {
				t.Fatal("expected zero actionCost combine to be rejected")
			}
			if uiSlot(inv, menu.UIAnvilMaterial).Empty() {
				t.Fatal("material was consumed on rejected anvil combine")
			}
		})
	})

	t.Run("zero action cost combine with rename rejected", func(t *testing.T) {
		w, _ := newWorld(t)
		<-w.Exec(func(tx *world.Tx) {
			in := item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1)
			mat := item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1)
			o := &stationOwner{mode: world.GameModeSurvival, level: 30}
			b, inv := stationBatch(t, tx, cube.Pos{}, block.Anvil{Type: block.UndamagedAnvil()}, o, map[int]item.Stack{
				menu.UIAnvilInput:    in,
				menu.UIAnvilMaterial: mat,
			})
			if err := b.Repair(name("Blade")); err == nil {
				t.Fatal("expected zero actionCost combine with rename to be rejected")
			}
			if uiSlot(inv, menu.UIAnvilMaterial).Empty() {
				t.Fatal("material was consumed on rejected anvil combine")
			}
		})
	})

	t.Run("tridents and maces combine in anvil", func(t *testing.T) {
		w, _ := newWorld(t)
		<-w.Exec(func(tx *world.Tx) {
			for _, tc := range []struct {
				name string
				it   world.Item
				dur  int
			}{
				{name: "trident", it: item.Trident{}, dur: 100},
				{name: "mace", it: item.Mace{}, dur: 200},
			} {
				o := &stationOwner{mode: world.GameModeSurvival, level: 30}
				in := item.NewStack(tc.it, 1).WithDurability(tc.dur)
				mat := item.NewStack(tc.it, 1).WithDurability(tc.dur).WithEnchantments(item.NewEnchantment(enchantment.Unbreaking, 1))
				b, inv := stationBatch(t, tx, cube.Pos{}, block.Anvil{Type: block.UndamagedAnvil()}, o, map[int]item.Stack{
					menu.UIAnvilInput:    in,
					menu.UIAnvilMaterial: mat,
				})
				if err := b.Repair(nil); err != nil {
					t.Fatalf("%s anvil combine failed: %v", tc.name, err)
				}
				res := uiSlot(inv, menu.UIResult)
				if res.Durability() <= tc.dur {
					t.Fatalf("%s durability = %d, want > %d", tc.name, res.Durability(), tc.dur)
				}
				if _, ok := res.Enchantment(enchantment.Unbreaking); !ok {
					t.Fatalf("%s did not merge Unbreaking enchantment", tc.name)
				}
			}
		})
	})
}

func TestAnvilRejectsIncompatibleOnDurableItem(t *testing.T) {
	w, _ := newWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		sword := item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1).
			WithEnchantments(item.NewEnchantment(enchantment.Sharpness, 2))
		smiteBook := item.NewStack(item.EnchantedBook{}, 1).
			WithEnchantments(item.NewEnchantment(enchantment.Smite, 2))

		o := &stationOwner{mode: world.GameModeSurvival, level: 30}
		b, inv := stationBatch(t, tx, cube.Pos{}, block.Anvil{Type: block.UndamagedAnvil()}, o, map[int]item.Stack{
			menu.UIAnvilInput:    sword,
			menu.UIAnvilMaterial: smiteBook,
		})
		if err := b.Repair(nil); err == nil {
			t.Fatal("expected incompatible enchantment book on undamaged sword to be rejected")
		}
		if o.level != 30 || len(b.Changes()) != 0 {
			t.Fatalf("refused repair changed state: level=%d changes=%d", o.level, len(b.Changes()))
		}
		if uiSlot(inv, menu.UIAnvilMaterial).Empty() {
			t.Fatal("material book was consumed on refused repair")
		}

		// Rename-only on an undamaged sword still works.
		rename := "Excalibur"
		b2, inv2 := stationBatch(t, tx, cube.Pos{}, block.Anvil{Type: block.UndamagedAnvil()}, o, map[int]item.Stack{
			menu.UIAnvilInput: sword,
		})
		if err := b2.Repair(&rename); err != nil {
			t.Fatalf("rename-only failed: %v", err)
		}
		b2.Commit()
		if got := uiSlot(inv2, menu.UIResult).CustomName(); got != "Excalibur" {
			t.Fatalf("rename result name = %q, want Excalibur", got)
		}
	})
}

func TestAnvilRejectsStackedCombineButAllowsRename(t *testing.T) {
	sharpBook := item.NewStack(item.EnchantedBook{}, 1).
		WithEnchantments(item.NewEnchantment(enchantment.Sharpness, 1))
	// A stackable input exercises the same count check in survival and creative mode.
	stackedSticks := item.NewStack(item.Stick{}, 64)

	for _, mode := range []struct {
		name string
		gm   world.GameMode
	}{
		{"survival", world.GameModeSurvival},
		{"creative", world.GameModeCreative},
	} {
		t.Run(mode.name, func(t *testing.T) {
			w, _ := newWorld(t)
			<-w.Exec(func(tx *world.Tx) {
				o := &stationOwner{mode: mode.gm, level: 50}
				b, _ := stationBatch(t, tx, cube.Pos{}, block.Anvil{Type: block.UndamagedAnvil()}, o, map[int]item.Stack{
					menu.UIAnvilInput:    stackedSticks,
					menu.UIAnvilMaterial: sharpBook,
				})
				if err := b.Repair(nil); err == nil {
					t.Fatalf("%s: expected combining stack of 64 with enchanted book to fail", mode.name)
				}
				if len(b.Changes()) != 0 {
					t.Fatalf("%s: rejected combine mutated %d slots", mode.name, len(b.Changes()))
				}
			})
		})
	}

	t.Run("rename stacked items still succeeds", func(t *testing.T) {
		w, _ := newWorld(t)
		<-w.Exec(func(tx *world.Tx) {
			o := &stationOwner{mode: world.GameModeSurvival, level: 30}
			rename := "Bundle"
			b, inv := stationBatch(t, tx, cube.Pos{}, block.Anvil{Type: block.UndamagedAnvil()}, o, map[int]item.Stack{
				menu.UIAnvilInput: stackedSticks,
			})
			if err := b.Repair(&rename); err != nil {
				t.Fatalf("rename-only on stack failed: %v", err)
			}
			b.Commit()
			res := uiSlot(inv, menu.UIResult)
			if res.Count() != 64 || res.CustomName() != "Bundle" {
				t.Fatalf("rename result = %dx %q, want 64x \"Bundle\"", res.Count(), res.CustomName())
			}
		})
	})
}
