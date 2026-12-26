package chunk

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"slices"
	"sync"
	"unsafe"
)

var isLittleEndian = func() bool {
	var v uint16 = 1
	return *(*byte)(unsafe.Pointer(&v)) == 1
}()

func writeUint32sLE(buf *bytes.Buffer, indices []uint32) {
	if len(indices) == 0 {
		return
	}
	if isLittleEndian {
		b := unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(indices))), len(indices)*4)
		_, _ = buf.Write(b)
		return
	}
	buf.Grow(len(indices) * 4)
	var chunkBuf [512]byte
	for len(indices) != 0 {
		n := min(len(indices), len(chunkBuf)/4)
		for i, v := range indices[:n] {
			chunkBuf[i*4] = byte(v)
			chunkBuf[i*4+1] = byte(v >> 8)
			chunkBuf[i*4+2] = byte(v >> 16)
			chunkBuf[i*4+3] = byte(v >> 24)
		}
		_, _ = buf.Write(chunkBuf[:n*4])
		indices = indices[n:]
	}
}

const (
	// SubChunkVersion is the current version of the written sub chunks, specifying the format they are
	// written on disk and over network.
	SubChunkVersion = 9
	// CurrentBlockVersion is the block-state encoding version observed in persisted palettes
	// from BDS 1.26.52.3. It is distinct from the game/protocol version.
	CurrentBlockVersion int32 = 18168865
)

var (
	// pool is used to pool byte buffers used for encoding chunks.
	pool = sync.Pool{
		New: func() any {
			return bytes.NewBuffer(make([]byte, 0, 16<<10))
		},
	}
	emptySubChunkPayloads [256][3]byte
)

func init() {
	for i := range emptySubChunkPayloads {
		emptySubChunkPayloads[i] = [3]byte{SubChunkVersion, 0, uint8(i)}
	}
}

func putEncodeBuf(buf *bytes.Buffer) {
	if buf.Cap() <= 128<<10 {
		buf.Reset()
		pool.Put(buf)
	}
}

type (
	// SerialisedData holds the serialised data of a chunk. It consists of the chunk's block data itself, a height
	// map, the biomes and entities and block entities.
	SerialisedData struct {
		// sub holds the data of the serialised sub chunks in a chunk. Sub chunks that are empty or that otherwise
		// don't exist are represented as an empty slice (or technically, nil).
		SubChunks [][]byte
		// Biomes is the biome data of the chunk, which is composed of a biome storage for each sub-chunk.
		Biomes []byte
	}
	// blockEntry represents a block as found in a disk save of a world.
	blockEntry struct {
		Name    string         `nbt:"name"`
		State   map[string]any `nbt:"states"`
		Version int32          `nbt:"version"`
	}
)

// Encode encodes Chunk to an intermediate representation SerialisedData, in the Encoding passed.
func Encode(c *Chunk, e Encoding) SerialisedData {
	d := SerialisedData{SubChunks: make([][]byte, len(c.sub))}
	buf := pool.Get().(*bytes.Buffer)
	defer putEncodeBuf(buf)

	var offsetsBuf [32][2]int
	offsets := offsetsBuf[:0]
	if len(c.sub) > len(offsetsBuf) {
		offsets = make([][2]int, 0, len(c.sub))
	}
	var cache *diskCodecCache
	if e.network() == 0 {
		cache = diskCodecCacheFor(c.br)
	}
	for i, s := range c.sub {
		y := uint8(i + (c.r[0] >> 4))
		if len(s.storages) == 0 {
			d.SubChunks[i] = emptySubChunkPayloads[y][:]
			offsets = append(offsets, [2]int{-1, -1})
			continue
		}
		start := buf.Len()
		encodeSubChunkTo(buf, c, s, y, e, cache)
		offsets = append(offsets, [2]int{start, buf.Len()})
	}
	if buf.Len() > 0 {
		blob := slices.Clone(buf.Bytes())
		for i, off := range offsets {
			if off[0] >= 0 {
				d.SubChunks[i] = blob[off[0]:off[1]:off[1]]
			}
		}
	}

	buf.Reset()
	encodeBiomesTo(buf, c, e)
	d.Biomes = slices.Clone(buf.Bytes())
	return d
}

