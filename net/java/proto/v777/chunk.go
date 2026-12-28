package v777

import (
	"fmt"
	"math/bits"

	"github.com/dm-vev/adamant/net/java"
)

const (
	chunkSectionEntries = 4096
	biomeSectionEntries = 64
	lightSectionBytes   = 2048
)

// PalettedContainer represents a Minecraft 26.3 PalettedContainer on the wire.
// BitsPerEntry == 0 uses SingleValue (Value), otherwise Palette (if BitsPerEntry <= maxIndirectBits)
// and packed 64-bit big-endian words (Data, written with NO length prefix).
type PalettedContainer struct {
	BitsPerEntry uint8
	Value        int32
	Palette      []int32
	Data         []uint64
}

// NewSinglePalettedContainer returns a single-value (0-bits-per-entry) container.
func NewSinglePalettedContainer(id int32) PalettedContainer {
	return PalettedContainer{BitsPerEntry: 0, Value: id}
}

// PackPalettedIndices packs entryCount indices into 64-bit words matching
// net.minecraft.util.SimpleBitStorage (values never span across 64-bit boundaries).
func PackPalettedIndices(indices []int32, bpe int) []uint64 {
	if bpe <= 0 || bpe > 64 {
		return nil
	}
	vpl := 64 / bpe
	longCount := (len(indices) + vpl - 1) / vpl
	out := make([]uint64, longCount)
	mask := (uint64(1) << bpe) - 1
	for i, val := range indices {
		word := i / vpl
		off := (i % vpl) * bpe
		out[word] |= (uint64(val) & mask) << off
	}
	return out
}

// UnpackPalettedIndices extracts entryCount indices from SimpleBitStorage words.
func UnpackPalettedIndices(words []uint64, bpe, entryCount int) []int32 {
	if bpe <= 0 || bpe > 64 || entryCount <= 0 {
		return nil
	}
	vpl := 64 / bpe
	out := make([]int32, entryCount)
	mask := (uint64(1) << bpe) - 1
	for i := range entryCount {
		word := i / vpl
		if word >= len(words) {
			break
		}
		off := (i % vpl) * bpe
		out[i] = int32((words[word] >> off) & mask)
	}
	return out
}

// EncodePalettedContainer writes c without a length prefix before its long array.
func (c PalettedContainer) encode(w *java.Writer, maxIndirectBits int, entryCount int) {
	w.Byte(c.BitsPerEntry)
	if c.BitsPerEntry == 0 {
		w.VarInt(c.Value)
		return
	}
	if int(c.BitsPerEntry) <= maxIndirectBits {
		java.WriteSlice(w, c.Palette, (*java.Writer).VarInt)
	}
	expected := expectedPalettedLongs(int(c.BitsPerEntry), entryCount)
	if len(c.Data) != expected {
		w.Fail(fmt.Errorf("v777: paletted container has %d longs, want %d for %d bpe/%d entries",
			len(c.Data), expected, c.BitsPerEntry, entryCount))
		return
	}
	for _, word := range c.Data {
		w.Uint64(word)
	}
}

func expectedPalettedLongs(bpe, entryCount int) int {
	if bpe <= 0 {
		return 0
	}
	vpl := 64 / bpe
	if vpl == 0 {
		return 0
	}
	return (entryCount + vpl - 1) / vpl
}

func decodePalettedContainer(r *java.Reader, maxIndirectBits, entryCount int) PalettedContainer {
	bpe := r.Byte()
	if r.Err() != nil {
		return PalettedContainer{}
	}
	if bpe == 0 {
		return PalettedContainer{BitsPerEntry: 0, Value: r.VarInt()}
	}
	if int(bpe) > 64 {
		r.Failf("v777: invalid paletted bits-per-entry %d", bpe)
		return PalettedContainer{}
	}
	var palette []int32
	if int(bpe) <= maxIndirectBits {
		palette = java.ReadSlice(r, entryCount, (*java.Reader).VarInt)
	}
	longCount := expectedPalettedLongs(int(bpe), entryCount)
	if longCount*8 > r.Len() {
		r.Failf("v777: paletted data %d bytes exceeds remaining %d", longCount*8, r.Len())
		return PalettedContainer{}
	}
	data := make([]uint64, longCount)
	for i := range data {
		data[i] = r.Uint64()
	}
	return PalettedContainer{
		BitsPerEntry: bpe,
		Palette:      palette,
		Data:         data,
	}
}

