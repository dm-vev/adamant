package chunk

import (
	"bytes"
	"encoding/binary"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/block/cube"
)

type testBlockRegistry struct {
	air uint32
}

func (r testBlockRegistry) StateToRuntimeID(name string, _ map[string]any) (uint32, bool) {
	switch name {
	case "minecraft:air":
		return 0, true
	case "minecraft:stone":
		return 1, true
	default:
		return 0, false
	}
}

func (r testBlockRegistry) RuntimeIDToState(rid uint32) (string, map[string]any, bool) {
	switch rid {
	case 0:
		return "minecraft:air", nil, true
	case 1:
		return "minecraft:stone", nil, true
	default:
		return "", nil, false
	}
}

func (r testBlockRegistry) AirRuntimeID() uint32              { return r.air }
func (r testBlockRegistry) LightBlock(uint32) uint8           { return 0 }
func (r testBlockRegistry) FilteringBlock(uint32) uint8       { return 0 }
func (r testBlockRegistry) BlockCount() int                   { return 2 }
func (r testBlockRegistry) RandomTickBlock(uint32) bool       { return false }
func (r testBlockRegistry) NBTBlock(uint32) bool              { return false }
func (r testBlockRegistry) LiquidDisplacingBlock(uint32) bool { return false }
func (r testBlockRegistry) LiquidBlock(uint32) bool           { return false }

func encodeBlockNBT(t *testing.T, name string) []byte {
	t.Helper()
	var buf bytes.Buffer
	entry := blockEntry{Name: name, State: map[string]any{}, Version: CurrentBlockVersion}
	if err := nbt.NewEncoderWithEncoding(&buf, nbt.LittleEndian).Encode(entry); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func buildSubChunkV1(bits byte, indices []uint32, paletteCount uint32, writeCount bool, paletteBytes []byte) []byte {
	var buf bytes.Buffer
	buf.WriteByte(1) // version 1
	buf.WriteByte(bits << 1)
	for _, w := range indices {
		_ = binary.Write(&buf, binary.LittleEndian, w)
	}
	if writeCount {
		_ = binary.Write(&buf, binary.LittleEndian, paletteCount)
	}
	buf.Write(paletteBytes)
	return buf.Bytes()
}

func TestDecodeDiskBlockStorageRejectsCorruptPaletteCount(t *testing.T) {
	br := testBlockRegistry{}
	r := cube.Range{0, 15}
	airNBT := encodeBlockNBT(t, "minecraft:air")

	tests := []struct {
		name         string
		size         paletteSize
		paletteCount uint32
		extra        []byte
	}{
		{name: "zero_1bit", size: 1, paletteCount: 0},
		{name: "exceeds_1_shift_size_1bit", size: 1, paletteCount: 3, extra: bytes.Repeat(airNBT, 3)},
		{name: "exceeds_1_shift_size_2bit", size: 2, paletteCount: 5, extra: bytes.Repeat(airNBT, 5)},
		{name: "exceeds_maxint16_plus_1_16bit", size: 16, paletteCount: math.MaxInt16 + 2},
		{name: "exceeds_remaining_bytes_8bit", size: 8, paletteCount: 256, extra: airNBT},
		{name: "huge_count_oom_guard_16bit", size: 16, paletteCount: 0xffffffff},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			indices := make([]uint32, tc.size.uint32s())
			sub := buildSubChunkV1(byte(tc.size), indices, tc.paletteCount, true, tc.extra)
			_, err := DiskDecode(br, SerialisedData{SubChunks: [][]byte{sub}}, r)
			if err == nil {
				t.Fatalf("expected error for corrupt paletteCount=%d (size=%d)", tc.paletteCount, tc.size)
			}
		})
	}
}

