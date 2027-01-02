package chunk

// markUsedIndices marks every palette index referenced by the 4096 cells.
func markUsedIndices(indices []uint32, bits uint16, used []bool) {
	if bits <= 6 {
		markIndexMask(used, usedIndexMask(indices, bits, (uint64(1)<<len(used))-1))
		return
	}
	if bits == 8 {
		for _, w := range indices {
			if idx := uint8(w); int(idx) < len(used) {
				used[idx] = true
			}
			if idx := uint8(w >> 8); int(idx) < len(used) {
				used[idx] = true
			}
			if idx := uint8(w >> 16); int(idx) < len(used) {
				used[idx] = true
			}
			if idx := uint8(w >> 24); int(idx) < len(used) {
				used[idx] = true
			}
		}
		return
	}
	// The remaining supported width is 16, with two cells per word.
	for _, w := range indices {
		if idx := uint16(w); int(idx) < len(used) {
			used[idx] = true
		}
		if idx := uint16(w >> 16); int(idx) < len(used) {
			used[idx] = true
		}
	}
}

func markIndexMask(used []bool, mask uint64) {
	for i := range used {
		if mask&(1<<i) != 0 {
			used[i] = true
		}
	}
}

// usedIndexMask returns the set of indices present in a storage with at
// most six bits per cell. Padding in the final word is not a cell.
func usedIndexMask(indices []uint32, bits uint16, allUsed uint64) uint64 {
	var mask64 uint64
	switch bits {
	case 0:
		return 1
	case 1:
		for _, w := range indices {
			if w != 0 {
				mask64 |= 2
			}
			if w != ^uint32(0) {
				mask64 |= 1
			}
			if mask64 == allUsed {
				break
			}
		}
	case 2:
		for _, w := range indices {
			mask64 |= 1<<(w&3) | 1<<((w>>2)&3) | 1<<((w>>4)&3) | 1<<((w>>6)&3) |
				1<<((w>>8)&3) | 1<<((w>>10)&3) | 1<<((w>>12)&3) | 1<<((w>>14)&3) |
				1<<((w>>16)&3) | 1<<((w>>18)&3) | 1<<((w>>20)&3) | 1<<((w>>22)&3) |
				1<<((w>>24)&3) | 1<<((w>>26)&3) | 1<<((w>>28)&3) | 1<<((w>>30)&3)
			if mask64 == allUsed {
				break
			}
		}
	case 3:
		fullWords := min(len(indices), 409)
		for _, w := range indices[:fullWords] {
			mask64 |= 1<<(w&7) | 1<<((w>>3)&7) | 1<<((w>>6)&7) | 1<<((w>>9)&7) | 1<<((w>>12)&7) |
				1<<((w>>15)&7) | 1<<((w>>18)&7) | 1<<((w>>21)&7) | 1<<((w>>24)&7) | 1<<((w>>27)&7)
			if mask64 == allUsed {
				break
			}
		}
		if mask64 != allUsed && len(indices) > 409 {
			w := indices[409]
			for range 6 {
				mask64 |= 1 << (w & 7)
				w >>= 3
			}
		}
	case 4:
		for _, w := range indices {
			mask64 |= 1<<(w&15) | 1<<((w>>4)&15) | 1<<((w>>8)&15) | 1<<((w>>12)&15) |
				1<<((w>>16)&15) | 1<<((w>>20)&15) | 1<<((w>>24)&15) | 1<<((w>>28)&15)
			if mask64 == allUsed {
				break
			}
		}
	case 5:
		fullWords := min(len(indices), 682)
		for _, w := range indices[:fullWords] {
			mask64 |= 1<<(w&31) | 1<<((w>>5)&31) | 1<<((w>>10)&31) |
				1<<((w>>15)&31) | 1<<((w>>20)&31) | 1<<((w>>25)&31)
			if mask64 == allUsed {
				break
			}
		}
		if mask64 != allUsed && len(indices) > 682 {
			w := indices[682]
			for range 4 {
				mask64 |= 1 << (w & 31)
				w >>= 5
			}
		}
	case 6:
		fullWords := min(len(indices), 819)
		for _, w := range indices[:fullWords] {
			mask64 |= 1<<(w&63) | 1<<((w>>6)&63) | 1<<((w>>12)&63) | 1<<((w>>18)&63) | 1<<((w>>24)&63)
			if mask64 == allUsed {
				break
			}
		}
		if mask64 != allUsed && len(indices) > 819 {
			mask64 |= 1 << (indices[819] & 63)
		}
	}
	return mask64
}

