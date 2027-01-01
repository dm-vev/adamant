package session

import (
	"sync"
	"testing"

	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/item/potion"
	"github.com/dm-vev/adamant/server/item/recipe"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/world"
)

var quickMoveRecipesOnce sync.Once

func ensureQuickMoveRecipes() {
	quickMoveRecipesOnce.Do(func() {
		if !recipe.ValidBrewingReagent(block.NetherWart{}) {
			recipe.Register(recipe.NewPotion(
				item.NewStack(item.Potion{Type: potion.Water()}, 1),
				item.NewStack(block.NetherWart{}, 1),
				item.NewStack(item.Potion{Type: potion.Awkward()}, 1),
			))
		}
		if len(recipesForBlock("smithing_table")) == 0 {
			recipe.Register(recipe.NewSmithingTransform(
				item.NewStack(item.Chestplate{Tier: item.ArmourTierDiamond{}}, 1),
				item.NewStack(item.NetheriteIngot{}, 1),
				item.NewStack(item.SmithingTemplate{Template: item.TemplateNetheriteUpgrade()}, 1),
				item.NewStack(item.Chestplate{Tier: item.ArmourTierNetherite{}}, 1),
				"smithing_table",
			))
		}
		invalidateRecipeCache()
	})
}

func newQuickMoveTestEnv(t *testing.T, w *world.World, tx *world.Tx) (*Session, *round2Controllable) {
	t.Helper()
	s, _ := newCapturingSession(t)
	s.inv = inventory.New(36, nil)
	s.offHand = inventory.New(1, nil)
	s.ui = inventory.New(54, nil)
	s.armour = inventory.NewArmour(nil)
	s.conf.BlockRegistry = w.BlockRegistry()
	s.dimMu.Lock()
	s.blockReg = w.BlockRegistry()
	s.dimMu.Unlock()
	c := &round2Controllable{
		stubControllable: stubControllable{s: s, inv: s.inv, offHand: s.offHand, armour: s.armour, ui: s.ui},
		tx:               tx,
	}
	return s, c
}

func openQuickMoveMenu(s *Session, c *round2Controllable, tx *world.Tx, pos cube.Pos, b world.Block) *menu.Menu {
	tx.SetBlock(pos, b, nil)
	m := menu.OpenBlock(tx, pos, s, nil)
	c.menu = m
	s.OpenMenu(m, tx)
	return m
}

func quickMoveClick(t *testing.T, s *Session, c *round2Controllable, tx *world.Tx, cid int32, slot int16) {
	t.Helper()
	if err := s.handleContainerClick(&v777.PlayC2SContainerClickPacket{
		ContainerID: cid,
		SlotNum:     slot,
		ButtonNum:   0,
		ContainerIn: v777.ContainerInputQuickMove,
	}, tx, c); err != nil {
		t.Errorf("handleContainerClick(cid=%d, slot=%d): %v", cid, slot, err)
	}
}

func TestQuickMovePlayer2x2ResultAndEquip(t *testing.T) {
	w := world.Config{}.New()
	defer w.Close()

	<-w.Exec(func(tx *world.Tx) {
		ensureOakPlanksRecipe(w.BlockRegistry())
		s, c := newQuickMoveTestEnv(t, w, tx)

		_ = s.ui.SetItem(menu.UICraftingSmall, item.NewStack(block.Log{Wood: block.OakWood(), Axis: cube.Y}, 1))
		quickMoveClick(t, s, c, tx, 0, 0)
		if got := slotItemOrEmpty(s.inv, 8); got.Count() != 4 {
			t.Errorf("2x2 craft result landed in inv[8]=%v, want 4 planks", got)
		}
		if _, ok := slotItemOrEmpty(s.inv, 8).Item().(block.Planks); !ok {
			t.Errorf("inv[8] = %v, want oak planks", slotItemOrEmpty(s.inv, 8))
		}
		if !slotItemOrEmpty(s.inv, 0).Empty() {
			t.Errorf("inv[0] = %v, want empty (reversed fill starts at inv[8])", slotItemOrEmpty(s.inv, 0))
		}

		// Iron helmet from main slot 9 -> armour slot 0 (Java slot 5).
		_ = s.inv.SetItem(9, item.NewStack(item.Helmet{Tier: item.ArmourTierIron{}}, 1))
		quickMoveClick(t, s, c, tx, 0, 9)
		if _, ok := s.armour.Helmet().Item().(item.Helmet); !ok {
			t.Errorf("armour helmet = %v, want iron helmet", s.armour.Helmet())
		}

		// Second helmet when head slot is occupied swaps main -> hotbar (slot 0).
		_ = s.inv.SetItem(9, item.NewStack(item.Helmet{Tier: item.ArmourTierDiamond{}}, 1))
		quickMoveClick(t, s, c, tx, 0, 9)
		if _, ok := slotItemOrEmpty(s.inv, 0).Item().(item.Helmet); !ok {
			t.Errorf("inv[0] = %v, want diamond helmet swapped to hotbar", slotItemOrEmpty(s.inv, 0))
		}

		// Shield from main slot 10 -> offhand.
		_ = s.inv.SetItem(10, item.NewStack(item.Shield{}, 1))
		quickMoveClick(t, s, c, tx, 0, 10)
		if _, ok := slotItemOrEmpty(s.offHand, 0).Item().(item.Shield); !ok {
			t.Errorf("offHand = %v, want shield", slotItemOrEmpty(s.offHand, 0))
		}
	})
}