// LevelChunkSection is a 16x16x16 sub-chunk section in 26.3 wire order.
// 26.3 sends both BlockCount and FluidCount before States and Biomes.
type LevelChunkSection struct {
	BlockCount int16
	FluidCount int16
	States     PalettedContainer
	Biomes     PalettedContainer
}

func (s LevelChunkSection) encode(w *java.Writer) {
	s.encodeWith(w, false)
}

func (s LevelChunkSection) encodeWith(w *java.Writer, perBlockBiomes bool) {
	w.Int16(s.BlockCount)
	w.Int16(s.FluidCount)
	s.States.encode(w, 8, chunkSectionEntries)
	if perBlockBiomes {
		s.Biomes.encode(w, 8, chunkSectionEntries)
		return
	}
	s.Biomes.encode(w, 3, biomeSectionEntries)
}

func decodeLevelChunkSection(r *java.Reader) LevelChunkSection {
	return decodeLevelChunkSectionWith(r, false)
}

func decodeLevelChunkSectionWith(r *java.Reader, perBlockBiomes bool) LevelChunkSection {
	maxBiomeBits, biomeEntries := 3, biomeSectionEntries
	if perBlockBiomes {
		maxBiomeBits, biomeEntries = 8, chunkSectionEntries
	}
	return LevelChunkSection{
		BlockCount: r.Int16(),
		FluidCount: r.Int16(),
		States:     decodePalettedContainer(r, 8, chunkSectionEntries),
		Biomes:     decodePalettedContainer(r, maxBiomeBits, biomeEntries),
	}
}

// EncodeChunkSections encodes a slice of LevelChunkSection payloads into raw section bytes
// suitable for ChunkData.Data using 26.1–26.3 (4x4x4 noise-biome) biome containers.
func EncodeChunkSections(sections []LevelChunkSection) ([]byte, error) {
	return EncodeChunkSectionsWith(sections, false)
}

// EncodeChunkSectionsWith encodes a slice of LevelChunkSection payloads into raw section bytes.
// When perBlockBiomes is true (Java Edition 26.4+, protocol >= 778), section biomes are
// encoded as 16x16x16 (4096-entry, maxIndirectBits=8) PalettedContainers.
func EncodeChunkSectionsWith(sections []LevelChunkSection, perBlockBiomes bool) ([]byte, error) {
	w := java.Writer{B: make([]byte, 0, len(sections)*32)}
	for _, s := range sections {
		s.encodeWith(&w, perBlockBiomes)
	}
	return w.B, w.Err()
}

// DecodeChunkSections decodes sectionCount LevelChunkSections from raw ChunkData.Data
// using 26.1–26.3 (4x4x4 noise-biome) biome containers.
func DecodeChunkSections(data []byte, sectionCount int) ([]LevelChunkSection, error) {
	return DecodeChunkSectionsWith(data, sectionCount, false)
}

