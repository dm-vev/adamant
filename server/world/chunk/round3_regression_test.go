package chunk

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"
)

func TestDecodeDiskPaletteIntoBiomeMaxEntries(t *testing.T) {
	var buf bytes.Buffer
	const count = math.MaxInt16 + 2
	_ = binary.Write(&buf, binary.LittleEndian, uint32(count))
	// Provide enough bytes so the remaining-buffer check doesn't mask the MaxInt16+1 cap.
	buf.Write(make([]byte, count*4))

	p := &Palette{}
	err := decodeDiskPaletteInto(&buf, 16, BiomePaletteEncoding, p)
	if err == nil {
		t.Fatalf("expected error for biome paletteCount=%d exceeding MaxInt16+1", count)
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
