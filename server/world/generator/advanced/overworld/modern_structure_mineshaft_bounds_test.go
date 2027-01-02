package overworld

import (
	"math/rand/v2"
	"reflect"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/generator/advanced/internal/structure"
)

func TestMineshaftCorridorChunkClipping(t *testing.T) {
	t.Parallel()
	stone, err := gamedata.BlockStateID("minecraft:stone", nil)
	if err != nil {
		t.Fatal(err)
	}
	// Two five-block sections straddle the zero seam. A gap under the
	// track and an open ceiling force a floor and two pairs of posts.
	for _, facing := range []string{"north", "south", "east", "west"} {
		t.Run(facing, func(t *testing.T) {
			p := minePiece{kind: "corridor", facing: facing, sections: 2, rails: true, wood: "normal"}
			along, across, shape := 2, 0, "north_south"
			p.box = mbox(-9, 10, -5, -7, 12, 4)
			if facing == "east" || facing == "west" {
				along, across, shape = 0, 2, "east_west"
				p.box = mbox(-5, 10, -9, 4, 12, -7)
			}
			for _, origin := range []int32{-16, 0} {
				clip := structure.Bounds{Min: [3]int32{-16, -64, -16}, Max: [3]int32{-1, 319, -1}}
				clip.Min[along], clip.Max[along] = origin, origin+15
				place := func() (structure.Placement, int64) {
					random := vanilla.NewLegacyRandom(-71)
					out, err := p.Place(clip, structure.ProcessorEnvironment{
						Range: cube.Range{-64, 319}, Random: &random,
						BiomeAt:    func(int32, int32, int32) string { return "minecraft:plains" },
						BaseHeight: func(int32, int32, bool) int32 { return 40 },
						BlockStateID: func(_, y, _ int32) (uint32, error) {
							if y == 8 || y == 9 || y == 13 {
								return structureJournalAirID, nil
							}
							return stone, nil
						},
					})
					if err != nil {
						t.Fatal(err)
					}
					return out, random.NextLong()
				}
				out, next := place()
				if again, nextAgain := place(); !reflect.DeepEqual(out, again) || nextAgain != next {
					t.Fatalf("clip %v changed writes or random stream on replay", clip)
				}
				rails, posts := 0, 0
				for _, block := range out.Blocks {
					pos := block.Pos
					for axis := range 3 {
						if pos[axis] < clip.Min[axis] || pos[axis] > clip.Max[axis] {
							t.Fatalf("write %v outside clip %v", pos, clip)
						}
					}
					switch block.State.Name {
					case "minecraft:rail":
						if pos[across] != -8 || pos[1] != 10 || block.State.Properties["shape"] != shape {
							t.Fatalf("misaligned rail at %v: %v", pos, block.State)
						}
						rails++
					case "minecraft:oak_log":
						if pos[1] != 8 || (pos[across] != -9 && pos[across] != -7) || (pos[along] != -3 && pos[along] != 2) {
							t.Fatalf("misaligned support at %v", pos)
						}
						posts++
					}
				}
				if rails == 0 || posts != 2 {
					t.Fatalf("clip %v got %d rails and %d posts, want rails and two posts", clip, rails, posts)
				}
			}
		})
	}
}

