package session

import (
	"encoding/binary"
	"math/bits"
	"slices"
	"sync"
	"unsafe"

	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
)

// hostLittleEndian reports whether the CPU stores multi-byte integers in
// little-endian byte order, allowing []uint32 palette index words to be copied
// directly onto the wire without per-word encoding.
var hostLittleEndian = func() bool {
	var v uint16 = 1
	return *(*byte)(unsafe.Pointer(&v)) == 1
}()

// chunkWireBufferPool holds scratch buffers for variable-length chunk payloads
// before bytes are copied out at their exact length.
var chunkWireBufferPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 1024)
		return &b
	},
}

// emptyNetworkSubChunkPayloads holds the immutable 3-byte network payload for
// empty sub-chunks at every possible Y index byte.
var emptyNetworkSubChunkPayloads = func() [256][3]byte {
	var out [256][3]byte
	for i := range out {
		out[i] = [3]byte{chunk.SubChunkVersion, 0, byte(i)}
	}
	return out
}()

// encodeSubChunk returns the sub-chunk at index ind of the chunk passed as
// Bedrock clients that know blocks by the hashes passed read it: the
// sub-chunk version, the count of its layers and its Y, then each layer as
// a paletted storage whose palette holds network block hashes, as BDS
// sends them with block network ID hashes enabled.
// Clients resolve a hash by its state, not by where the state sits in their
// own palette.
func encodeSubChunk(c *chunk.Chunk, ind int, hashes *blockHashes) []byte {
	sub := c.Sub()[ind]
	if len(sub.Layers()) == 0 {
		y := uint8(ind + (c.Range()[0] >> 4))
		return emptyNetworkSubChunkPayloads[y][:3:3]
	}
	out := make([]byte, encodedSubChunkLen(sub, hashes))
	writeEncodedSubChunk(out, c, ind, hashes)
	return out
}

func encodedSubChunkLen(sub *chunk.SubChunk, hashes *blockHashes) int {
	layers := sub.Layers()
	if len(layers) == 0 {
		return 3
	}
	hashTable := hashes.hash
	hashLen := uint32(len(hashTable))
	total := 3
	for _, storage := range layers {
		words, b := storage.Indices()
		p := storage.Palette()
		pLen := p.Len()
		total += 1 + len(words)*4
		if b != 0 {
			total += varint32Len(int32(pLen))
		}
		for i := range pLen {
			var hash uint32
			if rid := p.Value(uint16(i)); rid < hashLen {
				hash = hashTable[rid]
			}
			total += varint32Len(int32(hash))
		}
	}
	return total
}

func writeEncodedSubChunk(out []byte, c *chunk.Chunk, ind int, hashes *blockHashes) int {
	layers := c.Sub()[ind].Layers()
	out[0] = chunk.SubChunkVersion
	out[1] = byte(len(layers))
	out[2] = uint8(ind + (c.Range()[0] >> 4))
	if len(layers) == 0 {
		return 3
	}
	hashTable := hashes.hash
	hashLen := uint32(len(hashTable))
	pos := 3
	for _, storage := range layers {
		words, b := storage.Indices()
		out[pos] = byte(b<<1) | 1
		pos++
		if n := len(words) * 4; n > 0 {
			putUint32sLE(out[pos:pos+n], words)
			pos += n
		}
		p := storage.Palette()
		pLen := p.Len()
		if b != 0 {
			pos += putVarint32(out[pos:], int32(pLen))
		}
		for i := range pLen {
			var hash uint32
			if rid := p.Value(uint16(i)); rid < hashLen {
				hash = hashTable[rid]
			}
			pos += putVarint32(out[pos:], int32(hash))
		}
	}
	return pos
}

// encodeBiomes returns the biomes of the chunk passed as Bedrock clients read
// them: a paletted storage for each sub-chunk from the bottom, one equal to
// the storage below it written as a single byte, whose palette holds the
// positions of the biomes in world.BiomeIDs. A biome that is not registered
// is written as the first.
func encodeBiomes(c *chunk.Chunk) []byte {
	b := encodeBiomesTerminated(c)
	return b[: len(b)-1 : len(b)-1]
}

// encodeBiomesTerminated returns the biomes of the chunk as encodeBiomes
// does, and a zero byte after them: the payload of a column whose sub-chunks
// the client asks for.
func encodeBiomesTerminated(c *chunk.Chunk) []byte {
	var stackBuf [64]byte
	if biomes, ok := encodeBiomesStack(stackBuf[:], c); ok {
		out := make([]byte, len(biomes)+1)
		copy(out, biomes)
		return out
	}
	buf := chunkWireBufferPool.Get().(*[]byte)
	b := appendBiomes((*buf)[:0], c)
	b = append(b, 0)
	return releaseChunkWireBuffer(buf, b)
}

