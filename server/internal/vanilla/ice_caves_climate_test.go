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

func TestOverworldClimateTieBreakRegression(t *testing.T) {
	cases := []struct {
		name  string
		point [6]float32
		want  string
	}{
		{
			name:  "forest over plains at humidity -1000",
			point: [6]float32{-0.0078, -0.1000, 0.7379, -0.8160, 0.0, -0.0829},
			want:  "minecraft:forest",
		},
		{
			name:  "lush_caves over dripstone_caves at humidity 7000",
			point: [6]float32{0.0, 0.7000, 0.9000, 0.0, 0.5000, 0.0},
			want:  "minecraft:lush_caves",
		},
		{
			name:  "lush_caves over ice_caves at humidity 7000",
			point: [6]float32{-0.9000, 0.7000, -0.5000, 0.0, 0.5000, 0.8000},
			want:  "minecraft:lush_caves",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := FindOverworldBiome(tc.point); got != tc.want {
				t.Fatalf("FindOverworldBiome(%v) = %q, want %q", tc.point, got, tc.want)
			}
		})
	}
}