func TestDecodeDiskPaletteIntoRejectsCorruptPaletteCount(t *testing.T) {
	tests := []struct {
		name  string
		size  paletteSize
		enc   paletteEncoding
		count uint32
		extra []byte
	}{
		{name: "biome_zero", size: 1, enc: BiomePaletteEncoding, count: 0},
		{name: "biome_exceeds_1_shift_size", size: 1, enc: BiomePaletteEncoding, count: 3, extra: make([]byte, 12)},
		{name: "biome_exceeds_remaining_bytes", size: 8, enc: BiomePaletteEncoding, count: 256, extra: make([]byte, 4)},
		{name: "block_exceeds_maxint16_plus_1", size: 16, enc: BlockPaletteEncoding{Blocks: testBlockRegistry{}}, count: math.MaxInt16 + 2},
		{name: "block_exceeds_remaining_bytes", size: 4, enc: BlockPaletteEncoding{Blocks: testBlockRegistry{}}, count: 16, extra: make([]byte, 8)},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			_ = binary.Write(&buf, binary.LittleEndian, tc.count)
			buf.Write(tc.extra)
			var p Palette
			if err := decodeDiskPaletteInto(&buf, tc.size, tc.enc, &p); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestDecodeDiskBlockStorageRejects0x7f(t *testing.T) {
	br := testBlockRegistry{}
	r := cube.Range{0, 15}

	// Version 1 subchunk with 0x7f repeat-previous flag.
	v1 := []byte{1, 0x7f << 1}
	if _, err := DiskDecode(br, SerialisedData{SubChunks: [][]byte{v1}}, r); err == nil {
		t.Fatal("expected error for blockSize == 0x7f in v1 subchunk")
	}

	// Version 8 subchunk with 1 layer having 0x7f flag.
	v8 := []byte{8, 1, 0x7f << 1}
	if _, err := DiskDecode(br, SerialisedData{SubChunks: [][]byte{v8}}, r); err == nil {
		t.Fatal("expected error for blockSize == 0x7f in v8 subchunk")
	}

	// Direct call to decodeDiskBlockStorage must return error, not (nil, nil).
	buf := bytes.NewBuffer([]byte{0x7f << 1})
	if st, err := decodeDiskBlockStorage(buf, br, nil); err == nil || st != nil {
		t.Fatalf("decodeDiskBlockStorage(0x7f) = (%v, %v), want (nil, err)", st, err)
	}
}

func TestDecodeRejectsOutOfRangePaletteIndices(t *testing.T) {
	br := testBlockRegistry{}
	r := cube.Range{0, 15}
	airNBT := encodeBlockNBT(t, "minecraft:air")
	stoneNBT := encodeBlockNBT(t, "minecraft:stone")
	twoEntries := append(append([]byte(nil), airNBT...), stoneNBT...)

	tests := []struct {
		name    string
		size    paletteSize
		count   uint32
		entries []byte
		corrupt uint32
	}{
		{name: "1bit_index_1_with_len_1", size: 1, count: 1, entries: airNBT, corrupt: 1},
		{name: "2bit_index_3_with_len_2", size: 2, count: 2, entries: twoEntries, corrupt: 3},
		{name: "8bit_index_255_with_len_2", size: 8, count: 2, entries: twoEntries, corrupt: 255},
		{name: "16bit_index_2_with_len_2", size: 16, count: 2, entries: twoEntries, corrupt: 2},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			indices := make([]uint32, tc.size.uint32s())
			indices[len(indices)-1] = tc.corrupt
			// For 16-bit and 8-bit, ensure the corrupt index falls in the first 4096 entries.
			indices[0] = tc.corrupt
			sub := buildSubChunkV1(byte(tc.size), indices, tc.count, true, tc.entries)
			if _, err := DiskDecode(br, SerialisedData{SubChunks: [][]byte{sub}}, r); err == nil {
				t.Fatalf("expected error for out-of-range palette index in %s", tc.name)
			}
		})
	}

	// Biome decoding must also reject out-of-range packed palette indices.
	var biomeBuf bytes.Buffer
	biomeBuf.WriteByte(2 << 1)
	bIndices := make([]uint32, paletteSize(2).uint32s())
	bIndices[0] = 3 // palette len is 1
	for _, w := range bIndices {
		_ = binary.Write(&biomeBuf, binary.LittleEndian, w)
	}
	_ = binary.Write(&biomeBuf, binary.LittleEndian, uint32(1))
	_ = binary.Write(&biomeBuf, binary.LittleEndian, uint32(0))
	if _, err := DiskDecode(br, SerialisedData{Biomes: biomeBuf.Bytes()}, r); err == nil {
		t.Fatal("expected error for out-of-range biome palette index")
	}
}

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

func TestDiskDecodeRejectsOutOfBoundsSubChunkIndex(t *testing.T) {
	br := testBlockRegistry{}
	r := cube.Range{0, 15} // 1 subchunk
	airNBT := encodeBlockNBT(t, "minecraft:air")
	validSub := buildSubChunkV1(0, nil, 1, false, airNBT)

	subs := make([][]byte, 257)
	subs[256] = validSub
	if _, err := DiskDecode(br, SerialisedData{SubChunks: subs}, r); err == nil {
		t.Fatal("expected error for sub-chunk index 256 (wraps uint8)")
	}
}

func TestEncodeSubChunkToGuardsStorageCount(t *testing.T) {
	br := testBlockRegistry{}
	c := New(br, cube.Range{0, 15})
	s := &SubChunk{storages: make([]*PalettedStorage, 256)}
	for i := range s.storages {
		s.storages[i] = emptyStorage(0)
	}
	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("expected panic when len(s.storages) > 255")
		}
		if msg, ok := r.(string); !ok || !strings.Contains(msg, "255") {
			t.Fatalf("unexpected panic value: %v", r)
		}
	}()
	var buf bytes.Buffer
	encodeSubChunkTo(&buf, c, s, 0, DiskEncoding, nil)
}

func TestLightAreaRejectsEmptySlice(t *testing.T) {
	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("expected panic for empty LightArea slice")
		}
		if r != "area must have a square chunk area" {
			t.Fatalf("unexpected panic value: %v", r)
		}
	}()
	LightArea(nil, 0, 0)
}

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
