package chunk

import (
	"slices"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
)

func TestMarkUsedIndicesBoundsCheck(t *testing.T) {
	// 8-bit storage with shorter used slice must not panic on out-of-range index.
	used := make([]bool, 2)
	indices8 := make([]uint32, paletteSize(8).uint32s())
	indices8[0] = 0xfffefeff
	markUsedIndices(indices8, 8, used)

	// 16-bit storage with shorter used slice must not panic on out-of-range index.
	indices16 := make([]uint32, paletteSize(16).uint32s())
	indices16[0] = 0x12345678
	markUsedIndices(indices16, 16, used)
}

func TestFullPaletteCompactsBeforeAdd(t *testing.T) {
	fullValues := make([]uint32, 32768)
	for i := range fullValues {
		fullValues[i] = uint32(i + 1)
	}
	// Only index 0 is referenced by indices; indices 1..32767 are dead.
	makeFullSub := func() *SubChunk {
		vals := slices.Clone(fullValues)
		indices := make([]uint32, paletteSize(16).uint32s())
		storage := newPalettedStorageWithValues(indices, 16, vals)
		return &SubChunk{air: 1, storages: []*PalettedStorage{storage}}
	}

	// PalettedStorage.Set / addNew.
	sub := makeFullSub()
	const newRID = uint32(99999)
	sub.storages[0].Set(2, 3, 4, newRID)
	if got := sub.storages[0].At(2, 3, 4); got != newRID {
		t.Fatalf("Set on full palette got %d, want %d", got, newRID)
	}

	// SubChunk.Fill.
	subFill := makeFullSub()
	changed := subFill.Fill(0, 0, 0, 0, 0, 0, newRID)
	if changed != 1 {
		t.Fatalf("Fill changed = %d, want 1", changed)
	}
	if got := subFill.Block(0, 0, 0, 0); got != newRID {
		t.Fatalf("Fill block = %d, want %d", got, newRID)
	}

	// Chunk.LayerStorageWithTwoRuntimeIDs.
	c := New(testBlockRegistry{}, cube.Range{0, 15})
	c.sub[0] = makeFullSub()
	const ridA, ridB = uint32(88881), uint32(88882)
	st, idxA, idxB := c.LayerStorageWithTwoRuntimeIDs(0, 0, ridA, ridB)
	if st.palette.Value(idxA) != ridA || st.palette.Value(idxB) != ridB {
		t.Fatalf("LayerStorageWithTwoRuntimeIDs returned wrong palette entries: (%d->%d, %d->%d)", idxA, st.palette.Value(idxA), idxB, st.palette.Value(idxB))
	}
}

func TestPalettedStorageSetClearsAndAvoidsMissingStateEntries(t *testing.T) {
	const air = uint32(0)
	const stone = uint32(1)

	t.Run("same_rid_clears_missing_without_affecting_neighbour", func(t *testing.T) {
		st := emptyStorage(stone)
		st.missingStateEntries = map[uint16]missingStateEntry{
			0: {properties: []string{"half"}},
		}

		st.Set(1, 2, 3, stone)

		clearedIdx := st.paletteIndex(1, 2, 3)
		keptIdx := st.paletteIndex(0, 0, 0)
		if clearedIdx == keptIdx {
			t.Fatalf("expected Set to allocate metadata-free palette index, both cells at index %d", clearedIdx)
		}
		if _, hasMissing := st.missingStateEntries[clearedIdx]; hasMissing {
			t.Fatalf("cleared cell kept missingStateEntries entry at index %d", clearedIdx)
		}
		if _, hasMissing := st.missingStateEntries[keptIdx]; !hasMissing {
			t.Fatalf("neighbour cell lost missingStateEntries entry at index %d", keptIdx)
		}
	})

	t.Run("different_rid_avoids_target_with_missing_only", func(t *testing.T) {
		st := emptyStorage(air)
		idx, resize := st.palette.Add(stone)
		if resize {
			st.resize(st.palette.size)
		}
		st.missingStateEntries = map[uint16]missingStateEntry{
			uint16(idx): {properties: []string{"facing"}},
		}
		st.setPaletteIndex(0, 0, 0, uint16(idx))

		// New stone must use a palette entry without missing state metadata.
		st.Set(1, 0, 0, stone)

		gotIdx := st.paletteIndex(1, 0, 0)
		if gotIdx == uint16(idx) {
			t.Fatalf("Set adopted target palette index %d carrying missingStateEntries", idx)
		}
		if st.At(1, 0, 0) != stone {
			t.Fatalf("At(1,0,0) = %d, want %d", st.At(1, 0, 0), stone)
		}
		if _, hasMissing := st.missingStateEntries[gotIdx]; hasMissing {
			t.Fatalf("new cell unexpectedly has missingStateEntries at index %d", gotIdx)
		}
		if _, hasMissing := st.missingStateEntries[uint16(idx)]; !hasMissing {
			t.Fatalf("original cell lost missingStateEntries at index %d", idx)
		}
	})
}
