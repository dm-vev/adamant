package chunk

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"sync"
	"unsafe"

	"github.com/dm-vev/adamant/server/block/cube"
)

func readUint32sLE(data []byte, dst []uint32) {
	if isLittleEndian {
		copy(unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(dst))), len(dst)*4), data)
		return
	}
	for i := range dst {
		dst[i] = uint32(data[i*4]) | uint32(data[i*4+1])<<8 | uint32(data[i*4+2])<<16 | uint32(data[i*4+3])<<24
	}
}

var decodeBufPool = sync.Pool{
	New: func() any { return new(bytes.Buffer) },
}

// DiskDecode decodes the data from a SerialisedData object into a chunk and returns it. If the data was invalid,
// an error is returned.
//
// The BlockRegistry passed must be finalized and must correspond to the runtime IDs used in the chunk data.
func DiskDecode(br BlockRegistry, data SerialisedData, r cube.Range) (*Chunk, error) {
	c := newChunk(br, r, len(data.Biomes) == 0)
	buf := decodeBufPool.Get().(*bytes.Buffer)
	defer func() {
		*buf = bytes.Buffer{}
		decodeBufPool.Put(buf)
	}()

	if len(data.Biomes) != 0 {
		*buf = *bytes.NewBuffer(data.Biomes)
		if err := decodeBiomes(buf, c, DiskEncoding); err != nil {
			return nil, err
		}
	}
	cache := diskCodecCacheFor(br)
	for i, sub := range data.SubChunks {
		if len(sub) == 0 {
			// No data for this sub chunk.
			continue
		}
		if len(sub) == 3 && sub[0] == 9 && sub[1] == 0 {
			idx := int(int8(sub[2])) - (c.r[0] >> 4)
			if idx < 0 || idx >= len(c.sub) {
				return nil, fmt.Errorf("invalid sub-chunk index %d: chunk range has %d sub-chunks", idx, len(c.sub))
			}
			c.sub[idx].storages = nil
			continue
		}
		if i >= len(c.sub) || i > 255 {
			return nil, fmt.Errorf("invalid sub-chunk index %d: chunk range has %d sub-chunks", i, len(c.sub))
		}
		index := uint8(i)
		*buf = *bytes.NewBuffer(sub)
		if decodeErr := decodeSubChunkIntoWithCache(buf, c, &index, DiskEncoding, cache); decodeErr != nil {
			return nil, decodeErr
		}
		c.recordMissingBlockStates(index, c.sub[index])
	}
	return c, nil
}
func (c *Chunk) recordMissingBlockStates(subIndex uint8, sub *SubChunk) {
	baseY := int(c.SubY(int16(subIndex)))
	for layer, storage := range sub.storages {
		if len(storage.missingStateEntries) == 0 {
			continue
		}
		for x := byte(0); x < 16; x++ {
			for z := byte(0); z < 16; z++ {
				for y := byte(0); y < 16; y++ {
					paletteIndex := storage.paletteIndex(x, y, z)
					entry, missing := storage.missingStateEntries[paletteIndex]
					if !missing {
						continue
					}
					if c.missingBlockStates == nil {
						c.missingBlockStates = make(map[missingBlockStateKey][]string)
					}
					c.missingBlockStates[missingBlockStateKey{
						position: cube.Pos{int(x), baseY + int(y), int(z)},
						layer:    uint8(layer),
					}] = entry.properties
				}
			}
		}
	}
}

// decodeSubChunkInto decodes a SubChunk from a bytes.Buffer directly into c.sub[*index].
func decodeSubChunkInto(buf *bytes.Buffer, c *Chunk, index *byte, e Encoding) error {
	return decodeSubChunkIntoWithCache(buf, c, index, e, diskCodecCacheFor(c.br))
}

