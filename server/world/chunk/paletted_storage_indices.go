package chunk

import "unsafe"

// paletteIndex looks up the Palette index at a given x, y and z value in the PalettedStorage. This palette
// index is not the value at this offset, but merely an index in the Palette pointing to a value.
func (storage *PalettedStorage) paletteIndex(x, y, z byte) uint16 {
	if storage.bitsPerIndex == 0 {
		return 0
	}
	x, y, z = x&15, y&15, z&15
	index := (uint16(x) << 8) | (uint16(z) << 4) | uint16(y)
	var (
		uint32Offset uint16
		bitOffset    uint16
	)
	switch storage.bitsPerIndex {
	case 1:
		uint32Offset = index >> 5
		bitOffset = index & 31
	case 2:
		uint32Offset = index >> 4
		bitOffset = (index & 15) << 1
	case 3:
		uint32Offset = index / 10
		bitOffset = (index - uint32Offset*10) * 3
	case 4:
		uint32Offset = index >> 3
		bitOffset = (index & 7) << 2
	case 5:
		uint32Offset = index / 6
		bitOffset = (index - uint32Offset*6) * 5
	case 6:
		uint32Offset = index / 5
		bitOffset = (index - uint32Offset*5) * 6
	case 8:
		uint32Offset = index >> 2
		bitOffset = (index & 3) << 3
	case 16:
		uint32Offset = index >> 1
		bitOffset = (index & 1) << 4
	default:
		filled := storage.filledBitsPerIndex &^ sharedStorageFlag
		offset := index * storage.bitsPerIndex
		uint32Offset, bitOffset = offset/filled, offset%filled
	}

	w := *(*uint32)(unsafe.Pointer(uintptr(storage.indicesStart) + uintptr(uint32Offset<<2)))
	return uint16((w >> bitOffset) & storage.indexMask)
}

// setPaletteIndex sets the palette index at a given x, y and z to paletteIndex. This index should point
// to a value in the PalettedStorage's Palette.
func (storage *PalettedStorage) setPaletteIndex(x, y, z byte, i uint16) {
	if storage.bitsPerIndex == 0 {
		return
	}
	x, y, z = x&15, y&15, z&15
	index := (uint16(x) << 8) | (uint16(z) << 4) | uint16(y)
	var (
		uint32Offset uint16
		bitOffset    uint16
	)
	switch storage.bitsPerIndex {
	case 1:
		uint32Offset = index >> 5
		bitOffset = index & 31
	case 2:
		uint32Offset = index >> 4
		bitOffset = (index & 15) << 1
	case 3:
		uint32Offset = index / 10
		bitOffset = (index - uint32Offset*10) * 3
	case 4:
		uint32Offset = index >> 3
		bitOffset = (index & 7) << 2
	case 5:
		uint32Offset = index / 6
		bitOffset = (index - uint32Offset*6) * 5
	case 6:
		uint32Offset = index / 5
		bitOffset = (index - uint32Offset*5) * 6
	case 8:
		uint32Offset = index >> 2
		bitOffset = (index & 3) << 3
	case 16:
		uint32Offset = index >> 1
		bitOffset = (index & 1) << 4
	default:
		filled := storage.filledBitsPerIndex &^ sharedStorageFlag
		offset := index * storage.bitsPerIndex
		uint32Offset, bitOffset = offset/filled, offset%filled
	}

	ptr := (*uint32)(unsafe.Pointer(uintptr(storage.indicesStart) + uintptr(uint32Offset<<2)))
	*ptr = (*ptr &^ (storage.indexMask << bitOffset)) | (uint32(i) << bitOffset)
}

// resize changes the size of a PalettedStorage to newPaletteSize in place.
func (storage *PalettedStorage) resize(newPaletteSize paletteSize) {
	if newPaletteSize == paletteSize(storage.bitsPerIndex) {
		return // Don't resize if the size is already equal.
	}
	newIndices := make([]uint32, newPaletteSize.uint32s())
	if storage.bitsPerIndex != 0 && newPaletteSize != 0 {
		repackIndices(newIndices, uint16(newPaletteSize), storage.indices, storage.bitsPerIndex, nil)
	}
	storage.initIndices(newIndices)
}

// repackIndices sequentially unpacks 4096 indices from src (at srcBits per index),
// optionally remaps them through remap, and packs them into dst (at dstBits per index).
func repackIndices(dst []uint32, dstBits uint16, src []uint32, srcBits uint16, remap []uint16) {
	srcPerWord := uint32BitSize / int(srcBits)
	srcMask := (uint32(1) << srcBits) - 1
	dstPerWord := uint32BitSize / int(dstBits)
	outWordIdx, outCount := 0, 0
	var outVal uint32
	var outShift uint16
	remaining := 4096
	for _, w := range src {
		n := min(srcPerWord, remaining)
		for range n {
			v := uint16(w & srcMask)
			w >>= srcBits
			if remap != nil {
				v = remap[v]
			}
			outVal |= uint32(v) << outShift
			outShift += dstBits
			outCount++
			if outCount == dstPerWord {
				dst[outWordIdx] = outVal
				outWordIdx++
				outVal, outShift, outCount = 0, 0, 0
			}
		}
		remaining -= n
		if remaining == 0 {
			break
		}
	}
	if outCount > 0 {
		dst[outWordIdx] = outVal
	}
}
