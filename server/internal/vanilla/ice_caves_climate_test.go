package vanilla

import "testing"

func TestOverworldClimateIncludesIceCaves(t *testing.T) {
	if OverworldBiomeCount != 57 {
		t.Fatalf("OverworldBiomeCount = %d, want 57", OverworldBiomeCount)
	}
	if got := FindOverworldBiome([6]float32{-0.9, 0.0, -0.5, 0.0, 0.5, 0.8}); got != "minecraft:ice_caves" {
		t.Fatalf("FindOverworldBiome(ice_caves point) = %q, want minecraft:ice_caves", got)
	}
	if got := FindOverworldBiome([6]float32{-0.9, 0.9, -0.5, 0.0, 0.5, 0.8}); got == "minecraft:ice_caves" {
		t.Fatalf("FindOverworldBiome(high humidity) = %q, should not be minecraft:ice_caves", got)
	}
}
