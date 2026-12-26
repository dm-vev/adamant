package overworld

import (
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/biome"
	"github.com/dm-vev/adamant/server/world/chunk"
	"github.com/dm-vev/adamant/server/world/generator/advanced/internal/structure"
)

const iceCavesMaxDecorationY = 256

// decorateIceCavesChunk places Deep Freeze cave decorations (icicles, ice crystals,
// and brittle ice patches) in columns whose biome is ice_caves. It runs cleanly on
// any chunk holding biome.IceCaves without perturbing existing 26.3 biomes.
func decorateIceCavesChunk(pos world.ChunkPos, c *chunk.Chunk, br chunk.BlockRegistry, r *vanilla.Random, structures *modernStructureContext) (icicles, crystals, brittle int) {
	if br == nil || c == nil {
		return 0, 0, 0
	}
	iceCavesID := uint32(biome.IceCaves{}.EncodeBiome())
	storages := c.BiomeStorages()
	hasIceCaves := false
	for _, s := range storages {
		if s != nil && s.Palette().Index(iceCavesID) >= 0 {
			hasIceCaves = true
			break
		}
	}
	if !hasIceCaves {
		return 0, 0, 0
	}

	packedIceRID := mustStateRuntimeID(br, "minecraft:packed_ice", nil)
	brittleIceRID := mustStateRuntimeID(br, "minecraft:brittle_ice", map[string]any{"age": int32(0)})
	icicleTipRID := mustStateRuntimeID(br, "minecraft:icicle", map[string]any{"attached_bit": true, "dripstone_thickness": "tip", "hanging": true})
	crystalUpRID := mustStateRuntimeID(br, "minecraft:ice_crystal", map[string]any{"minecraft:block_face": "up"})
	waterRID := mustStateRuntimeID(br, "minecraft:water", nil)
	airRID := br.AirRuntimeID()

	var structBoxes []structure.Box
	if structures != nil {
		for _, start := range structures.starts {
			if !intersectsChunk(start.box, pos) {
				continue
			}
			for _, piece := range start.pieces {
				if b := piece.Bounds(); intersectsChunk(b, pos) {
					structBoxes = append(structBoxes, b)
				}
			}
		}
	}

	bounds := c.Range()
	minDecoY := bounds.Min() + 1
	maxDecoY := min(bounds.Max()-1, iceCavesMaxDecorationY)
	if minDecoY > maxDecoY {
		return 0, 0, 0
	}
	chunkMinX, chunkMinZ := int32(pos[0])<<4, int32(pos[1])<<4

	for subIdx, s := range storages {
		if s == nil || s.Palette().Index(iceCavesID) < 0 {
			continue
		}
		subMinY := int(c.SubY(int16(subIdx)))
		yStart := max(subMinY, minDecoY)
		yEnd := min(subMinY+15, maxDecoY)
		if yStart > yEnd {
			continue
		}
		for x := uint8(0); x < 16; x++ {
			wx := chunkMinX + int32(x)
			for z := uint8(0); z < 16; z++ {
				wz := chunkMinZ + int32(z)
				for y := yStart; y <= yEnd; y++ {
					yy := int16(y)
					if c.Biome(x, yy, z) != iceCavesID || c.Block(x, yy, z, 0) != airRID {
						continue
					}
					if inStructureBoxes(structBoxes, wx, int32(yy), wz) {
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
							if c.Biome(x, yy-1, z) != iceCavesID || inStructureBoxes(structBoxes, wx, int32(yy-1), wz) {
								continue
							}
							if !isSafeBrittleBacking(br, c.Block(x, yy-2, z, 0), airRID, waterRID) {
								continue
							}
							c.SetBlock(x, yy-1, z, 0, brittleIceRID)
							brittle++
						}
					}
				}
			}
		}
	}
	return icicles, crystals, brittle
}

func inStructureBoxes(boxes []structure.Box, x, y, z int32) bool {
	for i := range boxes {
		b := &boxes[i]
		if x >= b.Min[0] && x <= b.Max[0] &&
			y >= b.Min[1] && y <= b.Max[1] &&
			z >= b.Min[2] && z <= b.Max[2] {
			return true
		}
	}
	return false
}

// isSafeBrittleBacking reports whether a block directly below a candidate
// brittle_ice replacement provides solid or water backing (never air, lava, or
// fragile hanging/standing cave ice decorations).
func isSafeBrittleBacking(br chunk.BlockRegistry, rid, airRID, waterRID uint32) bool {
	if rid == airRID {
		return false
	}
	if br.LiquidBlock(rid) {
		if wb, ok := br.(world.BlockRegistry); ok {
			kind, _, _ := wb.LiquidInfo(rid)
			return kind == 1
		}
		return rid == waterRID
	}
	if name, _, ok := br.RuntimeIDToState(rid); ok {
		if name == "minecraft:icicle" || name == "minecraft:ice_crystal" {
			return false
		}
	}
	return true
}

func mustStateRuntimeID(br chunk.BlockRegistry, name string, props map[string]any) uint32 {
	rid, ok := br.StateToRuntimeID(name, props)
	if !ok {
		panic("overworld: missing block state " + name)
	}
	return rid
}