func TestQuickMoveFurnaceVariants(t *testing.T) {
	w := world.Config{}.New()
	defer w.Close()

	<-w.Exec(func(tx *world.Tx) {
		pos := cube.Pos{0, 64, 0}

		// Furnace: coal -> fuel(1), iron ore -> input(0), dirt -> hotbar, coal does not spill into input(0).
		s, c := newQuickMoveTestEnv(t, w, tx)
		m := openQuickMoveMenu(s, c, tx, pos, block.NewFurnace(cube.North))
		cid := s.currentMenuContainerID()
		_ = s.inv.SetItem(9, item.NewStack(item.Coal{}, 4))
		_ = s.inv.SetItem(10, item.NewStack(block.IronOre{}, 3))
		_ = s.inv.SetItem(11, item.NewStack(block.Dirt{}, 2))
		quickMoveClick(t, s, c, tx, cid, 3) // inv[9] coal
		quickMoveClick(t, s, c, tx, cid, 4) // inv[10] iron ore
		quickMoveClick(t, s, c, tx, cid, 5) // inv[11] dirt
		if _, ok := slotItemOrEmpty(m.Inventory(), 1).Item().(item.Coal); !ok {
			t.Errorf("furnace fuel(1) = %v, want coal", slotItemOrEmpty(m.Inventory(), 1))
		}
		if _, ok := slotItemOrEmpty(m.Inventory(), 0).Item().(block.IronOre); !ok {
			t.Errorf("furnace input(0) = %v, want iron ore", slotItemOrEmpty(m.Inventory(), 0))
		}
		if _, ok := slotItemOrEmpty(s.inv, 0).Item().(block.Dirt); !ok {
			t.Errorf("dirt did not swap to hotbar inv[0], got %v", slotItemOrEmpty(s.inv, 0))
		}

		// Coal does not spill into input(0) when fuel(1) holds incompatible fuel.
		s2, c2 := newQuickMoveTestEnv(t, w, tx)
		m2 := openQuickMoveMenu(s2, c2, tx, pos, block.NewFurnace(cube.North))
		cid2 := s2.currentMenuContainerID()
		_ = m2.Inventory().SetItem(1, item.NewStack(item.Charcoal{}, 1))
		_ = s2.inv.SetItem(9, item.NewStack(item.Coal{}, 2))
		quickMoveClick(t, s2, c2, tx, cid2, 3)
		if !slotItemOrEmpty(m2.Inventory(), 0).Empty() {
			t.Errorf("coal spilled into furnace input(0): %v", slotItemOrEmpty(m2.Inventory(), 0))
		}
		if _, ok := slotItemOrEmpty(s2.inv, 9).Item().(item.Coal); !ok {
			t.Errorf("coal should remain in inv[9], got %v", slotItemOrEmpty(s2.inv, 9))
		}

		// Blast furnace: coal -> fuel(1), iron ore -> input(0), cobblestone -> hotbar.
		s3, c3 := newQuickMoveTestEnv(t, w, tx)
		m3 := openQuickMoveMenu(s3, c3, tx, pos, block.NewBlastFurnace(cube.North))
		cid3 := s3.currentMenuContainerID()
		_ = s3.inv.SetItem(9, item.NewStack(item.Coal{}, 1))
		_ = s3.inv.SetItem(10, item.NewStack(block.IronOre{}, 1))
		_ = s3.inv.SetItem(11, item.NewStack(block.Cobblestone{}, 1))
		quickMoveClick(t, s3, c3, tx, cid3, 3)
		quickMoveClick(t, s3, c3, tx, cid3, 4)
		quickMoveClick(t, s3, c3, tx, cid3, 5)
		if _, ok := slotItemOrEmpty(m3.Inventory(), 1).Item().(item.Coal); !ok {
			t.Errorf("blast furnace fuel(1) = %v, want coal", slotItemOrEmpty(m3.Inventory(), 1))
		}
		if _, ok := slotItemOrEmpty(m3.Inventory(), 0).Item().(block.IronOre); !ok {
			t.Errorf("blast furnace input(0) = %v, want iron ore", slotItemOrEmpty(m3.Inventory(), 0))
		}
		if _, ok := slotItemOrEmpty(s3.inv, 0).Item().(block.Cobblestone); !ok {
			t.Errorf("blast furnace cobblestone should swap to hotbar inv[0], got %v", slotItemOrEmpty(s3.inv, 0))
		}

		// Smoker: coal -> fuel(1), raw beef -> input(0), cobblestone -> hotbar.
		s4, c4 := newQuickMoveTestEnv(t, w, tx)
		m4 := openQuickMoveMenu(s4, c4, tx, pos, block.NewSmoker(cube.North))
		cid4 := s4.currentMenuContainerID()
		_ = s4.inv.SetItem(9, item.NewStack(item.Coal{}, 1))
		_ = s4.inv.SetItem(10, item.NewStack(item.Beef{}, 1))
		_ = s4.inv.SetItem(11, item.NewStack(block.Cobblestone{}, 1))
		quickMoveClick(t, s4, c4, tx, cid4, 3)
		quickMoveClick(t, s4, c4, tx, cid4, 4)
		quickMoveClick(t, s4, c4, tx, cid4, 5)
		if _, ok := slotItemOrEmpty(m4.Inventory(), 1).Item().(item.Coal); !ok {
			t.Errorf("smoker fuel(1) = %v, want coal", slotItemOrEmpty(m4.Inventory(), 1))
		}
		if _, ok := slotItemOrEmpty(m4.Inventory(), 0).Item().(item.Beef); !ok {
			t.Errorf("smoker input(0) = %v, want raw beef", slotItemOrEmpty(m4.Inventory(), 0))
		}
		if _, ok := slotItemOrEmpty(s4.inv, 0).Item().(block.Cobblestone); !ok {
			t.Errorf("smoker cobblestone should swap to hotbar inv[0], got %v", slotItemOrEmpty(s4.inv, 0))
		}
	})
}

