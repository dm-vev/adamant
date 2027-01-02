package end

import (
	"reflect"
	"testing"

	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/generator/advanced/internal/structure"
)

func TestEndCityStartStreams(t *testing.T) {
	// Legacy random vectors include negative cells on either side of the origin.
	for _, tc := range []struct {
		seed         int64
		cellX, cellZ int
		x, z         int
		rotation     endCityRotation
		next         int64
	}{
		{0, 2, -20, 47, -396, endCityRotNone, -858466608960702088},
		{987654, -1, 0, -18, 3, endCityRotCounterClockwise90, 6512238802082154163},
		{-99, -7, -13, -139, -255, endCityRotClockwise180, -1808538900595203187},
	} {
		g := &End{seed: tc.seed}
		x, z := g.endCityStartChunk(tc.cellX, tc.cellZ)
		if x != tc.x || z != tc.z || floorDiv(x, 20) != tc.cellX || floorDiv(z, 20) != tc.cellZ {
			t.Fatalf("seed %d start = (%d,%d), want (%d,%d)", tc.seed, x, z, tc.x, tc.z)
		}
		r := g.endCityStartRand(x, z)
		rotation := g.endCityRotation(r)
		if next := r.Long(); rotation != tc.rotation || next != tc.next {
			t.Errorf("seed %d rotation and next draw = %d %d, want %d %d", tc.seed, rotation, next, tc.rotation, tc.next)
		}
	}
}

func TestEndCityLayoutAcrossCacheHits(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	g := NewEnd(0)
	// The reference ship start crosses several chunks. Its aggregate bounds
	// control whether any of the individual pieces get a placement pass.
	const x, z = 47, -396
	first, err := g.endCityStructure(x, z)
	if err != nil || first == nil || len(first.pieces) == 0 {
		t.Fatalf("missing reference city: %v", err)
	}
	ship, err := getEndCityTemplate("ship")
	if err != nil {
		t.Fatal(err)
	}
	ships := 0
	bounds := first.pieces[0].bb
	for _, piece := range first.pieces {
		bounds.expandTo(piece.bb)
		if piece.template == ship {
			ships++
		}
	}
	if ships != 1 || bounds != first.bb {
		t.Fatalf("got %d ships and city bounds %v, want one ship and %v", ships, first.bb, bounds)
	}
	cached, err := g.endCityStructure(x, z)
	if err != nil || !reflect.DeepEqual(first, cached) {
		t.Fatalf("cached city differs: %v", err)
	}
	fresh, err := NewEnd(0).endCityStructure(x, z)
	if err != nil || !reflect.DeepEqual(first, fresh) {
		t.Fatalf("fresh generator produced a different layout: %v", err)
	}
}

func TestEndCityPieceBoundsMatchPlacementRotations(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	g := NewEnd(0)
	rotations := [...]structure.Rotation{structure.None, structure.Clockwise90, structure.Clockwise180, structure.CounterClockwise90}
	for rot := endCityRotNone; rot <= endCityRotCounterClockwise90; rot++ {
		parent := &endCityPiece{pos: endCityPos{-17, 80, 15}, rot: rot}
		offset := endCityPos{4, -1, -8}
		delta := structure.TransformPosition([3]int32{4, -1, -8}, structure.NoMirror, rotations[rot])
		origin := endCityPos{-17 + int(delta[0]), 79, 15 + int(delta[2])}
		childRot := rot.add(endCityRotClockwise90)
		if childRot.canonical() != rotations[(rot+1)%4] {
			t.Fatalf("quarter turn from %d produced rotation %d", rot, childRot)
		}
		for _, name := range []string{"tower_piece", "bridge_gentle_stairs", "ship"} {
			piece, err := g.addEndCityPiece(parent, offset, name, childRot, true)
			if err != nil {
				t.Fatal(err)
			}
			// Placement transforms local block coordinates around the template origin.
			// At quarter turns the two opposite corners still bound the whole piece.
			size := piece.template.Template.Size
			far := structure.TransformPosition([3]int32{size[0] - 1, size[1] - 1, size[2] - 1}, structure.NoMirror, childRot.canonical())
			want := endCityBB{
				minX: origin.x + min(0, int(far[0])), minY: origin.y, minZ: origin.z + min(0, int(far[2])),
				maxX: origin.x + max(0, int(far[0])), maxY: origin.y + int(far[1]), maxZ: origin.z + max(0, int(far[2])),
			}
			if piece.pos != origin || piece.rot != childRot || piece.bb != want {
				t.Errorf("%s rotation %d: origin %v bounds %v, want %v %v", name, childRot, piece.pos, piece.bb, origin, want)
			}
			if !piece.bb.intersectsXZ(want.maxX, want.maxZ, want.maxX, want.maxZ) ||
				piece.bb.intersectsXZ(want.maxX+1, want.minZ, want.maxX+16, want.maxZ) {
				t.Errorf("%s rotation %d: incorrect clip at edge of %v", name, childRot, want)
			}
		}
	}
}

func TestEndCityRecursiveChildrenCollisionAndDepth(t *testing.T) {
	parent := &endCityPiece{componentType: 7}
	existing := &endCityPiece{componentType: 8, bb: endCityBB{0, 0, 0, 4, 4, 4}}
	pieces := []*endCityPiece{existing}
	builder := &endCityBuilder{}
	generate := func(_ *endCityBuilder, _ *End, _ int, _ *endCityPiece, _ *endCityPos, out *[]*endCityPiece, _ *endRand) bool {
		*out = append(*out,
			&endCityPiece{bb: endCityBB{0, 5, 0, 4, 8, 4}},
			&endCityPiece{bb: endCityBB{4, 4, 4, 6, 6, 6}},
		)
		return true
	}
	r, want := newEndRand(77), newEndRand(77)
	if builder.recursiveChildren(nil, generate, 9, parent, nil, &pieces, r) || len(pieces) != 1 {
		t.Fatal("depth limit did not reject the group")
	}
	if builder.recursiveChildren(nil, generate, 8, parent, nil, &pieces, r) || len(pieces) != 1 {
		t.Fatal("a shared corner with another component must reject the whole group")
	}
	want.Int32() // Only the collision consumes a component ID.
	existing.componentType = parent.componentType
	if !builder.recursiveChildren(nil, generate, 8, parent, nil, &pieces, r) || len(pieces) != 3 {
		t.Fatal("overlap with the parent component should be allowed")
	}
	if id := int(want.Int32()); pieces[1].componentType != id || pieces[2].componentType != id || r.Long() != want.Long() {
		t.Fatal("unexpected component IDs or random draw count")
	}
}
