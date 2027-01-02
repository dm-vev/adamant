package chunk

// BiomeStorages returns the paletted storages of the biomes of the chunk, one
// for each sub-chunk from the bottom. The slice belongs to the chunk, and
// individual storages may be shared copy-on-write across sub-chunks or chunks;
// callers must clone a storage before mutating it in place.
func (chunk *Chunk) BiomeStorages() []*PalettedStorage {
	return chunk.biomes
}

// Biome returns the biome ID at a specific column in the chunk.
func (chunk *Chunk) Biome(x uint8, y int16, z uint8) uint32 {
	return chunk.biomes[chunk.SubIndex(y)].At(x, uint8(y), z)
}

// SetBiome sets the biome ID at a specific column in the chunk.
func (chunk *Chunk) SetBiome(x uint8, y int16, z uint8, biome uint32) {
	idx := chunk.SubIndex(y)
	storage := chunk.biomes[idx]
	if storage.isShared() {
		if storage.At(x, uint8(y), z) == biome {
			return
		}
		storage = storage.Clone()
		chunk.biomes[idx] = storage
	}
	storage.Set(x, uint8(y), z, biome)
}

// FillBiomes2D fills all biome storages in the chunk from a 16x16 biome grid.
// The biomes slice must be indexed as x + z*16 and have length at least 256.
// Every Y level in a column receives the same biome ID.
func (chunk *Chunk) FillBiomes2D(biomes []uint32) {
	if len(biomes) < 16*16 {
		return
	}

	var columnPaletteIndex [16 * 16]uint16
	var paletteBuf [16]uint32
	paletteValues := paletteBuf[:0]
	for i, biome := range biomes[:16*16] {
		index := uint16(0xffff)
		for j, v := range paletteValues {
			if v == biome {
				index = uint16(j)
				break
			}
		}
		if index == 0xffff {
			index = uint16(len(paletteValues))
			paletteValues = append(paletteValues, biome)
		}
		columnPaletteIndex[i] = index
	}

	size := paletteSizeFor(len(paletteValues))
	var storage *PalettedStorage
	switch {
	case size == 0 && paletteValues[0] == 0:
		storage = zeroBiomeStorage
	case size == 0:
		storage = emptyStorage(paletteValues[0])
		if len(chunk.biomes) > 1 {
			storage.markShared()
		}
	default:
		valuesCopy := make([]uint32, len(paletteValues))
		copy(valuesCopy, paletteValues)
		storage = newPalettedStorageWithValues(make([]uint32, size.uint32s()), size, valuesCopy)
		fillColumns2D(storage, &columnPaletteIndex)
		if len(chunk.biomes) > 1 {
			storage.markShared()
		}
	}
	for i := range chunk.biomes {
		chunk.biomes[i] = storage
	}
}

func fillColumns2D(storage *PalettedStorage, colIdx *[16 * 16]uint16) {
	switch storage.bitsPerIndex {
	case 1:
		for x := range 16 {
			for halfZ := range 8 {
				z := halfZ << 1
				lo := uint32(colIdx[x+z*16]) * 0x0000ffff
				hi := uint32(colIdx[x+(z+1)*16]) * 0xffff0000
				storage.indices[(x<<3)|halfZ] = lo | hi
			}
		}
	case 2:
		for x := range 16 {
			for z := range 16 {
				storage.indices[(x<<4)|z] = uint32(colIdx[x+z*16]) * 0x55555555
			}
		}
	case 4:
		for x := range 16 {
			for z := range 16 {
				w := uint32(colIdx[x+z*16]) * 0x11111111
				base := ((x << 4) | z) << 1
				storage.indices[base], storage.indices[base+1] = w, w
			}
		}
	case 8:
		for x := range 16 {
			for z := range 16 {
				w := uint32(colIdx[x+z*16]) * 0x01010101
				base := ((x << 4) | z) << 2
				storage.indices[base], storage.indices[base+1] = w, w
				storage.indices[base+2], storage.indices[base+3] = w, w
			}
		}
	default:
		for x := byte(0); x < 16; x++ {
			for z := byte(0); z < 16; z++ {
				index := colIdx[int(x)+int(z)*16]
				for y := byte(0); y < 16; y++ {
					storage.setPaletteIndex(x, y, z, index)
				}
			}
		}
	}
}

// deduplicateBiomes shares pointers among equal biome storages in the chunk
// using copy-on-write without altering any palette or bit width.
func (chunk *Chunk) deduplicateBiomes() {
	for i, b := range chunk.biomes {
		if b == nil || b == zeroBiomeStorage {
			continue
		}
		if b.bitsPerIndex == 0 && len(b.palette.values) == 1 && b.palette.values[0] == 0 {
			chunk.biomes[i] = zeroBiomeStorage
			continue
		}
		if i > 0 {
			prev := chunk.biomes[i-1]
			if b == prev {
				continue
			}
			if b.Equal(prev) {
				prev.markShared()
				chunk.biomes[i] = prev
				continue
			}
		}
		for j := range i {
			other := chunk.biomes[j]
			if b == other {
				break
			}
			if b.Equal(other) {
				other.markShared()
				chunk.biomes[i] = other
				break
			}
		}
	}
}
