package chunk

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"slices"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
)

func TestDiskSubChunkVersionOffsets(t *testing.T) {
	r := cube.Range{-64, 31}
	br := testBlockRegistry{}
	c := New(br, r)
	c.SetBlock(15, -17, 15, 0, 1)
	encoded := EncodeSubChunk(c, DiskEncoding, 2)
	if !bytes.Equal(encoded[:3], []byte{9, 1, 0xfe}) {
		t.Fatalf("version, count and signed Y = %x", encoded[:3])
	}
	for _, tc := range []struct {
		version byte
		header  []byte
		wantY   int16
	}{
		{1, []byte{1}, -49},
		{8, []byte{8, 1}, -49},
		{9, []byte{9, 1, 0xfe}, -17},
		{9, []byte{9, 1, 0xfc}, -49},
		{9, []byte{9, 1, 1}, 31},
	} {
		// Supply the payload at index zero. Only version 9 overrides its slot.
		data := SerialisedData{SubChunks: [][]byte{append(tc.header, encoded[3:]...)}}
		got, err := DiskDecode(br, data, r)
		if err != nil {
			t.Fatalf("header %x: %v", tc.header, err)
		}
		if got.Block(15, tc.wantY, 15, 0) != 1 || got.HighestBlock(15, 15) != tc.wantY {
			t.Errorf("version %d: block at %d, want %d", tc.version, got.HighestBlock(15, 15), tc.wantY)
		}
	}
	for _, bad := range [][]byte{{0}, {7}, {10}, {8}, {9}, {9, 1}, {9, 0, 0xfb}, {9, 0, 2},
		append([]byte{9, 1, 0xfb}, encoded[3:]...), append([]byte{9, 1, 2}, encoded[3:]...)} {
		if _, err := DiskDecode(br, SerialisedData{SubChunks: [][]byte{bad}}, r); err == nil {
			t.Errorf("accepted invalid subchunk header %x", bad[:min(len(bad), 3)])
		}
	}
}

func TestDiskDecodeTruncatedStorage(t *testing.T) {
	br := testBlockRegistry{}
	r := cube.Range{-16, 15}
	c := New(br, r)
	c.SetBlock(15, -1, 15, 0, 1)
	c.SetBiome(15, -1, 15, 0x87654321)
	data := Encode(c, DiskEncoding)
	got, err := DiskDecode(br, data, r)
	if err != nil {
		t.Fatal(err)
	}
	if got.Block(15, -1, 15, 0) != 1 || got.Biome(15, -1, 15) != 0x87654321 {
		t.Fatal("complete payload lost the last cell")
	}
	// A zero-length slice represents an absent section. Check every non-empty
	// prefix, including the cached NBT entry and the final uniform biome.
	sub := data.SubChunks[0]
	for n := 1; n < len(sub); n++ {
		if _, err := DiskDecode(br, SerialisedData{SubChunks: [][]byte{sub[:n]}}, r); err == nil {
			t.Fatalf("accepted %d of %d subchunk bytes", n, len(sub))
		}
	}
	for n := 1; n < len(data.Biomes); n++ {
		if _, err := DiskDecode(br, SerialisedData{Biomes: data.Biomes[:n]}, r); err == nil {
			t.Fatalf("accepted %d of %d biome bytes", n, len(data.Biomes))
		}
	}
	if _, err := DiskDecode(br, SerialisedData{Biomes: []byte{0xfe, 0xfe}}, r); err == nil {
		t.Fatal("accepted repeat flag before first biome")
	}
}

func TestDiskBiomePaletteLittleEndian(t *testing.T) {
	values := []uint32{0x01020304, 0x89abcdef, 0xffffffff}
	want := []byte{3, 0, 0, 0, 4, 3, 2, 1, 0xef, 0xcd, 0xab, 0x89, 0xff, 0xff, 0xff, 0xff}
	var buf bytes.Buffer
	DiskEncoding.encodePalette(&buf, newPalette(2, values), BiomePaletteEncoding)
	if !bytes.Equal(buf.Bytes(), want) {
		t.Fatalf("encoded biome palette %x, want %x", buf.Bytes(), want)
	}
	buf.WriteByte(0xfe)
	p, err := DiskEncoding.decodePalette(&buf, 2, BiomePaletteEncoding)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.values, values) || !bytes.Equal(buf.Bytes(), []byte{0xfe}) {
		t.Fatalf("decoded %x, leftover bytes %x", p.values, buf.Bytes())
	}
}

// wireTestEncoding exercises the package's generic network flags, packed
// indices and repeat markers. The Bedrock session maps IDs to hashes outside
// this package. Use synthetic IDs directly as the signed varint payloads.
type wireTestEncoding struct{}

func (wireTestEncoding) network() byte { return 1 }

func (wireTestEncoding) encodePalette(buf *bytes.Buffer, p *Palette, _ paletteEncoding) {
	if p.size != 0 {
		buf.Write(binary.AppendVarint(nil, int64(p.Len())))
	}
	for _, v := range p.values {
		buf.Write(binary.AppendVarint(nil, int64(int32(v))))
	}
}

func (wireTestEncoding) decodePalette(buf *bytes.Buffer, size paletteSize, _ paletteEncoding) (*Palette, error) {
	n := int64(1)
	if size != 0 {
		var err error
		n, err = binary.ReadVarint(buf)
		if err != nil || n <= 0 || n > 1<<size {
			return nil, fmt.Errorf("bad test palette count %d", n)
		}
	}
	values := make([]uint32, n)
	for i := range values {
		v, err := binary.ReadVarint(buf)
		if err != nil {
			return nil, err
		}
		values[i] = uint32(v)
	}
	return newPalette(size, values), nil
}

func TestNetworkStorageFraming(t *testing.T) {
	e := wireTestEncoding{}
	c := New(testBlockRegistry{}, cube.Range{-16, 15})
	c.SetBlock(15, -1, 15, 0, 1)
	c.SetStateID(15, -1, 15, 42)
	var grid [256]uint32
	for i := range grid {
		grid[i] = 300
	}
	c.FillBiomes2D(grid[:])
	data := Encode(c, e)
	sub := data.SubChunks[0]
	if !bytes.Equal(sub[:4], []byte{9, 1, 0xff, 5}) || !bytes.Equal(sub[len(sub)-4:], []byte{6, 0, 2, 2}) {
		t.Fatalf("unexpected header %x or palette %x", sub[:4], sub[len(sub)-4:])
	}
	if !bytes.Equal(data.Biomes, []byte{1, 0xd8, 4, 0xff}) {
		t.Fatalf("unexpected uniform biome or repeat flag %x", data.Biomes)
	}
	got := New(c.br, c.r)
	index := byte(1)
	buf := bytes.NewBuffer(sub)
	if err := decodeSubChunkInto(buf, got, &index, e); err != nil {
		t.Fatal(err)
	}
	if buf.Len() != 0 || index != 0 || got.Block(15, -1, 15, 0) != 1 || got.StateID(15, -1, 15) != 0 {
		t.Fatal("network storage lost block data or retained disk metadata")
	}
	if err := decodeBiomes(bytes.NewBuffer(data.Biomes), got, e); err != nil {
		t.Fatal(err)
	}
	got.SetBiome(0, 0, 0, 2)
	if got.Biome(0, -16, 0) != 300 || got.Biome(0, 0, 0) != 2 {
		t.Fatal("repeated network biome did not detach on write")
	}
}
