package overworld

import (
	"slices"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
)

// treeTestTerrain puts a flat dirt floor below the tree, on both sides of
// the chunk boundary.
type treeTestTerrain struct {
	ModernFeatureSource
	air, dirt world.NativeState
}

func (s treeTestTerrain) BaseState(_, y, _ int32) world.NativeState {
	if y < 64 {
		return s.dirt
	}
	return s.air
}

func (s treeTestTerrain) UseLegacyRandomSource() bool { return false }

func newTreeTestFeatures(tb testing.TB) *ModernFeatures {
	tb.Helper()
	reg := world.DefaultBlockRegistry
	air := reg.AirRuntimeID()
	dirt, err := world.ResolveState(reg, world.BlockState{Name: "minecraft:dirt"})
	if err != nil {
		tb.Fatal(err)
	}
	return &ModernFeatures{source: treeTestTerrain{air: world.NativeState{Block: air, Liquid: air}, dirt: dirt}}
}

func recordTestTree(t *testing.T, config map[string]any, seed int64) ([]recordedWrite, int64) {
	t.Helper()
	f := newTreeTestFeatures(t)
	f.seed = seed
	region := newRecordingRegion(f, world.DefaultBlockRegistry, cube.Range{0, 127})
	defer region.release()
	var step originStep
	defer step.release()
	region.recording = &step
	region.SetOrigin(-1, 0)
	random := vanilla.NewXoroshiroRandom(seed)
	if !region.PlaceValue(config, featurePos{-1, 64, 15}, &random) {
		t.Fatal("tree placement failed")
	}
	return slices.Clone(step.writes), random.NextLong()
}

// The write counts and next random draws come from the pre-split generator.
// Exercise each trunk placer across a chunk corner, including a decorated tree.
func TestTreeSeedDeterminism(t *testing.T) {
	for _, tc := range []struct {
		name  string
		count int
		next  int64
	}{
		{"acacia", 91, 5006122899839990217},
		{"azalea_tree", 82, -5283469629874015424},
		{"cherry", 144, 8273035297991553882},
		{"dark_oak", 164, 1436742833797480063},
		{"fancy_oak", 75, -2709663387407740017},
		{"mangrove", 167, 2853890991779491092},
		{"mega_jungle_tree", 601, 3036517585923093962},
		{"mega_pine", 302, 8838918580548739570},
		{"oak", 60, -673539429851117423},
		{"orange_poplar", 228, 4587731626639631082},
		{"jungle_tree", 95, -9136176368255994460},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := requireJSON("configured_feature", tc.name)
			want, next := recordTestTree(t, config, 52)
			if len(want) != tc.count || next != tc.next {
				t.Fatalf("got %d writes, next draw %d, want %d and %d", len(want), next, tc.count, tc.next)
			}
			// Change both the random stream and pool contents before replay.
			recordTestTree(t, config, -17)
			got, next := recordTestTree(t, config, 52)
			if !slices.Equal(got, want) || next != tc.next {
				t.Fatalf("replay changed ordered writes or next draw (%d writes, next %d)", len(got), next)
			}
		})
	}
}

func BenchmarkTreePlacement(b *testing.B) {
	for _, name := range []string{"oak", "fancy_oak", "dark_oak"} {
		b.Run(name, func(b *testing.B) {
			f := newTreeTestFeatures(b)
			config := requireJSON("configured_feature", name)
			b.ReportAllocs()
			for b.Loop() {
				region := newRecordingRegion(f, world.DefaultBlockRegistry, cube.Range{0, 127})
				region.SetOrigin(-1, 0)
				random := vanilla.NewXoroshiroRandom(52)
				placed := region.PlaceValue(config, featurePos{-1, 64, 15}, &random)
				region.release()
				if !placed {
					b.Fatal("tree placement failed")
				}
			}
		})
	}
}

func TestTreeLiteralPropertiesPerPosition(t *testing.T) {
	r := templateFluidTestRegion()
	defer r.release()
	random := vanilla.NewLegacyRandom(52)
	log := treeProvider(map[string]any{"type": "minecraft:simple", "state": "minecraft:oak_log"})
	leaves := treeProvider(map[string]any{"id": "minecraft:oak_leaves"})
	for i, axis := range []string{"x", "z", "y"} {
		p := featurePos{int32(i), 64, 0}
		if !treeAxis(r, p, log, axis, &random) {
			t.Fatal("log placement failed")
		}
		if _, props := r.State(p); props["axis"] != axis {
			t.Fatalf("axis at %v = %v, want %s", p, props["axis"], axis)
		}
		p.y++
		wet := i == 0
		if wet {
			r.Set(p, countLayerNativeState(t, "water"))
		}
		if !treeSetFoliage(r, p, leaves, &random) {
			t.Fatal("leaf placement failed")
		}
		if _, props := r.State(p); props["waterlogged"] != wet {
			t.Fatalf("waterlogged at %v = %v, want %v", p, props["waterlogged"], wet)
		}
	}
}

func TestTreeProviderResamples(t *testing.T) {
	r := templateFluidTestRegion()
	defer r.release()
	raw := diskTestWeightedProvider()
	weighted := treeProvider(raw)
	actor := treeProvider(map[string]any{"id": "minecraft:copper_golem_statue"})
	random := vanilla.NewLegacyRandom(52)
	reference := vanilla.NewLegacyRandom(52)
	for i := range 16 {
		p := featurePos{int32(i), 64, 0}
		want, _, _ := r.SampleNativeState(raw, p, &reference)
		if got, _, ok := sampleTreeState(r, weighted, p, &random); !ok || got != want {
			t.Fatalf("weighted sample %d = %v, want %v", i, got, want)
		}
		if _, block, ok := sampleTreeState(r, actor, p, &random); !ok || block == nil {
			t.Fatalf("actor missing at position %v", p)
		}
	}
	if random.NextLong() != reference.NextLong() {
		t.Fatal("tree sampling changed the random stream")
	}
}
