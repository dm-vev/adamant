package loot

import (
	"testing"

	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
)

func BenchmarkGenerate(b *testing.B) {
	pick := item.NewStack(item.Pickaxe{Tier: item.ToolTierDiamond}, 1).
		WithForcedEnchantments(item.NewEnchantment(enchantment.Fortune, 3))
	for _, tc := range []struct {
		name, id string
		ctx      Context
	}{
		{"Mob", "minecraft:entities/skeleton", Context{PlayerKilled: true}},
		{"Chest", "minecraft:chests/simple_dungeon", Context{}},
		{"Block", "minecraft:blocks/diamond_ore", Context{ToolStack: pick}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			// Repeat the same mix of rolls across runs, including empty drops.
			var seed int64
			for b.Loop() {
				if _, err := Generate(tc.id, seed, tc.ctx); err != nil {
					b.Fatal(err)
				}
				seed = (seed + 1) % 256
			}
		})
	}
}