func decodeSubChunkIntoWithCache(buf *bytes.Buffer, c *Chunk, index *byte, e Encoding, cache *diskCodecCache) error {
	ver, err := buf.ReadByte()
	if err != nil {
		return fmt.Errorf("error reading version: %w", err)
	}
	switch ver {
	default:
		return fmt.Errorf("unknown sub chunk version %v: can't decode", ver)
	case 1:
		if int(*index) >= len(c.sub) {
			return fmt.Errorf("invalid sub-chunk index %d: chunk range has %d sub-chunks", *index, len(c.sub))
		}
		storage, err := decodeBlockStorageWithCache(buf, e, c.br, cache)
		if err != nil {
			return err
		}
		if storage == nil {
			return fmt.Errorf("decoded nil block storage")
		}
		c.sub[*index].storages = []*PalettedStorage{storage}
	case 8, 9:
		// Version 8 allows up to 256 layers for one sub chunk.
		storageCount, err := buf.ReadByte()
		if err != nil {
			return fmt.Errorf("error reading storage count: %w", err)
		}
		if ver == 9 {
			uIndex, err := buf.ReadByte()
			if err != nil {
				return fmt.Errorf("error reading sub-chunk index: %w", err)
			}
			// The index as written here isn't the actual index of the sub-chunk within the chunk. Rather, it is the Y
			// value of the sub-chunk. This means that we need to translate it to an index.
			idx := int(int8(uIndex)) - (c.r[0] >> 4)
			if idx < 0 || idx >= len(c.sub) {
				return fmt.Errorf("invalid sub-chunk index %d: chunk range has %d sub-chunks", idx, len(c.sub))
			}
			*index = uint8(idx)
		}
		if int(*index) >= len(c.sub) {
			return fmt.Errorf("invalid sub-chunk index %d: chunk range has %d sub-chunks", *index, len(c.sub))
		}
		if storageCount == 0 {
			c.sub[*index].storages = nil
			return nil
		}
		storages := make([]*PalettedStorage, storageCount)
		for i := byte(0); i < storageCount; i++ {
			storages[i], err = decodeBlockStorageWithCache(buf, e, c.br, cache)
			if err != nil {
				return err
			}
			if storages[i] == nil {
				return fmt.Errorf("decoded nil block storage")
			}
		}
		c.sub[*index].storages = storages
	}
	return nil
}

func decodeBlockStorage(buf *bytes.Buffer, e Encoding, br BlockRegistry) (*PalettedStorage, error) {
	return decodeBlockStorageWithCache(buf, e, br, diskCodecCacheFor(br))
}

func decodeBlockStorageWithCache(buf *bytes.Buffer, e Encoding, br BlockRegistry, cache *diskCodecCache) (*PalettedStorage, error) {
	if _, ok := e.(diskEncoding); ok {
		return decodeDiskBlockStorage(buf, br, cache)
	}
	migration := paletteStateMigration{decodeCanonical: e.network() == 0, cache: cache}
	storage, err := decodePalettedStorage(buf, e, blockPaletteMigrationEncoding{
		BlockPaletteEncoding: BlockPaletteEncoding{Blocks: br},
		migration:            &migration,
	})
	if err != nil {
		return nil, err
	}
	if storage == nil {
		return nil, fmt.Errorf("cannot read block storage: unexpected nil storage")
	}
	storage.missingStateEntries = migration.entries
	storage.stateIDs = migration.stateIDs
	return storage, nil
}

func validPaletteSize(size paletteSize) bool {
	switch size {
	case 0, 1, 2, 3, 4, 5, 6, 8, 16:
		return true
	default:
		return false
	}
}

func validateDiskPaletteCount(size paletteSize, paletteCount uint32, remaining int) error {
	if paletteCount == 0 {
		return fmt.Errorf("invalid palette entry count: found 0, but palette with %v bits per block must have at least 1 value", size)
	}
	if maxEntries := uint32(1) << size; paletteCount > maxEntries {
		return fmt.Errorf("invalid palette entry count %d: exceeds maximum %d for %v bits per block", paletteCount, maxEntries, size)
	}
	if paletteCount > math.MaxInt16+1 {
		return fmt.Errorf("invalid palette entry count %d: exceeds maximum %d", paletteCount, math.MaxInt16+1)
	}
	if uint64(paletteCount) > uint64(remaining/4) {
		return fmt.Errorf("invalid palette entry count %d: exceeds remaining buffer size %d", paletteCount, remaining)
	}
	return nil
}

