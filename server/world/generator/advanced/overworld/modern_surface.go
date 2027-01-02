package overworld

import (
	"math"
	"strings"
	"sync"

	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
)

const (
	modernSeaLevel = 63
	modernMinY     = -64
	modernMaxY     = 319
)

type modernSurfaceSource interface {
	PreliminarySurfaceHeight(x, z int32) int32
	BiomeAt(x, y, z int32) string
	OreVein(x, y, z int32) (copperDensity, ironDensity, richness, gap float32)
}

type modernSurface struct {
	random, oreRandom, bedrockRandom, deepslateRandom   vanilla.PositionalFactory
	surface, surfaceSecondary, clayBandsOffset          *vanilla.NormalNoise
	badlandsPillar, badlandsPillarRoof, badlandsSurface *vanilla.NormalNoise
	icebergPillar, icebergPillarRoof, icebergSurface    *vanilla.NormalNoise
	sulfurGradient, swamp, calcite, gravel, smallPatch  *vanilla.NormalNoise
	powderSnow, packedIce, ice                          *vanilla.NormalNoise
	biomeInfo                                           *vanilla.SimplexNoise
	frozenTemperatureLayers                             [3]*vanilla.SimplexNoise
	clayBands                                           [192]string
	clayBandIDs                                         [192]uint8
	defaultBlocksOnce                                   sync.Once
	defaultBlocks                                       surfaceBlocks
}

func newModernSurface(seed int64) *modernSurface {
	n := vanilla.NewOverworldMaterialNoises(seed)
	oreRandom := n.Random.FromHashOf("minecraft:ore")
	bedrockRandom := n.Random.FromHashOf("minecraft:bedrock_floor")
	deepslateRandom := n.Random.FromHashOf("minecraft:deepslate")
	s := &modernSurface{
		random:                  n.Random,
		oreRandom:               oreRandom.ForkPositional(),
		bedrockRandom:           bedrockRandom.ForkPositional(),
		deepslateRandom:         deepslateRandom.ForkPositional(),
		surface:                 n.Surface,
		surfaceSecondary:        n.SurfaceSecondary,
		clayBandsOffset:         n.ClayBandsOffset,
		badlandsPillar:          n.BadlandsPillar,
		badlandsPillarRoof:      n.BadlandsPillarRoof,
		badlandsSurface:         n.BadlandsSurface,
		icebergPillar:           n.IcebergPillar,
		icebergPillarRoof:       n.IcebergPillarRoof,
		icebergSurface:          n.IcebergSurface,
		sulfurGradient:          n.SulfurCaveGradient,
		swamp:                   n.Swamp,
		calcite:                 n.Calcite,
		gravel:                  n.Gravel,
		powderSnow:              n.PowderSnow,
		packedIce:               n.PackedIce,
		ice:                     n.Ice,
		smallPatch:              n.SmallPatch,
		biomeInfo:               n.BiomeInfo,
		frozenTemperatureLayers: n.FrozenTemperatureLayers,
	}
	s.makeClayBands()
	return s
}

