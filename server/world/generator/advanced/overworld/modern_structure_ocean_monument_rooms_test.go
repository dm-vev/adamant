package overworld

import (
	"math"
	"slices"
	"testing"

	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/generator/advanced/internal/structure"
)

func fittedMonument(t testing.TB, seed int64) (*modernOceanMonumentPiece, int64) {
	t.Helper()
	piece := &modernOceanMonumentPiece{west: -29, north: -29, seed: seed}
	random := vanilla.NewLegacyRandom(seed)
	if err := buildModernMonumentRoomGraph(piece, &random); err != nil {
		t.Fatal(err)
	}
	piece.children = fitModernMonumentRooms(piece, &random)
	return piece, random.NextLong()
}

func TestOceanMonumentRoomConnectivity(t *testing.T) {
	t.Parallel()
	for _, seed := range []int64{math.MinInt64, -1, 0, 1, 42, math.MaxInt64} {
		piece, next := fittedMonument(t, seed)
		again, nextAgain := fittedMonument(t, seed)
		if piece.rooms != again.rooms || !slices.Equal(piece.roomOrder, again.roomOrder) ||
			!slices.Equal(piece.children, again.children) || next != nextAgain {
			t.Fatalf("seed %d changed room graph, fitting order or random stream on replay", seed)
		}

		// Follow the open doors from the entrance. Wings are terminal nodes,
		// so only grid rooms must have a reciprocal opening.
		queue := []int{2}
		seen := map[int]bool{2: true}
		for i := 0; i < len(queue); i++ {
			room := piece.rooms[queue[i]]
			for direction, open := range room.hasOpening {
				if !open {
					continue
				}
				id := room.connections[direction]
				if id < 0 || id >= len(piece.rooms) || piece.rooms[id].index != id {
					t.Fatalf("seed %d room %d opens into missing room %d", seed, room.index, id)
				}
				other := piece.rooms[id]
				back := oppositeMonumentDirection(direction)
				if other.connections[back] != room.index || (id < 1000 && !other.hasOpening[back]) {
					t.Fatalf("seed %d broken connection %d -> %d", seed, room.index, id)
				}
				if !seen[id] {
					seen[id] = true
					queue = append(queue, id)
				}
			}
		}
		if len(seen) != 46+3 {
			t.Fatalf("seed %d reached %d rooms, want 46 grid rooms and 3 special rooms", seed, len(seen))
		}
		// Every fitted child consumes a disjoint cuboid of the 5x5 room layers.
		for _, child := range piece.children {
			w, h, d := modernMonumentChildRoomDimensions(child.kind)
			for y := range h {
				for z := range d {
					for x := range w {
						id := child.room + x + 5*z + 25*y
						if !seen[id] || !piece.rooms[id].claimed {
							t.Fatalf("seed %d child %+v covers missing, repeated or unclaimed room %d", seed, child, id)
						}
						delete(seen, id)
					}
				}
			}
		}
		if len(seen) != 0 {
			t.Fatalf("seed %d rooms left without a child: %v", seed, seen)
		}
	}
}

func TestOceanMonumentChildClipping(t *testing.T) {
	t.Parallel()
	piece, _ := fittedMonument(t, 42)
	// Expected inclusive corners in the building frame, before world rotation.
	for _, tc := range []struct {
		kind modernMonumentChildKind
		room int
		box  structure.Box
	}{
		{monumentChildEntry, 2, mbox(25, 0, 22, 32, 3, 29)},
		{monumentChildCore, 11, mbox(17, 0, 38, 32, 7, 53)},
		{monumentChildDoubleX, 1, mbox(17, 0, 22, 32, 3, 29)},
		{monumentChildDoubleY, 7, mbox(25, 0, 30, 32, 7, 37)},
		{monumentChildDoubleZ, 28, mbox(33, 4, 22, 40, 7, 37)},
		{monumentChildSimple, 30, mbox(9, 4, 30, 16, 7, 37)},
		{monumentChildDoubleXY, 5, mbox(9, 0, 30, 24, 7, 37)},
		{monumentChildDoubleYZ, 8, mbox(33, 0, 30, 40, 7, 45)},
		{monumentChildSimpleTop, 58, mbox(33, 8, 30, 40, 11, 37)},
		{monumentChildWing, 1001, mbox(1, 1, 1, 23, 8, 21)},
		{monumentChildWing, 1002, mbox(34, 1, 1, 56, 8, 21)},
		{monumentChildPenthouse, 1003, mbox(22, 13, 22, 35, 17, 35)},
	} {
		child := modernMonumentChild{kind: tc.kind, room: tc.room}
		for orientation := range 4 {
			piece.orientation = orientation
			for _, corner := range [][3]int32{tc.box.Min, tc.box.Max} {
				x, y, z := corner[0]-tc.box.Min[0], corner[1]-tc.box.Min[1], corner[2]-tc.box.Min[2]
				if got := modernMonumentChildToBuilding(piece, child, x, y, z); got != corner {
					t.Fatalf("orientation %d child %+v corner %v, want %v", orientation, child, got, corner)
				}
				pos := piece.worldPos(corner[0], corner[1], corner[2])
				if !modernMonumentChildIntersects(piece, child, structure.Bounds{Min: pos, Max: pos}) {
					t.Fatalf("orientation %d child %+v missed corner %v", orientation, child, pos)
				}
				for axis := range 3 {
					outside := corner
					if corner == tc.box.Min {
						outside[axis]--
					} else {
						outside[axis]++
					}
					pos := piece.worldPos(outside[0], outside[1], outside[2])
					if modernMonumentChildIntersects(piece, child, structure.Bounds{Min: pos, Max: pos}) {
						t.Fatalf("orientation %d child %+v intersects outside point %v", orientation, child, pos)
					}
				}
			}
		}
	}
}