func TestQuickMoveBrewingStand(t *testing.T) {
	w := world.Config{}.New()
	defer w.Close()

	<-w.Exec(func(tx *world.Tx) {
		ensureQuickMoveRecipes()
		s, c := newQuickMoveTestEnv(t, w, tx)
		m := openQuickMoveMenu(s, c, tx, cube.Pos{1, 64, 0}, block.NewBrewingStand())
		cid := s.currentMenuContainerID()

		_ = s.inv.SetItem(9, item.NewStack(item.BlazePowder{}, 5))
		_ = s.inv.SetItem(10, item.NewStack(block.NetherWart{}, 4))
		_ = s.inv.SetItem(11, item.NewStack(item.GlassBottle{}, 3))
		quickMoveClick(t, s, c, tx, cid, 5) // inv[9] blaze powder -> Java slot 4 (server 4)
		quickMoveClick(t, s, c, tx, cid, 6) // inv[10] nether wart -> Java slot 3 (server 0)
		quickMoveClick(t, s, c, tx, cid, 7) // inv[11] 3 glass bottles -> Java 0..2 (server 1..3)

		if _, ok := slotItemOrEmpty(m.Inventory(), 4).Item().(item.BlazePowder); !ok {
			t.Errorf("brewing fuel = %v, want blaze powder", slotItemOrEmpty(m.Inventory(), 4))
		}
		if _, ok := slotItemOrEmpty(m.Inventory(), 0).Item().(block.NetherWart); !ok {
			t.Errorf("brewing ingredient = %v, want nether wart", slotItemOrEmpty(m.Inventory(), 0))
		}
		for serverSlot := 1; serverSlot <= 3; serverSlot++ {
			st := slotItemOrEmpty(m.Inventory(), serverSlot)
			if _, ok := st.Item().(item.GlassBottle); !ok || st.Count() != 1 {
				t.Errorf("brewing bottle server slot %d = %v, want 1 glass bottle", serverSlot, st)
			}
		}
		if !slotItemOrEmpty(s.inv, 11).Empty() {
			t.Errorf("expected all 3 glass bottles moved, remaining=%v", slotItemOrEmpty(s.inv, 11))
		}
	})
}