func (s *modernSurface) Apply(pos world.ChunkPos, c *chunk.Chunk, source modernSurfaceSource) {
	registry := c.BlockRegistry()
	blocks := s.blocksFor(registry)
	air := registry.AirRuntimeID()
	minY, maxY := max(c.Range()[0], modernMinY), min(c.Range()[1], modernMaxY)
	chunkX, chunkZ := int(pos[0])<<4, int(pos[1])<<4
	var heights [18][18]int
	for x := range 16 {
		for z := range 16 {
			heights[x+1][z+1] = surfaceHeight(c, x, z, minY, maxY, air)
		}
	}
	for x := range 16 {
		for z := range 16 {
			worldX, worldZ := chunkX+x, chunkZ+z
			height := heights[x+1][z+1]
			surfaceBiome := biomeName(source.BiomeAt(int32(worldX), int32(height), int32(worldZ)))
			if surfaceBiome == "eroded_badlands" {
				s.erodedBadlands(c, uint8(x), uint8(z), int32(worldX), int32(worldZ), height, minY, maxY, blocks, air)
				height = surfaceHeight(c, x, z, minY, maxY, air)
				heights[x+1][z+1] = height
			}
			gradientX := heights[min(x+2, 16)][z+1] - heights[max(x, 1)][z+1]
			gradientZ := heights[x+1][min(z+2, 16)] - heights[x+1][max(z, 1)]
			preliminary := int(source.PreliminarySurfaceHeight(int32(worldX), int32(worldZ)))
			columnRandom := s.random.At(int32(worldX), 0, int32(worldZ))
			bandNoise := s.surface.Sample64(float64(worldX), 0, float64(worldZ))
			surfaceDepth := int(bandNoise*2.75 + 3 + columnRandom.NextDouble()*0.25)
			secondaryDepth, deepSecondaryDepth := s.secondaryDepths(worldX, worldZ)
			waterHeight := math.MinInt
			stoneAbove, nextCeiling := 0, math.MaxInt
			for y := min(height, maxY); y >= minY; y-- {
				y16 := int16(y)
				rid := c.Block(uint8(x), y16, uint8(z), 0)
				if rid == air {
					stoneAbove = 0
					waterHeight = math.MinInt
					continue
				}
				if registry.LiquidBlock(rid) {
					if waterHeight == math.MinInt {
						waterHeight = y + 1
					}
					continue
				}
				if nextCeiling >= y {
					nextCeiling = minY
					for lookaheadY := y - 1; lookaheadY >= minY; lookaheadY-- {
						lower := c.Block(uint8(x), int16(lookaheadY), uint8(z), 0)
						if lower == air || registry.LiquidBlock(lower) {
							nextCeiling = lookaheadY + 1
							break
						}
					}
				}
				stoneAbove++
				stoneBelow := y - nextCeiling + 1
				biome := biomeName(source.BiomeAt(int32(worldX), int32(y), int32(worldZ)))
				if s.verticalGradient("bedrock_floor", int32(worldX), int32(y), int32(worldZ), minY, minY+5) {
					c.SetBlock(uint8(x), y16, uint8(z), 0, blocks.id("bedrock"))
					continue
				}
				copper, iron, richness, gap := source.OreVein(int32(worldX), int32(y), int32(worldZ))
				if ore, ok := s.oreVeinMaterial(int32(worldX), int32(y), int32(worldZ), copper, iron, richness, gap); ok {
					c.SetBlock(uint8(x), y16, uint8(z), 0, blocks.id(ore))
					continue
				}
				if y < preliminary+surfaceDepth-8 {
					if biome == "sulfur_caves" {
						if material := s.sulfurMaterial(worldX, y, worldZ); material != "" {
							c.SetBlock(uint8(x), y16, uint8(z), 0, blocks.id(material))
							continue
						}
					}
					if s.verticalGradient("deepslate", int32(worldX), int32(y), int32(worldZ), 0, 8) {
						c.SetBlock(uint8(x), y16, uint8(z), 0, blocks.id("deepslate"))
					}
					continue
				}
				notUnderwater := waterHeight == math.MinInt || y >= waterHeight-1
				notUnderDeepWater := waterHeight == math.MinInt || y+stoneAbove >= waterHeight-6-surfaceDepth
				onFloor := stoneAbove <= 1
				underFloor := stoneAbove <= 1+surfaceDepth
				deepUnderFloor := stoneAbove <= 1+surfaceDepth+secondaryDepth
				veryDeepUnderFloor := stoneAbove <= 1+surfaceDepth+deepSecondaryDepth
				material := s.surfaceMaterial(biome, worldX, y, worldZ, stoneAbove, stoneBelow, surfaceDepth, notUnderwater, notUnderDeepWater, onFloor, underFloor, deepUnderFloor, veryDeepUnderFloor, gradientX, gradientZ, bandNoise)
				if material != "" {
					c.SetBlock(uint8(x), y16, uint8(z), 0, blocks.id(material))
					continue
				}
				if biome == "sulfur_caves" {
					if material := s.sulfurMaterial(worldX, y, worldZ); material != "" {
						c.SetBlock(uint8(x), y16, uint8(z), 0, blocks.id(material))
						continue
					}
				}
				if s.verticalGradient("deepslate", int32(worldX), int32(y), int32(worldZ), 0, 8) {
					c.SetBlock(uint8(x), y16, uint8(z), 0, blocks.id("deepslate"))
				}
			}
			if surfaceBiome == "frozen_ocean" || surfaceBiome == "deep_frozen_ocean" {
				minSurface := preliminary + surfaceDepth - 8
				s.frozenOcean(c, uint8(x), uint8(z), int32(worldX), int32(worldZ), height, minY, maxY, minSurface, surfaceBiome, blocks)
			}
			heights[x+1][z+1] = surfaceHeight(c, x, z, minY, maxY, air)
		}
	}
}

