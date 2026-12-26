package overworld

import (
	"testing"

	_ "github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/biome"
	"github.com/dm-vev/adamant/server/world/chunk"
	"github.com/dm-vev/adamant/server/world/generator/advanced/internal/structure"
)

type stubStructurePiece struct{ box structure.Box }

func (p stubStructurePiece) Bounds() structure.Box { return p.box }
func (p stubStructurePiece) Place(structure.Bounds, structure.ProcessorEnvironment) (structure.Placement, error) {
	return structure.Placement{}, nil
}

func TestDecorateIceCavesChunk(t *testing.T) {
	br := world.DefaultBlockRegistry
	br.Finalize()
	c := chunk.New(br, cube.Range{0, 63})
	iceCavesID := uint32(biome.IceCaves{}.EncodeBiome())
	packedIceRID, _ := br.StateToRuntimeID("minecraft:packed_ice", nil)
	stoneRID, _ := br.StateToRuntimeID("minecraft:stone", nil)

	for x := uint8(0); x < 16; x++ {
		for z := uint8(0); z < 16; z++ {
			c.SetBlock(x, 14, z, 0, stoneRID)
			c.SetBlock(x, 15, z, 0, packedIceRID)
			c.SetBlock(x, 21, z, 0, packedIceRID)
			for y := int16(15); y <= 20; y++ {
				c.SetBiome(x, y, z, iceCavesID)
			}
		}
	}

	rng := vanilla.NewLegacyRandom(12345)
	icicles, crystals, brittle := decorateIceCavesChunk(world.ChunkPos{0, 0}, c, br, &rng, nil)
	if icicles == 0 || crystals == 0 || brittle == 0 {
		t.Fatalf("expected all three ice_caves decorations, got icicles=%d crystals=%d brittle=%d", icicles, crystals, brittle)
	}
}

func TestDecorateIceCavesGuards(t *testing.T) {
	br := world.DefaultBlockRegistry
	br.Finalize()
	iceCavesID := uint32(biome.IceCaves{}.EncodeBiome())
	packedIceRID, _ := br.StateToRuntimeID("minecraft:packed_ice", nil)
	brittleIceRID, _ := br.StateToRuntimeID("minecraft:brittle_ice", map[string]any{"age": int32(0)})
	lavaRID, _ := br.StateToRuntimeID("minecraft:lava", nil)
	waterRID, _ := br.StateToRuntimeID("minecraft:water", nil)

	t.Run("brittle_ice requires ice_caves biome and solid/water backing", func(t *testing.T) {
		c := chunk.New(br, cube.Range{0, 63})
		for x := uint8(0); x < 16; x++ {
			for z := uint8(0); z < 16; z++ {
				c.SetBlock(x, 15, z, 0, packedIceRID)
				c.SetBiome(x, 16, z, iceCavesID)
				// Leave y=15 as default biome (not ice_caves) for x < 5.
				if x >= 5 {
					c.SetBiome(x, 15, z, iceCavesID)
				}
				switch {
				case x >= 5 && x < 9:
					// Air backing at y=14 (1-block bridge over chasm).
				case x >= 9 && x < 13:
					c.SetBlock(x, 14, z, 0, lavaRID)
				case x >= 13:
					c.SetBlock(x, 14, z, 0, waterRID)
				}
			}
		}
		rng := vanilla.NewLegacyRandom(99)
		_, _, brittle := decorateIceCavesChunk(world.ChunkPos{0, 0}, c, br, &rng, nil)
		if brittle == 0 {
			t.Fatal("expected brittle_ice over water backing inside ice_caves biome")
		}
		for x := uint8(0); x < 13; x++ {
			for z := uint8(0); z < 16; z++ {
				if c.Block(x, 15, z, 0) == brittleIceRID {
					t.Fatalf("unexpected brittle_ice at (%d, 15, %d)", x, z)
				}
			}
		}
	})

	t.Run("caps decoration at y<=256 and skips structure volumes", func(t *testing.T) {
		c := chunk.New(br, cube.Range{240, 319})
		for x := uint8(0); x < 16; x++ {
			for z := uint8(0); z < 16; z++ {
				c.SetBlock(x, 260, z, 0, packedIceRID)
				c.SetBlock(x, 265, z, 0, packedIceRID)
				for y := int16(260); y <= 266; y++ {
					c.SetBiome(x, y, z, iceCavesID)
				}
			}
		}
		rng := vanilla.NewLegacyRandom(1)
		if ic, cr, bt := decorateIceCavesChunk(world.ChunkPos{0, 0}, c, br, &rng, nil); ic != 0 || cr != 0 || bt != 0 {
			t.Fatalf("expected no decorations above y=256, got ic=%d cr=%d bt=%d", ic, cr, bt)
		}

		c2 := chunk.New(br, cube.Range{0, 63})
		for x := uint8(0); x < 16; x++ {
			for z := uint8(0); z < 16; z++ {
				c2.SetBlock(x, 14, z, 0, packedIceRID)
				c2.SetBlock(x, 15, z, 0, packedIceRID)
				c2.SetBlock(x, 21, z, 0, packedIceRID)
				for y := int16(15); y <= 20; y++ {
					c2.SetBiome(x, y, z, iceCavesID)
				}
			}
		}
		box := structure.Box{Min: [3]int32{0, 0, 0}, Max: [3]int32{15, 63, 15}}
		sctx := &modernStructureContext{starts: []modernStructureStart{{box: box, pieces: []modernStructurePiece{stubStructurePiece{box: box}}}}}
		rng2 := vanilla.NewLegacyRandom(12345)
		if ic, cr, bt := decorateIceCavesChunk(world.ChunkPos{0, 0}, c2, br, &rng2, sctx); ic != 0 || cr != 0 || bt != 0 {
			t.Fatalf("expected no decorations inside structure volume, got ic=%d cr=%d bt=%d", ic, cr, bt)
		}
	})
}
