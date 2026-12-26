package menu_test

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/item/recipe"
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

func TestFixesRound3AnvilUncomparableAndNoOp(t *testing.T) {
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

func TestFixesRound3SmithValidatesBeforeConsuming(t *testing.T) {
	w, _ := newWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		badTemplate := item.NewStack(item.Stick{}, 1)
		badTrim := recipe.NewSmithingTrim(
			recipe.NewItemTag("minecraft:trimmable_armors", 1),
			recipe.NewItemTag("minecraft:trim_materials", 1),
			badTemplate,
			"smithing_table",
		)
		b, inv := stationBatch(t, tx, cube.Pos{}, block.SmithingTable{}, &stationOwner{}, map[int]item.Stack{
			menu.UISmithingInput:    item.NewStack(item.Chestplate{Tier: item.ArmourTierDiamond{}}, 1),
			menu.UISmithingMaterial: item.NewStack(item.IronIngot{}, 1),
			menu.UISmithingTemplate: badTemplate,
		})
		if err := b.Smith(badTrim); err == nil {
			t.Fatal("expected smithing trim with non-template to fail")
		}
		if len(b.Changes()) != 0 {
			t.Fatalf("failed Smith made %d slot changes, want 0", len(b.Changes()))
		}
		if uiSlot(inv, menu.UISmithingInput).Empty() || uiSlot(inv, menu.UISmithingMaterial).Empty() || uiSlot(inv, menu.UISmithingTemplate).Empty() {
			t.Fatal("failed Smith consumed input slots")
		}
	})
}

func TestFixesRound3GrindSumsBothInputsXP(t *testing.T) {
	w, _ := newWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		first := item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1).WithEnchantments(item.NewEnchantment(enchantment.Sharpness, 1))
		second := item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1).WithEnchantments(item.NewEnchantment(enchantment.Smite, 5))
		c1, _ := enchantment.Sharpness.Cost(1)
		c2, _ := enchantment.Smite.Cost(5)
		total := c1 + c2
		minXP := (total + 1) / 2

		b, _ := stationBatch(t, tx, cube.Pos{}, block.Grindstone{}, &stationOwner{}, map[int]item.Stack{
			menu.UIGrindstoneFirst:  first,
			menu.UIGrindstoneSecond: second,
		})
		if err := b.Grind(); err != nil {
			t.Fatal(err)
		}
		b.Commit()
		got, _ := orbs(tx)
		if got < minXP || got > total {
			t.Fatalf("grind XP = %d, want in [%d, %d] (costs %d + %d)", got, minXP, total, c1, c2)
		}
	})
}

func TestFixesRound3BeaconRejectsInvalidCombos(t *testing.T) {
	pos := cube.Pos{0, 64, 0}
	cases := []struct {
		name               string
		primary, secondary effect.LastingType
		wantOK             bool
	}{
		{"regen primary rejected", effect.Regeneration, nil, false},
		{"regen II rejected", effect.Regeneration, effect.Regeneration, false},
		{"speed + haste rejected", effect.Speed, effect.Haste, false},
		{"speed + regen allowed", effect.Speed, effect.Regeneration, true},
		{"speed II allowed", effect.Speed, effect.Speed, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
			t.Cleanup(func() { _ = w.Close() })
			<-w.Exec(func(tx *world.Tx) {
				beaconOfLevel(tx, pos, 4)
				m := menu.OpenBlock(tx, pos, &fakeViewer{}, nil)
				b, inv := testBatch(tx, m, nil)
				_ = inv.UI.SetItem(menu.UIBeaconPayment, item.NewStack(item.IronIngot{}, 1))
				err := b.PayBeacon(tc.primary, tc.secondary)
				if (err == nil) != tc.wantOK {
					t.Fatalf("PayBeacon(%T, %T) err = %v, wantOK = %v", tc.primary, tc.secondary, err, tc.wantOK)
				}
			})
		})
	}
}

func TestFixesRound3MultiCraftPendingMapGuard(t *testing.T) {
	p := &mapProvider{maps: map[int64]world.MapData{42: {ID: 42, Scale: 1, Colors: make([]byte, 128*128)}}, nextID: 42}
	w := world.Config{Provider: p, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		pos := cube.Pos{0, 64, 0}
		tx.SetBlock(pos, block.CartographyTable{}, nil)
		m := menu.OpenBlock(tx, pos, &fakeViewer{}, nil)
		source := item.NewStack(item.FilledMap{NativeID: 42, HasNativeID: true}, 1)

		// Case 1: prior result in batch blocks map craft.
		b, inv := ownerBatch(tx, m, &fakeOwner{mode: world.GameModeSurvival})
		if err := b.AddResults(item.NewStack(item.Stick{}, 1)); err != nil {
			t.Fatal(err)
		}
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
		if err := mc.Finish(func(r item.Stack) bool { return r.Equal(source) }); err == nil {
			t.Fatal("expected map craft after prior result to fail")
		}
		b.Rollback()

		// Case 2: deferred map craft blocks both a second map craft and any other result.
		b, inv = ownerBatch(tx, m, &fakeOwner{mode: world.GameModeSurvival})
		_ = inv.UI.SetItem(menu.UICartographyInput, source)
		_ = inv.UI.SetItem(menu.UICartographyAdditional, item.NewStack(block.GlassPane{}, 1))
		mc, err = b.BeginMultiCraft(multi(mapLockUUID), 1)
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
		if _, err := b.BeginMultiCraft(multi(mapLockUUID), 1); err == nil {
			t.Fatal("expected second multi craft after deferred map craft to fail")
		}
		if err := b.AddResults(item.NewStack(item.Stick{}, 1)); err == nil {
			t.Fatal("expected AddResults after deferred map craft to fail")
		}
		b.Rollback()

		p.mu.Lock()
		nextID := p.nextID
		p.mu.Unlock()
		if nextID != 42 {
			t.Fatalf("leaked map ID: nextID = %d, want 42", nextID)
		}
	})
}