func TestQuickMoveStationsEnchantLoomSmithingBeacon(t *testing.T) {
	w := world.Config{}.New()
	defer w.Close()

	<-w.Exec(func(tx *world.Tx) {
		ensureQuickMoveRecipes()
		// Enchantment table: lapis -> 1, sword -> 0.
		s, c := newQuickMoveTestEnv(t, w, tx)
		openQuickMoveMenu(s, c, tx, cube.Pos{2, 64, 0}, block.EnchantingTable{})
		cid := s.currentMenuContainerID()
		_ = s.inv.SetItem(9, item.NewStack(item.LapisLazuli{}, 8))
		_ = s.inv.SetItem(10, item.NewStack(item.Sword{Tier: item.ToolTierDiamond}, 1))
		quickMoveClick(t, s, c, tx, cid, 2)
		quickMoveClick(t, s, c, tx, cid, 3)
		if _, ok := slotItemOrEmpty(s.ui, menu.UIEnchantingLapis).Item().(item.LapisLazuli); !ok {
			t.Errorf("enchant lapis = %v, want lapis", slotItemOrEmpty(s.ui, menu.UIEnchantingLapis))
		}
		if _, ok := slotItemOrEmpty(s.ui, menu.UIEnchantingInput).Item().(item.Sword); !ok {
			t.Errorf("enchant input = %v, want sword", slotItemOrEmpty(s.ui, menu.UIEnchantingInput))
		}

		// Loom: banner -> 0, dye -> 1, pattern -> 2.
		s2, c2 := newQuickMoveTestEnv(t, w, tx)
		openQuickMoveMenu(s2, c2, tx, cube.Pos{3, 64, 0}, block.Loom{})
		cid2 := s2.currentMenuContainerID()
		_ = s2.inv.SetItem(9, item.NewStack(block.Banner{Colour: item.ColourWhite()}, 1))
		_ = s2.inv.SetItem(10, item.NewStack(item.Dye{Colour: item.ColourRed()}, 2))
		_ = s2.inv.SetItem(11, item.NewStack(item.BannerPattern{Type: item.CreeperBannerPattern()}, 1))
		quickMoveClick(t, s2, c2, tx, cid2, 4)
		quickMoveClick(t, s2, c2, tx, cid2, 5)
		quickMoveClick(t, s2, c2, tx, cid2, 6)
		if _, ok := slotItemOrEmpty(s2.ui, menu.UILoomBanner).Item().(block.Banner); !ok {
			t.Errorf("loom banner = %v, want banner", slotItemOrEmpty(s2.ui, menu.UILoomBanner))
		}
		if _, ok := slotItemOrEmpty(s2.ui, menu.UILoomDye).Item().(item.Dye); !ok {
			t.Errorf("loom dye = %v, want dye", slotItemOrEmpty(s2.ui, menu.UILoomDye))
		}
		if _, ok := slotItemOrEmpty(s2.ui, menu.UILoomPattern).Item().(item.BannerPattern); !ok {
			t.Errorf("loom pattern = %v, want banner pattern", slotItemOrEmpty(s2.ui, menu.UILoomPattern))
		}

		// Smithing table: template -> 0, chestplate -> 1, netherite ingot -> 2.
		s3, c3 := newQuickMoveTestEnv(t, w, tx)
		openQuickMoveMenu(s3, c3, tx, cube.Pos{4, 64, 0}, block.SmithingTable{})
		cid3 := s3.currentMenuContainerID()
		_ = s3.inv.SetItem(9, item.NewStack(item.SmithingTemplate{Template: item.TemplateNetheriteUpgrade()}, 1))
		_ = s3.inv.SetItem(10, item.NewStack(item.Chestplate{Tier: item.ArmourTierDiamond{}}, 1))
		_ = s3.inv.SetItem(11, item.NewStack(item.NetheriteIngot{}, 1))
		quickMoveClick(t, s3, c3, tx, cid3, 4)
		quickMoveClick(t, s3, c3, tx, cid3, 5)
		quickMoveClick(t, s3, c3, tx, cid3, 6)
		if _, ok := slotItemOrEmpty(s3.ui, menu.UISmithingTemplate).Item().(item.SmithingTemplate); !ok {
			t.Errorf("smithing template = %v, want smithing template", slotItemOrEmpty(s3.ui, menu.UISmithingTemplate))
		}
		if _, ok := slotItemOrEmpty(s3.ui, menu.UISmithingInput).Item().(item.Chestplate); !ok {
			t.Errorf("smithing input = %v, want chestplate", slotItemOrEmpty(s3.ui, menu.UISmithingInput))
		}
		if _, ok := slotItemOrEmpty(s3.ui, menu.UISmithingMaterial).Item().(item.NetheriteIngot); !ok {
			t.Errorf("smithing material = %v, want netherite ingot", slotItemOrEmpty(s3.ui, menu.UISmithingMaterial))
		}

		// Beacon: stack of 5 diamonds moves exactly 1 to slot 0.
		s4, c4 := newQuickMoveTestEnv(t, w, tx)
		openQuickMoveMenu(s4, c4, tx, cube.Pos{5, 64, 0}, block.Beacon{})
		cid4 := s4.currentMenuContainerID()
		_ = s4.inv.SetItem(9, item.NewStack(item.Diamond{}, 5))
		quickMoveClick(t, s4, c4, tx, cid4, 1)
		if got := slotItemOrEmpty(s4.ui, menu.UIBeaconPayment); got.Count() != 1 {
			t.Errorf("beacon payment = %v, want 1 diamond", got)
		}
		if rem := slotItemOrEmpty(s4.inv, 9); rem.Count() != 4 {
			t.Errorf("inv[9] remaining diamonds = %v, want 4", rem)
		}
	})
}