// compact clears unused indexes in the palette by scanning for usages in the PalettedStorage. This is a
// relatively heavy task which should only happen right before the sub chunk holding this PalettedStorage is
// saved to disk. compact also shrinks the palette size if possible.
func (storage *PalettedStorage) compact() {
	paletteLen := storage.palette.Len()
	if paletteLen == 0 {
		return
	}
	if paletteLen == 1 {
		storage.initIndices(nil)
		storage.palette.size = 0
		return
	}

	// Check the mask before clearing scratch buffers on the common path.
	// A palette grown directly via Palette.Add may outgrow its stored width.
	if storage.bitsPerIndex <= 6 && paletteLen <= 64 {
		all := (uint64(1) << paletteLen) - 1
		mask := usedIndexMask(storage.indices, storage.bitsPerIndex, all)
		if mask == all && paletteSizeFor(paletteLen) == storage.palette.size {
			return
		}
		var used [64]bool
		markIndexMask(used[:paletteLen], mask)
		var conversion [64]uint16
		storage.compactMarked(used[:paletteLen], conversion[:paletteLen])
		return
	}
	if paletteLen > 256 {
		storage.compactWide(paletteLen)
		return
	}
	var used [256]bool
	var conversion [256]uint16
	storage.compactWithBuffers(used[:paletteLen], conversion[:paletteLen])
}

// compactWide keeps the larger scratch buffers off the common small-palette
// path. At most 4096 entries can be live, but more may exist before compaction.
func (storage *PalettedStorage) compactWide(n int) {
	if n > 4096 {
		storage.compactWithBuffers(make([]bool, n), make([]uint16, n))
		return
	}
	var used [4096]bool
	var conversion [4096]uint16
	storage.compactWithBuffers(used[:n], conversion[:n])
}

func (storage *PalettedStorage) compactWithBuffers(usedIndices []bool, conversion []uint16) {
	markUsedIndices(storage.indices, storage.bitsPerIndex, usedIndices)
	storage.compactMarked(usedIndices, conversion)
}

func (storage *PalettedStorage) compactMarked(usedIndices []bool, conversion []uint16) {
	usedCount := 0
	for _, used := range usedIndices {
		if used {
			usedCount++
		}
	}

	size := paletteSizeFor(usedCount)
	if usedCount == len(usedIndices) && size == storage.palette.size {
		return
	}

	newRuntimeIDs := make([]uint32, 0, usedCount)
	for index, used := range usedIndices {
		if used {
			conversion[index] = uint16(len(newRuntimeIDs))
			newRuntimeIDs = append(newRuntimeIDs, storage.palette.values[index])
		}
	}

	var newIndices []uint32
	if size != 0 {
		newIndices = make([]uint32, size.uint32s())
		if storage.bitsPerIndex != 0 {
			repackIndices(newIndices, uint16(size), storage.indices, storage.bitsPerIndex, conversion)
		}
	}
	initPalette(storage.palette, size, newRuntimeIDs)
	storage.initIndices(newIndices)
	storage.remapMetadata(usedIndices, conversion)
}

func (storage *PalettedStorage) remapMetadata(usedIndices []bool, conversion []uint16) {
	if len(storage.missingStateEntries) != 0 {
		entries := make(map[uint16]missingStateEntry, len(storage.missingStateEntries))
		for index, entry := range storage.missingStateEntries {
			if int(index) < len(usedIndices) && usedIndices[index] {
				entries[conversion[index]] = entry
			}
		}
		storage.missingStateEntries = entries
	}
	if len(storage.stateIDs) != 0 {
		ids := make(map[uint16]uint32, len(storage.stateIDs))
		for index, id := range storage.stateIDs {
			if int(index) < len(usedIndices) && usedIndices[index] {
				ids[conversion[index]] = id
			}
		}
		storage.stateIDs = ids
	}
}