// DecodeChunkSectionsWith decodes sectionCount LevelChunkSections from raw ChunkData.Data.
// Set perBlockBiomes true for Java Edition 26.4+ (protocol >= 778).
func DecodeChunkSectionsWith(data []byte, sectionCount int, perBlockBiomes bool) ([]LevelChunkSection, error) {
	if sectionCount < 0 {
		return nil, fmt.Errorf("v777: negative chunk section count %d", sectionCount)
	}
	if sectionCount > len(data)/6 {
		return nil, fmt.Errorf("v777: chunk section count %d exceeds %d bytes", sectionCount, len(data))
	}
	r := java.NewReader(data)
	out := make([]LevelChunkSection, sectionCount)
	for i := range out {
		out[i] = decodeLevelChunkSectionWith(r, perBlockBiomes)
		if err := r.Err(); err != nil {
			return nil, err
		}
	}
	if r.Len() != 0 {
		return nil, fmt.Errorf("v777: %d trailing bytes in chunk sections", r.Len())
	}
	return out, nil
}

// PackHeightmapValues packs 256 column heightmap values into 64-bit big-endian words
// (bitsPerEntry = ceil(log2(worldHeight+1))).
func PackHeightmapValues(heights []int32, worldHeight int) []int64 {
	bpe := max(bits.Len(uint(max(worldHeight, 1))), 1)
	words := PackPalettedIndices(heights, bpe)
	out := make([]int64, len(words))
	for i, w := range words {
		out[i] = int64(w)
	}
	return out
}

// HeightmapEntry encodes one entry in ClientboundLevelChunkPacketData heightmaps.
type HeightmapEntry struct {
	TypeID int32
	Data   []int64
}

// BlockEntityInfo encodes one block entity entry inside ChunkData.
type BlockEntityInfo struct {
	PackedXZ uint8
	Y        int16
	TypeID   int32
	Tag      any // nil writes 0x00 (empty optional tag)
}

// PackBlockEntityXZ packs chunk-local (0..15) X and Z into the 8-bit wire byte.
func PackBlockEntityXZ(x, z int) uint8 {
	return uint8(((x & 15) << 4) | (z & 15))
}

// UnpackBlockEntityXZ extracts chunk-local X and Z from PackedXZ.
func UnpackBlockEntityXZ(packed uint8) (x, z int) {
	return int((packed >> 4) & 15), int(packed & 15)
}

func (b BlockEntityInfo) encode(w *java.Writer) {
	w.Byte(b.PackedXZ)
	w.Int16(b.Y)
	w.VarInt(b.TypeID)
	if b.Tag == nil {
		w.Byte(0)
		return
	}
	_ = w.NetworkNBT(b.Tag)
}

func decodeBlockEntityInfo(r *java.Reader) BlockEntityInfo {
	return BlockEntityInfo{
		PackedXZ: r.Byte(),
		Y:        r.Int16(),
		TypeID:   r.VarInt(),
		Tag:      r.NetworkNBT(),
	}
}

// ChunkData encodes ClientboundLevelChunkPacketData (heightmaps + sections bytes + block entities).
type ChunkData struct {
	Heightmaps    []HeightmapEntry
	Data          []byte
	BlockEntities []BlockEntityInfo
}

func (c ChunkData) encode(w *java.Writer) {
	java.WriteSlice(w, c.Heightmaps, func(w *java.Writer, h HeightmapEntry) {
		w.VarInt(h.TypeID)
		java.WriteSlice(w, h.Data, (*java.Writer).Int64)
	})
	w.ByteArray(c.Data)
	java.WriteSlice(w, c.BlockEntities, func(w *java.Writer, b BlockEntityInfo) {
		b.encode(w)
	})
}

func decodeChunkData(r *java.Reader) ChunkData {
	return ChunkData{
		Heightmaps: java.ReadSlice(r, 32, func(r *java.Reader) HeightmapEntry {
			return HeightmapEntry{
				TypeID: r.VarInt(),
				Data:   java.ReadSlice(r, 64, (*java.Reader).Int64),
			}
		}),
		Data:          r.ByteArrayMax(2 << 20),
		BlockEntities: java.ReadSlice(r, 65536, decodeBlockEntityInfo),
	}
}

