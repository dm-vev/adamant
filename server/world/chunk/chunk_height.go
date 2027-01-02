package chunk

// Light returns the light level at a specific position in the chunk.
func (chunk *Chunk) Light(x uint8, y int16, z uint8) uint8 {
	ux, uy, uz, sub := x&0xf, uint8(y&0xf), z&0xf, chunk.SubChunk(y)
	sky := sub.SkyLight(ux, uy, uz)
	if sky == 15 {
		// The skylight was already on the maximum value, so return it without checking block light.
		return sky
	}
	if block := sub.BlockLight(ux, uy, uz); block > sky {
		return block
	}
	return sky
}

// SkyLight returns the skylight level at a specific position in the chunk.
func (chunk *Chunk) SkyLight(x uint8, y int16, z uint8) uint8 {
	return chunk.SubChunk(y).SkyLight(x&15, uint8(y&15), z&15)
}

// HighestLightBlocker iterates from the highest non-empty sub chunk downwards to find the Y value of the
// highest block that completely blocks any light from going through. If none is found, the value returned is
// the minimum height.
func (chunk *Chunk) HighestLightBlocker(x, z uint8) int16 {
	return chunk.highestLightBlocker(x, z, false, false)
}

// highestLightBlocker iterates from the highest non-empty sub chunk downwards
// to find the Y value of the highest block that completely blocks any light
// from going through. If none is found, the value returned is the minimum
// height. If addOne is true, one is added to the Y returned if a block was
// found. includeDiffusers also considers partially filtering blocks, as required
// by the skylight height map; HighestLightBlocker retains its opaque-only query.
func (chunk *Chunk) highestLightBlocker(x, z uint8, includeDiffusers, addOne bool) int16 {
	var plus int16
	if addOne {
		plus++
	}
	for index := int16(len(chunk.sub) - 1); index >= 0; index-- {
		if sub := chunk.sub[index]; !sub.Empty() {
			for y := 15; y >= 0; y-- {
				filter := chunk.br.FilteringBlock(sub.storages[0].At(x, uint8(y), z))
				if filter == 15 || (includeDiffusers && filter != 0) {
					return int16(y) | chunk.SubY(index) + plus
				}
			}
		}
	}
	return int16(chunk.r[0])
}

// HighestBlock iterates from the highest non-empty sub chunk downwards to find the Y value of the highest
// non-air block at an x and z. If no blocks are present in the column, the minimum height is returned.
func (chunk *Chunk) HighestBlock(x, z uint8) int16 {
	for index := int16(len(chunk.sub) - 1); index >= 0; index-- {
		if sub := chunk.sub[index]; !sub.Empty() {
			for y := 15; y >= 0; y-- {
				if rid := sub.storages[0].At(x, uint8(y), z); rid != chunk.air {
					return int16(y) | chunk.SubY(index)
				}
			}
		}
	}
	return int16(chunk.r[0])
}

// HighestBlocks sets heights[x<<4|z] to what HighestBlock returns for x and
// z, for every x and z of the chunk, walking each sub chunk once.
func (chunk *Chunk) HighestBlocks(heights *[256]int16) {
	var found [256]bool
	left := len(heights)
	for index := int16(len(chunk.sub) - 1); index >= 0 && left > 0; index-- {
		sub := chunk.sub[index]
		if sub.Empty() {
			continue
		}
		storage, subY := sub.storages[0], chunk.SubY(index)
		for i := range heights {
			if found[i] {
				continue
			}
			for y := 15; y >= 0; y-- {
				if storage.At(uint8(i>>4), uint8(y), uint8(i)) != chunk.air {
					heights[i], found[i] = int16(y)|subY, true
					left--
					break
				}
			}
		}
	}
	for i := range heights {
		if !found[i] {
			heights[i] = int16(chunk.r[0])
		}
	}
}

// InvalidateHeightMap marks the chunk's height map as needing recalculation on
// the next call to HeightMap.
func (chunk *Chunk) InvalidateHeightMap() {
	chunk.recalculateHeightMap = true
}

// HeightMap returns the height map of the chunk. If the chunk is edited, the height map will be recalculated on the
// next call to this function.
func (chunk *Chunk) HeightMap() HeightMap {
	if chunk.recalculateHeightMap {
		if len(chunk.heightMap) == 0 {
			chunk.heightMap = make(HeightMap, 256)
		}
		for x := uint8(0); x < 16; x++ {
			for z := uint8(0); z < 16; z++ {
				chunk.heightMap.Set(x, z, chunk.highestLightBlocker(x, z, true, true))
			}
		}
		chunk.recalculateHeightMap = false
	}
	return chunk.heightMap
}
