package overworld

import (
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/biome"
	"github.com/dm-vev/adamant/server/world/chunk"
)

// decorateIceCavesChunk places Deep Freeze cave decorations (icicles, ice crystals,
// and brittle ice patches) in columns whose biome is ice_caves. It runs cleanly on
// any chunk holding biome.IceCaves without perturbing existing 26.3 biomes.
func decorateIceCavesChunk(c *chunk.Chunk, br world.BlockRegistry, r *vanilla.Random) (icicles, crystals, brittle int) {
	if br == nil || c == nil {
		return 0, 0, 0
	}
	iceCavesID := uint32(biome.IceCaves{}.EncodeBiome())
	packedIceRID := br.BlockRuntimeID(mustStateBlock(br, "minecraft:packed_ice", nil))
	brittleIceRID := br.BlockRuntimeID(mustStateBlock(br, "minecraft:brittle_ice", map[string]any{"age": int32(0)}))
	icicleTipRID := br.BlockRuntimeID(mustStateBlock(br, "minecraft:icicle", map[string]any{"attached_bit": true, "dripstone_thickness": "tip", "hanging": true}))
	crystalUpRID := br.BlockRuntimeID(mustStateBlock(br, "minecraft:ice_crystal", map[string]any{"minecraft:block_face": "up"}))
	airRID := br.BlockRuntimeID(mustStateBlock(br, "minecraft:air", nil))

	bounds := c.Range()
	hasIceCaves := false
	for x := uint8(0); x < 16 && !hasIceCaves; x += 4 {
		for z := uint8(0); z < 16 && !hasIceCaves; z += 4 {
			for y := bounds.Min(); y <= bounds.Max(); y += 4 {
				if c.Biome(x, int16(y), z) == iceCavesID {
					hasIceCaves = true
					break
				}
			}
		}
	}
	if !hasIceCaves {
		return 0, 0, 0
	}

	for x := uint8(0); x < 16; x++ {
		for z := uint8(0); z < 16; z++ {
			for y := bounds.Min() + 1; y < bounds.Max(); y++ {
				yy := int16(y)
				if c.Biome(x, yy, z) != iceCavesID || c.Block(x, yy, z, 0) != airRID {
					continue
				}
				above := c.Block(x, yy+1, z, 0)
				below := c.Block(x, yy-1, z, 0)
				if above == packedIceRID && r.NextInt(10) == 0 {
					c.SetBlock(x, yy, z, 0, icicleTipRID)
					icicles++
					continue
				}
				if below == packedIceRID {
					switch roll := r.NextInt(16); {
					case roll == 0:
						c.SetBlock(x, yy, z, 0, crystalUpRID)
						crystals++
					case roll == 1 && y-1 > bounds.Min():
						c.SetBlock(x, yy-1, z, 0, brittleIceRID)
						brittle++
					}
				}
			}
		}
	}
	return icicles, crystals, brittle
}

func mustStateBlock(br world.BlockRegistry, name string, props map[string]any) world.Block {
	b, ok := br.BlockByName(name, props)
	if !ok {
		panic("overworld: missing block state " + name)
	}
	return b
}