// LightData encodes ClientboundLightUpdatePacketData (4 masks + 2048-byte light arrays).
type LightData struct {
	SkyYMask      []int64
	BlockYMask    []int64
	EmptySkyMask  []int64
	EmptyBlockMsk []int64
	SkyUpdates    [][]byte
	BlockUpdates  [][]byte
}

func encodeLightUpdates(w *java.Writer, updates [][]byte) {
	java.WriteSlice(w, updates, func(w *java.Writer, arr []byte) {
		if len(arr) != lightSectionBytes {
			w.Fail(fmt.Errorf("v777: light section byte length %d != %d", len(arr), lightSectionBytes))
			return
		}
		w.ByteArray(arr)
	})
}

func decodeLightUpdates(r *java.Reader) [][]byte {
	return java.ReadSlice(r, 64, func(r *java.Reader) []byte {
		return r.ByteArrayMax(lightSectionBytes)
	})
}

// EncodeWith writes l using ByteBufCodecs.BIT_SET (byte length + LE bytes)
// when byteBitSet is true (26.3+), or FriendlyByteBuf.writeBitSet (long count
// + big-endian int64 words) when false (26.1–26.2).
func (l LightData) EncodeWith(w *java.Writer, byteBitSet bool) {
	writeMask := (*java.Writer).BitSet
	if byteBitSet {
		writeMask = (*java.Writer).ByteBitSet
	}
	writeMask(w, l.SkyYMask)
	writeMask(w, l.BlockYMask)
	writeMask(w, l.EmptySkyMask)
	writeMask(w, l.EmptyBlockMsk)
	encodeLightUpdates(w, l.SkyUpdates)
	encodeLightUpdates(w, l.BlockUpdates)
}

func (l LightData) encode(w *java.Writer) { l.EncodeWith(w, true) }

// DecodeLightDataWith reads LightData using ByteBitSet when byteBitSet is true,
// or legacy long-array BitSet when false.
func DecodeLightDataWith(r *java.Reader, byteBitSet bool) LightData {
	readMask := (*java.Reader).BitSet
	if byteBitSet {
		readMask = (*java.Reader).ByteBitSet
	}
	return LightData{
		SkyYMask:      readMask(r),
		BlockYMask:    readMask(r),
		EmptySkyMask:  readMask(r),
		EmptyBlockMsk: readMask(r),
		SkyUpdates:    decodeLightUpdates(r),
		BlockUpdates:  decodeLightUpdates(r),
	}
}

func decodeLightData(r *java.Reader) LightData { return DecodeLightDataWith(r, true) }

// PlayS2CLevelChunkWithLightPacket is Play S2C 0x2E.
type PlayS2CLevelChunkWithLightPacket struct {
	X         int32
	Z         int32
	ChunkData ChunkData
	LightData LightData
}

func (p *PlayS2CLevelChunkWithLightPacket) ID() int32             { return PlayS2CLevelChunkWithLight }
func (p *PlayS2CLevelChunkWithLightPacket) Encode(w *java.Writer) { p.EncodeWith(w, true) }

// EncodeWith writes p using ByteBitSet when byteBitSet is true (26.3+),
// or legacy long-array BitSet when false (26.1–26.2).
func (p *PlayS2CLevelChunkWithLightPacket) EncodeWith(w *java.Writer, byteBitSet bool) {
	w.Int32(p.X)
	w.Int32(p.Z)
	p.ChunkData.encode(w)
	p.LightData.EncodeWith(w, byteBitSet)
}

func (p *PlayS2CLevelChunkWithLightPacket) Decode(r *java.Reader) { p.DecodeWith(r, true) }

// DecodeWith reads p using ByteBitSet when byteBitSet is true (26.3+),
// or legacy long-array BitSet when false (26.1–26.2).
func (p *PlayS2CLevelChunkWithLightPacket) DecodeWith(r *java.Reader, byteBitSet bool) {
	p.X = r.Int32()
	p.Z = r.Int32()
	p.ChunkData = decodeChunkData(r)
	p.LightData = DecodeLightDataWith(r, byteBitSet)
}

