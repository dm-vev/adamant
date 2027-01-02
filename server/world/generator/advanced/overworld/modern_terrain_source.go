package overworld

import (
	"fmt"

	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
	"github.com/dm-vev/adamant/server/world/generator/advanced/internal/structure"
)

// modernTerrainSource separates generator base-column queries from the mutable
// WorldGenRegion used while replaying decoration stages.
type modernTerrainSource struct {
	generator *Overworld
	raw       bool
}

func (modernTerrainSource) UseLegacyRandomSource() bool { return false }

func (modernTerrainSource) HasSkyLight() bool { return true }

func (modernTerrainSource) GenerationDepth() int32 { return modernMaxY - modernMinY + 1 }

func (modernTerrainSource) FluidTickDelay(name string) int32 {
	switch name {
	case "minecraft:water":
		return 5
	case "minecraft:lava":
		return 30
	default:
		panic("overworld: unsupported generation fluid tick " + name)
	}
}

func (modernTerrainSource) SeaLevel() int32 { return modernSeaLevel }

func (s modernTerrainSource) FeatureBiomeNames() []string {
	return modernBiomeNames[:]
}

// NoiseBiomeAt reads the noise biome from the biomes of its chunk when
// the decoration of the chunks around it sampled them, and samples it alone
// otherwise, as for the scattered positions of structure placement.
func (s modernTerrainSource) NoiseBiomeAt(quartX, quartY, quartZ int32) string {
	return vanilla.OverworldBiomeName(s.noiseBiomeIndexAt(quartX, quartY, quartZ, nil))
}

func (s modernTerrainSource) noiseBiomeIndexAt(quartX, quartY, quartZ int32, hint *vanilla.ClimateHint) uint8 {
	quartY = max(-16, min(quartY, 79))
	pos := world.ChunkPos{quartX >> 2, quartZ >> 2}
	if biomes, ok := s.generator.chunkBiomes.get(pos); ok {
		return biomes.index[quartX&3][quartZ&3][quartY-chunkBiomeMinQuartY]
	}
	if quartY == 0 && quartX&3 == 0 && quartZ&3 == 0 {
		return s.generator.chunkBiomes.originBiome(pos, s.generator.noise)
	}
	return s.generator.noise.SampleBiomeColumn(quartX*4, quartZ*4).BiomeIndexNear(quartY*4, hint)
}

func (s modernTerrainSource) BiomeAt(x, y, z int32) string {
	px, py, pz := (x-2)>>2, (y-2)>>2, (z-2)>>2
	if px&3 < 3 && pz&3 < 3 {
		if biomes, ok := s.generator.chunkBiomes.get(world.ChunkPos{px >> 2, pz >> 2}); ok {
			lx, lz := px&3, pz&3
			ly0 := max(-16, min(py, 79)) - chunkBiomeMinQuartY
			ly1 := max(-16, min(py+1, 79)) - chunkBiomeMinQuartY
			first := biomes.index[lx][lz][ly0]
			if biomes.index[lx][lz][ly1] == first &&
				biomes.index[lx][lz+1][ly0] == first &&
				biomes.index[lx][lz+1][ly1] == first &&
				biomes.index[lx+1][lz][ly0] == first &&
				biomes.index[lx+1][lz][ly1] == first &&
				biomes.index[lx+1][lz+1][ly0] == first &&
				biomes.index[lx+1][lz+1][ly1] == first {
				return vanilla.OverworldBiomeName(first)
			}
		}
	}
	qx, qy, qz := vanilla.FiddledBiomeQuart(s.generator.zoomSeed, x, y, z)
	return s.NoiseBiomeAt(qx, qy, qz)
}

func (s modernTerrainSource) BaseState(x, y, z int32) world.NativeState {
	if y < modernMinY || y > modernMaxY {
		return world.NativeState{Block: s.generator.airRID, Liquid: s.generator.airRID}
	}
	entry := s.generator.terrainColumn(world.ChunkPos{x >> 4, z >> 4}, s.raw)
	return world.NativeStateAt(entry.c, uint8(x&15), int16(y), uint8(z&15))
}

// baseChunk returns the chunk holding the base states of the chunk at pos
// within the build height.
func (s modernTerrainSource) baseChunk(pos world.ChunkPos) *chunk.Chunk {
	if s.generator == nil {
		return nil
	}
	return s.generator.terrainColumn(pos, s.raw).c
}

func (s modernTerrainSource) BaseBlock(x, y, z int32) world.Block {
	rid := s.BaseState(x, y, z).Block
	b, ok := world.BlockByRuntimeID(rid)
	if !ok {
		panic(fmt.Sprintf("overworld: invalid base runtime ID %d at %d,%d,%d", rid, x, y, z))
	}
	return b
}

func (s modernTerrainSource) BaseHeight(x, z int32, oceanFloor bool) int32 {
	pos := world.ChunkPos{x >> 4, z >> 4}
	lx, lz := uint8(x&15), uint8(z&15)
	if s.raw {
		if entry := s.generator.rawCache.peek(pos); entry != nil {
			return s.generator.chunkHeight(entry.c, lx, lz, oceanFloor)
		}
		return s.generator.rawBaseHeight(pos, lx, lz, oceanFloor)
	}
	entry := s.generator.terrainColumn(pos, false)
	return s.generator.chunkHeight(entry.c, lx, lz, oceanFloor)
}

func (s modernTerrainSource) PlaceStructureStep(pos world.ChunkPos, step int, env structure.ProcessorEnvironment, emit func(structure.Placement)) {
	entry := s.generator.terrainColumn(pos, false)
	entry.structures.PlaceStep(pos, entry.c.Range(), step, env, emit)
}
