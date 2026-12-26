package structure

import (
	"testing"

	"github.com/dm-vev/adamant/server/world"
)

func TestCopperChestPairPayload(t *testing.T) {
	t.Parallel()
	for _, name := range []string{
		"minecraft:copper_chest",
		"minecraft:exposed_copper_chest",
		"minecraft:weathered_copper_chest",
		"minecraft:oxidized_copper_chest",
		"minecraft:waxed_copper_chest",
		"minecraft:waxed_exposed_copper_chest",
		"minecraft:waxed_weathered_copper_chest",
		"minecraft:waxed_oxidized_copper_chest",
	} {
		state := world.BlockState{
			Name:       name,
			Properties: map[string]any{"facing": "north", "type": "left"},
		}
		got, err := BlockEntityPayload(state, [3]int32{10, 64, 20}, map[string]any{})
		if err != nil {
			t.Fatalf("%s: BlockEntityPayload failed: %v", name, err)
		}
		if got["id"] != "Chest" {
			t.Fatalf("%s: id = %v, want Chest", name, got["id"])
		}
		if got["pairx"] != int32(11) || got["pairz"] != int32(20) {
			t.Fatalf("%s: pair = (%v,%v), want (11,20)", name, got["pairx"], got["pairz"])
		}
	}
}
