package nether

import (
	"maps"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
)

// A rejected candidate must leave the next piece's chest roll or fill seed intact.
func TestFortressPieceIntersectionsAndRandomDraws(t *testing.T) {
	for kind := bridgeStraight; kind <= bridgeEnd; kind++ {
		for _, facing := range []cube.Direction{cube.North, cube.East, cube.South, cube.West} {
			r := vanilla.NewLegacyRandom(1234)
			initial := r.State()
			piece := createBridgePiece(kind, nil, &r, -32, 64, -16, facing, 7)
			if piece == nil {
				t.Fatalf("kind %d facing %s rejected an empty site", kind, facing)
			}
			base := piece.pieceBase()
			if base.facing != facing || base.componentType != 7 {
				t.Fatalf("kind %d facing %s: got facing %s, depth %d", kind, facing, base.facing, base.componentType)
			}
			bb := base.bb
			corner := structureBB{bb.maxX, bb.maxY, bb.maxZ, bb.maxX, bb.maxY, bb.maxZ}
			obstacle := newBridgeStraight(0, corner, cube.North)
			create := func(y int) bridgePiece {
				return createBridgePiece(kind, []bridgePiece{obstacle}, &r, -32, y, -16, facing, 7)
			}

			r = vanilla.FromState(initial)
			if create(64) != nil || r.State() != initial {
				t.Fatalf("kind %d facing %s: overlap at a single corner must reject without a draw", kind, facing)
			}
			obstacle.bb.offset(1, 0, 0)
			if adjacent := create(64); adjacent == nil || adjacent.pieceBase().bb != bb {
				t.Fatalf("kind %d facing %s: adjacent obstacle blocked or changed the piece", kind, facing)
			}
			r = vanilla.FromState(initial)
			if create(64-bb.minY+10) != nil || r.State() != initial {
				t.Fatalf("kind %d facing %s: minY 10 must reject without a draw", kind, facing)
			}
			accepted := create(64 - bb.minY + 11)
			if accepted == nil || accepted.pieceBase().bb.minY != 11 {
				t.Fatalf("kind %d facing %s: minY 11 rejected", kind, facing)
			}
			want := vanilla.FromState(initial)
			switch kind {
			case bridgeCorridor, bridgeCorridor2:
				want.NextInt(3)
			case bridgeEnd:
				want.NextInt32()
			}
			if r.State() != want.State() {
				t.Errorf("kind %d facing %s: unexpected random stream after successful creation", kind, facing)
			}
		}
	}
}

func TestFortressPieceStairOrientation(t *testing.T) {
	g := NewNether(1)
	local := [...]cube.Direction{cube.North, cube.East, cube.South, cube.West}
	for _, tc := range []struct {
		facing cube.Direction
		want   [4]cube.Direction
	}{
		{cube.North, local},
		{cube.South, [4]cube.Direction{cube.South, cube.East, cube.North, cube.West}},
		{cube.East, [4]cube.Direction{cube.East, cube.South, cube.West, cube.North}},
		{cube.West, [4]cube.Direction{cube.West, cube.South, cube.East, cube.North}},
	} {
		bb := structureBB{-4, 50, -4, -1, 53, -1}
		p := bridgePieceBase{bb: bb, facing: tc.facing}
		region := &journalFortressRegion{chunkX: -1, chunkZ: -1, registry: world.DefaultBlockRegistry, writes: make(map[cube.Pos]uint32)}
		for i, dir := range local {
			p.setStairs(region, -1, -1, bb, i, 0, 0, dir, g)
			pos := cube.Pos{p.getXWithOffset(i, 0), 50, p.getZWithOffset(i, 0)}
			if rid, ok := region.writes[pos]; !ok || rid != g.netherBrickStairsRID[tc.want[i]] {
				t.Errorf("piece facing %s, stair %s at %v: got RID %d, want %s", tc.facing, dir, pos, rid, tc.want[i])
			}
		}
	}
}

func TestFortressEndFillIndependentOfChunkOrder(t *testing.T) {
	g := NewNether(1)
	r := vanilla.NewLegacyRandom(42)
	end := createBridgeEnd(nil, &r, -1, 64, -8, cube.South, 3).(*netherBridgeEnd)
	// Legacy seed 42 gives a signed fill seed of -1170105035. Each entry
	// counts consecutive bricks along +Z, indexed by local Y then X.
	lengths := [6][5]int{
		{1, 2, 2, 3, 1}, {2, 2, 3, 3, 2}, {1, 1, 4, 3, 3},
		{5, 7, 6, 3, 7}, {2, 4, 6, 2, 2}, {8, 0, 0, 0, 1},
	}
	want := make(map[cube.Pos]uint32)
	for y, row := range lengths {
		for x, length := range row {
			for z := range length {
				want[cube.Pos{x - 2, y + 61, z - 8}] = g.netherBricksRID
			}
		}
	}
	render := func(chunkX int, seed int64) map[cube.Pos]uint32 {
		region := &journalFortressRegion{chunkX: chunkX, chunkZ: -1, registry: world.DefaultBlockRegistry, writes: make(map[cube.Pos]uint32)}
		clip := structureBB{chunkX * 16, 0, -16, chunkX*16 + 15, 127, -1}
		random := vanilla.NewLegacyRandom(seed)
		before := random.State()
		renderFortressPiece(end, region, chunkX, -1, clip, &random, g, nil, nil)
		if random.State() != before {
			t.Fatal("bridge end consumed the caller's random stream")
		}
		if len(region.writes) == 0 {
			t.Fatalf("no bridge end blocks in chunk %d", chunkX)
		}
		return region.writes
	}
	for _, order := range [][2]int{{-1, 0}, {0, -1}} {
		got := render(order[0], 2)
		maps.Copy(got, render(order[1], 3))
		if !maps.Equal(got, want) {
			t.Fatalf("bridge end differs after splitting across chunks in order %v: %d writes, want %d", order, len(got), len(want))
		}
	}
}

func BenchmarkFortressEndFill(b *testing.B) {
	g := NewNether(1)
	r := vanilla.NewLegacyRandom(42)
	end := createBridgeEnd(nil, &r, 1, 64, 0, cube.South, 3)
	region := &journalFortressRegion{registry: world.DefaultBlockRegistry, writes: make(map[cube.Pos]uint32)}
	clip := structureBB{0, 0, 0, 15, 127, 15}
	b.ReportAllocs()
	for b.Loop() {
		clear(region.writes)
		renderFortressPiece(end, region, 0, 0, clip, &r, g, nil, nil)
	}
}
