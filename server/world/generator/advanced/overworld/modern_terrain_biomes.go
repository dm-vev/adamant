package overworld

import "github.com/dm-vev/adamant/server/world/chunk"

func (w *modernTerrainScratch) biomeInChunk(subIdx, cellIdx int) uint8 {
	if u := w.subUniformBiome[subIdx]; u != 0xFF {
		return u
	}
	return w.biomes[subIdx][cellIdx]
}

func (w *modernTerrainScratch) biomeAt(x, y, z, worldX, worldZ int) uint8 {
	if y < modernMinY || y > modernMaxY {
		return w.lattice.BiomeIndexAt(int32(worldX), int32(y), int32(worldZ))
	}
	subIdx := (y - modernMinY) >> 4
	if u := w.subUniformBiome[subIdx]; u != 0xFF {
		return u
	}
	return w.biomes[subIdx][x<<8|z<<4|((y-modernMinY)&15)]
}

func computeSubUniformBiomes(work *modernTerrainScratch) {
	for subIdx := range 24 {
		qyStart := max(0, subIdx*4-1)
		qyEnd := min(chunkBiomeQuartsY-1, subIdx*4+4)
		first := work.biomeChunks[1][1].index[0][0][qyStart]
		uniform := true
		for dx := range 6 {
			cx, lx := 1, dx-1
			switch dx {
			case 0:
				cx, lx = 0, 3
			case 5:
				cx, lx = 2, 0
			}
			for dz := range 6 {
				cz, lz := 1, dz-1
				switch dz {
				case 0:
					cz, lz = 0, 3
				case 5:
					cz, lz = 2, 0
				}
				col := &work.biomeChunks[cx][cz].index[lx][lz]
				for qy := qyStart; qy <= qyEnd; qy++ {
					if col[qy] != first {
						uniform = false
						break
					}
				}
				if !uniform {
					break
				}
			}
			if !uniform {
				break
			}
		}
		if uniform {
			work.subUniformBiome[subIdx] = first
		} else {
			work.subUniformBiome[subIdx] = 0xFF
		}
	}
}

func biomeChunkCoord(c int) (chunkIdx, localIdx int) {
	if c == 0 {
		return 0, 3
	}
	if c == 5 {
		return 2, 0
	}
	return 1, c - 1
}

func fillSubchunkBiomes(storage *chunk.PalettedStorage, work *modernTerrainScratch, subIdx int, baseX, baseZ int32) {
	subMinY := int32(modernMinY) + int32(subIdx)*16
	buf := &work.biomes[subIdx]
	var domIdx, firstVal uint8
	domVotes, allSame, firstSeen := 0, true, false
	vote := func(b uint8, n int) {
		if !firstSeen {
			firstVal, firstSeen = b, true
		} else if b != firstVal {
			allSame = false
		}
		switch {
		case domVotes == 0:
			domIdx, domVotes = b, n
		case domIdx == b:
			domVotes += n
		case domVotes >= n:
			domVotes -= n
		default:
			domIdx, domVotes = b, n-domVotes
		}
	}
	for cx := range 5 {
		xLo, xHi := max(0, cx*4-2), min(15, cx*4+1)
		c0x, l0x := biomeChunkCoord(cx)
		c1x, l1x := biomeChunkCoord(cx + 1)
		for cz := range 5 {
			zLo, zHi := max(0, cz*4-2), min(15, cz*4+1)
			c0z, l0z := biomeChunkCoord(cz)
			c1z, l1z := biomeChunkCoord(cz + 1)
			col00 := &work.biomeChunks[c0x][c0z].index[l0x][l0z]
			col01 := &work.biomeChunks[c0x][c1z].index[l0x][l1z]
			col10 := &work.biomeChunks[c1x][c0z].index[l1x][l0z]
			col11 := &work.biomeChunks[c1x][c1z].index[l1x][l1z]
			for cy := range 5 {
				yLo, yHi := max(0, cy*4-2), min(15, cy*4+1)
				qy0 := max(0, min(subIdx*4+cy-1, chunkBiomeQuartsY-1))
				qy1 := max(0, min(subIdx*4+cy, chunkBiomeQuartsY-1))
				b := col00[qy0]
				if col00[qy1] == b && col01[qy0] == b && col01[qy1] == b &&
					col10[qy0] == b && col10[qy1] == b && col11[qy0] == b && col11[qy1] == b {
					vote(b, (xHi-xLo+1)*(zHi-zLo+1)*(yHi-yLo+1))
					for x := xLo; x <= xHi; x++ {
						for z := zLo; z <= zHi; z++ {
							off := x<<8 | z<<4
							for ly := yLo; ly <= yHi; ly++ {
								buf[off|ly] = b
							}
						}
					}
					continue
				}
				for x := xLo; x <= xHi; x++ {
					wx := baseX + int32(x)
					for z := zLo; z <= zHi; z++ {
						wz := baseZ + int32(z)
						off := x<<8 | z<<4
						for ly := yLo; ly <= yHi; ly++ {
							idx := work.lattice.BiomeIndexAt(wx, subMinY+int32(ly), wz)
							buf[off|ly] = idx
							vote(idx, 1)
						}
					}
				}
			}
		}
	}
	domBID := modernBiomeIDs[domIdx]
	storage.Palette().Replace(func(uint32) uint32 { return domBID })
	if allSame {
		return
	}
	for x := range uint8(16) {
		for z := range uint8(16) {
			off := int(x)<<8 | int(z)<<4
			for ly := range uint8(16) {
				if idx := buf[off|int(ly)]; idx != domIdx {
					storage.Set(x, ly, z, modernBiomeIDs[idx])
				}
			}
		}
	}
}

func fillChunkBiomes(c *chunk.Chunk, work *modernTerrainScratch, baseX, baseZ int32) {
	storages := c.BiomeStorages()
	for subIdx := range 24 {
		storage := storages[subIdx]
		if u := work.subUniformBiome[subIdx]; u != 0xFF {
			bid := modernBiomeIDs[u]
			if storage.Palette().Len() == 1 && storage.At(0, 0, 0) == bid {
				continue
			}
			// Clone before mutating because Chunk.BiomeStorages may share copy-on-write storages.
			storage = storage.Clone()
			storages[subIdx] = storage
			storage.Palette().Replace(func(uint32) uint32 { return bid })
			continue
		}
		// Clone before mutating because Chunk.BiomeStorages may share copy-on-write storages.
		storage = storage.Clone()
		storages[subIdx] = storage
		fillSubchunkBiomes(storage, work, subIdx, baseX, baseZ)
	}
}