func decodeDiskBlockStorage(buf *bytes.Buffer, br BlockRegistry, cache *diskCodecCache) (*PalettedStorage, error) {
	blockSize, err := buf.ReadByte()
	if err != nil {
		return nil, fmt.Errorf("error reading block size: %w", err)
	}
	blockSize >>= 1
	if blockSize == 0x7f {
		return nil, fmt.Errorf("cannot read block storage: unexpected repeat-previous flag 0x7f")
	}
	size := paletteSize(blockSize)
	if !validPaletteSize(size) {
		return nil, fmt.Errorf("cannot read paletted storage (size=%v) %T: invalid bits per block", blockSize, blockPaletteMigrationEncoding{})
	}
	uint32Count := size.uint32s()
	var uint32s []uint32
	if uint32Count > 0 {
		byteCount := uint32Count * 4
		data := buf.Next(byteCount)
		if len(data) != byteCount {
			return nil, fmt.Errorf("cannot read paletted storage (size=%v) %T: not enough block data present: expected %v bytes, got %v", blockSize, blockPaletteMigrationEncoding{}, byteCount, len(data))
		}
		uint32s = make([]uint32, uint32Count)
		readUint32sLE(data, uint32s)
	}
	paletteCount := uint32(1)
	if size != 0 {
		b := buf.Next(4)
		if len(b) != 4 {
			return nil, fmt.Errorf("error reading palette entry count: %w", io.ErrUnexpectedEOF)
		}
		paletteCount = binary.LittleEndian.Uint32(b)
	}
	if err := validateDiskPaletteCount(size, paletteCount, buf.Len()); err != nil {
		return nil, err
	}
	if err := validatePaletteIndices(uint32s, uint16(size), int(paletteCount)); err != nil {
		return nil, err
	}

	var storage *PalettedStorage
	var values []uint32
	if size == 0 && paletteCount == 1 {
		u := &uniformPalettedStorage{}
		values = u.val[:1:1]
		initPalette(&u.palette, 0, values)
		u.storage.palette = &u.palette
		storage = &u.storage
	} else {
		pair := &palettedStorageWithPalette{}
		values = make([]uint32, paletteCount)
		initPalette(&pair.palette, size, values)
		pair.storage.palette = &pair.palette
		pair.storage.initIndices(uint32s)
		storage = &pair.storage
	}

	var (
		migration    *paletteStateMigration
		scratchProps map[string]any
	)
	for i := uint32(0); i < paletteCount; i++ {
		if rid, scratch, ok := tryDecodeCachedBlockEntry(buf, br, cache, scratchProps); ok {
			scratchProps = scratch
			if migration != nil {
				migration.index++
			}
			values[i] = rid
			continue
		}
		if migration == nil {
			migration = &paletteStateMigration{
				index:           uint16(i),
				decodeCanonical: true,
				scratchProps:    scratchProps,
				cache:           cache,
			}
		} else {
			migration.scratchProps = scratchProps
		}
		rid, err := (blockPaletteMigrationEncoding{
			BlockPaletteEncoding: BlockPaletteEncoding{Blocks: br},
			migration:            migration,
		}).decodeSlow(buf)
		if err != nil {
			return storage, err
		}
		scratchProps = migration.scratchProps
		values[i] = rid
	}
	if migration != nil {
		storage.missingStateEntries = migration.entries
		storage.stateIDs = migration.stateIDs
	}
	return storage, nil
}

