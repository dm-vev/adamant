package overworld

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
)

type sculkFeatureSource struct {
	ModernFeatureSource
	terrain string
	states  map[string]world.NativeState
}

func (s sculkFeatureSource) BaseState(x, y, z int32) world.NativeState {
	name := "air"
	if y >= 0 && y < 32 && s.terrain != "empty" {
		switch {
		case s.terrain == "blocked" && x == 8 && y == 8 && z == 8:
			name = "stone"
		case s.terrain == "fence" && x == 8 && y == 7 && z == 8:
			name = "oak_fence"
		case s.terrain == "snow" && x == 8 && y == 7 && z == 8:
			name = "snow"
		case s.terrain == "sculk_start" && x == 8 && y == 8 && z == 8:
			name = "sculk"
		case s.terrain == "vein_start" && x == 8 && y == 8 && z == 8:
			name = "sculk_vein"
		case s.terrain == "flowing" && x == 8 && y == 8 && z == 8:
			name = "flowing"
		case s.terrain == "flooded" && y == 8:
			name = "water"
		case y == 8 && (x != 8 || z != 8):
			switch s.terrain {
			case "grass":
				name = "short_grass"
			case "flowers":
				name = "dandelion"
			case "fire":
				name = "fire"
			}
		case y == 7:
			name = "stone"
		case s.terrain == "wet" && x == 8 && y == 8 && z == 8:
			name = "water"
		}
	}
	return s.states[name]
}

func sculkTestStates(t testing.TB) map[string]world.NativeState {
	t.Helper()
	states := map[string]world.NativeState{}
	for _, name := range []string{"air", "stone", "oak_fence", "water", "sculk", "short_grass", "dandelion", "fire"} {
		state, err := world.ResolveState(world.DefaultBlockRegistry, world.BlockState{Name: "minecraft:" + name})
		if err != nil {
			t.Fatal(err)
		}
		states[name] = state
	}
	for name, source := range map[string]world.BlockState{
		"snow":       {Name: "minecraft:snow", Properties: map[string]any{"layers": int32(8)}},
		"sculk_vein": {Name: "minecraft:sculk_vein", Properties: map[string]any{"down": true}},
		"flowing":    {Name: "minecraft:water", Properties: map[string]any{"level": int32(1)}},
	} {
		state, err := world.ResolveState(world.DefaultBlockRegistry, source)
		if err != nil {
			t.Fatal(err)
		}
		states[name] = state
	}
	return states
}

func sculkTestChunk(source sculkFeatureSource) *chunk.Chunk {
	c := chunk.New(world.DefaultBlockRegistry, cube.Range{0, 31})
	for x := uint8(0); x < 16; x++ {
		for z := uint8(0); z < 16; z++ {
			for y := int16(0); y < 32; y++ {
				world.SetNativeState(c, x, y, z, source.BaseState(int32(x), int32(y), int32(z)))
			}
		}
	}
	return c
}

