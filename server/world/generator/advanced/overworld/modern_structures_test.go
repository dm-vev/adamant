package overworld

import (
	"math"
	"reflect"
	"slices"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/generator/advanced/internal/structure"
)

func TestStructurePrepareSeedAndCacheReplay(t *testing.T) {
	t.Parallel()
	// The ring and spread sets share an origin. The other rings deliberately
	// arrive out of order so Prepare must sort by Z, X and set.
	pos := world.ChunkPos{-3, -3}
	coords := [][2]int32{{-3, -2}, {-2, -3}, {-3, -3}, {-4, -3}, {-3, -4}}
	for _, seed := range []int64{math.MinInt64, 0, math.MaxInt64} {
		entries := []modernStructureEntry{{name: "minecraft:mineshaft", weight: 1}}
		s := &modernStructures{
			seed: seed, source: structureStateTerrain{},
			structureConfigs: map[string]map[string]any{
				"minecraft:mineshaft": {"type": "mineshaft", "step": "underground_structures", "biomes": "#minecraft:is_overworld"},
			},
			sets: []modernStructureSet{
				{name: "ring", structures: entries, placement: map[string]any{"type": "concentric_rings"}},
				{name: "spread", structures: entries, placement: map[string]any{"type": "random_spread", "spacing": 3, "separation": 2}},
			},
			rings:     map[string]map[[2]int32]struct{}{"ring": {}},
			ringOrder: map[string][][2]int32{"ring": coords},
		}
		for _, coord := range coords {
			s.rings["ring"][coord] = struct{}{}
		}
		s.initStartCache()
		// Scan the uncompiled sets in decoration order, independently of
		// Prepare's region projection, negative floor division and sorting.
		var want []modernStructureStart
		for z := pos[1] - 8; z <= pos[1]+8; z++ {
			for x := pos[0] - 8; x <= pos[0]+8; x++ {
				for _, set := range s.sets {
					if !s.isStructureChunk(set, x, z) {
						continue
					}
					if start, ok := s.makeStart(set, x, z); ok && intersectsChunk(start.box, pos) {
						want = append(want, start)
					}
				}
			}
		}
		if len(want) < 2 {
			t.Fatalf("seed %d produced only %d starts", seed, len(want))
		}
		s.compileSetPlacements()
		s.clearStartCache()
		for _, pass := range []string{"cold", "warm"} {
			got := s.Prepare(pos).starts
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("seed %d %s cache: compiled starts differ from the scan (%d vs %d)", seed, pass, len(got), len(want))
			}
		}
	}
}

type structureDispatchProbe struct {
	box   structure.Box
	calls *[]int64
}

func (p structureDispatchProbe) Bounds() structure.Box { return p.box }
func (p structureDispatchProbe) Place(_ structure.Bounds, env structure.ProcessorEnvironment) (structure.Placement, error) {
	*p.calls = append(*p.calls, env.Random.NextLong())
	return structure.Placement{}, nil
}

func TestStructureStepDispatchAtChunkEdges(t *testing.T) {
	t.Parallel()
	const seed, step = -71023, 3
	pos := world.ChunkPos{-1, -2}
	var calls []int64
	piece := func(x, y, z int32) modernStructurePiece {
		return structureDispatchProbe{box: mbox(x, y, z, x, y, z), calls: &calls}
	}
	lo, hi := piece(-16, -64, -32), piece(-1, 319, -17)
	outside := []modernStructurePiece{
		piece(-17, 0, -32), piece(0, 0, -17), piece(-16, 0, -33), piece(-1, 0, -16),
		piece(-16, -65, -32), piece(-1, 320, -17),
	}
	// The planner checks X/Z only. Vertical clipping happens at dispatch.
	for i, p := range outside {
		if intersectsChunk(p.Bounds(), pos) != (i >= 4) {
			t.Fatalf("incorrect horizontal intersection for %v", p.Bounds())
		}
	}
	if !intersectsChunk(lo.Bounds(), pos) || !intersectsChunk(hi.Bounds(), pos) || intersectsChunk(emptyStructureBox(), pos) {
		t.Fatal("incorrect inclusive chunk corners or empty box intersection")
	}
	ctx := modernStructureContext{
		seed:           seed,
		structureSteps: map[int][]modernStructureStepEntry{step: {{name: "a", index: 2}, {name: "b", index: 7}}},
		starts: []modernStructureStart{
			{name: "b", step: step, pieces: []modernStructurePiece{lo}},
			{name: "a", step: step + 1, pieces: []modernStructurePiece{lo}},
			{name: "a", step: step, pieces: append(outside, lo)},
			{name: "a", step: step, pieces: []modernStructurePiece{hi}},
		},
	}
	ctx.PlaceStep(pos, cube.Range{-64, 319}, step, structure.ProcessorEnvironment{}, func(structure.Placement) {})
	a, b := featureRandom(seed, -16, -32, 2, step), featureRandom(seed, -16, -32, 7, step)
	if want := []int64{a.NextLong(), a.NextLong(), b.NextLong()}; !slices.Equal(calls, want) {
		t.Fatalf("placement random draws %v, want %v in registry order", calls, want)
	}
}

func TestStructureCandidateChunkLimits(t *testing.T) {
	t.Parallel()
	// A spacing of one visits every chunk. Empty sets leave negative cache
	// entries that let us inspect exactly which candidates were attempted.
	for _, tc := range []struct {
		center, lo, hi int32
	}{
		{math.MaxInt32, math.MaxInt32 - 8, math.MaxInt32},
		{math.MinInt32, math.MinInt32, math.MinInt32 + 8},
		{math.MaxInt32 - 8, math.MaxInt32 - 16, math.MaxInt32},
	} {
		for _, compiled := range []bool{true, false} {
			s := &modernStructures{sets: []modernStructureSet{{name: "grid", placement: map[string]any{"type": "random_spread", "spacing": 1}}}}
			s.initStartCache()
			if compiled {
				s.compileSetPlacements()
			}
			s.Prepare(world.ChunkPos{tc.center, tc.center})
			visited := 0
			for i := range s.startShards {
				for key := range s.startShards[i].negCache {
					if key.x < tc.lo || key.x > tc.hi || key.z < tc.lo || key.z > tc.hi {
						t.Fatalf("center %d compiled=%t wrapped candidate %+v", tc.center, compiled, key)
					}
					visited++
				}
			}
			if want := int((tc.hi - tc.lo + 1) * (tc.hi - tc.lo + 1)); visited != want {
				t.Fatalf("center %d compiled=%t got %d candidates, want %d", tc.center, compiled, visited, want)
			}
		}
	}
}

func TestStructureExclusionChunkLimits(t *testing.T) {
	t.Parallel()
	for _, compiled := range []bool{false, true} {
		s := &modernStructures{
			sets: []modernStructureSet{
				{name: "grid", placement: map[string]any{"type": "random_spread", "spacing": 1, "exclusion_zone": map[string]any{"other_set": "ring", "chunk_count": 1}}},
				{name: "ring", placement: map[string]any{"type": "concentric_rings"}},
			},
			rings: map[string]map[[2]int32]struct{}{"ring": {{math.MinInt32, math.MaxInt32}: {}}},
		}
		if compiled {
			s.compileSetPlacements()
		}
		if !s.exclusionForbids(s.sets[0], math.MinInt32, math.MaxInt32) || s.exclusionForbids(s.sets[0], math.MaxInt32, math.MinInt32) {
			t.Fatalf("exclusion crossed the chunk coordinate limit, compiled=%t", compiled)
		}
	}
}
