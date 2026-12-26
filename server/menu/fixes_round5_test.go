package menu_test

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/world"
)

func TestFixesRound5TradeLockedSecondaryInput(t *testing.T) {
	t.Run("rejected when secondary input is used", func(t *testing.T) {
		tradeTest(t, func(_ *world.Tx, b *menu.Tx, inv menu.Inventories, _ *tradeViewer, _ entity.Merchant) {
			_ = inv.UI.SetItem(menu.UITradeInputA, item.NewStack(item.Emerald{}, 1))
			_ = inv.UI.SetItem(menu.UITradeInputB, item.NewStack(item.Stick{}, 1).WithLockMode(item.LockInSlot))
			if err := b.Trade(tradeSword, 1); err == nil {
				t.Fatal("expected trade using locked secondary input to be rejected")
			}
			if len(b.Changes()) != 0 {
				t.Fatalf("rejected trade mutated %d slots", len(b.Changes()))
			}
		})
	})

	t.Run("allowed when secondary input is unused", func(t *testing.T) {
		tradeTest(t, func(_ *world.Tx, b *menu.Tx, inv menu.Inventories, _ *tradeViewer, _ entity.Merchant) {
			_ = inv.UI.SetItem(menu.UITradeInputA, item.NewStack(item.Emerald{}, 2))
			lockedStick := item.NewStack(item.Stick{}, 1).WithLockMode(item.LockInSlot)
			_ = inv.UI.SetItem(menu.UITradeInputB, lockedStick)
			if err := b.Trade(tradeBread, 1); err != nil {
				t.Fatalf("trade not using secondary input failed: %v", err)
			}
			if got := uiSlot(inv, menu.UITradeInputB); !got.Equal(lockedStick) {
				t.Fatalf("unused secondary input changed to %#v, want %#v", got, lockedStick)
			}
		})
	})
}

func TestFixesRound5AnvilRejectsStackedCombineAllowsRename(t *testing.T) {
	sharpBook := item.NewStack(item.EnchantedBook{}, 1).
		WithEnchantments(item.NewEnchantment(enchantment.Sharpness, 1))
	// Use a stackable item for >1 count so we test stack rejection directly (both survival and creative).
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

func TestFixesRound5CraftDynamicAtomicLockCheck(t *testing.T) {
	inTx(t, func(tx *world.Tx) {
		b, inv := ownerBatch(tx, craftingMenu(tx), &fakeOwner{mode: world.GameModeSurvival})
		armour := item.NewStack(item.WolfArmor{}, 1)
		lockedDye := item.NewStack(item.Dye{Colour: item.ColourLime()}, 3).WithLockMode(item.LockInSlot)
		_ = inv.UI.SetItem(menu.UICraftingLarge, armour)
		_ = inv.UI.SetItem(menu.UICraftingLarge+4, lockedDye)

		if err := b.CraftDynamic(1); err == nil {
			t.Fatal("expected CraftDynamic with locked dye to fail")
		}
		if len(b.Changes()) != 0 {
			t.Fatalf("failed CraftDynamic mutated %d slots", len(b.Changes()))
		}
		if got := slotOf(inv.UI, menu.UICraftingLarge); !got.Equal(armour) {
			t.Fatalf("first grid slot mutated to %#v, want %#v", got, armour)
		}
		if got := slotOf(inv.UI, menu.UICraftingLarge+4); !got.Equal(lockedDye) {
			t.Fatalf("second grid slot mutated to %#v, want %#v", got, lockedDye)
		}
	})
}
