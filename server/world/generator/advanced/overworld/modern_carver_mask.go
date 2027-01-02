package overworld

import (
	"math/bits"
	"sync"

	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
)

// A carvingMask stores contiguous Y spans in x,z column order. Its storage
// includes both bounds, even though ellipsoids exclude the lower bound.
type carvingMask struct {
	minY   int32
	height int32
	bits   []uint64
}

func newCarvingMask(minY, maxY int32) *carvingMask {
	if minY > maxY {
		return &carvingMask{minY: minY}
	}
	height := maxY - minY + 1
	bitCount := int(256 * height)
	return &carvingMask{minY: minY, height: height, bits: make([]uint64, (bitCount+63)/64)}
}

var carvingMaskPool = sync.Pool{New: func() any { return &carvingMask{} }}

func acquireCarvingMask(minY, maxY int32) *carvingMask {
	m := carvingMaskPool.Get().(*carvingMask)
	if minY > maxY {
		m.bits = m.bits[:0]
		m.minY = minY
		m.height = 0
		return m
	}
	height := maxY - minY + 1
	words := (int(256*height) + 63) / 64
	if cap(m.bits) < words {
		m.bits = make([]uint64, words)
	} else {
		m.bits = m.bits[:words]
		clear(m.bits)
	}
	m.minY = minY
	m.height = height
	return m
}

func releaseCarvingMask(m *carvingMask) {
	carvingMaskPool.Put(m)
}

func (m *carvingMask) set(x, y, z int32) {
	index := int(y-m.minY) + int(z+(x<<4))*int(m.height)
	m.bits[index>>6] |= uint64(1) << uint(index&63)
}

func (m *carvingMask) nextSetBit(start int) int {
	wordIndex := start >> 6
	if wordIndex >= len(m.bits) {
		return -1
	}
	word := m.bits[wordIndex] & (^uint64(0) << uint(start&63))
	for {
		if word != 0 {
			return wordIndex*64 + bits.TrailingZeros64(word)
		}
		wordIndex++
		if wordIndex >= len(m.bits) {
			return -1
		}
		word = m.bits[wordIndex]
	}
}

func (m *carvingMask) nextClearBit(start int) int {
	wordIndex := start >> 6
	if wordIndex >= len(m.bits) {
		return len(m.bits) * 64
	}
	word := ^m.bits[wordIndex] & (^uint64(0) << uint(start&63))
	for {
		if word != 0 {
			return wordIndex*64 + bits.TrailingZeros64(word)
		}
		wordIndex++
		if wordIndex >= len(m.bits) {
			return len(m.bits) * 64
		}
		word = ^m.bits[wordIndex]
	}
}

func (m *carvingMask) apply(pos world.ChunkPos, c *chunk.Chunk, aquifer ModernCarverAquifer, result *world.GenerationResult) {
	nativeAquifer, useFast := aquifer.(modernCarverFluid)
	useFast = useFast && c.BlockRegistry() == world.DefaultBlockRegistry
	for start := m.nextSetBit(0); start >= 0; {
		end := m.nextClearBit(start) - 1
		startColumn, endColumn := start/int(m.height), end/int(m.height)
		for column := startColumn; column <= endColumn; column++ {
			x, z := int32(column>>4&15), int32(column&15)
			base := column * int(m.height)
			bottom := int32(maxInt(start-base, 0)) + m.minY
			top := int32(minInt(end-base, int(m.height)-1)) + m.minY
			if useFast {
				m.applySpanNative(pos, c, x, z, bottom, top, nativeAquifer, result)
			} else {
				m.applySpan(pos, c, x, z, bottom, top, aquifer, result)
			}
		}
		start = m.nextSetBit(end + 1)
	}
}
