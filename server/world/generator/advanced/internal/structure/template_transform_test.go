package structure

import (
	"testing"

	"github.com/dm-vev/adamant/server/world"
)

func TestTemplateCornerTransformsAndClipping(t *testing.T) {
	// An asymmetric far corner distinguishes the order of mirror and rotation.
	// Numeric entity Facing rotates before mirroring. Block state directions
	// follow the opposite order, so the two expectations are independent.
	const north, south, west, east int8 = 2, 3, 4, 5
	corner := [3]int32{2, 1, 3}
	origin := [3]int32{-10, 50, -20}
	stairs := world.BlockState{Name: "minecraft:oak_stairs", Properties: map[string]any{"facing": "north"}}
	template := Template{
		Size:     [3]int32{3, 2, 4},
		Palettes: [][]Block{{{State: stairs}, {Pos: corner, State: stairs}}},
		Entities: []Entity{
			{BlockPos: [3]int32{}},
			{BlockPos: corner, Pos: [3]float64{2.25, 1.5, 3.625}, NBT: map[string]any{
				"UUID": []int32{1, 2, 3, 4}, "Facing": north,
				"block_pos": map[string]any{"X": int32(2), "Y": int32(1), "Z": int32(3)},
			}},
		},
	}
	for _, tc := range []struct {
		mirror           Mirror
		rotation         Rotation
		x, z             int32
		entityX, entityZ float64
		facing           string
		entityFacing     int8
	}{
		{NoMirror, None, 2, 3, 2.25, 3.625, "north", north},
		{NoMirror, Clockwise90, -3, 2, -2.625, 2.25, "east", east},
		{NoMirror, Clockwise180, -2, -3, -1.25, -2.625, "south", south},
		{NoMirror, CounterClockwise90, 3, -2, 3.625, -1.25, "west", west},
		{LeftRight, None, 2, -3, 2.25, -2.625, "south", south},
		{LeftRight, Clockwise90, 3, 2, 3.625, 2.25, "west", east},
		{LeftRight, Clockwise180, -2, 3, -1.25, 3.625, "north", north},
		{LeftRight, CounterClockwise90, -3, -2, -2.625, -1.25, "east", west},
		{FrontBack, None, -2, 3, -1.25, 3.625, "north", north},
		{FrontBack, Clockwise90, -3, -2, -2.625, -1.25, "east", west},
		{FrontBack, Clockwise180, 2, -3, 2.25, -2.625, "south", south},
		{FrontBack, CounterClockwise90, 3, 2, 3.625, 2.25, "west", east},
	} {
		pos := [3]int32{origin[0] + tc.x, origin[1] + 1, origin[2] + tc.z}
		if tc.mirror == NoMirror {
			var want Box
			for axis := range 3 {
				want.Min[axis], want.Max[axis] = min(origin[axis], pos[axis]), max(origin[axis], pos[axis])
			}
			if got := templateBounds(&template, origin, tc.rotation); got != want {
				t.Errorf("rotation %d: bounds %+v, want %+v", tc.rotation, got, want)
			}
		}
		placed, err := template.Place(0, origin, tc.rotation, tc.mirror, Bounds{Min: pos, Max: pos}, 17)
		if err != nil || len(placed.Blocks) != 1 || len(placed.Entities) != 1 {
			t.Fatalf("mirror %d rotation %d at %v: %d blocks, %d entities, err %v", tc.mirror, tc.rotation, pos, len(placed.Blocks), len(placed.Entities), err)
		}
		block, entity := placed.Blocks[0], placed.Entities[0]
		if block.Pos != pos || block.State.Properties["facing"] != tc.facing {
			t.Errorf("mirror %d rotation %d: got %v facing %v, want %v facing %s", tc.mirror, tc.rotation, block.Pos, block.State.Properties["facing"], pos, tc.facing)
		}
		want := [3]float64{float64(origin[0]) + tc.entityX, 51.5, float64(origin[2]) + tc.entityZ}
		if got := entity.NBT["Facing"]; got != tc.entityFacing {
			t.Errorf("mirror %d rotation %d: entity Facing = %v, want %d", tc.mirror, tc.rotation, got, tc.entityFacing)
		}
		bp := entity.NBT["block_pos"].(map[string]any)
		if entity.Pos != want || entity.BlockPos != pos || bp["X"] != pos[0] || bp["Y"] != pos[1] || bp["Z"] != pos[2] || entity.NBT["UUID"] != nil {
			t.Errorf("mirror %d rotation %d: got entity %+v, want %v in block %v without UUID", tc.mirror, tc.rotation, entity, want, pos)
		}
	}
	source := template.Entities[1].NBT
	if source["UUID"] == nil || source["block_pos"].(map[string]any)["X"] != corner[0] || stairs.Properties["facing"] != "north" {
		t.Fatal("placement changed the source entity or block state")
	}
}

func TestTemplatePaletteAndClipLimits(t *testing.T) {
	template := Template{
		Size:     [3]int32{1, 1, 1},
		Palettes: [][]Block{{{State: world.BlockState{Name: "minecraft:stone"}}}},
		Entities: []Entity{{}},
	}
	for _, palette := range []int{-1, len(template.Palettes)} {
		if _, err := template.Place(palette, [3]int32{}, None, NoMirror, Bounds{}, 0); err == nil {
			t.Errorf("accepted out-of-range palette %d", palette)
		}
	}
	for _, clip := range []Bounds{
		{Min: [3]int32{1, 0, 0}, Max: [3]int32{2, 0, 0}},
		{Min: [3]int32{0, 1, 0}, Max: [3]int32{0, -1, 0}},
	} {
		got, err := template.Place(0, [3]int32{}, None, NoMirror, clip, 0)
		if err != nil || len(got.Blocks) != 0 || len(got.Entities) != 0 {
			t.Errorf("clip %+v: got %+v, err %v, want empty placement", clip, got, err)
		}
	}
}
