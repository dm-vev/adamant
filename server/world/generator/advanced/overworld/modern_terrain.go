package overworld

import (
	"math"
	"runtime"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
	"github.com/dm-vev/adamant/server/world/generator/advanced/internal/structure"
)

// modernTerrainScratch belongs to one column build at a time. The terrain
// pass overwrites every block and column height. Uniform biome sections use
// subUniformBiome directly and may leave old values in biomes.
type modernTerrainScratch struct {
	lattice         vanilla.OverworldChunk
	aquifer         vanilla.OverworldAquifer
	biomeChunks     [3][3]*chunkBiomes
	biomePos        world.ChunkPos
	quartBiomeFn    vanilla.QuartBiomes
	densities       [4096]float32
	blocks          [24][4096]uint32
	subUniformBlock [24]uint32
	subMixedBlock   [24]bool
	subNonAir       [24]bool
	biomes          [24][4096]uint8
	subUniformBiome [24]uint8
	heights         [18][18]int16
}

func newModernTerrainScratch() *modernTerrainScratch {
	s := &modernTerrainScratch{}
	s.quartBiomeFn = func(quartX, quartY, quartZ int32) uint8 {
		biomes := s.biomeChunks[quartX>>2-s.biomePos[0]+1][quartZ>>2-s.biomePos[1]+1]
		return biomes.index[quartX&3][quartZ&3][quartY-chunkBiomeMinQuartY]
	}
	return s
}

func (w *modernTerrainScratch) setFlatBlock(subIdx, cellIdx int, rid, air uint32) {
	w.blocks[subIdx][cellIdx] = rid
	if rid != air {
		w.subNonAir[subIdx] = true
	}
	if !w.subMixedBlock[subIdx] && rid != w.subUniformBlock[subIdx] {
		w.subMixedBlock[subIdx] = true
	}
}

func (w *modernTerrainScratch) columnHeight(x, z int, air uint32) int {
	colOff := x<<8 | z<<4
	for subIdx := 23; subIdx >= 0; subIdx-- {
		if !w.subNonAir[subIdx] {
			continue
		}
		buf := &w.blocks[subIdx]
		baseY := modernMinY + subIdx*16
		for ly := 15; ly >= 0; ly-- {
			if buf[colOff|ly] != air {
				return baseY + ly + 1
			}
		}
	}
	return modernMinY
}

// terrainColumn has two acyclic stages: structure height queries use raw noise;
// decoration reads surfaced/carved terrain with structure beardification. Neither
// cache contains placed features or live entity handles.
func (g *Overworld) terrainColumn(pos world.ChunkPos, raw bool) *previewCacheEntry {
	cache := g.previewCache.Load()
	if raw {
		cache = g.rawCache
	}
	return cache.load(pos, func() *previewCacheEntry {
		return g.buildTerrainColumn(pos, raw)
	})
}

func (g *Overworld) acquireTerrainScratch() *modernTerrainScratch {
	g.terrainScratchMu.Lock()
	if n := len(g.terrainScratchFree); n > 0 {
		work := g.terrainScratchFree[n-1]
		g.terrainScratchFree[n-1] = nil
		g.terrainScratchFree = g.terrainScratchFree[:n-1]
		g.terrainScratchMu.Unlock()
		return work
	}
	g.terrainScratchMu.Unlock()
	return newModernTerrainScratch()
}

func (g *Overworld) releaseTerrainScratch(work *modernTerrainScratch) {
	work.biomeChunks = [3][3]*chunkBiomes{}
	limit := runtime.GOMAXPROCS(0) + 2
	g.terrainScratchMu.Lock()
	if len(g.terrainScratchFree) < limit {
		g.terrainScratchFree = append(g.terrainScratchFree, work)
	}
	g.terrainScratchMu.Unlock()
}

func (g *Overworld) clearTerrainScratchPool() {
	g.terrainScratchMu.Lock()
	clear(g.terrainScratchFree)
	g.terrainScratchFree = nil
	g.terrainScratchMu.Unlock()
}

