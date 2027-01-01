package block_test

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/player"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func replaceableByStone(b world.Block) bool {
	r, ok := b.(block.Replaceable)
	return ok && r.ReplaceableBy(block.Stone{})
}

func TestReplaceableParityWithJava(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		blk      world.Block
		javaName string
		javaProp map[string]any
		// wantJava is BlockBehaviour.Properties.replaceable() (bit 1<<20).
		wantJava bool
		// want is ReplaceableBy(Stone{}), which reflects context overrides
		// such as SnowLayerBlock (only layers == 1) and MultifaceBlock.
		want bool
	}{
		{"leaf_litter", block.LeafLitter{}, "leaf_litter", nil, true, true},
		{"leaf_litter_stacked", block.LeafLitter{AdditionalCount: 3, Facing: cube.South}, "leaf_litter", map[string]any{"segment_amount": int32(4)}, true, true},
		{"seagrass", block.SeaGrass{Type: block.SeaGrassDefault()}, "seagrass", nil, true, true},
		{"tall_seagrass_bottom", block.SeaGrass{Type: block.SeaGrassDoubleBottom()}, "tall_seagrass", map[string]any{"half": "lower"}, true, true},
		{"tall_seagrass_top", block.SeaGrass{Type: block.SeaGrassDoubleTop()}, "tall_seagrass", map[string]any{"half": "upper"}, true, true},
		{"azalea", block.Azalea{}, "azalea", nil, false, false},
		{"flowering_azalea", block.FloweringAzalea{}, "flowering_azalea", nil, false, false},
		{"firefly_bush", block.FireflyBush{}, "firefly_bush", nil, false, false},
		{"cactus_flower", block.CactusFlower{}, "cactus_flower", nil, false, false},
		{"pale_hanging_moss", block.PaleHangingMoss{Tip: true}, "pale_hanging_moss", map[string]any{"tip": true}, false, false},
		// TreeSapling still embeds replaceable because TestDispenseBehavioursGolden
		// locks dispensing shulker boxes and fish/axolotl buckets onto oak_sapling.
		{"oak_sapling", block.TreeSapling{Type: "oak_sapling"}, "oak_sapling", nil, false, true},
		{"mangrove_propagule", block.TreeSapling{Type: "mangrove_propagule", Age: 4}, "mangrove_propagule", nil, false, true},
		{"tripwire", block.Tripwire{Suspended: true}, "tripwire", nil, false, false},
		{"vine", block.Vines{NorthDirection: true}, "vine", nil, true, true},
		{"snow_layer_1", block.SnowLayer{Layers: 1}, "snow", map[string]any{"layers": int32(1)}, true, true},
		{"snow_layer_2", block.SnowLayer{Layers: 2}, "snow", map[string]any{"layers": int32(2)}, true, false},
		{"glow_lichen", block.GlowLichen{Faces: 1}, "glow_lichen", nil, true, true},
		{"sculk_vein", block.SculkVein{Faces: 1}, "sculk_vein", nil, false, true},
		{"resin_clump", block.ResinClump{Faces: 1}, "resin_clump", nil, true, true},
		{"tall_grass", block.DoubleTallGrass{Type: block.NormalDoubleTallGrass()}, "tall_grass", nil, true, true},
		{"short_grass", block.ShortGrass{}, "short_grass", nil, true, true},
		{"pink_petals", block.PinkPetals{}, "pink_petals", nil, false, false},
		{"wildflowers", block.Wildflowers{}, "wildflowers", nil, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			shape, err := gamedata.BlockGenerationShape(tc.javaName, tc.javaProp)
			if err != nil {
				t.Fatalf("BlockGenerationShape(%q, %v): %v", tc.javaName, tc.javaProp, err)
			}
			if shape.Replaceable != tc.wantJava {
				t.Errorf("java %s.Replaceable = %v, want %v", tc.javaName, shape.Replaceable, tc.wantJava)
			}
			if got := replaceableByStone(tc.blk); got != tc.want {
				t.Errorf("%T.ReplaceableBy(Stone{}) = %v, want %v (java %s.Replaceable=%v)", tc.blk, got, tc.want, tc.javaName, shape.Replaceable)
			}
		})
	}
}