// PlayS2CLightUpdatePacket is Play S2C 0x31.
type PlayS2CLightUpdatePacket struct {
	X         int32
	Z         int32
	LightData LightData
}

func (p *PlayS2CLightUpdatePacket) ID() int32             { return PlayS2CLightUpdate }
func (p *PlayS2CLightUpdatePacket) Encode(w *java.Writer) { p.EncodeWith(w, true) }

// EncodeWith writes p using ByteBitSet when byteBitSet is true (26.3+),
// or legacy long-array BitSet when false (26.1–26.2).
func (p *PlayS2CLightUpdatePacket) EncodeWith(w *java.Writer, byteBitSet bool) {
	w.VarInt(p.X)
	w.VarInt(p.Z)
	p.LightData.EncodeWith(w, byteBitSet)
}
func (p *PlayS2CLightUpdatePacket) Decode(r *java.Reader) {
	p.X = r.VarInt()
	p.Z = r.VarInt()
	p.LightData = decodeLightData(r)
}

// PlayS2CForgetLevelChunkPacket is Play S2C 0x26.
type PlayS2CForgetLevelChunkPacket struct {
	Pos ChunkPos
}

func (p *PlayS2CForgetLevelChunkPacket) ID() int32             { return PlayS2CForgetLevelChunk }
func (p *PlayS2CForgetLevelChunkPacket) Encode(w *java.Writer) { w.Int64(p.Pos.Pack()) }
func (p *PlayS2CForgetLevelChunkPacket) Decode(r *java.Reader) { p.Pos = UnpackChunkPos(r.Int64()) }

// PlayS2CChunkBatchStartPacket is Play S2C 0x0C.
type PlayS2CChunkBatchStartPacket struct{}

func (p *PlayS2CChunkBatchStartPacket) ID() int32           { return PlayS2CChunkBatchStart }
func (p *PlayS2CChunkBatchStartPacket) Encode(*java.Writer) {}
func (p *PlayS2CChunkBatchStartPacket) Decode(*java.Reader) {}

// PlayS2CChunkBatchFinishedPacket is Play S2C 0x0B.
type PlayS2CChunkBatchFinishedPacket struct {
	BatchSize int32
}

func (p *PlayS2CChunkBatchFinishedPacket) ID() int32             { return PlayS2CChunkBatchFinished }
func (p *PlayS2CChunkBatchFinishedPacket) Encode(w *java.Writer) { w.VarInt(p.BatchSize) }
func (p *PlayS2CChunkBatchFinishedPacket) Decode(r *java.Reader) { p.BatchSize = r.VarInt() }

// ChunkBiomeData is one chunk column's packed biome containers inside PlayS2CChunksBiomesPacket.
type ChunkBiomeData struct {
	Pos    ChunkPos
	Buffer []byte
}

// PlayS2CChunksBiomesPacket is Play S2C 0x0D.
type PlayS2CChunksBiomesPacket struct {
	Chunks []ChunkBiomeData
}

func (p *PlayS2CChunksBiomesPacket) ID() int32 { return PlayS2CChunksBiomes }
func (p *PlayS2CChunksBiomesPacket) Encode(w *java.Writer) {
	java.WriteSlice(w, p.Chunks, func(w *java.Writer, c ChunkBiomeData) {
		w.Int64(c.Pos.Pack())
		w.ByteArray(c.Buffer)
	})
}
func (p *PlayS2CChunksBiomesPacket) Decode(r *java.Reader) {
	p.Chunks = java.ReadSlice(r, 4096, func(r *java.Reader) ChunkBiomeData {
		return ChunkBiomeData{
			Pos:    UnpackChunkPos(r.Int64()),
			Buffer: r.ByteArrayMax(2 << 20),
		}
	})
}

