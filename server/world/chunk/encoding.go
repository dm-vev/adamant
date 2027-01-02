package chunk

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"slices"

	"github.com/df-mc/worldupgrader/blockupgrader"
	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/internal/gamedata"
)

type (
	// Encoding is an encoding type used for Chunk encoding. Its implementation is DiskEncoding, which encodes a Chunk
	// to the intermediate representation of the world format.
	Encoding interface {
		encodePalette(buf *bytes.Buffer, p *Palette, e paletteEncoding)
		decodePalette(buf *bytes.Buffer, blockSize paletteSize, e paletteEncoding) (*Palette, error)
		network() byte
	}
	// paletteEncoding is an encoding type used for Chunk encoding. It is used to encode different types of palettes
	// (for example, blocks or biomes) differently.
	paletteEncoding interface {
		encode(buf *bytes.Buffer, v uint32)
		decode(buf *bytes.Buffer) (uint32, error)
	}
)

var (
	// DiskEncoding is the Encoding for writing a Chunk to disk. It writes block palettes using NBT and does not use
	// varints.
	DiskEncoding diskEncoding
	// BiomePaletteEncoding is the paletteEncoding used for encoding a palette of biomes.
	BiomePaletteEncoding biomePaletteEncoding
)

// biomePaletteEncoding implements the encoding of biome palettes to disk.
type biomePaletteEncoding struct{}

func (biomePaletteEncoding) encode(buf *bytes.Buffer, v uint32) {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], v)
	_, _ = buf.Write(b[:])
}
func (biomePaletteEncoding) decode(buf *bytes.Buffer) (uint32, error) {
	b := buf.Next(4)
	if len(b) != 4 {
		return 0, io.ErrUnexpectedEOF
	}
	return binary.LittleEndian.Uint32(b), nil
}

// BlockPaletteEncoding implements the encoding of block palettes to disk. It requires a BlockRegistry for converting
// between runtime IDs and block states.
type BlockPaletteEncoding struct {
	Blocks BlockRegistry
}

type missingStateEntry struct {
	properties []string
	state      blockEntry
}

type paletteStateMigration struct {
	index           uint16
	entries         map[uint16]missingStateEntry
	stateIDs        map[uint16]uint32
	decodeCanonical bool
	dec             *nbt.Decoder
	enc             *nbt.Encoder
	scratchProps    map[string]any
	cache           *diskCodecCache
}

type blockPaletteMigrationEncoding struct {
	BlockPaletteEncoding
	migration *paletteStateMigration
	stateIDs  map[uint16]uint32
}

func (bpe BlockPaletteEncoding) encode(buf *bytes.Buffer, v uint32) {
	writeCachedBlockEntry(buf, bpe.Blocks, diskCodecCacheFor(bpe.Blocks), v)
}
func (bpe BlockPaletteEncoding) decode(buf *bytes.Buffer) (uint32, error) {
	if rid, _, ok := tryDecodeCachedBlockEntry(buf, bpe.Blocks, diskCodecCacheFor(bpe.Blocks), nil); ok {
		return rid, nil
	}
	var m map[string]any
	if err := nbt.NewDecoderWithEncoding(buf, nbt.LittleEndian).Decode(&m); err != nil {
		return 0, fmt.Errorf("error decoding block palette entry: %w", err)
	}
	rid, _, _, err := bpe.decodeBlockState(m)
	return rid, err
}

func (bpe blockPaletteMigrationEncoding) encode(buf *bytes.Buffer, v uint32) {
	index := bpe.migration.index
	entry, ok := bpe.migration.entries[index]
	stateID := bpe.stateIDs[index]
	if !ok && stateID == 0 {
		writeCachedBlockEntry(buf, bpe.Blocks, bpe.migration.cache, v)
		bpe.migration.index++
		return
	}
	if !ok && stateID != 0 {
		writeCachedBlockEntryWithState(buf, bpe.Blocks, bpe.migration.cache, v, stateID)
		bpe.migration.index++
		return
	}
	if stateID == 0 && writeFastBlockEntry(buf, entry.state) {
		bpe.migration.index++
		return
	}
	native := map[string]any{
		"name": entry.state.Name, "states": entry.state.State, "version": entry.state.Version,
	}
	if stateID != 0 {
		if name, properties, found := gamedata.BlockStateFromID(stateID); found {
			native["adamant:state"] = map[string]any{"name": name, "properties": properties}
		}
	}
	if bpe.migration.enc == nil {
		bpe.migration.enc = nbt.NewEncoderWithEncoding(buf, nbt.LittleEndian)
	}
	_ = bpe.migration.enc.Encode(native)
	bpe.migration.index++
}