func TestLeafLitterStackAndReplace(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		p := tx.AddEntity(world.EntitySpawnOpts{}.New(player.Type, player.Config{
			Position: mgl64.Vec3{4.5, 65, 0.5},
			GameMode: world.GameModeCreative,
		})).(*player.Player)
		below := cube.Pos{0, 64, 0}
		pos := below.Side(cube.FaceUp)
		opts := &world.SetOpts{DisableBlockUpdates: true, DisableRedstoneUpdates: true}
		tx.SetBlock(below, block.Dirt{}, opts)
		tx.SetBlock(pos, block.LeafLitter{AdditionalCount: 0, Facing: cube.North}, opts)

		// Clicking LeafLitter with LeafLitter must increment AdditionalCount.
		p.SetHeldItems(item.NewStack(block.LeafLitter{}, 2), item.Stack{})
		p.UseItemOnBlock(pos, cube.FaceUp, mgl64.Vec3{0.5, 0.1, 0.5})
		got, ok := tx.Block(pos).(block.LeafLitter)
		if !ok || got.AdditionalCount != 1 {
			t.Fatalf("after stacking LeafLitter: %#v, want AdditionalCount=1", tx.Block(pos))
		}

		// Clicking LeafLitter with Stone must replace it in-place at pos.
		p.SetHeldItems(item.NewStack(block.Stone{}, 1), item.Stack{})
		p.UseItemOnBlock(pos, cube.FaceUp, mgl64.Vec3{0.5, 0.1, 0.5})
		if _, ok := tx.Block(pos).(block.Stone); !ok {
			t.Fatalf("after placing Stone on LeafLitter: %#v, want Stone", tx.Block(pos))
		}
	})
}

func TestSeaGrassReplaceBySolidBlock(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		sg   block.SeaGrass
	}{
		{"seagrass", block.SeaGrass{Type: block.SeaGrassDefault()}},
		{"tall_seagrass_bottom", block.SeaGrass{Type: block.SeaGrassDoubleBottom()}},
		{"tall_seagrass_top", block.SeaGrass{Type: block.SeaGrassDoubleTop()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if r, ok := any(tc.sg).(block.Replaceable); !ok {
				t.Fatalf("%#v does not implement block.Replaceable", tc.sg)
			} else if r.ReplaceableBy(block.Water{Depth: 8, Still: true}) {
				t.Errorf("%#v ReplaceableBy(Water) = true, want false (handled by sourceWaterDisplacer)", tc.sg)
			} else if r.ReplaceableBy(block.Lava{Depth: 8, Still: true}) {
				t.Errorf("%#v ReplaceableBy(Lava) = true, want false", tc.sg)
			}
			w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
			t.Cleanup(func() { _ = w.Close() })
			<-w.Exec(func(tx *world.Tx) {
				p := tx.AddEntity(world.EntitySpawnOpts{}.New(player.Type, player.Config{
					Position: mgl64.Vec3{4.5, 65, 0.5},
					GameMode: world.GameModeCreative,
				})).(*player.Player)
				pos := cube.Pos{0, 64, 0}
				tx.SetBlock(pos.Side(cube.FaceDown), block.Sand{}, nil)
				tx.SetBlock(pos, tc.sg, nil)
				tx.SetLiquid(pos, block.Water{Depth: 8, Still: true})
				p.SetHeldItems(item.NewStack(block.Stone{}, 1), item.Stack{})
				p.UseItemOnBlock(pos, cube.FaceUp, mgl64.Vec3{0.5, 0.5, 0.5})
				if _, ok := tx.Block(pos).(block.Stone); !ok {
					t.Fatalf("after placing Stone on %#v: %#v, want Stone", tc.sg, tx.Block(pos))
				}
			})
		})
	}
}
