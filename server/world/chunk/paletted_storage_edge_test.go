package chunk

import (
	"math"
	"slices"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
)

// Check the wire layout independently of paletteIndex and repackIndices.
// Each resize must preserve all previously written cells, including cell 4095.
func TestPalettedStorageGrowthAndPacking(t *testing.T) {
	s := emptyStorage(0)
	var want [4096]uint32
	count := 1
	for _, step := range []struct {
		width uint16
		count int
	}{{0, 1}, {1, 2}, {2, 4}, {3, 8}, {4, 16}, {5, 32}, {6, 64}, {8, 256}, {16, 513}} {
		for ; count < step.count; count++ {
			i := 4096 - count
			s.Set(byte(i>>8), byte(i), byte(i>>4), uint32(count))
			want[i] = uint32(count)
		}
		words, width := s.Indices()
		if width != step.width {
			t.Fatalf("palette length %d: width %d, want %d", count, width, step.width)
		}
		var packed []uint32
		if width != 0 {
			perWord := 32 / int(width)
			packed = make([]uint32, (4096+perWord-1)/perWord)
			for i, v := range want {
				packed[i/perWord] |= v << (i % perWord * int(width))
			}
		}
		if !slices.Equal(words, packed) {
			t.Fatalf("wrong %d-bit wire layout", width)
		}
		for i, v := range want {
			if got := s.At(byte(i>>8)|0xf0, byte(i), byte(i>>4)); got != v {
				t.Fatalf("%d bits, cell %d = %d, want %d", width, i, got, v)
			}
		}
	}
	s.SetStateID(15, 15, 15, 41)
	clone := s.Clone()
	for i := 1; i < 4095; i++ {
		clone.Set(byte(i>>8), byte(i), byte(i>>4), 0)
	}
	clone.compact()
	if clone.bitsPerIndex != 1 || clone.At(15, 15, 15) != 1 || clone.StateID(15, 15, 15) != 41 {
		t.Fatal("compaction lost the final cell or its canonical state")
	}
	clone.Set(15, 15, 15, 0)
	clone.compact()
	if clone.bitsPerIndex != 0 || len(clone.indices) != 0 || len(clone.stateIDs) != 0 {
		t.Fatal("uniform storage kept words or stale metadata")
	}
	if s.At(15, 14, 15) != 2 || s.StateID(15, 15, 15) != 41 || s.bitsPerIndex != 16 {
		t.Fatal("changing clone affected source")
	}
}

func TestPaddedPaletteIgnoresUnusedBits(t *testing.T) {
	for _, width := range []paletteSize{3, 5, 6} {
		words := make([]uint32, width.uint32s())
		perWord := 32 / int(width)
		for i := range words {
			cells := min(perWord, 4096-i*perWord)
			words[i] = uint32(math.MaxUint32) << (cells * int(width))
		}
		// Keep just the final cell at index 1. Every padding bit is set.
		words[len(words)-1] |= 1 << (4095 % perWord * int(width))
		if err := validatePaletteIndices(words, uint16(width), 2); err != nil {
			t.Fatal(err)
		}
		values := make([]uint32, 1<<width)
		values[1] = 17
		s := newPalettedStorageWithValues(words, width, values)
		s.compact()
		if s.bitsPerIndex != 1 || s.At(15, 15, 15) != 17 || s.At(15, 14, 15) != 0 {
			t.Fatalf("%d-bit padding influenced compaction", width)
		}
		words[len(words)-1] |= 2 << (4095 % perWord * int(width))
		if validatePaletteIndices(words, uint16(width), 2) == nil {
			t.Fatalf("%d-bit invalid last index accepted", width)
		}
	}
}

func TestSetPaletteIndexRejectsInvalidIndex(t *testing.T) {
	for _, width := range []paletteSize{0, 1, 3, 16} {
		values := make([]uint32, min(1<<width, 3))
		s := newPalettedStorageWithValues(make([]uint32, width.uint32s()), width, values)
		for _, index := range []uint16{uint16(len(values)), math.MaxUint16} {
			s.SetPaletteIndex(0, 0, 0, index)
			if len(s.indices) > 0 && s.indices[0] != 0 {
				t.Errorf("%d-bit invalid index %d changed first word to %#x", width, index, s.indices[0])
			}
		}
	}
	s := emptyStorage(3)
	s.SetStateID(0, 0, 0, 99)
	s.SetPaletteIndex(0, 0, 0, math.MaxUint16)
	if s.StateID(0, 0, 0) != 99 {
		t.Fatal("invalid write removed metadata")
	}
}

func TestLayerStorageEqualRuntimeIDs(t *testing.T) {
	c := New(testBlockRegistry{}, cube.Range{-16, 15})
	for _, y := range []int16{-16, 15} {
		if y == 15 {
			c.SubChunk(y).Layer(0)
		}
		s, a, b := c.LayerStorageWithTwoRuntimeIDs(y, 0, 1, 1)
		if a != b || s.Palette().Len() != 2 || s.Palette().Value(a) != 1 {
			t.Errorf("y %d: got indices %d and %d with %d entries", y, a, b, s.Palette().Len())
		}
	}
}

func TestCompactUniformLastPaletteEntry(t *testing.T) {
	for _, width := range []paletteSize{1, 2, 3, 4, 5, 6, 8, 16} {
		n := min(1<<width, 1<<15)
		values := make([]uint32, n)
		values[n-1] = 7
		s := newPalettedStorageWithValues(make([]uint32, width.uint32s()), width, values)
		for i := range 4096 {
			s.SetPaletteIndex(byte(i>>8), byte(i), byte(i>>4), uint16(n-1))
		}
		s.stateIDs = map[uint16]uint32{0: 9, uint16(n - 1): 11}
		s.compact()
		if s.bitsPerIndex != 0 || s.palette.Len() != 1 || s.At(0, 0, 0) != 7 || s.StateID(15, 15, 15) != 11 || len(s.stateIDs) != 1 {
			t.Fatalf("%d-bit uniform compaction did not remap the last entry", width)
		}
	}
}

func TestCompactAfterPaletteOutgrowsStorage(t *testing.T) {
	s := emptyStorage(0)
	s.Set(0, 1, 0, 1)
	for i := uint32(2); i <= 64; i++ {
		s.Palette().Add(i)
	}
	// A valid index wider than the packed width safely grows the storage instead of corrupting cells.
	s.SetPaletteIndex(0, 0, 0, 3)
	s.compact()
	if s.bitsPerIndex != 2 || s.Palette().Len() != 3 || s.At(0, 0, 0) != 3 || s.At(0, 1, 0) != 1 {
		t.Fatalf("unexpected compacted state: bits=%d len=%d at(0,0,0)=%d at(0,1,0)=%d", s.bitsPerIndex, s.Palette().Len(), s.At(0, 0, 0), s.At(0, 1, 0))
	}
}