// PlayS2CSetChunkCacheCenterPacket is Play S2C 0x60.
type PlayS2CSetChunkCacheCenterPacket struct {
	X int32
	Z int32
}

func (p *PlayS2CSetChunkCacheCenterPacket) ID() int32 { return PlayS2CSetChunkCacheCenter }
func (p *PlayS2CSetChunkCacheCenterPacket) Encode(w *java.Writer) {
	w.VarInt(p.X)
	w.VarInt(p.Z)
}
func (p *PlayS2CSetChunkCacheCenterPacket) Decode(r *java.Reader) {
	p.X = r.VarInt()
	p.Z = r.VarInt()
}

// PlayS2CSetChunkCacheRadiusPacket is Play S2C 0x61.
type PlayS2CSetChunkCacheRadiusPacket struct{ Radius int32 }

func (p *PlayS2CSetChunkCacheRadiusPacket) ID() int32             { return PlayS2CSetChunkCacheRadius }
func (p *PlayS2CSetChunkCacheRadiusPacket) Encode(w *java.Writer) { w.VarInt(p.Radius) }
func (p *PlayS2CSetChunkCacheRadiusPacket) Decode(r *java.Reader) { p.Radius = r.VarInt() }

// PlayS2CSetSimulationDistancePacket is Play S2C 0x71.
type PlayS2CSetSimulationDistancePacket struct{ SimulationDistance int32 }

func (p *PlayS2CSetSimulationDistancePacket) ID() int32             { return PlayS2CSetSimulationDistance }
func (p *PlayS2CSetSimulationDistancePacket) Encode(w *java.Writer) { w.VarInt(p.SimulationDistance) }
func (p *PlayS2CSetSimulationDistancePacket) Decode(r *java.Reader) {
	p.SimulationDistance = r.VarInt()
}

// PlayS2CBlockUpdatePacket is Play S2C 0x08.
type PlayS2CBlockUpdatePacket struct {
	Pos        java.Position
	BlockState int32
}

func (p *PlayS2CBlockUpdatePacket) ID() int32 { return PlayS2CBlockUpdate }
func (p *PlayS2CBlockUpdatePacket) Encode(w *java.Writer) {
	w.Position(p.Pos)
	w.VarInt(p.BlockState)
}
func (p *PlayS2CBlockUpdatePacket) Decode(r *java.Reader) {
	p.Pos = r.Position()
	p.BlockState = r.VarInt()
}

// SectionBlockEntry packs a 12-bit section-local coordinate and block state ID.
type SectionBlockEntry struct {
	LocalPos   uint16
	BlockState int32
}

// PackSectionLocalPos packs 4-bit section coordinates: (x&15)<<8 | (z&15)<<4 | (y&15).
func PackSectionLocalPos(x, y, z int) uint16 {
	return uint16(((x & 15) << 8) | ((z & 15) << 4) | (y & 15))
}

// UnpackSectionLocalPos extracts section-local X, Y, Z from a packed LocalPos.
func UnpackSectionLocalPos(pos uint16) (x, y, z int) {
	return int((pos >> 8) & 15), int(pos & 15), int((pos >> 4) & 15)
}

// PlayS2CSectionBlocksUpdatePacket is Play S2C 0x56.
type PlayS2CSectionBlocksUpdatePacket struct {
	SectionPos SectionPos
	Blocks     []SectionBlockEntry
}

func (p *PlayS2CSectionBlocksUpdatePacket) ID() int32 { return PlayS2CSectionBlocksUpdate }
func (p *PlayS2CSectionBlocksUpdatePacket) Encode(w *java.Writer) {
	w.Int64(p.SectionPos.Pack())
	java.WriteSlice(w, p.Blocks, func(w *java.Writer, b SectionBlockEntry) {
		w.VarLong((int64(b.BlockState) << 12) | int64(b.LocalPos&0xFFF))
	})
}
func (p *PlayS2CSectionBlocksUpdatePacket) Decode(r *java.Reader) {
	p.SectionPos = UnpackSectionPos(r.Int64())
	p.Blocks = java.ReadSlice(r, 4096, func(r *java.Reader) SectionBlockEntry {
		v := r.VarLong()
		return SectionBlockEntry{
			LocalPos:   uint16(v & 0xFFF),
			BlockState: int32(v >> 12),
		}
	})
}