// encodeBiomesStack encodes the biomes of c into dst without allocating.
// It returns (encoded, true) when dst is large enough, or (nil, false) otherwise.
func encodeBiomesStack(dst []byte, c *chunk.Chunk) ([]byte, bool) {
	storages := c.BiomeStorages()
	pos := 0
	var previous *chunk.PalettedStorage
	for _, storage := range storages {
		if storage.Equal(previous) {
			if pos >= len(dst) {
				return nil, false
			}
			dst[pos] = 0x7f<<1 | 1
			pos++
			previous = storage
			continue
		}
		words, bpb := storage.Indices()
		p := storage.Palette()
		pLen := p.Len()
		need := 1 + len(words)*4 + 5 + pLen*5
		if len(dst)-pos < need {
			return nil, false
		}
		dst[pos] = byte(bpb<<1) | 1
		pos++
		if wordBytes := len(words) * 4; wordBytes > 0 {
			putUint32sLE(dst[pos:pos+wordBytes], words)
			pos += wordBytes
		}
		if bpb != 0 {
			pos += putVarint32(dst[pos:], int32(pLen))
		}
		for i := range pLen {
			index, _ := world.BiomeIndex(p.Value(uint16(i)))
			pos += putVarint32(dst[pos:], int32(index))
		}
		previous = storage
	}
	return dst[:pos], true
}

// appendBiomes appends the network-encoded biomes of c (without trailing zero byte) to b.
func appendBiomes(b []byte, c *chunk.Chunk) []byte {
	storages := c.BiomeStorages()
	var previous *chunk.PalettedStorage
	for _, storage := range storages {
		if storage.Equal(previous) {
			b = append(b, 0x7f<<1|1)
			previous = storage
			continue
		}
		words, bpb := storage.Indices()
		p := storage.Palette()
		pLen := p.Len()
		wordBytes := len(words) * 4
		b = slices.Grow(b, 1+wordBytes+5+pLen*5)
		b = append(b, byte(bpb<<1)|1)
		if wordBytes > 0 {
			n := len(b)
			b = b[:n+wordBytes]
			putUint32sLE(b[n:], words)
		}
		if bpb != 0 {
			b = appendVarint32(b, int32(pLen))
		}
		for i := range pLen {
			index, _ := world.BiomeIndex(p.Value(uint16(i)))
			b = appendVarint32(b, int32(index))
		}
		previous = storage
	}
	return b
}

// putUint32sLE writes words in little-endian byte order into dst, which must
// have length at least len(words)*4.
func putUint32sLE(dst []byte, words []uint32) {
	if hostLittleEndian {
		copy(dst, unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(words))), len(words)*4))
		return
	}
	for i, w := range words {
		binary.LittleEndian.PutUint32(dst[i*4:], w)
	}
}

// varint32Len returns the encoded length in bytes of v as a zigzag varint32.
func varint32Len(v int32) int {
	u := uint32((v << 1) ^ (v >> 31))
	return (bits.Len32(u|1) + 6) / 7
}

// putVarint32 writes v to dst as a zigzag varint32 and returns bytes written.
func putVarint32(dst []byte, v int32) int {
	u := uint32((v << 1) ^ (v >> 31))
	i := 0
	for u >= 0x80 {
		dst[i] = byte(u) | 0x80
		u >>= 7
		i++
	}
	dst[i] = byte(u)
	return i + 1
}

// appendVarint32 appends v to b as the zigzag varint Bedrock clients read.
func appendVarint32(b []byte, v int32) []byte {
	u := uint32((v << 1) ^ (v >> 31))
	for u >= 0x80 {
		b = append(b, byte(u)|0x80)
		u >>= 7
	}
	return append(b, byte(u))
}

// putChunkWireBuffer returns a pooled scratch buffer to chunkWireBufferPool
// unless it grew past what is worth keeping.
func putChunkWireBuffer(buf *[]byte, b []byte) {
	if cap(b) <= maxPooledChunkEncodeCap {
		*buf = b[:0]
		chunkWireBufferPool.Put(buf)
	}
}

// releaseChunkWireBuffer returns a copy of the bytes b encoded into the
// buffer of the pool, at their length, and puts the buffer back into the pool
// unless it grew past what is worth keeping.
func releaseChunkWireBuffer(buf *[]byte, b []byte) []byte {
	out := make([]byte, len(b))
	copy(out, b)
	putChunkWireBuffer(buf, b)
	return out
}