func (bpe blockPaletteMigrationEncoding) decode(buf *bytes.Buffer) (uint32, error) {
	if rid, scratch, ok := tryDecodeCachedBlockEntry(buf, bpe.Blocks, bpe.migration.cache, bpe.migration.scratchProps); ok {
		bpe.migration.scratchProps = scratch
		bpe.migration.index++
		return rid, nil
	}
	return bpe.decodeSlow(buf)
}

func (bpe blockPaletteMigrationEncoding) decodeSlow(buf *bytes.Buffer) (uint32, error) {
	index := bpe.migration.index
	if bpe.migration.dec == nil {
		bpe.migration.dec = nbt.NewDecoderWithEncoding(buf, nbt.LittleEndian)
	}
	var m map[string]any
	if err := bpe.migration.dec.Decode(&m); err != nil {
		return 0, fmt.Errorf("error decoding block palette entry %d: %w", index, err)
	}
	var canonicalID uint32
	if bpe.migration.decodeCanonical {
		extKey := "adamant:state"
		extension, exists := m[extKey]
		if !exists {
			extKey = "adamant:java"
			extension, exists = m[extKey]
		}
		if exists {
			state, ok := extension.(map[string]any)
			if !ok {
				return 0, fmt.Errorf("invalid %s metadata in block palette entry %d: expected compound", extKey, index)
			}
			name, ok := state["name"].(string)
			if !ok {
				return 0, fmt.Errorf("invalid %s metadata in block palette entry %d: missing string name", extKey, index)
			}
			properties, ok := state["properties"].(map[string]any)
			if !ok {
				return 0, fmt.Errorf("invalid %s metadata in block palette entry %d: missing properties compound", extKey, index)
			}
			var err error
			canonicalID, err = gamedata.BlockStateID(name, properties)
			if err != nil {
				return 0, fmt.Errorf("invalid %s metadata in block palette entry %d: %w", extKey, index, err)
			}
			delete(m, "adamant:state")
			delete(m, "adamant:java")
		}
	}
	rid, missing, entry, err := bpe.decodeBlockState(m)
	if err != nil {
		return 0, fmt.Errorf("error decoding block palette entry %d: %w", index, err)
	}
	if len(missing) != 0 {
		if bpe.migration.entries == nil {
			bpe.migration.entries = make(map[uint16]missingStateEntry)
		}
		bpe.migration.entries[index] = missingStateEntry{properties: missing, state: entry}
	}
	if canonicalID != 0 {
		if bpe.migration.stateIDs == nil {
			bpe.migration.stateIDs = make(map[uint16]uint32)
		}
		bpe.migration.stateIDs[index] = canonicalID
	}
	bpe.migration.index++
	return rid, nil
}

func (bpe BlockPaletteEncoding) EncodeBlockState(v uint32) blockEntry {
	// Get the block state registered with the runtime IDs we have in the palette of the block storage
	// as we need the name and data value to store.
	name, props, _ := bpe.Blocks.RuntimeIDToState(v)
	return blockEntry{Name: name, State: props, Version: CurrentBlockVersion}
}

func (bpe BlockPaletteEncoding) DecodeBlockState(m map[string]any) (uint32, error) {
	rid, _, _, err := bpe.decodeBlockState(m)
	return rid, err
}