func TestQuickMoveChestReversedAndCrafterSkipsDisabled(t *testing.T) {
	w := world.Config{}.New()
	defer w.Close()

	<-w.Exec(func(tx *world.Tx) {
		// Chest -> player fills reversed (inv[8] first, then inv[7]).
		s, c := newQuickMoveTestEnv(t, w, tx)
		mChest := openQuickMoveMenu(s, c, tx, cube.Pos{6, 64, 0}, block.NewChest())
		cid := s.currentMenuContainerID()
		_ = mChest.Inventory().SetItem(0, item.NewStack(item.Apple{}, 2))
		_ = mChest.Inventory().SetItem(1, item.NewStack(item.Stick{}, 3))
		quickMoveClick(t, s, c, tx, cid, 0)
		quickMoveClick(t, s, c, tx, cid, 1)
		if _, ok := slotItemOrEmpty(s.inv, 8).Item().(item.Apple); !ok {
			t.Errorf("chest->player inv[8] = %v, want apple", slotItemOrEmpty(s.inv, 8))
		}
		if _, ok := slotItemOrEmpty(s.inv, 7).Item().(item.Stick); !ok {
			t.Errorf("chest->player inv[7] = %v, want stick", slotItemOrEmpty(s.inv, 7))
		}

		// Crafter skips disabled slots 0 and 1, lands in slot 2.
		s2, c2 := newQuickMoveTestEnv(t, w, tx)
		cr := block.NewCrafter()
		cr.DisabledSlots = (1 << 0) | (1 << 1)
		mCr := openQuickMoveMenu(s2, c2, tx, cube.Pos{7, 64, 0}, cr)
		cid2 := s2.currentMenuContainerID()
		_ = s2.inv.SetItem(9, item.NewStack(item.Stick{}, 4))
		quickMoveClick(t, s2, c2, tx, cid2, 9)
		if !slotItemOrEmpty(mCr.Inventory(), 0).Empty() || !slotItemOrEmpty(mCr.Inventory(), 1).Empty() {
			t.Errorf("crafter wrote into disabled slot 0=%v 1=%v", slotItemOrEmpty(mCr.Inventory(), 0), slotItemOrEmpty(mCr.Inventory(), 1))
		}
		if got := slotItemOrEmpty(mCr.Inventory(), 2); got.Count() != 4 {
			t.Errorf("crafter slot 2 = %v, want 4 sticks", got)
		}
	})
}