func TestSculkPatchMatchesReference(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("testdata/java263_sculk.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name, Terrain                                         string
		Seed, NextLong                                        int64
		Charges, Amount, Attempts, GrowthRounds, SpreadRounds int
		Placed, Xoroshiro                                     bool
		PostProcessed                                         []cube.Pos
		Writes                                                []struct {
			Position [3]int32
			State    any
		}
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	states := sculkTestStates(t)
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%s/xor=%v", tc.Name, tc.Xoroshiro), func(t *testing.T) {
			source := sculkFeatureSource{terrain: tc.Terrain, states: states}
			region := newFeatureRegion(&ModernFeatures{source: source}, sculkTestChunk(source), world.ChunkPos{}, &world.GenerationResult{})
			defer region.release()
			config := map[string]any{"charge_count": float64(tc.Charges), "amount_per_charge": float64(tc.Amount), "spread_attempts": float64(tc.Attempts), "growth_rounds": float64(tc.GrowthRounds), "spread_rounds": float64(tc.SpreadRounds)}
			random := vanilla.NewLegacyRandom(tc.Seed)
			if tc.Xoroshiro {
				random = vanilla.NewXoroshiroRandom(tc.Seed)
			}
			if got := region.f.placeConfiguredData(region, "sculk_patch", config, featurePos{8, 8, 8}, &random); got != tc.Placed {
				t.Errorf("placed=%v source=%v", got, tc.Placed)
			}
			if next := random.NextLong(); next != tc.NextLong {
				t.Errorf("following stream=%d, source=%d", next, tc.NextLong)
			}
			if region.overlay.len() != len(tc.Writes) {
				t.Errorf("written positions=%d, source=%d", region.overlay.len(), len(tc.Writes))
			}
			var wantMarkers world.GenerationResult
			for _, pos := range tc.PostProcessed {
				if pos[0] >= 0 && pos[0] < 16 && pos[2] >= 0 && pos[2] < 16 {
					wantMarkers.MarkForPostProcessing(pos, region.c.Range())
				}
			}
			if !reflect.DeepEqual(region.result.PostProcessing, wantMarkers.PostProcessing) {
				t.Error("ordered post-processing markers differ from the source")
			}
			mismatches := 0
			for _, input := range tc.Writes {
				p := featurePos{input.Position[0], input.Position[1], input.Position[2]}
				block, ok := featureStateBlock(input.State)
				if !ok {
					t.Fatal("invalid source block")
				}
				want, err := block.ResolveNative(region.c.BlockRegistry())
				if err != nil {
					t.Fatal(err)
				}
				if got, ok := region.overlay.get(p); !ok || got != want {
					mismatches++
					if mismatches <= 5 {
						t.Errorf("at %v: got=%+v present=%v source projection=%+v", p, got, ok, want)
					}
				}
			}
			if mismatches > 5 {
				t.Errorf("total block mismatches=%d", mismatches)
			}
		})
	}
}

func TestSculkCursorMovementBoundary(t *testing.T) {
	region := countLayerTestRegion()
	defer region.release()
	// The only destination is 12 blocks from one origin and 13 from the
	// other. The height difference does not count towards the spread radius.
	target := featurePos{13, 10, 8}
	if !region.Set(target, getSculkDefaults().sculk) {
		t.Fatal("could not set sculk destination")
	}
	from := sculkCursor{pos: featurePos{12, 10, 8}, charge: 9, decayDelay: 1}
	for _, tc := range []struct {
		origin featurePos
		moves  bool
	}{
		{featurePos{1, 8, 8}, true},
		{featurePos{0, 8, 8}, false},
	} {
		random := vanilla.NewXoroshiroRandom(606)
		// A spent cursor before the active one forces in-place compaction.
		got := sculkUpdateCursors(region, tc.origin, []sculkCursor{{}, from}, &random, false)
		if !tc.moves {
			if len(got) != 0 {
				t.Errorf("cursor survived outside the spread radius: %+v", got)
			}
		} else if len(got) != 1 || got[0].pos != target || got[0].charge != from.charge || got[0].updateDelay != 1 {
			t.Errorf("unexpected cursor at the spread radius: %+v", got)
		}
	}
}

// Exercise the spread_then_growth reference case with a fresh stone floor.
func BenchmarkSculkPatch(b *testing.B) {
	source := sculkFeatureSource{terrain: "dry", states: sculkTestStates(b)}
	base := sculkTestChunk(source)
	f := &ModernFeatures{source: source}
	config := map[string]any{
		"charge_count": float64(2), "amount_per_charge": float64(96), "spread_attempts": float64(64),
		"growth_rounds": float64(2), "spread_rounds": float64(2),
	}
	patch := func() {
		region := newFeatureRegion(f, base.Clone(), world.ChunkPos{}, &world.GenerationResult{})
		random := vanilla.NewXoroshiroRandom(606)
		placed := placeModernSculkPatch(region, config, featurePos{8, 8, 8}, &random)
		region.release()
		if !placed {
			b.Fatal("sculk patch was not placed")
		}
	}
	patch() // Resolve default states and warm the pools before timing.
	b.ReportAllocs()
	for b.Loop() {
		patch()
	}
}
