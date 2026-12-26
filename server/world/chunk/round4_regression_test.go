package chunk

import "testing"

func TestSubChunkPartialFillClearsMissingStateOnUniformZeroBit(t *testing.T) {
	const air = uint32(0)
	const stone = uint32(1)

	sub := NewSubChunk(air)
	st := emptyStorage(stone)
	st.missingStateEntries = map[uint16]missingStateEntry{
		0: {properties: []string{"facing"}},
	}
	sub.storages = []*PalettedStorage{st}

	sub.Fill(1, 1, 1, 2, 2, 2, stone)

	layer0 := sub.storages[0]
	for x := byte(0); x < 4; x++ {
		for y := byte(0); y < 4; y++ {
			for z := byte(0); z < 4; z++ {
				if layer0.At(x, y, z) != stone {
					t.Fatalf("At(%d,%d,%d) = %d, want %d", x, y, z, layer0.At(x, y, z), stone)
				}
				idx := layer0.paletteIndex(x, y, z)
				_, hasMissing := layer0.missingStateEntries[idx]
				inside := x >= 1 && x <= 2 && y >= 1 && y <= 2 && z >= 1 && z <= 2
				if inside && hasMissing {
					t.Fatalf("inside cell (%d,%d,%d) kept missingStateEntries on palette index %d", x, y, z, idx)
				}
				if !inside && !hasMissing {
					t.Fatalf("outside cell (%d,%d,%d) lost missingStateEntries on palette index %d", x, y, z, idx)
				}
			}
		}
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

		// Set (1, 0, 0) from clean air to stone: must NOT adopt index idx with missingStateEntries.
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
