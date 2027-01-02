package item_test

import (
	"encoding/gob"
	"fmt"
	"image/color"
	"math"
	"reflect"
	"slices"
	"testing"

	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/item/potion"
)

// Decode the same bytes twice so that even a change to a nested compound or
// slice in the caller's map is visible. NBT compound order is unspecified.
func binaryCompound(t testing.TB, data map[string]any) map[string]any {
	t.Helper()
	buf, err := nbt.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	var decoded, original map[string]any
	if err := nbt.Unmarshal(buf, &decoded); err != nil {
		t.Fatal(err)
	}
	if err := nbt.Unmarshal(buf, &original); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if !reflect.DeepEqual(decoded, original) {
			t.Error("decoder modified the caller's NBT")
		}
	})
	return decoded
}

func enchantedSword() item.Stack {
	return item.NewStack(item.Sword{Tier: item.ToolTierDiamond}, 1).
		Damage(73).AsUnbreakable().WithAnvilCost(7).WithLockMode(item.LockInSlot).
		WithCustomName("Blade Δ").WithLore("line one", "", "雪").
		WithForcedEnchantments(item.NewEnchantment(enchantment.Sharpness, 5),
			item.NewEnchantment(enchantment.Unbreaking, 3), item.NewEnchantment(enchantment.Mending, 1),
			item.NewEnchantment(enchantment.SweepingEdge, 2))
}

func nestedBundle() item.Stack {
	b := item.Bundle{}
	blue := item.Bundle{Dyed: true, Colour: item.ColourBlue()}
	inner := b.WithContents(item.NewStack(blue, 1), item.BundleContents{Selected: -1, Items: []item.Stack{
		item.NewStack(item.Emerald{}, 3).WithCustomName("gem").WithLore("green"),
		item.NewStack(item.Book{}, 2),
	}}).WithCustomName("inner").WithLockMode(item.LockInInventory)
	return b.WithContents(item.NewStack(b, 1), item.BundleContents{Selected: -1, Items: []item.Stack{
		inner, item.NewStack(item.Diamond{}, 4),
	}})
}

type inventoryData map[string]any

func TestBinaryNBTStacks(t *testing.T) {
	// WithValue requires gob registration for concrete maps behind interfaces.
	gob.Register(inventoryData{})
	tier := item.ArmourTierLeather{Colour: color.RGBA{R: 0x1a, G: 0x58, B: 0xd1, A: 0xff}}
	for name, want := range map[string]item.Stack{
		"plain":     item.NewStack(item.Diamond{}, 64),
		"new tool":  item.NewStack(item.Pickaxe{Tier: item.ToolTierIron}, 1),
		"enchanted": enchantedSword(),
		"custom": enchantedSword().WithValue("id", int64(42)).WithValue("label", "sample").
			WithValue("extra", inventoryData{"sub": inventoryData{"key": "value"}}).WithValue("bytes", []byte{1, 3, 5}),
		"bundle":         nestedBundle(),
		"potion":         item.NewStack(item.Potion{Type: potion.Swiftness()}, 1),
		"splash":         item.NewStack(item.SplashPotion{Type: potion.StrongHealing()}, 1),
		"lingering":      item.NewStack(item.LingeringPotion{Type: potion.Regeneration()}, 1),
		"dyed":           item.NewStack(item.Helmet{Tier: tier}, 1).Damage(9).AsUnbreakable(),
		"writable":       item.NewStack(item.BookAndQuill{Pages: []string{"a", "", "三"}}, 1),
		"written":        item.NewStack(item.WrittenBook{Title: "Title", Author: "Writer", Generation: item.CopyGeneration(), Pages: []string{"one", "two"}}, 1),
		"enchanted book": item.NewStack(item.Book{}, 1).WithEnchantments(item.NewEnchantment(enchantment.Mending, 1)).WithAnvilCost(3),
		"knowledge":      item.NewStack(item.KnowledgeBook{Recipes: []string{"minecraft:stick"}}, 1),
	} {
		t.Run(name, func(t *testing.T) {
			encoded := item.WriteNBT(want)
			data := binaryCompound(t, encoded)
			got := item.ReadNBT(data)
			if !got.Equal(want) || !reflect.DeepEqual(got.Values(), want.Values()) {
				t.Fatalf("got %v, want %v", got, want)
			}
			if !reflect.DeepEqual(item.WriteNBT(got), encoded) {
				t.Error("re-encoding changed the native compound")
			}
			if _, bundle := want.Item().(item.Bundle); bundle {
				outer := item.Bundle{}.Contents(got).Items
				if len(outer) != 2 || outer[0].CustomName() != "inner" || outer[1].Count() != 4 {
					t.Fatalf("outer contents = %v", outer)
				}
				inner := item.Bundle{}.Contents(outer[0]).Items
				if len(inner) != 2 || inner[0].Count() != 3 || !slices.Equal(inner[0].Lore(), []string{"green"}) {
					t.Fatalf("inner contents = %v", inner)
				}
			} else if !reflect.DeepEqual(got.Item(), want.Item()) {
				t.Errorf("decoded item = %#v, want %#v", got.Item(), want.Item())
			}
		})
	}
}

