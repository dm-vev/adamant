package overworld

import (
	"math"

	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world/chunk"
)

func (s *modernSurface) band(y, x, z int) string {
	offset := int(math.Round(s.clayBandsOffset.Sample64(float64(x), 0, float64(z)) * 4))
	return s.clayBands[(y+offset+192)%192]
}

func (s *modernSurface) makeClayBands() {
	for i := range s.clayBands {
		s.clayBands[i] = "terracotta"
	}
	r := s.random.FromHashOf("minecraft:clay_bands")
	for i := 0; i < len(s.clayBands); i++ {
		i += int(r.NextInt(5)) + 1
		if i < len(s.clayBands) {
			s.clayBands[i] = "orange_terracotta"
		}
	}
	s.makeBands(&r, 1, "yellow_terracotta")
	s.makeBands(&r, 2, "brown_terracotta")
	s.makeBands(&r, 1, "red_terracotta")
	count := int(r.NextInt(7)) + 9
	for start, n := 0, 0; n < count && start < len(s.clayBands); start, n = start+int(r.NextInt(16))+4, n+1 {
		s.clayBands[start] = "white_terracotta"
		if start-1 > 0 && r.NextBoolean() {
			s.clayBands[start-1] = "light_gray_terracotta"
		}
		if start+1 < len(s.clayBands) && r.NextBoolean() {
			s.clayBands[start+1] = "light_gray_terracotta"
		}
	}
	for i, name := range s.clayBands {
		s.clayBandIDs[i] = uint8(surfaceBlockIndex(name))
	}
}

func (s *modernSurface) makeBands(r *vanilla.Random, width int, name string) {
	count := int(r.NextInt(10)) + 6
	for range count {
		bandWidth := width + int(r.NextInt(3))
		start := int(r.NextInt(192))
		for p := range min(bandWidth, len(s.clayBands)-start) {
			s.clayBands[start+p] = name
		}
	}
}

func (s *modernSurface) erodedBadlands(c *chunk.Chunk, x, z uint8, wx, wz int32, height, minY, maxY int, b surfaceBlocks, air uint32) {
	pillar := math.Min(math.Abs(s.badlandsSurface.Sample64(float64(wx), 0, float64(wz))*8.25), s.badlandsPillar.Sample64(float64(wx)*0.2, 0, float64(wz)*0.2)*15)
	if pillar <= 0 {
		return
	}
	roof := math.Abs(s.badlandsPillarRoof.Sample64(float64(wx)*0.75, 0, float64(wz)*0.75) * 1.5)
	top := 64 + math.Min(pillar*pillar*2.5, math.Ceil(roof*50)+24)
	start := int(math.Floor(top))
	if height > start {
		return
	}
	for y := min(start, maxY); y >= minY; y-- {
		rid := c.Block(x, int16(y), z, 0)
		if rid == b.id("stone") {
			break
		}
		if rid == b.id("water") {
			return
		}
	}
	for y := min(start, maxY); y >= minY && c.Block(x, int16(y), z, 0) == air; y-- {
		c.SetBlock(x, int16(y), z, 0, b.id("stone"))
	}
}

func (s *modernSurface) frozenOcean(c *chunk.Chunk, x, z uint8, wx, wz int32, height, minY, maxY, minSurface int, biome string, b surfaceBlocks) {
	iceberg := math.Min(math.Abs(s.icebergSurface.Sample64(float64(wx), 0, float64(wz))*8.25), s.icebergPillar.Sample64(float64(wx)*1.28, 0, float64(wz)*1.28)*15)
	if iceberg <= 1.8 {
		return
	}
	roof := math.Abs(s.icebergPillarRoof.Sample64(float64(wx)*1.17, 0, float64(wz)*1.17) * 1.5)
	top := math.Min(iceberg*iceberg*1.2, math.Ceil(roof*40)+14)
	if s.icebergTemperature(wx, wz, biome) > 0.1 {
		top -= 2
	}
	if top <= 2 {
		return
	}
	bottom := float64(modernSeaLevel) - top - 7
	upper := float64(modernSeaLevel) + top
	r := s.random.At(wx, 0, wz)
	maxSnow := 2 + int(r.NextInt(4))
	minSnow := modernSeaLevel + 18 + int(r.NextInt(10))
	snow := 0
	// Both the iceberg and the first air block can be above a short chunk.
	start := min(max(height, int(upper)+1), maxY)
	endY := max(minSurface, minY)
	for y := start; y >= endY; y-- {
		rid := c.Block(x, int16(y), z, 0)
		replace := rid == c.BlockRegistry().AirRuntimeID() && y < int(upper) && r.NextDouble() > 0.01 || rid == b.id("water") && y > int(bottom) && y < modernSeaLevel && r.NextDouble() > 0.15
		if !replace {
			continue
		}
		if snow <= maxSnow && y > minSnow {
			c.SetBlock(x, int16(y), z, 0, b.id("snow_block"))
			snow++
		} else {
			c.SetBlock(x, int16(y), z, 0, b.id("packed_ice"))
		}
	}
}

func (s *modernSurface) icebergTemperature(x, z int32, biome string) float32 {
	base := float32(0)
	if biome == "deep_frozen_ocean" {
		base = 0.5
	}
	large := s.frozenTemperatureLayers[0].Sample2D(float64(x)*0.05, float64(z)*0.05) * float64(float32(0.14285715))
	large += s.frozenTemperatureLayers[1].Sample2D(float64(x)*0.025, float64(z)*0.025) * float64(float32(0.2857143))
	large += s.frozenTemperatureLayers[2].Sample2D(float64(x)*0.0125, float64(z)*0.0125) * float64(float32(0.5714286))
	icePatches := large*7 + s.biomeInfo.Sample2D(float64(x)*0.2, float64(z)*0.2)
	if icePatches < 0.3 && s.biomeInfo.Sample2D(float64(x)*0.09, float64(z)*0.09) < 0.8 {
		return 0.2
	}
	return base
}