func BenchmarkOceanMonumentPlacement(b *testing.B) {
	piece, _ := fittedMonument(b, 42)
	water, ok := monumentFixtureBlock("minecraft:water")
	if !ok {
		b.Fatal("missing water block")
	}
	env := structure.ProcessorEnvironment{
		BaseBlock:    func(int32, int32, int32) world.Block { return water },
		SkipEntities: true,
	}
	clip := structure.Bounds{Min: [3]int32{-16, -64, -16}, Max: [3]int32{-1, 319, -1}}
	b.ReportAllocs()
	for b.Loop() {
		random := vanilla.NewLegacyRandom(42)
		env.Random = &random
		placement, err := piece.Place(clip, env)
		if err != nil || len(placement.Blocks) == 0 {
			b.Fatalf("monument produced %d blocks, err=%v", len(placement.Blocks), err)
		}
		piece.orientation = (piece.orientation + 1) % 4
	}
}

func BenchmarkOceanMonumentChildIntersections(b *testing.B) {
	piece, _ := fittedMonument(b, 42)
	clip := structure.Bounds{Min: [3]int32{-16, -64, -16}, Max: [3]int32{-1, 319, -1}}
	b.ReportAllocs()
	for b.Loop() {
		hits := 0
		for _, child := range piece.children {
			if modernMonumentChildIntersects(piece, child, clip) {
				hits++
			}
		}
		if hits == 0 || hits == len(piece.children) {
			b.Fatalf("unexpected number of intersecting children: %d", hits)
		}
		piece.orientation = (piece.orientation + 1) % 4
	}
}

func TestOceanMonumentChildExtremeBounds(t *testing.T) {
	t.Parallel()
	piece, _ := fittedMonument(t, 42)
	child := modernMonumentChild{kind: monumentChildEntry, room: 2}
	for _, origin := range []int32{1<<30 + 100, -1<<30 - 100, math.MinInt32, math.MaxInt32 - 57} {
		piece.west, piece.north = origin, origin
		for orientation := range 4 {
			piece.orientation = orientation
			for _, x := range []int32{24, 25, 32, 33} {
				for _, z := range []int32{21, 22, 29, 30} {
					pos := piece.worldPos(x, 0, z)
					want := x >= 25 && x <= 32 && z >= 22 && z <= 29
					if modernMonumentChildIntersects(piece, child, structure.Bounds{Min: pos, Max: pos}) != want {
						t.Fatalf("origin %d orientation %d entry point %v want intersection %v", origin, orientation, pos, want)
					}
				}
			}
		}
	}
	// A child crossing MaxInt32 still intersects the last representable
	// block, but its far end must not reappear at MinInt32.
	piece.west, piece.north, piece.orientation = math.MaxInt32-27, 0, 2
	for _, x := range []int32{math.MaxInt32, math.MinInt32, 0} {
		pos := [3]int32{x, 39, 22}
		if modernMonumentChildIntersects(piece, child, structure.Bounds{Min: pos, Max: pos}) != (x == math.MaxInt32) {
			t.Fatalf("incorrect clipped entry at %v", pos)
		}
	}
}