func (g *Overworld) buildTerrainColumn(pos world.ChunkPos, raw bool) *previewCacheEntry {
	work := g.acquireTerrainScratch()
	defer g.releaseTerrainScratch(work)
	baseX, baseZ := pos[0]*16, pos[1]*16
	if !raw {
		g.loadQuartBiomes(pos, &work.biomeChunks)
		work.biomePos = pos
		computeSubUniformBiomes(work)
		work.lattice.Prepare(g.noise, g.zoomSeed, baseX, baseZ, work.quartBiomeFn)
	} else {
		work.lattice.PrepareRaw(g.noise, baseX, baseZ)
	}
	work.aquifer.Prepare(g.noise, baseX, baseZ)
	c := chunk.New(world.DefaultBlockRegistry, cube.Range{int(modernMinY), int(modernMaxY)})
	entry := &previewCacheEntry{pos: pos, c: c}
	var terrainResult world.GenerationResult
	var beardMinY, beardMaxY int32 = 1, 0
	if !raw {
		entry.structures = g.modernStructures.Prepare(pos)
		beardMinY, beardMaxY = beardifierYBounds(entry.structures, pos)
	}
	g.fillBaseTerrain(work, c, entry.structures, baseX, baseZ, beardMinY, beardMaxY, raw, &terrainResult)
	if !raw {
		fillChunkBiomes(c, work, baseX, baseZ)
		g.modernSurface.applyFlat(pos, work, c.BlockRegistry(), g.airRID, g.waterRID, g.lavaRID)
		flushBlocksToChunk(c, work, g.airRID)
		carved := g.modernFeatures.Carve(pos, c, modernCarverFluid{
			aquifer:  &work.aquifer,
			surface:  g.modernSurface,
			lattice:  &work.lattice,
			chunk:    c,
			pos:      pos,
			airRID:   g.airRID,
			waterRID: g.waterRID,
			lavaRID:  g.lavaRID,
		})
		appendPostProcessing(&terrainResult, carved.PostProcessing)
		entry.postProcessing = terrainResult.PostProcessing
	} else {
		flushBlocksToChunk(c, work, g.airRID)
	}
	c.Compact()
	return entry
}

func (g *Overworld) fillBaseTerrain(work *modernTerrainScratch, c *chunk.Chunk, structures *modernStructureContext, baseX, baseZ, beardMinY, beardMaxY int32, raw bool, terrainResult *world.GenerationResult) {
	materials := [...]uint32{g.stoneRID, g.airRID, g.waterRID, g.lavaRID}
	for x := range 16 {
		for z := range 16 {
			work.heights[x+1][z+1] = modernMinY
		}
	}
	hasBeard := beardMinY <= beardMaxY
	skipAirY := max(work.aquifer.SkipAbove(), int32(62))
	r := c.Range()
	for subIdx := 23; subIdx >= 0; subIdx-- {
		subMinY := int32(modernMinY) + int32(subIdx)*16
		subMaxY := subMinY + 15
		subBeard := hasBeard && subMaxY >= beardMinY && subMinY <= beardMaxY
		work.lattice.FillSubChunkDensities(subIdx, &work.densities)
		blkBuf := &work.blocks[subIdx]
		if subMinY > skipAirY && !subBeard {
			g.fillSkySubChunk(work, subIdx, subMinY, blkBuf)
			continue
		}
		var firstRID uint32
		mixed, nonAir := false, false
		for z := range int32(16) {
			worldZ := baseZ + z
			for x := range int32(16) {
				worldX := baseX + x
				colOff := int(x)<<8 | int(z)<<4
				colH := work.heights[x+1][z+1]
				for ly := int32(15); ly >= 0; ly-- {
					y := subMinY + ly
					density := work.densities[colOff|int(ly)]
					if subBeard && y >= beardMinY && y <= beardMaxY {
						density += structures.AdjustDensity(worldX, y, worldZ)
					}
					var rid uint32
					var material vanilla.AquiferMaterial
					var schedule bool
					if density > 0 {
						rid = g.stoneRID
					} else if y > skipAirY {
						rid = g.airRID
					} else if y < -54 {
						rid = g.lavaRID
					} else {
						material, schedule = work.aquifer.Substance(worldX, y, worldZ, float64(density))
						rid = materials[material]
					}
					blkBuf[colOff|int(ly)] = rid
					if rid != g.airRID {
						nonAir = true
						if colH == modernMinY {
							colH = int16(y + 1)
						}
					}
					if !mixed {
						if z == 0 && x == 0 && ly == 15 {
							firstRID = rid
						} else if rid != firstRID {
							mixed = true
						}
					}
					if !raw && schedule && (material == vanilla.AquiferWater || material == vanilla.AquiferLava) {
						terrainResult.MarkForPostProcessing(cube.Pos{int(worldX), int(y), int(worldZ)}, r)
					}
				}
				work.heights[x+1][z+1] = colH
			}
		}
		work.subNonAir[subIdx] = nonAir
		work.subMixedBlock[subIdx] = mixed
		work.subUniformBlock[subIdx] = firstRID
	}
}

func (g *Overworld) fillSkySubChunk(work *modernTerrainScratch, subIdx int, subMinY int32, blkBuf *[4096]uint32) {
	airRID, stoneRID := g.airRID, g.stoneRID
	firstRID := airRID
	if work.densities[15] > 0 {
		firstRID = stoneRID
	}
	mixed, nonAir := false, false
	for z := range int32(16) {
		for x := range int32(16) {
			colOff := int(x)<<8 | int(z)<<4
			colH := work.heights[x+1][z+1]
			for ly := int32(15); ly >= 0; ly-- {
				rid := airRID
				if work.densities[colOff|int(ly)] > 0 {
					rid = stoneRID
					nonAir = true
					if colH == modernMinY {
						colH = int16(subMinY + ly + 1)
					}
				}
				blkBuf[colOff|int(ly)] = rid
				if rid != firstRID {
					mixed = true
				}
			}
			work.heights[x+1][z+1] = colH
		}
	}
	work.subNonAir[subIdx] = nonAir
	work.subMixedBlock[subIdx] = mixed
	work.subUniformBlock[subIdx] = firstRID
}

