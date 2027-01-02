package overworld

import (
	"reflect"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
	"github.com/dm-vev/adamant/server/world/generator/advanced/internal/structure"
)

func TestFeatureRegionWriteBounds(t *testing.T) {
	// The 3x3 write area is centred on the origin. Only its north-east
	// neighbour is the target. Negative block coordinates round down.
	reg := world.DefaultBlockRegistry
	c := chunk.New(reg, cube.Range{-16, 31})
	r := newFeatureRegion(&ModernFeatures{}, c, world.ChunkPos{0, -1}, &world.GenerationResult{})
	defer r.release()
	r.SetOrigin(-1, 0)
	stone := countLayerNativeState(t, "stone")
	for _, tc := range []struct {
		p                       featurePos
		within, target, written bool
	}{
		{featurePos{-33, 0, 0}, false, false, false},
		{featurePos{-32, 1, -16}, true, false, true},
		{featurePos{-1, 2, -1}, true, false, true},
		{featurePos{0, 3, -17}, false, false, false},
		{featurePos{0, -16, -16}, true, true, true},
		{featurePos{15, 31, -1}, true, true, true},
		{featurePos{16, 4, -1}, false, false, false},
		{featurePos{15, 5, 0}, true, false, true},
		{featurePos{15, 6, 31}, true, false, true},
		{featurePos{15, 7, 32}, false, false, false},
		{featurePos{0, -17, -1}, true, true, false},
		{featurePos{0, 32, -1}, true, true, false},
	} {
		p := tc.p
		if r.withinWriteArea(p) != tc.within || r.inTarget(p) != tc.target {
			t.Errorf("%v: within=%v target=%v, want %v and %v", p, r.withinWriteArea(p), r.inTarget(p), tc.within, tc.target)
		}
		if got := r.Set(p, stone); got != tc.written {
			t.Errorf("Set(%v) = %v, want %v", p, got, tc.written)
		}
		if state, ok := r.overlay.get(p); ok != tc.written || ok && state != stone {
			t.Errorf("overlay[%v] = %v, present=%v", p, state, ok)
		}
		if p.y >= r.MinY() && p.y <= r.MaxY() {
			got := world.NativeStateAt(c, uint8(p.x&15), int16(p.y), uint8(p.z&15))
			if (got == stone) != tc.target {
				t.Errorf("target chunk at local coordinates of %v = %v, want stone=%v", p, got, tc.target)
			}
		}
	}
}

func TestFeatureRegionRecordingBounds(t *testing.T) {
	r := newRecordingRegion(newTreeTestFeatures(t), world.DefaultBlockRegistry, cube.Range{0, 127})
	defer r.release()
	var step originStep
	defer step.release()
	r.recording = &step
	r.recordBeyondOrigin = true
	r.SetOrigin(0, 0)
	stone := countLayerNativeState(t, "stone")
	inside, neighbor := featurePos{0, 64, 0}, featurePos{-1, 64, 0}
	if r.inTarget(inside) || r.recordsAt(inside) || !r.recordsAt(neighbor) {
		t.Fatal("recording must exclude the origin and have no target")
	}
	if !r.Set(inside, stone) || !r.Set(neighbor, stone) || r.Set(featurePos{-17, 64, 0}, stone) {
		t.Fatal("unexpected recording write bounds")
	}
	if len(step.writes) != 1 || step.writes[0].pos != neighbor || r.nativeState(inside) != stone {
		t.Fatal("expected both writes in the overlay and only the neighbour in the record")
	}
}

