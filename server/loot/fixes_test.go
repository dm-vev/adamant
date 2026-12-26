package loot

import (
	"math"
	"testing"

	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
)

func TestGenerateSeedZero(t *testing.T) {
	stacks, err := Generate("minecraft:chests/simple_dungeon", 0, Context{})
	if err != nil {
		t.Fatalf("Generate with seed=0 failed: %v", err)
	}
	if len(stacks) == 0 {
		t.Fatal("Generate with seed=0 returned empty loot")
	}
}

func TestLootCycleAndDepthGuard(t *testing.T) {
	const name = "minecraft:test/cycle_a"
	tables[name] = table{Pools: []pool{{Rolls: 1, Entries: []entry{{Type: "minecraft:loot_table", Value: name, Weight: 1}}}}}
	t.Cleanup(func() { delete(tables, name) })

	if _, err := Generate(name, 1, Context{}); err == nil {
		t.Fatal("expected cycle error, got nil")
	}
}

func TestLootWeightAndBonusOverflowGuard(t *testing.T) {
	r := vanilla.NewLegacyRandom(1)
	_, err := choose([]entry{
		{Type: "minecraft:item", Name: "minecraft:apple", Weight: math.MaxInt32},
		{Type: "minecraft:item", Name: "minecraft:stick", Weight: math.MaxInt32},
	}, &Context{Random: &r})
	if err == nil {
		t.Fatal("expected weight sum overflow error")
	}

	tool := item.NewStack(item.Pickaxe{Tier: item.ToolTierDiamond}, 1).
		WithForcedEnchantments(item.NewEnchantment(enchantment.Fortune, math.MaxInt32))
	got := applyBonus(1, modifier{Formula: "minecraft:ore_drops", Enchantment: "minecraft:fortune"}, &Context{Random: &r, ToolStack: tool})
	if got < 1 {
		t.Fatalf("applyBonus overflow returned %d", got)
	}
}

func TestLootCountAbove99(t *testing.T) {
	r := vanilla.NewLegacyRandom(1)
	s, err := applyModifiers("minecraft:apple", 120, map[string]any{}, nil, &Context{Random: &r})
	if err != nil {
		t.Fatalf("applyModifiers with count=120 failed: %v", err)
	}
	if s.Count() != 120 {
		t.Fatalf("count = %d, want 120", s.Count())
	}
}

func TestSetEnchantmentsDeterministicOrder(t *testing.T) {
	m := modifier{
		Type: "minecraft:set_enchantments",
		Enchantments: map[string]any{
			"minecraft:sharpness":  map[string]any{"type": "minecraft:uniform", "min": 1, "max": 5},
			"minecraft:unbreaking": map[string]any{"type": "minecraft:uniform", "min": 1, "max": 3},
			"minecraft:looting":    map[string]any{"type": "minecraft:uniform", "min": 1, "max": 3},
			"minecraft:fire_aspect": map[string]any{"type": "minecraft:uniform", "min": 1, "max": 2},
		},
	}
	var baseline []item.Enchantment
	for i := range 20 {
		r := vanilla.NewLegacyRandom(42)
		s, err := applyModifiers("minecraft:diamond_sword", 1, map[string]any{}, []modifier{m}, &Context{Random: &r})
		if err != nil {
			t.Fatal(err)
		}
		enchants := s.Enchantments()
		if i == 0 {
			baseline = enchants
			continue
		}
		if len(enchants) != len(baseline) {
			t.Fatalf("run %d length mismatch: %v vs %v", i, enchants, baseline)
		}
		for j := range enchants {
			if enchants[j] != baseline[j] {
				t.Fatalf("run %d non-deterministic enchantments: %v vs %v", i, enchants, baseline)
			}
		}
	}
}
