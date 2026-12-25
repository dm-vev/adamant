package overworld

import (
	"testing"

	_ "github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/biome"
	"github.com/dm-vev/adamant/server/world/chunk"
)

func TestDecorateIceCavesChunk(t *testing.T) {
	br := world.DefaultBlockRegistry
	br.Finalize()
	c := chunk.New(br, cube.Range{0, 63})
	iceCavesID := uint32(biome.IceCaves{}.EncodeBiome())
	packedIce, _ := br.BlockByName("minecraft:packed_ice", nil)
	packedIceRID := br.BlockRuntimeID(packedIce)

	for x := uint8(0); x < 16; x++ {
		for z := uint8(0); z < 16; z++ {
			c.SetBiome(x, 16, z, iceCavesID)
			c.SetBiome(x, 20, z, iceCavesID)
			c.SetBlock(x, 15, z, 0, packedIceRID)
			c.SetBlock(x, 21, z, 0, packedIceRID)
			for y := int16(16); y <= 20; y++ {
				c.SetBiome(x, y, z, iceCavesID)
			}
		}
	}

	rng := vanilla.NewLegacyRandom(12345)
	icicles, crystals, brittle := decorateIceCavesChunk(c, br, &rng)
	if icicles == 0 || crystals == 0 || brittle == 0 {
		t.Fatalf("expected all three ice_caves decorations, got icicles=%d crystals=%d brittle=%d", icicles, crystals, brittle)
	}
}