func TestFeatureRegionResetForReuse(t *testing.T) {
	r := newRecordingRegion(newTreeTestFeatures(t), world.DefaultBlockRegistry, cube.Range{0, 127})
	defer r.release()
	r.SetOrigin(-1, 2)
	p := featurePos{-1, 64, 32}
	if !r.Set(p, countLayerNativeState(t, "stone")) {
		t.Fatal("could not populate overlay")
	}
	r.recording, r.structureRecording = &originStep{}, &originStep{}
	r.recordBeyondOrigin = true
	r.treeDecorationPositions = &treePositionSet{}
	r.baseGrid[0], r.lastBase = r.c, r.c
	r.heightsGrid[24], r.lastHeights = &worldgenHeights{}, &worldgenHeights{}
	r.baseChunks = map[world.ChunkPos]*chunk.Chunk{{3, 5}: r.c}
	r.placementPending = append(r.placementPending, placementFrame{p, 1})
	r.placementOut = append(r.placementOut, p)
	r.currentOreName, r.lastOreName = "ore", "ore"
	r.lastOreCount, r.lastOreMask, r.lastOreAllFast = 1, featFlagBaseStone, true
	r.lastOreTargets[0].predicate = map[string]any{"type": "true"}
	r.RegionRandom().NextLong()
	pos := cube.Pos{-1, 64, 32}
	r.ScheduleTick(pos, chunk.BlockTick, "stone", 1)
	r.blockActorRecords[pos] = structure.Block{}
	r.blockActorData[pos] = map[string]any{"x": -1}
	r.nativeProjections[pos] = struct{}{}

	// Inspect the reset while we still own the region. Pool.Get need not
	// return the object most recently put back.
	r.resetForReuse()
	want := featureRegionPool.New().(*featureRegion)
	want.baseChunks = make(map[world.ChunkPos]*chunk.Chunk)
	if !reflect.DeepEqual(r, want) {
		t.Fatal("reset left feature, recording, terrain, or scratch state behind")
	}
}

func TestFeatureRegionHighWater(t *testing.T) {
	r := countLayerTestRegion()
	defer r.release()
	r.placementPending = make([]placementFrame, 0, maxPooledPlacementCap+1)
	r.placementOut = make([]featurePos, 0, maxPooledPlacementCap+1)
	columns, actors := r.columns, r.blockActorData
	for i := range maxPooledRegionEntries + 1 {
		columns[uint64(i)] = featureColumn{}
		actors[cube.Pos{i, 0, 0}] = nil
	}
	r.resetForReuse()
	if cap(r.placementPending) > maxPooledPlacementCap || cap(r.placementOut) > maxPooledPlacementCap {
		t.Fatal("retained oversized placement storage")
	}
	if len(r.columns) != 0 || len(r.blockActorData) != 0 {
		t.Fatal("reused maps still contain entries")
	}
	// New writes must not share the oversized backing maps.
	clear(columns)
	clear(actors)
	r.columns[0] = featureColumn{}
	r.blockActorData[cube.Pos{}] = nil
	if len(columns) != 0 || len(actors) != 0 {
		t.Fatal("retained oversized region maps")
	}
}

func BenchmarkFeatureRegionReadWrite(b *testing.B) {
	reg := world.DefaultBlockRegistry
	c := chunk.New(reg, cube.Range{0, 127})
	f := newTreeTestFeatures(b)
	stone, err := world.ResolveState(reg, world.BlockState{Name: "minecraft:stone"})
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		r := newFeatureRegion(f, c, world.ChunkPos{}, &world.GenerationResult{})
		r.SetOrigin(0, 0)
		for x := int32(-16); x < 16; x++ {
			p := featurePos{x, 64, 0}
			if !r.Set(p, stone) || r.nativeState(p) != stone {
				b.Fatal("region read after write failed")
			}
		}
		r.release()
	}
}

func TestFeatureRegionDrainedActorMaps(t *testing.T) {
	for _, kind := range []string{"actors", "projections"} {
		t.Run(kind, func(t *testing.T) {
			r := countLayerTestRegion()
			defer r.release()
			records, data, projections := r.blockActorRecords, r.blockActorData, r.nativeProjections
			position := func(i int) cube.Pos { return cube.Pos{i & 15, i >> 8, (i >> 4) & 15} }
			for i := range maxPooledRegionEntries + 1 {
				pos := position(i)
				if kind == "actors" {
					records[pos] = structure.Block{}
					data[pos] = nil
				} else {
					projections[pos] = struct{}{}
				}
			}
			stone := countLayerNativeState(t, "stone")
			for i := range maxPooledRegionEntries + 1 {
				pos := position(i)
				if kind == "actors" {
					r.removeBlockEntityPayloads(pos)
				} else if !r.Set(featurePos{int32(pos[0]), int32(pos[1]), int32(pos[2])}, stone) {
					t.Fatal("projection overwrite failed")
				}
			}
			if len(records)+len(data)+len(projections) != 0 {
				t.Fatal("burst did not drain")
			}
			r.resetForReuse()
			r.blockActorRecords[cube.Pos{}] = structure.Block{}
			r.blockActorData[cube.Pos{}] = nil
			r.nativeProjections[cube.Pos{}] = struct{}{}
			if len(records)+len(data)+len(projections) != 0 || r.discardActorMaps {
				t.Fatal("reset retained oversized map storage or the discard flag")
			}
		})
	}
}