// TopMaterial evaluates the same Overworld material rule at a single post-carver
// position, using the depth and fluid context from Java MaterialSystem.topMaterial.
func (s *modernSurface) TopMaterial(pos world.ChunkPos, c *chunk.Chunk, source modernSurfaceSource, x, y, z int32, hasFluid bool) (uint32, bool) {
	registry := c.BlockRegistry()
	blocks := s.blocksFor(registry)
	minY, maxY := max(c.Range()[0], modernMinY), min(c.Range()[1], modernMaxY)
	localX := int(x - (int32(pos[0]) << 4))
	localZ := int(z - (int32(pos[1]) << 4))
	air := registry.AirRuntimeID()
	gradientX := surfaceHeight(c, min(localX+1, 15), localZ, minY, maxY, air) - surfaceHeight(c, max(localX-1, 0), localZ, minY, maxY, air)
	gradientZ := surfaceHeight(c, localX, min(localZ+1, 15), minY, maxY, air) - surfaceHeight(c, localX, max(localZ-1, 0), minY, maxY, air)
	columnRandom := s.random.At(x, 0, z)
	bandNoise := s.surface.Sample64(float64(x), 0, float64(z))
	surfaceDepth := int(bandNoise*2.75 + 3 + columnRandom.NextDouble()*0.25)
	waterHeight := math.MinInt
	if hasFluid {
		waterHeight = int(y) + 1
	}
	stoneAbove, stoneBelow := 1, 1
	if int(y) > minY && localX >= 0 && localX < 16 && localZ >= 0 && localZ < 16 {
		lower := c.Block(uint8(localX), int16(y-1), uint8(localZ), 0)
		if lower != air && !registry.LiquidBlock(lower) {
			stoneBelow = 2
		}
	}
	biome := surfaceBiomeTagOf(biomeName(source.BiomeAt(x, y, z)))
	if s.verticalGradient("bedrock_floor", x, y, z, minY, minY+5) {
		return blocks[surfaceBedrock], true
	}
	if y >= -60 && y < 50 && (y < -8 || y >= 0) {
		copper, iron, richness, gap := source.OreVein(x, y, z)
		if mat := s.oreVeinMaterialIdx(x, y, z, copper, iron, richness, gap); mat != surfaceNone {
			return blocks[mat], true
		}
	}
	if int(y) < int(source.PreliminarySurfaceHeight(x, z))+surfaceDepth-8 {
		if biome == sbSulfurCaves {
			if mat := s.sulfurMaterialIdx(int(x), int(y), int(z)); mat != surfaceNone {
				return blocks[mat], true
			}
		}
		if s.verticalGradient("deepslate", x, y, z, 0, 8) {
			return blocks[surfaceDeepslate], true
		}
		return 0, false
	}
	notUnderwater := waterHeight == math.MinInt || int(y) >= waterHeight-1
	notUnderDeepWater := waterHeight == math.MinInt || int(y)+stoneAbove >= waterHeight-6-surfaceDepth
	underFloor := stoneAbove <= 1+surfaceDepth
	secondaryDepth, deepSecondaryDepth := s.secondaryDepths(int(x), int(z))
	deepUnderFloor := stoneAbove <= 1+surfaceDepth+secondaryDepth
	veryDeepUnderFloor := stoneAbove <= 1+surfaceDepth+deepSecondaryDepth
	if mat := s.surfaceMaterialIdx(biome, int(x), int(y), int(z), stoneAbove, stoneBelow, surfaceDepth, notUnderwater, notUnderDeepWater, true, underFloor, deepUnderFloor, veryDeepUnderFloor, gradientX, gradientZ, bandNoise); mat != surfaceNone {
		return blocks[mat], true
	}
	if biome == sbSulfurCaves {
		if mat := s.sulfurMaterialIdx(int(x), int(y), int(z)); mat != surfaceNone {
			return blocks[mat], true
		}
	}
	if s.verticalGradient("deepslate", x, y, z, 0, 8) {
		return blocks[surfaceDeepslate], true
	}
	return 0, false
}

func biomeName(name string) string { return strings.TrimPrefix(name, "minecraft:") }

func surfaceHeight(c *chunk.Chunk, x, z, minY, maxY int, air uint32) int {
	for y := maxY; y >= minY; y-- {
		if c.Block(uint8(x), int16(y), uint8(z), 0) != air {
			return y + 1
		}
	}
	return minY
}

func (s *modernSurface) secondaryDepths(x, z int) (int, int) {
	noise := s.surfaceSecondary.Sample64(float64(x), 0, float64(z))
	return int((noise + 1) * 0.5 * 6), int((noise + 1) * 0.5 * 30)
}

func (s *modernSurface) verticalGradient(name string, x, y, z int32, minY, maxY int) bool {
	if int(y) <= minY {
		return true
	}
	if int(y) >= maxY {
		return false
	}
	var random vanilla.Random
	switch name {
	case "bedrock_floor":
		random = s.bedrockRandom.At(x, y, z)
	case "deepslate":
		random = s.deepslateRandom.At(x, y, z)
	default:
		named := s.random.FromHashOf("minecraft:" + name)
		random = named.ForkPositional().At(x, y, z)
	}
	probability := float64(maxY-int(y)) / float64(maxY-minY)
	return float64(random.NextFloat()) < probability
}