// PlayS2CBlockChangedAckPacket is Play S2C 0x04.
type PlayS2CBlockChangedAckPacket struct{ Sequence int32 }

func (p *PlayS2CBlockChangedAckPacket) ID() int32             { return PlayS2CBlockChangedAck }
func (p *PlayS2CBlockChangedAckPacket) Encode(w *java.Writer) { w.VarInt(p.Sequence) }
func (p *PlayS2CBlockChangedAckPacket) Decode(r *java.Reader) { p.Sequence = r.VarInt() }

// PlayS2CBlockDestructionPacket is Play S2C 0x05.
type PlayS2CBlockDestructionPacket struct {
	EntityID int32
	Pos      java.Position
	Progress uint8
}

func (p *PlayS2CBlockDestructionPacket) ID() int32 { return PlayS2CBlockDestruction }
func (p *PlayS2CBlockDestructionPacket) Encode(w *java.Writer) {
	w.VarInt(p.EntityID)
	w.Position(p.Pos)
	w.Byte(p.Progress)
}
func (p *PlayS2CBlockDestructionPacket) Decode(r *java.Reader) {
	p.EntityID = r.VarInt()
	p.Pos = r.Position()
	p.Progress = r.Byte()
}

// PlayS2CBlockEntityDataPacket is Play S2C 0x06.
type PlayS2CBlockEntityDataPacket struct {
	Pos    java.Position
	TypeID int32
	Tag    any
}

func (p *PlayS2CBlockEntityDataPacket) ID() int32 { return PlayS2CBlockEntityData }
func (p *PlayS2CBlockEntityDataPacket) Encode(w *java.Writer) {
	w.Position(p.Pos)
	w.VarInt(p.TypeID)
	_ = w.NetworkNBT(p.Tag)
}
func (p *PlayS2CBlockEntityDataPacket) Decode(r *java.Reader) {
	p.Pos = r.Position()
	p.TypeID = r.VarInt()
	p.Tag = r.NetworkNBT()
}

// PlayS2CBlockEventPacket is Play S2C 0x07.
type PlayS2CBlockEventPacket struct {
	Pos     java.Position
	B0      uint8
	B1      uint8
	BlockID int32
}

func (p *PlayS2CBlockEventPacket) ID() int32 { return PlayS2CBlockEvent }
func (p *PlayS2CBlockEventPacket) Encode(w *java.Writer) {
	w.Position(p.Pos)
	w.Byte(p.B0)
	w.Byte(p.B1)
	w.VarInt(p.BlockID)
}
func (p *PlayS2CBlockEventPacket) Decode(r *java.Reader) {
	p.Pos = r.Position()
	p.B0 = r.Byte()
	p.B1 = r.Byte()
	p.BlockID = r.VarInt()
}

// PlayS2CLevelEventPacket is Play S2C 0x2F.
type PlayS2CLevelEventPacket struct {
	Type        int32
	Pos         java.Position
	Data        int32
	GlobalEvent bool
}

func (p *PlayS2CLevelEventPacket) ID() int32 { return PlayS2CLevelEvent }
func (p *PlayS2CLevelEventPacket) Encode(w *java.Writer) {
	w.Int32(p.Type)
	w.Position(p.Pos)
	w.Int32(p.Data)
	w.Bool(p.GlobalEvent)
}
func (p *PlayS2CLevelEventPacket) Decode(r *java.Reader) {
	p.Type = r.Int32()
	p.Pos = r.Position()
	p.Data = r.Int32()
	p.GlobalEvent = r.Bool()
}
