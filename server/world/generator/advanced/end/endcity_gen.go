package end

import (
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
)

type endCityStructure struct {
	pieces []*endCityPiece
	bb     endCityBB
}

func (g *End) endCityYPosForStructure(chunkX, chunkZ int, rotation endCityRotation) (int, error) {
	s := g.pool.Get().(*endScratch)
	defer g.pool.Put(s)

	terrain := g.terrainChunk(chunkX, chunkZ, s)

	i, j := 5, 5
	switch rotation {
	case endCityRotClockwise90:
		i = -5
	case endCityRotClockwise180:
		i, j = -5, -5
	case endCityRotCounterClockwise90:
		j = -5
	}

	h1 := max(0, terrain.highestY(7, 7))
	h2 := max(0, terrain.highestY(7, 7+j))
	h3 := max(0, terrain.highestY(7+i, 7))
	h4 := max(0, terrain.highestY(7+i, 7+j))
	return min(min(h1, h2), min(h3, h4)), nil
}

func (g *End) isEndCityStart(chunkX, chunkZ int) bool {
	return g.isIslandChunk(chunkX, chunkZ)
}

func (g *End) isIslandChunk(chunkX, chunkZ int) bool {
	distSq := int64(chunkX)*int64(chunkX) + int64(chunkZ)*int64(chunkZ)
	if distSq <= 4096 {
		return false
	}
	return g.islandHeightValue(chunkX, chunkZ, 1, 1) >= 0.0
}

func floorDiv(x, d int) int {
	if x >= 0 {
		return x / d
	}
	return -((-x + d - 1) / d)
}

func (g *End) endCityStartChunk(cellX, cellZ int) (int, int) {
	seed := int64(cellX)*341873128712 + int64(cellZ)*132897987541 + g.seed + 10387313
	r := newEndRand(seed)
	startX := cellX*20 + int((r.Intn(9)+r.Intn(9))/2)
	startZ := cellZ*20 + int((r.Intn(9)+r.Intn(9))/2)
	return startX, startZ
}

func (g *End) endCityRotation(random *endRand) endCityRotation {
	return endCityRotation(random.Intn(4))
}

func (g *End) endCityStructure(startChunkX, startChunkZ int) (*endCityStructure, error) {
	cache := &g.state().endCityCache
	pos := world.ChunkPos{int32(startChunkX), int32(startChunkZ)}
	if s, ok := cache.get(pos); ok {
		return s, nil
	}

	if !g.isIslandChunk(startChunkX, startChunkZ) {
		cache.put(pos, nil)
		return nil, nil
	}

	structureRandom := g.endCityStartRand(startChunkX, startChunkZ)
	rotation := g.endCityRotation(structureRandom)
	y, err := g.endCityYPosForStructure(startChunkX, startChunkZ, rotation)
	if err != nil {
		cache.put(pos, nil)
		return nil, err
	}
	if y < 60 {
		cache.put(pos, nil)
		return nil, nil
	}

	pieces := make([]*endCityPiece, 0, 32)
	builder := &endCityBuilder{}
	builder.shipCreated = false

	start := endCityPos{x: startChunkX*16 + 7, y: y, z: startChunkZ*16 + 7}
	base, err := g.newEndCityPiece("base_floor", start, rotation, true)
	if err != nil {
		cache.put(pos, nil)
		return nil, err
	}
	pieces = append(pieces, base)
	current := base

	second, err := g.addEndCityPiece(current, endCityPos{-1, 0, -1}, "second_floor_1", rotation, false)
	if err != nil {
		cache.put(pos, nil)
		return nil, err
	}
	pieces = append(pieces, second)
	current = second

	third, err := g.addEndCityPiece(current, endCityPos{-1, 4, -1}, "third_floor_1", rotation, false)
	if err != nil {
		cache.put(pos, nil)
		return nil, err
	}
	pieces = append(pieces, third)
	current = third

	roof, err := g.addEndCityPiece(current, endCityPos{-1, 8, -1}, "third_roof", rotation, true)
	if err != nil {
		cache.put(pos, nil)
		return nil, err
	}
	pieces = append(pieces, roof)
	current = roof

	builder.recursiveChildren(g, endCityTowerGenerator, 1, current, nil, &pieces, structureRandom)

	maxInt := int(^uint(0) >> 1)
	minInt := -maxInt - 1
	union := endCityBB{minX: maxInt, minY: maxInt, minZ: maxInt, maxX: minInt, maxY: minInt, maxZ: minInt}
	for _, p := range pieces {
		if p != nil {
			union.expandTo(p.bb)
		}
	}

	s := &endCityStructure{pieces: pieces, bb: union}
	cache.put(pos, s)
	return s, nil
}

func (g *End) endCityWorldgenRandom(chunkX, chunkZ int) *endRand {
	random := vanilla.NewWorldgenRandom(g.seed)
	decorationSeed := random.SetDecorationSeed(g.seed, int32(chunkX<<4), int32(chunkZ<<4))
	// End City is registry-order index 20 in the Java 26.3 surface_structures step.
	random.SetFeatureSeed(decorationSeed, 20, 4)
	return newEndRandWithRandom(random)
}

func (g *End) endCityStartRand(chunkX, chunkZ int) *endRand {
	random := newEndRand(g.seed)
	xScale, zScale := random.Long(), random.Long()
	seed := int64(chunkX)*xScale ^ int64(chunkZ)*zScale ^ g.seed
	return newEndRand(seed)
}