// decodeBiomes reads the paletted storages holding biomes from buf and stores it into the Chunk passed.
func decodeBiomes(buf *bytes.Buffer, c *Chunk, e Encoding) error {
	var last *PalettedStorage
	if buf.Len() != 0 {
		for i := 0; i < len(c.sub); i++ {
			b, err := decodePalettedStorage(buf, e, BiomePaletteEncoding)
			if err != nil {
				return err
			}
			// b == nil means this paletted storage had the flag pointing to the previous one. It basically means we should
			// inherit whatever palette we decoded last.
			if i == 0 && b == nil {
				// This should never happen and there is no way to handle this.
				return fmt.Errorf("first biome storage pointed to previous one")
			}
			if b == nil {
				// This means this paletted storage had the flag pointing to the previous one. It basically means we should
				// inherit whatever palette we decoded last.
				last.markShared()
				b = last
			} else {
				if b.bitsPerIndex == 0 && len(b.palette.values) == 1 && b.palette.values[0] == 0 {
					b = zeroBiomeStorage
				}
				last = b
			}
			c.biomes[i] = b
		}
	}
	return nil
}

// decodePalettedStorage decodes a PalettedStorage from a bytes.Buffer. The Encoding passed is used to read the
// block storage.
func decodePalettedStorage(buf *bytes.Buffer, e Encoding, pe paletteEncoding) (*PalettedStorage, error) {
	blockSize, err := buf.ReadByte()
	if err != nil {
		return nil, fmt.Errorf("error reading block size: %w", err)
	}
	blockSize >>= 1
	if blockSize == 0x7f {
		return nil, nil
	}

	size := paletteSize(blockSize)
	if !validPaletteSize(size) {
		return nil, fmt.Errorf("cannot read paletted storage (size=%v) %T: invalid bits per block", blockSize, pe)
	}
	uint32Count := size.uint32s()

	var uint32s []uint32
	if uint32Count > 0 {
		byteCount := uint32Count * 4
		data := buf.Next(byteCount)
		if len(data) != byteCount {
			return nil, fmt.Errorf("cannot read paletted storage (size=%v) %T: not enough block data present: expected %v bytes, got %v", blockSize, pe, byteCount, len(data))
		}
		uint32s = make([]uint32, uint32Count)
		readUint32sLE(data, uint32s)
	}

	if _, ok := e.(diskEncoding); ok {
		if size == 0 {
			u := &uniformPalettedStorage{}
			u.palette.values = u.val[:1:1]
			u.storage.palette = &u.palette
			if err := decodeDiskPaletteInto(buf, size, pe, &u.palette); err != nil {
				return &u.storage, err
			}
			if err := validatePaletteIndices(uint32s, uint16(size), u.palette.Len()); err != nil {
				return nil, err
			}
			return &u.storage, nil
		}
		pair := &palettedStorageWithPalette{}
		pair.storage.palette = &pair.palette
		pair.storage.initIndices(uint32s)
		if err := decodeDiskPaletteInto(buf, size, pe, &pair.palette); err != nil {
			return &pair.storage, err
		}
		if err := validatePaletteIndices(uint32s, uint16(size), pair.palette.Len()); err != nil {
			return nil, err
		}
		return &pair.storage, nil
	}
	p, err := e.decodePalette(buf, size, pe)
	if err != nil {
		return newPalettedStorage(uint32s, p), err
	}
	if p == nil {
		return nil, fmt.Errorf("decoded nil palette")
	}
	if err := validatePaletteIndices(uint32s, uint16(size), p.Len()); err != nil {
		return nil, err
	}
	return newPalettedStorage(uint32s, p), nil
}

func validatePaletteIndices(indices []uint32, bits uint16, paletteLen int) error {
	if bits == 0 {
		if paletteLen < 1 {
			return fmt.Errorf("invalid palette length %d for 0 bits per block", paletteLen)
		}
		return nil
	}
	if paletteLen >= (1 << bits) {
		return nil
	}
	perWord := uint32BitSize / int(bits)
	mask := (uint32(1) << bits) - 1
	limit := uint32(paletteLen)
	remaining := 4096
	for _, w := range indices {
		n := min(perWord, remaining)
		for range n {
			if idx := w & mask; idx >= limit {
				return fmt.Errorf("palette index %d out of range for palette of length %d", idx, paletteLen)
			}
			w >>= bits
		}
		remaining -= n
		if remaining == 0 {
			return nil
		}
	}
	return nil
}