func TestBinaryNBTDamage(t *testing.T) {
	base := item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1).Damage(17)
	for _, damage := range []int{0, 8, 249} {
		t.Run(fmt.Sprint(damage), func(t *testing.T) {
			want := base.WithDurability(250 - damage)
			tag := binaryCompound(t, item.WriteTag(want))
			if tag["Damage"] != int16(damage) {
				t.Fatalf("tag Damage = %v, want %d", tag["Damage"], damage)
			}
			got := item.ReadTag(tag, base)
			if !got.Equal(want) || !item.ReadTag(tag, got).Equal(want) {
				t.Errorf("applying damage %d to a worn sword gave durability %d, want %d on every read", damage, got.Durability(), want.Durability())
			}
		})
	}
	if got := item.ReadTag(binaryCompound(t, map[string]any{}), base); !got.Equal(base) {
		t.Fatal("absent damage reset the sword")
	}
}

func TestBinaryNBTIntegerWidths(t *testing.T) {
	for _, cast := range []func(int) any{
		func(v int) any { return byte(v) }, func(v int) any { return int16(v) },
		func(v int) any { return int32(v) }, func(v int) any { return int64(v) },
	} {
		t.Run(fmt.Sprintf("%T", cast(1)), func(t *testing.T) {
			tag := map[string]any{"Damage": cast(7), "RepairCost": cast(5), "Unbreakable": cast(1),
				"ench":         []any{map[string]any{"id": cast(9), "lvl": cast(4)}},
				"adamant:ench": []any{map[string]any{"id": "sweeping_edge", "lvl": cast(2)}}}
			base := item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1)
			want := base.Damage(7).WithAnvilCost(5).AsUnbreakable().WithForcedEnchantments(
				item.NewEnchantment(enchantment.Sharpness, 4), item.NewEnchantment(enchantment.SweepingEdge, 2))
			if got := item.ReadTag(binaryCompound(t, tag), base); !got.Equal(want) {
				t.Errorf("tag gave %v, want %v", got, want)
			}
			world := map[string]any{"Name": "minecraft:iron_sword", "Count": cast(1), "tag": tag}
			if got := item.ReadNBT(binaryCompound(t, world)); !got.Equal(want) {
				t.Errorf("world stack count = %d, durability = %d, cost = %d, unbreakable = %v", got.Count(), got.Durability(), got.AnvilCost(), got.Unbreakable())
			}
			p := item.NewStack(item.Potion{Type: potion.Healing()}, 1)
			_, meta := p.Item().EncodeItem()
			if got := item.ReadNBT(binaryCompound(t, map[string]any{"Name": "minecraft:potion", "Damage": cast(int(meta)), "Count": byte(1)})); !got.Equal(p) {
				t.Errorf("potion metadata lost, got %v", got)
			}
			components := map[string]any{"damage": cast(7), "repair_cost": cast(5), "unbreakable": cast(1),
				"enchantments": map[string]any{"sharpness": cast(4), "sweeping_edge": cast(2)}}
			s, err := item.StackFromStructureNBT(binaryCompound(t, map[string]any{"id": "iron_sword", "count": cast(1), "components": components}))
			if err != nil || !s.WithValue("java_components_json", nil).Equal(want) {
				t.Errorf("structure stack = %v, err = %v", s, err)
			}
		})
	}
}

func TestBinaryNBTInvalidNumbers(t *testing.T) {
	for _, count := range []any{int16(-1), int32(257), int64(1<<32 + 1)} {
		if s := item.ReadNBT(binaryCompound(t, map[string]any{"Name": "minecraft:apple", "Count": count})); !s.Empty() {
			t.Errorf("invalid count %d wrapped to %d", count, s.Count())
		}
	}
	tag := binaryCompound(t, map[string]any{
		"ench":        []any{map[string]any{"id": int32(65545)}, map[string]any{"lvl": int16(2)}},
		"Unbreakable": int32(257), "RepairCost": int64(1<<32 + 2),
	})
	if s := item.ReadTag(tag, item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1)); len(s.Enchantments()) != 0 || s.Unbreakable() || s.AnvilCost() != 0 {
		t.Errorf("invalid integers created stack state %v", s)
	}
}