func TestMineshaftSupportVerticalClipping(t *testing.T) {
	t.Parallel()
	stone, err := gamedata.BlockStateID("minecraft:stone", nil)
	if err != nil {
		t.Fatal(err)
	}
	p := minePiece{box: mbox(-5, 10, -3, -1, 12, -1), facing: "west"}
	clip := structure.Bounds{Min: [3]int32{-3, 6, -3}, Max: [3]int32{-3, 12, -3}}
	// Support searches use direct level reads beyond the clip. Only the
	// portion of the pillar or hanging chain inside it may be written.
	for _, tc := range []struct {
		anchor int32
		firstY int32
		want   [3]string
	}{
		{4, 6, [3]string{"oak_log", "oak_log", "oak_log"}},
		{15, 10, [3]string{"oak_fence", "iron_chain", "iron_chain"}},
	} {
		env := structure.ProcessorEnvironment{
			Range: cube.Range{-64, 319},
			BlockStateID: func(_, y, _ int32) (uint32, error) {
				if y == tc.anchor {
					return stone, nil
				}
				return structureJournalAirID, nil
			},
		}
		var out structure.Placement
		journal := newJournalStructureWorld(env, clip, &out)
		mineSupportColumn(p, env, journal, 0, -1, 2, "oak_log", "oak_fence")
		if len(out.Blocks) != len(tc.want) {
			t.Fatalf("anchor %d got %d support writes, want %d", tc.anchor, len(out.Blocks), len(tc.want))
		}
		for i, block := range out.Blocks {
			want := [3]int32{-3, tc.firstY + int32(i), -3}
			if block.Pos != want || block.State.Name != "minecraft:"+tc.want[i] {
				t.Fatalf("anchor %d got %s at %v, want %s at %v", tc.anchor, block.State.Name, block.Pos, tc.want[i], want)
			}
		}
	}
}

func TestMineshaftFenceRotation(t *testing.T) {
	t.Parallel()
	dirs := []string{"north", "east", "south", "west"}
	random := rand.New(rand.NewPCG(56, 17))
	order := []int{0, 1, 2, 3}
	for _, tc := range []struct {
		facing  string
		rotated [4]string
	}{
		{"north", [4]string{"north", "east", "south", "west"}},
		{"east", [4]string{"east", "south", "west", "north"}},
		{"south", [4]string{"south", "east", "north", "west"}},
		{"west", [4]string{"west", "south", "east", "north"}},
	} {
		for i := range 128 {
			random.Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })
			props := map[string]any{"waterlogged": false}
			want := map[string]any{"waterlogged": false}
			for _, j := range order {
				connected := i&(1<<j) != 0
				props[dirs[j]], want[tc.rotated[j]] = connected, connected
			}
			got := mineTransformState(tc.facing, world.BlockState{Name: "minecraft:oak_fence", Properties: props})
			if !reflect.DeepEqual(got.Properties, want) {
				t.Fatalf("%s rotation of %v in order %v got %v, want %v", tc.facing, props, order, got.Properties, want)
			}
		}
	}
}

func TestMineshaftOceanFloorHeight(t *testing.T) {
	t.Parallel()
	stone, err := gamedata.BlockStateID("minecraft:stone", nil)
	if err != nil {
		t.Fatal(err)
	}
	env := structure.ProcessorEnvironment{
		Range:      cube.Range{-64, 319},
		BaseHeight: func(int32, int32, bool) int32 { return -60 },
		BlockStateID: func(_, y, _ int32) (uint32, error) {
			if y < -60 {
				return stone, nil
			}
			return structureJournalAirID, nil
		},
	}
	var out structure.Placement
	j := newJournalStructureWorld(env, structure.Bounds{Min: [3]int32{0, -64, 0}, Max: [3]int32{15, 319, 15}}, &out)
	for _, tc := range []struct {
		x, y  int32
		block string
		want  int32
	}{
		{1, -55, "stone", -60}, // Another column must not affect the height.
		{0, -61, "cave_air", -61},
		{0, -62, "cave_air", -62},
		{0, -55, "stone", -54},
		{0, -55, "air", -62},
		{0, -63, "air", -63},
		{0, -64, "air", -64},
	} {
		if !j.set(tc.x, tc.y, 0, world.BlockState{Name: "minecraft:" + tc.block}) {
			t.Fatalf("failed to write %+v", tc)
		}
		if got := mineOceanFloorHeight(env, j, 0, 0); got != tc.want {
			t.Fatalf("after %+v got height %d", tc, got)
		}
	}
}
