package menu_test

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/world"
)

func TestFixesRound4AnvilRejectsIncompatibleOnDurableItem(t *testing.T) {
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

func TestFixesRound4GrindPreservesAnvilCostOnSingleUnenchanted(t *testing.T) {
	w, _ := newWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		worked := item.NewStack(item.Pickaxe{Tier: item.ToolTierIron}, 1).WithAnvilCost(7)
		b, inv := stationBatch(t, tx, cube.Pos{}, block.Grindstone{}, &stationOwner{}, map[int]item.Stack{
			menu.UIGrindstoneFirst: worked,
		})
		if err := b.Grind(); err != nil {
			t.Fatalf("single unenchanted item should match BDS grind behavior: %v", err)
		}
		if got := uiSlot(inv, menu.UIResult).AnvilCost(); got != 7 {
			t.Fatalf("result AnvilCost = %d, want 7 (must not wipe penalty without disenchant/merge)", got)
		}
	})
}

func TestFixesRound4EnchantAndBeaconRespectLocks(t *testing.T) {
	t.Run("enchant locked input and lapis", func(t *testing.T) {
		sword := item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1)
		lapis := item.NewStack(item.LapisLazuli{}, 3)
		for _, tc := range []struct {
			name         string
			input, lapis item.Stack
		}{
			{"locked input", sword.WithLockMode(item.LockInSlot), lapis},
			{"locked lapis", sword, lapis.WithLockMode(item.LockInInventory)},
		} {
			t.Run(tc.name, func(t *testing.T) {
				w, _ := newWorld(t)
				<-w.Exec(func(tx *world.Tx) {
					o := &stationOwner{mode: world.GameModeSurvival, level: 30, seed: 42}
					b, _ := stationBatch(t, tx, cube.Pos{}, block.EnchantingTable{}, o, map[int]item.Stack{
						menu.UIEnchantingInput: tc.input,
						menu.UIEnchantingLapis: tc.lapis,
					})
					if err := b.Enchant(0); err == nil {
						t.Fatalf("expected %s to be rejected", tc.name)
					}
					if len(b.Changes()) != 0 || o.level != 30 {
						t.Fatalf("refused enchant mutated state: level=%d changes=%d", o.level, len(b.Changes()))
					}
				})
			})
		}
	})

	t.Run("beacon locked payment", func(t *testing.T) {
		w, _ := newWorld(t)
		<-w.Exec(func(tx *world.Tx) {
			pos := cube.Pos{0, 64, 0}
			beaconOfLevel(tx, pos, 1)
			m := menu.OpenBlock(tx, pos, &fakeViewer{}, nil)
			b, inv := testBatch(tx, m, nil)
			_ = inv.UI.SetItem(menu.UIBeaconPayment, item.NewStack(item.IronIngot{}, 1).WithLockMode(item.LockInSlot))
			if err := b.PayBeacon(effect.Speed, nil); err == nil {
				t.Fatal("expected locked beacon payment to be rejected")
			}
			if len(b.Changes()) != 0 {
				t.Fatalf("refused beacon payment mutated %d slots", len(b.Changes()))
			}
		})
	})
}
