package chunk

import "testing"

func TestSubChunkCompactPreservesLayer0AndAirMetadata(t *testing.T) {
	const (
		air   = uint32(0)
		water = uint32(42)
	)

	// Empty layer 0 beneath non-empty layer 1 must not be dropped (would shift layer 1 into layer 0).
	sub := NewSubChunk(air)
	sub.SetBlock(1, 2, 3, 1, water)
	sub.compact()
	if len(sub.storages) != 2 {
		t.Fatalf("compact() len(storages) = %d, want 2", len(sub.storages))
	}
	if got := sub.Block(1, 2, 3, 0); got != air {
		t.Fatalf("layer 0 block = %d, want air (%d)", got, air)
	}
	if got := sub.Block(1, 2, 3, 1); got != water {
		t.Fatalf("layer 1 block = %d, want water (%d)", got, water)
	}

	// Trailing truly empty layer is still dropped.
	sub.SetBlock(1, 2, 3, 1, air)
	sub.compact()
	if len(sub.storages) != 0 {
		t.Fatalf("compact() after clearing layer 1 left %d storages, want 0", len(sub.storages))
	}

	// Air-only layer with stateID metadata (e.g. cave_air/void_air) must be preserved.
	caveSub := NewSubChunk(air)
	caveSub.Layer(0).SetStateID(0, 0, 0, 12345)
	caveSub.compact()
	if len(caveSub.storages) != 1 {
		t.Fatalf("compact() dropped air-only layer with stateIDs: len=%d, want 1", len(caveSub.storages))
	}
	if got := caveSub.Layer(0).StateID(0, 0, 0); got != 12345 {
		t.Fatalf("cave_air stateID = %d, want 12345", got)
	}
}

func TestSubChunkFillFullClearsMetadataOnUniformZeroBit(t *testing.T) {
	const air = uint32(0)
	const stone = uint32(1)

	t.Run("same_rid_clears_stateIDs_and_missing", func(t *testing.T) {
		sub := NewSubChunk(air)
		st := emptyStorage(stone)
		st.stateIDs = map[uint16]uint32{0: 99}
		st.missingStateEntries = map[uint16]missingStateEntry{0: {}}
		sub.storages = []*PalettedStorage{st}

		changed := sub.Fill(0, 0, 0, 15, 15, 15, stone)
		if changed != 4096 {
			t.Fatalf("Fill changed = %d, want 4096", changed)
		}
		if len(sub.storages) != 1 {
			t.Fatalf("len(storages) = %d, want 1", len(sub.storages))
		}
		if len(sub.storages[0].stateIDs) != 0 {
			t.Fatalf("stateIDs not cleared: %v", sub.storages[0].stateIDs)
		}
		if len(sub.storages[0].missingStateEntries) != 0 {
			t.Fatalf("missingStateEntries not cleared: %v", sub.storages[0].missingStateEntries)
		}
	})

	t.Run("air_clears_missing_only", func(t *testing.T) {
		sub := NewSubChunk(air)
		st := emptyStorage(air)
		st.missingStateEntries = map[uint16]missingStateEntry{0: {}}
		sub.storages = []*PalettedStorage{st}

		changed := sub.Fill(0, 0, 0, 15, 15, 15, air)
		if changed != 0 {
			t.Fatalf("Fill changed = %d, want 0", changed)
		}
		if len(sub.storages) != 0 {
			t.Fatalf("expected uniform air storage cleared, got len=%d", len(sub.storages))
		}
	})
}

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