// EncodeSubChunk encodes a sub-chunk from a chunk into bytes, in the Encoding passed.
func EncodeSubChunk(c *Chunk, e Encoding, ind int) []byte {
	s := c.sub[ind]
	y := uint8(ind + (c.r[0] >> 4))
	if len(s.storages) == 0 {
		return emptySubChunkPayloads[y][:]
	}
	buf := pool.Get().(*bytes.Buffer)
	defer putEncodeBuf(buf)

	var cache *diskCodecCache
	if e.network() == 0 {
		cache = diskCodecCacheFor(c.br)
	}
	encodeSubChunkTo(buf, c, s, y, e, cache)
	return slices.Clone(buf.Bytes())
}

func encodeSubChunkTo(buf *bytes.Buffer, c *Chunk, s *SubChunk, y uint8, e Encoding, cache *diskCodecCache) {
	if len(s.storages) > 255 {
		panic(fmt.Sprintf("encode sub-chunk: storage count %d exceeds maximum 255", len(s.storages)))
	}
	_ = buf.WriteByte(SubChunkVersion)
	_ = buf.WriteByte(byte(len(s.storages)))
	_ = buf.WriteByte(y)
	_, isDisk := e.(diskEncoding)
	for _, storage := range s.storages {
		if isDisk && len(storage.missingStateEntries) == 0 && len(storage.stateIDs) == 0 {
			encodeDiskBlockStorage(buf, storage, c.br, cache)
			continue
		}
		pe := paletteEncoding(BlockPaletteEncoding{Blocks: c.br})
		if e.network() == 0 && (len(storage.missingStateEntries) != 0 || len(storage.stateIDs) != 0) {
			pe = blockPaletteMigrationEncoding{
				BlockPaletteEncoding: BlockPaletteEncoding{Blocks: c.br},
				migration:            &paletteStateMigration{entries: storage.missingStateEntries, cache: cache},
				stateIDs:             storage.stateIDs,
			}
		}
		encodePalettedStorage(buf, storage, nil, e, pe)
	}
}

func encodeDiskBlockStorage(buf *bytes.Buffer, storage *PalettedStorage, br BlockRegistry, cache *diskCodecCache) {
	_ = buf.WriteByte(byte(storage.bitsPerIndex << 1))
	writeUint32sLE(buf, storage.indices)
	p := storage.palette
	if p.size != 0 {
		var b [4]byte
		binary.LittleEndian.PutUint32(b[:], uint32(len(p.values)))
		_, _ = buf.Write(b[:])
	}
	for _, v := range p.values {
		writeCachedBlockEntry(buf, br, cache, v)
	}
}

// EncodeBiomes encodes the biomes of a chunk into bytes, in the Encoding passed.
func EncodeBiomes(c *Chunk, e Encoding) []byte {
	buf := pool.Get().(*bytes.Buffer)
	defer putEncodeBuf(buf)

	encodeBiomesTo(buf, c, e)
	return slices.Clone(buf.Bytes())
}

func encodeBiomesTo(buf *bytes.Buffer, c *Chunk, e Encoding) {
	var previous *PalettedStorage
	for _, b := range c.biomes {
		encodePalettedStorage(buf, b, previous, e, BiomePaletteEncoding)
		previous = b
	}
}

// encodePalettedStorage encodes a PalettedStorage into a bytes.Buffer. The Encoding passed is used to write the Palette
// of the PalettedStorage.
func encodePalettedStorage(buf *bytes.Buffer, storage, previous *PalettedStorage, e Encoding, pe paletteEncoding) {
	if storage.Equal(previous) {
		_ = buf.WriteByte(0x7f<<1 | e.network())
		return
	}
	_ = buf.WriteByte(byte(storage.bitsPerIndex<<1) | e.network())
	writeUint32sLE(buf, storage.indices)

	e.encodePalette(buf, storage.palette, pe)
}