func (bpe BlockPaletteEncoding) decodeBlockState(m map[string]any) (uint32, []string, blockEntry, error) {
	// Decode the name and version of the block entry.
	name, _ := m["name"].(string)
	version, _ := m["version"].(int32)

	// Now check for a state field.
	stateI, ok := m["states"]
	if version < 17694723 {
		// This entry is a pre-1.13 block state, so decode the meta value instead.
		meta, _ := m["val"].(int16)

		// Upgrade the pre-1.13 state into a post-1.13 state.
		state, ok := upgradeLegacyEntry(name, meta)
		if !ok {
			return 0, nil, blockEntry{}, fmt.Errorf("cannot find mapping for legacy block entry: %v, %v", name, meta)
		}

		// Update the name, state, and version.
		name = state.Name
		stateI = state.State
		version = state.Version
	} else if !ok {
		// The state is a post-1.13 block state, but the states field is missing, likely due to a broken world
		// conversion.
		stateI = make(map[string]any)
	}
	state, ok := stateI.(map[string]any)
	if !ok {
		return 0, nil, blockEntry{}, fmt.Errorf("invalid state in block entry")
	}
	// The upgrade fills these in place: what the saved state lacked of them
	// is to be derived from the neighbours of its blocks.
	lacked := lackedDerivedProperties(name, state)

	// Upgrade the block state if necessary.
	upgraded := blockupgrader.Upgrade(blockupgrader.BlockState{
		Name:       name,
		Properties: state,
		Version:    version,
	})
	upgraded = upgradeRemovedBlock(upgraded)

	v, ok := bpe.Blocks.StateToRuntimeID(upgraded.Name, upgraded.Properties)
	if !ok {
		return 0, nil, blockEntry{}, fmt.Errorf("cannot get runtime ID of block state %v{%+v} %v", upgraded.Name, upgraded.Properties, upgraded.Version)
	}
	_, canonical, found := bpe.Blocks.RuntimeIDToState(v)
	var missing []string
	if found {
		for key := range canonical {
			if _, supplied := upgraded.Properties[key]; !supplied || slices.Contains(lacked, key) {
				missing = append(missing, key)
			}
		}
		slices.Sort(missing)
	}
	entry := blockEntry{Name: upgraded.Name, State: upgraded.Properties, Version: CurrentBlockVersion}
	return v, missing, entry, nil
}

// diskEncoding implements the Chunk encoding for writing to disk.
type diskEncoding struct{}

func (diskEncoding) network() byte { return 0 }
func (diskEncoding) encodePalette(buf *bytes.Buffer, p *Palette, e paletteEncoding) {
	if p.size != 0 {
		var b [4]byte
		binary.LittleEndian.PutUint32(b[:], uint32(p.Len()))
		_, _ = buf.Write(b[:])
	}
	if _, ok := e.(biomePaletteEncoding); ok {
		writeUint32sLE(buf, p.values)
		return
	}
	if bpe, ok := e.(BlockPaletteEncoding); ok {
		cache := diskCodecCacheFor(bpe.Blocks)
		for _, v := range p.values {
			writeCachedBlockEntry(buf, bpe.Blocks, cache, v)
		}
		return
	}
	for _, v := range p.values {
		e.encode(buf, v)
	}
}
func (d diskEncoding) decodePalette(buf *bytes.Buffer, blockSize paletteSize, e paletteEncoding) (*Palette, error) {
	p := &Palette{}
	if err := decodeDiskPaletteInto(buf, blockSize, e, p); err != nil {
		return p, err
	}
	return p, nil
}

func decodeDiskPaletteInto(buf *bytes.Buffer, blockSize paletteSize, e paletteEncoding, p *Palette) error {
	paletteCount := uint32(1)
	if blockSize != 0 {
		b := buf.Next(4)
		if len(b) != 4 {
			return fmt.Errorf("error reading palette entry count: %w", io.ErrUnexpectedEOF)
		}
		paletteCount = binary.LittleEndian.Uint32(b)
	}
	if paletteCount == 0 {
		initPalette(p, blockSize, nil)
		return fmt.Errorf("invalid palette entry count: found 0, but palette with %v bits per block must have at least 1 value", blockSize)
	}
	if maxEntries := uint32(1) << blockSize; paletteCount > maxEntries {
		initPalette(p, blockSize, nil)
		return fmt.Errorf("invalid palette entry count %d: exceeds maximum %d for %v bits per block", paletteCount, maxEntries, blockSize)
	}
	minEntrySize := 1
	switch e.(type) {
	case BlockPaletteEncoding, blockPaletteMigrationEncoding, biomePaletteEncoding:
		minEntrySize = 4
	}
	if paletteCount > math.MaxInt16+1 {
		initPalette(p, blockSize, nil)
		return fmt.Errorf("invalid palette entry count %d: exceeds maximum %d", paletteCount, math.MaxInt16+1)
	}
	if uint64(paletteCount) > uint64(buf.Len()/minEntrySize) {
		initPalette(p, blockSize, nil)
		return fmt.Errorf("invalid palette entry count %d: exceeds remaining buffer size %d", paletteCount, buf.Len())
	}

	values := p.values
	if uint32(len(values)) != paletteCount {
		values = make([]uint32, paletteCount)
	}
	initPalette(p, blockSize, values)
	if _, ok := e.(biomePaletteEncoding); ok {
		// The count check above guarantees four bytes per biome ID.
		readUint32sLE(buf.Next(len(values)*uint32ByteSize), values)
		return nil
	}
	var err error
	for i := uint32(0); i < paletteCount; i++ {
		values[i], err = e.decode(buf)
		if err != nil {
			return err
		}
	}
	return nil
}
