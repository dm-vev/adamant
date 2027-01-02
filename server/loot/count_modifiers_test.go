package loot

import (
	"testing"

	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
)

func TestApplyBonusParameters(t *testing.T) {
	t.Run("binomial_with_bonus_count runs extra trials at level 0", func(t *testing.T) {
		m := modifier{
			Type:        "minecraft:apply_bonus",
			Enchantment: "minecraft:fortune",
			Formula:     "minecraft:binomial_with_bonus_count",
			Raw: map[string]any{
				"parameters": map[string]any{
					"extra":       float64(3),
					"probability": float64(1.0),
				},
			},
		}
		r := vanilla.NewLegacyRandom(1)
		got := applyBonus(1, m, &Context{Random: &r})
		if got != 4 {
			t.Fatalf("binomial level=0 extra=3 p=1.0: got %d, want 4", got)
		}
	})

	t.Run("uniform_bonus_count reads bonusMultiplier from parameters", func(t *testing.T) {
		m := modifier{
			Type:        "minecraft:apply_bonus",
			Enchantment: "minecraft:fortune",
			Formula:     "minecraft:uniform_bonus_count",
			Raw: map[string]any{
				"parameters": map[string]any{
					"bonusMultiplier": float64(2),
				},
			},
		}
		tool := item.NewStack(item.Pickaxe{Tier: item.ToolTierDiamond}, 1).
			WithEnchantments(item.NewEnchantment(enchantment.Fortune, 3))
		sawAboveBase := false
		for seed := int64(1); seed <= 20; seed++ {
			r := vanilla.NewLegacyRandom(seed)
			got := applyBonus(1, m, &Context{Random: &r, ToolStack: tool})
			if got > 7 {
				t.Fatalf("uniform_bonus_count out of range: got %d", got)
			}
			if got > 1 {
				sawAboveBase = true
			}
		}
		if !sawAboveBase {
			t.Fatal("uniform_bonus_count never increased count using parameters.bonusMultiplier")
		}
	})
}

func TestLimitCount(t *testing.T) {
	r := vanilla.NewLegacyRandom(1)
	c := &Context{Random: &r}

	it, err := limitCountFunction(lootItem{count: 10}, &modifier{
		Raw: map[string]any{"limit": map[string]any{"min": float64(1), "max": float64(4)}},
	}, c)
	if err != nil || it.count != 4 {
		t.Fatalf("limit max=4: got %d, err=%v, want 4", it.count, err)
	}

	it, err = limitCountFunction(lootItem{count: 5}, &modifier{
		Raw: map[string]any{"limit": map[string]any{"max": float64(0)}},
	}, c)
	if err != nil || it.count != 0 {
		t.Fatalf("limit max=0: got %d, err=%v, want 0", it.count, err)
	}

	it, err = limitCountFunction(lootItem{count: 5}, &modifier{
		Raw: map[string]any{"limit": map[string]any{"min": float64(0)}},
	}, c)
	if err != nil || it.count != 5 {
		t.Fatalf("limit min=0 only: got %d, err=%v, want 5", it.count, err)
	}
}

func TestEnchantedCountIncrease(t *testing.T) {
	tool := item.NewStack(item.Sword{Tier: item.ToolTierDiamond}, 1).
		WithEnchantments(item.NewEnchantment(enchantment.Looting, 3))
	r := vanilla.NewLegacyRandom(1)
	c := &Context{Random: &r, ToolStack: tool}

	it, err := enchantedCountIncreaseFunction(lootItem{count: 1}, &modifier{
		Enchantment: "minecraft:looting",
		Count:       float64(2),
		Raw:         map[string]any{"limit": float64(4)},
	}, c)
	if err != nil || it.count != 4 {
		t.Fatalf("enchanted_count_increase with limit=4: got %d, err=%v, want 4", it.count, err)
	}
	it, err = enchantedCountIncreaseFunction(lootItem{count: 1}, &modifier{
		Enchantment: "minecraft:looting",
		Count:       float64(1.5),
		Raw:         map[string]any{},
	}, c)
	if err != nil || it.count != 6 {
		t.Fatalf("enchanted_count_increase 1 + round(3*1.5): got %d, err=%v, want 6", it.count, err)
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