func TestBinaryNBTStructure(t *testing.T) {
	source := binaryCompound(t, map[string]any{"id": "diamond_sword", "count": int32(1),
		"components": map[string]any{
			"custom_name": map[string]any{"text": "Blade"}, "lore": []string{"one", "two"},
			"enchantments": map[string]any{"levels": map[string]any{"sharpness": int16(5), "mod:extra": int32(3)}},
			"custom_data":  map[string]any{"nested": map[string]any{"key": "sample"}},
		},
		"tag": map[string]any{"Damage": int16(8), "display": map[string]any{"Name": `"legacy"`}},
	})
	s, err := item.StackFromStructureNBT(source)
	if err != nil {
		t.Fatal(err)
	}
	restored := item.ReadNBT(binaryCompound(t, item.WriteNBT(s)))
	if !restored.Equal(s) || restored.CustomName() != "Blade" || restored.Durability() != 1553 || !slices.Equal(restored.Lore(), []string{"one", "two"}) {
		t.Fatalf("restored stack = %v", restored)
	}
	out, err := item.StackToStructureNBT(restored)
	if err != nil {
		t.Fatal(err)
	}
	c := binaryCompound(t, out)["components"].(map[string]any)
	if got := c["minecraft:custom_data"].(map[string]any)["nested"].(map[string]any)["key"]; got != "sample" {
		t.Errorf("custom data = %v", got)
	}
	if levels := c["minecraft:enchantments"].(map[string]any); levels["minecraft:sharpness"] != int32(5) || number(levels["mod:extra"]) != 3 {
		t.Errorf("levels = %v", levels)
	}
}

func TestStackMetadataIsolation(t *testing.T) {
	s := enchantedSword().WithValue("old", int32(1)).WithValue("keep", "value")
	cp := s.WithItem(item.Sword{Tier: item.ToolTierIron})
	if !slices.Equal(cp.Enchantments(), s.Enchantments()) || !slices.Equal(cp.Lore(), s.Lore()) {
		t.Fatal("WithItem lost metadata")
	}
	cp.Lore()[0] = "changed"
	cp.Values()["keep"] = "changed"
	cp.Enchantments()[0] = item.NewEnchantment(enchantment.Protection, 1)
	tag := item.WriteTag(cp)
	tag["display"].(map[string]any)["Lore"].([]string)[0] = "changed"
	tag["ench"].([]map[string]any)[0]["lvl"] = int16(1)
	cp = cp.WithoutEnchantments(enchantment.Mending).WithLore("edited").WithValue("old", nil)
	if _, ok := cp.Enchantment(enchantment.Mending); ok {
		t.Fatal("copy still has mending")
	}
	patch := item.WriteTag(item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1).WithValue("new", "value").WithLore("new"))
	patch["ench"] = []map[string]any{{"id": int16(9), "lvl": int16(3)}, {"id": int16(9), "lvl": int16(2)}}
	updated := item.ReadTag(patch, s)
	if e, ok := updated.Enchantment(enchantment.Sharpness); !ok || e.Level() != 2 || len(updated.Enchantments()) != 4 {
		t.Errorf("unexpected enchantments after merge: %v", updated.Enchantments())
	}
	if v, _ := updated.Value("new"); v != "value" || len(updated.Values()) != 3 {
		t.Errorf("unexpected values after merge: %v", updated.Values())
	}
	if !s.Equal(enchantedSword().WithValue("old", int32(1)).WithValue("keep", "value")) {
		t.Fatal("editing the copy or applying a tag mutated the original")
	}
}

func TestStackComparableData(t *testing.T) {
	base := item.NewStack(item.Diamond{}, 1)
	for _, pair := range [][2]any{
		{[]int{1, 2}, []int{1, 2}}, {[]int{1, 2}, []int{2, 1}},
		{[]byte{}, []byte(nil)}, {int32(1), int64(1)}, {math.NaN(), math.NaN()},
		{map[string]any{"a": []int{1}}, map[string]any{"a": []int{1}}},
	} {
		a, b := base.WithValue("k", pair[0]), base.WithValue("k", pair[1])
		if !a.Comparable(a) || a.Comparable(b) != reflect.DeepEqual(a.Values(), b.Values()) {
			t.Errorf("comparison differs for %#v", pair)
		}
	}
}