func flushBlocksToChunk(c *chunk.Chunk, work *modernTerrainScratch, airRID uint32) {
	subs := c.Sub()
	for subIdx := range 24 {
		if !work.subNonAir[subIdx] {
			continue
		}
		blkBuf := &work.blocks[subIdx]
		if !work.subMixedBlock[subIdx] {
			rid := work.subUniformBlock[subIdx]
			if rid != airRID {
				subs[subIdx].Layer(0).Palette().Replace(func(uint32) uint32 { return rid })
			}
			continue
		}
		var rid1, rid2 uint32
		airCount := 0
		distinctNonAir := 0
		for _, rid := range blkBuf {
			if rid == airRID {
				airCount++
				continue
			}
			if distinctNonAir == 0 {
				rid1, distinctNonAir = rid, 1
			} else if rid != rid1 {
				if distinctNonAir == 1 {
					rid2, distinctNonAir = rid, 2
				} else if rid != rid2 {
					distinctNonAir = 3
					break
				}
			}
		}
		if distinctNonAir == 0 {
			continue
		}
		if airCount == 0 && distinctNonAir == 1 {
			subs[subIdx].Layer(0).Palette().Replace(func(uint32) uint32 { return rid1 })
			continue
		}
		if distinctNonAir == 1 && airCount < 2048 {
			storage := subs[subIdx].Layer(0)
			storage.Palette().Replace(func(uint32) uint32 { return rid1 })
			for x := range uint8(16) {
				for z := range uint8(16) {
					off := int(x)<<8 | int(z)<<4
					for ly := range uint8(16) {
						if blkBuf[off|int(ly)] == airRID {
							storage.Set(x, ly, z, airRID)
						}
					}
				}
			}
			continue
		}
		var storage *chunk.PalettedStorage
		if distinctNonAir <= 2 {
			if distinctNonAir == 1 {
				rid2 = rid1
			}
			storage, _, _ = c.LayerStorageWithTwoRuntimeIDs(int16(modernMinY+subIdx*16), 0, rid1, rid2)
		} else {
			storage = subs[subIdx].Layer(0)
		}
		for x := range uint8(16) {
			for z := range uint8(16) {
				off := int(x)<<8 | int(z)<<4
				for ly := range uint8(16) {
					if rid := blkBuf[off|int(ly)]; rid != airRID {
						storage.Set(x, ly, z, rid)
					}
				}
			}
		}
	}
}

func beardifierYBounds(ctx *modernStructureContext, pos world.ChunkPos) (int32, int32) {
	if ctx == nil || len(ctx.starts) == 0 {
		return 1, 0
	}
	chunkMinX, chunkMinZ := pos[0]*16, pos[1]*16
	chunkMaxX, chunkMaxZ := chunkMinX+15, chunkMinZ+15
	minY, maxY := int32(math.MaxInt32), int32(math.MinInt32)
	for i := range ctx.starts {
		start := &ctx.starts[i]
		for _, piece := range start.rigid {
			box := piece.Bounds
			if box.Max[0] < chunkMinX-12 || box.Min[0] > chunkMaxX+12 || box.Max[2] < chunkMinZ-12 || box.Min[2] > chunkMaxZ+12 {
				continue
			}
			groundY := box.Min[1] + piece.GroundLevelDelta
			switch piece.Adjustment {
			case structure.TerrainBury, structure.TerrainBeardThin:
				minY, maxY = min(minY, groundY-12), max(maxY, groundY+12)
			case structure.TerrainBeardBox:
				minY, maxY = min(minY, groundY-12), max(maxY, box.Max[1]+12)
			case structure.TerrainEncapsulate:
				minY, maxY = min(minY, box.Min[1]-12), max(maxY, box.Max[1]+12)
			}
		}
		for _, junction := range start.junctions {
			if junction.X > chunkMinX-12 && junction.Z > chunkMinZ-12 && junction.X < chunkMaxX+12 && junction.Z < chunkMaxZ+12 {
				minY, maxY = min(minY, junction.Y-12), max(maxY, junction.Y+12)
			}
		}
	}
	return minY, maxY
}

func appendPostProcessing(result *world.GenerationResult, markers [][]uint16) {
	if len(result.PostProcessing) < len(markers) {
		result.PostProcessing = append(result.PostProcessing, make([][]uint16, len(markers)-len(result.PostProcessing))...)
	}
	for section := range len(markers) {
		if result.PostProcessing[section] == nil {
			result.PostProcessing[section] = append([]uint16{}, markers[section]...)
			continue
		}
		result.PostProcessing[section] = append(result.PostProcessing[section], markers[section]...)
	}
}
