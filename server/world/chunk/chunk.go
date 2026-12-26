package chunk

import (
	"maps"
	"math"
	"slices"

	"github.com/dm-vev/adamant/server/block/cube"
)

// Chunk is a segment in the world with a size of 16x16x256 blocks. A chunk contains multiple sub chunks
// and stores other information such as biomes.
// It is not safe to call methods on Chunk simultaneously from multiple goroutines.
type Chunk struct {
	// r holds the (vertical) range of the Chunk. It includes both the minimum and maximum coordinates.
	r cube.Range
	// br is the block registry used for this chunk.
	br BlockRegistry
	// air is the runtime ID of air.
	air uint32
	// recalculateHeightMap is true if the chunk's height map should be recalculated on the next call to the HeightMap
	// function.
	recalculateHeightMap bool
	// heightMap is the height map of the chunk.
	heightMap HeightMap
	// sub holds all sub chunks part of the chunk. The pointers held by the array are nil if no sub chunk is
	// allocated at the indices.
	sub []*SubChunk
	// biomes is an array of biome IDs. There is one biome ID for every column in the chunk.
	biomes []*PalettedStorage
	// missingBlockStates records block states with canonical properties omitted for later reconstruction.
	missingBlockStates map[missingBlockStateKey][]string
}

type missingBlockStateKey struct {
	position cube.Pos
	layer    uint8
}

// MissingBlockState describes a block state whose canonical properties were omitted for reconstruction.
type MissingBlockState struct {
	Position   cube.Pos
	Layer      uint8
	Properties []string
}

// MissingBlockStates returns block states with omitted canonical properties.
func (chunk *Chunk) MissingBlockStates() []MissingBlockState {
	states := make([]MissingBlockState, 0, len(chunk.missingBlockStates))
	for key, properties := range chunk.missingBlockStates {
		states = append(states, MissingBlockState{
			Position: key.position, Layer: key.layer, Properties: slices.Clone(properties),
		})
	}
	slices.SortFunc(states, func(a, b MissingBlockState) int {
		for axis := range 3 {
			if a.Position[axis] < b.Position[axis] {
				return -1
			}
			if a.Position[axis] > b.Position[axis] {
				return 1
			}
		}
		if a.Layer < b.Layer {
			return -1
		}
		if a.Layer > b.Layer {
			return 1
		}
		return 0
	})
	return states
}

// CanonicalizeMissingBlockState moves one resolved cell off its partial palette entry.
// The entry remains partial when other cells still use it.
func (chunk *Chunk) CanonicalizeMissingBlockState(pos cube.Pos, layer uint8) bool {
	sub := chunk.SubChunk(int16(pos[1]))
	if int(layer) >= len(sub.storages) {
		return false
	}
	storage := sub.storages[layer]
	x, y, z := byte(int(pos[0])&15), byte(int(pos[1])&15), byte(int(pos[2])&15)
	paletteIndex := storage.paletteIndex(x, y, z)
	canonicalStateID := storage.StateID(x, y, z)
	if _, partial := storage.missingStateEntries[paletteIndex]; !partial {
		chunk.clearMissingBlockState(pos, layer)
		return true
	}
	rid := storage.palette.Value(paletteIndex)
	for index, candidate := range storage.palette.values {
		if candidate == rid {
			if _, partial := storage.missingStateEntries[uint16(index)]; !partial {
				storage.setPaletteIndex(x, y, z, uint16(index))
				storage.SetStateID(x, y, z, canonicalStateID)
				chunk.clearMissingBlockState(pos, layer)
				return true
			}
		}
	}
	if len(storage.palette.values) > math.MaxInt16 {
		return false
	}
	index, resize := storage.palette.Add(rid)
	if index < 0 {
		return false
	}
	if resize {
		storage.resize(storage.palette.size)
	}
	storage.setPaletteIndex(x, y, z, uint16(index))
	storage.SetStateID(x, y, z, canonicalStateID)
	chunk.clearMissingBlockState(pos, layer)
	return true
}
func (chunk *Chunk) clearMissingBlockState(pos cube.Pos, layer uint8) {
	pos[0] &= 15
	pos[2] &= 15
	delete(chunk.missingBlockStates, missingBlockStateKey{position: pos, layer: layer})
}

// New initialises a new chunk and returns it, so that it may be used.
// The BlockRegistry passed must be finalized and must correspond to the runtime IDs used in the chunk's storages.
func New(br BlockRegistry, r cube.Range) *Chunk {
	return newChunk(br, r, true)
}

func newChunk(br BlockRegistry, r cube.Range, initBiomes bool) *Chunk {
	n := (r.Height() >> 4) + 1
	sub := make([]*SubChunk, n)
	subBacking := make([]SubChunk, n)
	biomes := make([]*PalettedStorage, n)
	air := br.AirRuntimeID()
	for i := range n {
		subBacking[i].air = air
		sub[i] = &subBacking[i]
		if initBiomes {
			biomes[i] = zeroBiomeStorage
		}
	}
	return &Chunk{
		r:                    r,
		br:                   br,
		air:                  air,
		sub:                  sub,
		biomes:               biomes,
		recalculateHeightMap: true,
	}
}

// cloneBiomes clones a chunk's biome slice while preserving intra-chunk pointer
// sharing, without sharing any mutable storage between source and clone.
func cloneBiomes(src []*PalettedStorage) []*PalettedStorage {
	dst := make([]*PalettedStorage, len(src))
	for i, b := range src {
		if b == zeroBiomeStorage {
			dst[i] = zeroBiomeStorage
			continue
		}
		if i > 0 && b == src[i-1] {
			dst[i-1].markShared()
			dst[i] = dst[i-1]
			continue
		}
		if b.isShared() {
			reused := false
			for j := range i {
				if src[j] == b {
					dst[j].markShared()
					dst[i] = dst[j]
					reused = true
					break
				}
			}
			if reused {
				continue
			}
		}
		dst[i] = b.Clone()
	}
	return dst
}

func cloneSubChunks(src []*SubChunk, withLight bool) []*SubChunk {
	n := len(src)
	sub := make([]*SubChunk, n)
	subBacking := make([]SubChunk, n)
	totalStorages, totalIndices, totalValues := 0, 0, 0
	for _, s := range src {
		totalStorages += len(s.storages)
		for _, st := range s.storages {
			totalIndices += len(st.indices)
			totalValues += len(st.palette.values)
		}
	}
	var (
		storagePtrs []*PalettedStorage
		pairSlab    []palettedStorageWithPalette
		indicesSlab []uint32
		valuesSlab  []uint32
	)
	if totalStorages > 0 {
		storagePtrs = make([]*PalettedStorage, totalStorages)
		pairSlab = make([]palettedStorageWithPalette, totalStorages)
	}
	if totalIndices > 0 {
		indicesSlab = make([]uint32, totalIndices)
	}
	if totalValues > 0 {
		valuesSlab = make([]uint32, totalValues)
	}
	stOff, idxOff, valOff := 0, 0, 0
	for i, s := range src {
		dst := &subBacking[i]
		dst.air = s.air
		if k := len(s.storages); k != 0 {
			slice := storagePtrs[stOff : stOff+k : stOff+k]
			for j, st := range s.storages {
				var idxSlice []uint32
				if ni := len(st.indices); ni != 0 {
					idxSlice = indicesSlab[idxOff : idxOff+ni : idxOff+ni]
					copy(idxSlice, st.indices)
					idxOff += ni
				}
				var valSlice []uint32
				if nv := len(st.palette.values); nv != 0 {
					valSlice = valuesSlab[valOff : valOff+nv : valOff+nv]
					copy(valSlice, st.palette.values)
					valOff += nv
				}
				slice[j] = st.cloneInto(&pairSlab[stOff+j], idxSlice, valSlice)
			}
			stOff += k
			dst.storages = slice
		}
		if withLight {
			dst.blockLight = cloneLight(s.blockLight)
			dst.skyLight = cloneLight(s.skyLight)
		} else {
			dst.blockLight = noLight
			dst.skyLight = noLight
		}
		sub[i] = dst
	}
	return sub
}

// Clone returns an independent copy of the Chunk.
func (chunk *Chunk) Clone() *Chunk {
	recalc := chunk.recalculateHeightMap
	var hm HeightMap
	if !recalc && len(chunk.heightMap) != 0 {
		hm = slices.Clone(chunk.heightMap)
	} else {
		recalc = true
	}
	clone := &Chunk{
		r:                    chunk.r,
		br:                   chunk.br,
		air:                  chunk.air,
		recalculateHeightMap: recalc,
		heightMap:            hm,
		sub:                  cloneSubChunks(chunk.sub, true),
		biomes:               cloneBiomes(chunk.biomes),
	}
	if len(chunk.missingBlockStates) != 0 {
		clone.missingBlockStates = maps.Clone(chunk.missingBlockStates)
		for key, properties := range clone.missingBlockStates {
			clone.missingBlockStates[key] = slices.Clone(properties)
		}
	}
	return clone
}

// CloneBlocks returns a copy of the chunk as Clone does, but for its light:
// every sub-chunk of the copy is dark. It is the copy a save takes, as the
// encodings that store a chunk leave its light out, and copying the light
// would double what the copy costs.
func (chunk *Chunk) CloneBlocks() *Chunk {
	clone := &Chunk{
		r:                    chunk.r,
		br:                   chunk.br,
		air:                  chunk.air,
		recalculateHeightMap: true,
		sub:                  cloneSubChunks(chunk.sub, false),
		biomes:               cloneBiomes(chunk.biomes),
	}
	if len(chunk.missingBlockStates) != 0 {
		clone.missingBlockStates = maps.Clone(chunk.missingBlockStates)
		for key, properties := range clone.missingBlockStates {
			clone.missingBlockStates[key] = slices.Clone(properties)
		}
	}
	return clone
}

// Equals returns if the chunk passed is equal to the current one
func (chunk *Chunk) Equals(c *Chunk) bool {
	if !chunk.recalculateHeightMap && !c.recalculateHeightMap && !slices.Equal(c.heightMap, chunk.heightMap) {
		return false
	}

	if c.r != chunk.r || c.air != chunk.air || len(c.sub) != len(chunk.sub) {
		return false
	}

	for i, s := range c.sub {
		if !s.Equals(chunk.sub[i]) {
			return false
		}
	}

	return true
}

// Range returns the cube.Range of the Chunk as passed to New.
func (chunk *Chunk) Range() cube.Range {
	return chunk.r
}

// BlockRegistry returns the registry defining this chunk's block runtime IDs.
func (chunk *Chunk) BlockRegistry() BlockRegistry {
	return chunk.br
}

// Sub returns a list of all sub chunks present in the chunk.
func (chunk *Chunk) Sub() []*SubChunk {
	return chunk.sub
}

// BiomeStorages returns the paletted storages of the biomes of the chunk, one
// for each sub-chunk from the bottom. The slice belongs to the chunk, and
// individual storages may be shared copy-on-write across sub-chunks or chunks;
// callers must clone a storage before mutating it in place.
func (chunk *Chunk) BiomeStorages() []*PalettedStorage {
	return chunk.biomes
}

// Block returns the runtime ID of the block at a given x, y and z in a chunk at the given layer. If no
// sub chunk exists at the given y, the block is assumed to be air.
func (chunk *Chunk) Block(x uint8, y int16, z uint8, layer uint8) uint32 {
	sub := chunk.sub[chunk.SubIndex(y)]
	if uint8(len(sub.storages)) <= layer {
		return chunk.air
	}
	return sub.storages[layer].At(x, uint8(y), z)
}

// Native returns what Block returns for both layers and what StateID
// returns at a given x, y and z, finding the sub chunk and the first layer's
// palette index once.
func (chunk *Chunk) Native(x uint8, y int16, z uint8) (block, liquid, stateID uint32) {
	sub := chunk.sub[chunk.SubIndex(y)]
	switch len(sub.storages) {
	case 0:
		return chunk.air, chunk.air, 0
	case 1:
		block, stateID = sub.storages[0].valueAndStateID(x, uint8(y), z)
		return block, chunk.air, stateID
	}
	block, stateID = sub.storages[0].valueAndStateID(x, uint8(y), z)
	return block, sub.storages[1].At(x, uint8(y), z), stateID
}

// StateID returns the source Java state ID for the primary block cell, or zero when absent.
func (chunk *Chunk) StateID(x uint8, y int16, z uint8) uint32 {
	sub := chunk.sub[chunk.SubIndex(y)]
	if len(sub.storages) == 0 {
		return 0
	}
	return sub.storages[0].StateID(x, uint8(y), z)
}

// SetJavaStateID attaches source Java metadata to the primary block cell without changing its native state.
func (chunk *Chunk) SetStateID(x uint8, y int16, z uint8, id uint32) {
	sub := chunk.sub[chunk.SubIndex(y)]
	if id == 0 && len(sub.storages) == 0 {
		return
	}
	sub.Layer(0).SetStateID(x, uint8(y), z, id)
}

// SetBlock sets the runtime ID of a block at a given x, y and z in a chunk at the given layer. If no
// SubChunk exists at the given y, a new SubChunk is created and the block is set.
func (chunk *Chunk) SetBlock(x uint8, y int16, z uint8, layer uint8, block uint32) {
	sub := chunk.sub[chunk.SubIndex(y)]
	if layer != 0 && len(sub.storages) != 0 {
		sub.storages[0].SetStateID(x, uint8(y), z, 0)
	}
	if uint8(len(sub.storages)) <= layer && block == chunk.air {
		// Air was set at n layer, but there were less than n layers, so there already was air there.
		return
	}
	if uint8(len(sub.storages)) <= layer {
		sub.Layer(layer).Set(x, uint8(y), z, block)
		chunk.recalculateHeightMap = true
		return
	}
	sub.storages[layer].Set(x, uint8(y), z, block)
	chunk.recalculateHeightMap = true
}

// LayerStorageWithTwoRuntimeIDs returns the storage for a layer and ensures both runtime IDs are present.
// The palette indices for runtimeID1 and runtimeID2 are returned in that order.
// If the layer does not exist yet, it is initialised directly with a palette containing air and the runtime IDs.
func (chunk *Chunk) LayerStorageWithTwoRuntimeIDs(y int16, layer uint8, runtimeID1, runtimeID2 uint32) (*PalettedStorage, uint16, uint16) {
	sub := chunk.sub[chunk.SubIndex(y)]
	if uint8(len(sub.storages)) <= layer {
		valueCount := 1
		index1, index2 := uint16(0), uint16(0)
		if runtimeID1 != sub.air {
			index1 = uint16(valueCount)
			valueCount++
		}
		switch runtimeID2 {
		case sub.air:
			index2 = 0
		case runtimeID1:
			index2 = index1
		default:
			index2 = uint16(valueCount)
			valueCount++
		}

		valuesCopy := make([]uint32, valueCount)
		valuesCopy[0] = sub.air
		writeIndex := 1
		if index1 != 0 {
			valuesCopy[writeIndex] = runtimeID1
			writeIndex++
		}
		if index2 != 0 && runtimeID2 != runtimeID1 {
			valuesCopy[writeIndex] = runtimeID2
		}
		size := paletteSizeFor(valueCount)
		var indices []uint32
		if n := size.uint32s(); n > 0 {
			indices = make([]uint32, n)
		}
		storage := newPalettedStorageWithValues(indices, size, valuesCopy)

		currentLayers := uint8(len(sub.storages))
		for currentLayers < layer {
			sub.storages = append(sub.storages, emptyStorage(sub.air))
			currentLayers++
		}
		if currentLayers == layer {
			sub.storages = append(sub.storages, storage)
		} else {
			sub.storages[layer] = storage
		}
		return storage, index1, index2
	}

	storage := sub.storages[layer]
	index1 := storage.palette.Index(runtimeID1)
	index2 := storage.palette.Index(runtimeID2)
	need := 0
	if index1 == -1 {
		need++
	}
	if index2 == -1 && runtimeID2 != runtimeID1 {
		need++
	}
	if need > 0 && storage.palette.Len()+need > math.MaxInt16+1 {
		storage.compact()
		index1 = storage.palette.Index(runtimeID1)
		index2 = storage.palette.Index(runtimeID2)
	}
	if index1 == -1 {
		index1 = storage.addNew(runtimeID1)
	}
	if index2 == -1 {
		index2 = storage.addNew(runtimeID2)
	}
	if index1 < 0 || index2 < 0 {
		return storage, 0, 0
	}
	return storage, uint16(index1), uint16(index2)
}

// Biome returns the biome ID at a specific column in the chunk.
func (chunk *Chunk) Biome(x uint8, y int16, z uint8) uint32 {
	return chunk.biomes[chunk.SubIndex(y)].At(x, uint8(y), z)
}

// SetBiome sets the biome ID at a specific column in the chunk.
func (chunk *Chunk) SetBiome(x uint8, y int16, z uint8, biome uint32) {
	idx := chunk.SubIndex(y)
	storage := chunk.biomes[idx]
	if storage.isShared() {
		if storage.At(x, uint8(y), z) == biome {
			return
		}
		storage = storage.Clone()
		chunk.biomes[idx] = storage
	}
	storage.Set(x, uint8(y), z, biome)
}

// FillBiomes2D fills all biome storages in the chunk from a 16x16 biome grid.
// The biomes slice must be indexed as x + z*16 and have length at least 256.
// Every Y level in a column receives the same biome ID.
func (chunk *Chunk) FillBiomes2D(biomes []uint32) {
	if len(biomes) < 16*16 {
		return
	}

	var columnPaletteIndex [16 * 16]uint16
	var paletteBuf [16]uint32
	paletteValues := paletteBuf[:0]
	for i, biome := range biomes[:16*16] {
		index := uint16(0xffff)
		for j, v := range paletteValues {
			if v == biome {
				index = uint16(j)
				break
			}
		}
		if index == 0xffff {
			index = uint16(len(paletteValues))
			paletteValues = append(paletteValues, biome)
		}
		columnPaletteIndex[i] = index
	}

	size := paletteSizeFor(len(paletteValues))
	var storage *PalettedStorage
	switch {
	case size == 0 && paletteValues[0] == 0:
		storage = zeroBiomeStorage
	case size == 0:
		storage = emptyStorage(paletteValues[0])
		if len(chunk.biomes) > 1 {
			storage.markShared()
		}
	default:
		valuesCopy := make([]uint32, len(paletteValues))
		copy(valuesCopy, paletteValues)
		storage = newPalettedStorageWithValues(make([]uint32, size.uint32s()), size, valuesCopy)
		fillColumns2D(storage, &columnPaletteIndex)
		if len(chunk.biomes) > 1 {
			storage.markShared()
		}
	}
	for i := range chunk.biomes {
		chunk.biomes[i] = storage
	}
}

func fillColumns2D(storage *PalettedStorage, colIdx *[16 * 16]uint16) {
	switch storage.bitsPerIndex {
	case 1:
		for x := range 16 {
			for halfZ := range 8 {
				z := halfZ << 1
				lo := uint32(colIdx[x+z*16]) * 0x0000ffff
				hi := uint32(colIdx[x+(z+1)*16]) * 0xffff0000
				storage.indices[(x<<3)|halfZ] = lo | hi
			}
		}
	case 2:
		for x := range 16 {
			for z := range 16 {
				storage.indices[(x<<4)|z] = uint32(colIdx[x+z*16]) * 0x55555555
			}
		}
	case 4:
		for x := range 16 {
			for z := range 16 {
				w := uint32(colIdx[x+z*16]) * 0x11111111
				base := ((x << 4) | z) << 1
				storage.indices[base], storage.indices[base+1] = w, w
			}
		}
	case 8:
		for x := range 16 {
			for z := range 16 {
				w := uint32(colIdx[x+z*16]) * 0x01010101
				base := ((x << 4) | z) << 2
				storage.indices[base], storage.indices[base+1] = w, w
				storage.indices[base+2], storage.indices[base+3] = w, w
			}
		}
	default:
		for x := byte(0); x < 16; x++ {
			for z := byte(0); z < 16; z++ {
				index := colIdx[int(x)+int(z)*16]
				for y := byte(0); y < 16; y++ {
					storage.setPaletteIndex(x, y, z, index)
				}
			}
		}
	}
}

// Light returns the light level at a specific position in the chunk.
func (chunk *Chunk) Light(x uint8, y int16, z uint8) uint8 {
	ux, uy, uz, sub := x&0xf, uint8(y&0xf), z&0xf, chunk.SubChunk(y)
	sky := sub.SkyLight(ux, uy, uz)
	if sky == 15 {
		// The skylight was already on the maximum value, so return it without checking block light.
		return sky
	}
	if block := sub.BlockLight(ux, uy, uz); block > sky {
		return block
	}
	return sky
}

// SkyLight returns the skylight level at a specific position in the chunk.
func (chunk *Chunk) SkyLight(x uint8, y int16, z uint8) uint8 {
	return chunk.SubChunk(y).SkyLight(x&15, uint8(y&15), z&15)
}

// HighestLightBlocker iterates from the highest non-empty sub chunk downwards to find the Y value of the
// highest block that completely blocks any light from going through. If none is found, the value returned is
// the minimum height.
func (chunk *Chunk) HighestLightBlocker(x, z uint8) int16 {
	return chunk.highestLightBlocker(x, z, false, false)
}

// highestLightBlocker iterates from the highest non-empty sub chunk downwards
// to find the Y value of the highest block that completely blocks any light
// from going through. If none is found, the value returned is the minimum
// height. If addOne is true, one is added to the Y returned if a block was
// found. includeDiffusers also considers partially filtering blocks, as required
// by the skylight height map; HighestLightBlocker retains its opaque-only query.
func (chunk *Chunk) highestLightBlocker(x, z uint8, includeDiffusers, addOne bool) int16 {
	var plus int16
	if addOne {
		plus++
	}
	for index := int16(len(chunk.sub) - 1); index >= 0; index-- {
		if sub := chunk.sub[index]; !sub.Empty() {
			for y := 15; y >= 0; y-- {
				filter := chunk.br.FilteringBlock(sub.storages[0].At(x, uint8(y), z))
				if filter == 15 || (includeDiffusers && filter != 0) {
					return int16(y) | chunk.SubY(index) + plus
				}
			}
		}
	}
	return int16(chunk.r[0])
}

// HighestBlock iterates from the highest non-empty sub chunk downwards to find the Y value of the highest
// non-air block at an x and z. If no blocks are present in the column, the minimum height is returned.
func (chunk *Chunk) HighestBlock(x, z uint8) int16 {
	for index := int16(len(chunk.sub) - 1); index >= 0; index-- {
		if sub := chunk.sub[index]; !sub.Empty() {
			for y := 15; y >= 0; y-- {
				if rid := sub.storages[0].At(x, uint8(y), z); rid != chunk.air {
					return int16(y) | chunk.SubY(index)
				}
			}
		}
	}
	return int16(chunk.r[0])
}

// HighestBlocks sets heights[x<<4|z] to what HighestBlock returns for x and
// z, for every x and z of the chunk, walking each sub chunk once.
func (chunk *Chunk) HighestBlocks(heights *[256]int16) {
	var found [256]bool
	left := len(heights)
	for index := int16(len(chunk.sub) - 1); index >= 0 && left > 0; index-- {
		sub := chunk.sub[index]
		if sub.Empty() {
			continue
		}
		storage, subY := sub.storages[0], chunk.SubY(index)
		for i := range heights {
			if found[i] {
				continue
			}
			for y := 15; y >= 0; y-- {
				if storage.At(uint8(i>>4), uint8(y), uint8(i)) != chunk.air {
					heights[i], found[i] = int16(y)|subY, true
					left--
					break
				}
			}
		}
	}
	for i := range heights {
		if !found[i] {
			heights[i] = int16(chunk.r[0])
		}
	}
}

// InvalidateHeightMap marks the chunk's height map as needing recalculation on
// the next call to HeightMap.
func (chunk *Chunk) InvalidateHeightMap() {
	chunk.recalculateHeightMap = true
}

// HeightMap returns the height map of the chunk. If the chunk is edited, the height map will be recalculated on the
// next call to this function.
func (chunk *Chunk) HeightMap() HeightMap {
	if chunk.recalculateHeightMap {
		if len(chunk.heightMap) == 0 {
			chunk.heightMap = make(HeightMap, 256)
		}
		for x := uint8(0); x < 16; x++ {
			for z := uint8(0); z < 16; z++ {
				chunk.heightMap.Set(x, z, chunk.highestLightBlocker(x, z, true, true))
			}
		}
		chunk.recalculateHeightMap = false
	}
	return chunk.heightMap
}

// Compact compacts the chunk as much as possible, getting rid of any sub chunks that are empty, and compacts
// all storages in the sub chunks to occupy as little space as possible.
// Compact should be called right before the chunk is saved in order to optimise the storage space.
func (chunk *Chunk) Compact() {
	for i := range chunk.sub {
		chunk.sub[i].compact()
	}
	chunk.deduplicateBiomes()
}

// deduplicateBiomes shares pointers among equal biome storages in the chunk
// using copy-on-write without altering any palette or bit width.
func (chunk *Chunk) deduplicateBiomes() {
	for i, b := range chunk.biomes {
		if b == nil || b == zeroBiomeStorage {
			continue
		}
		if b.bitsPerIndex == 0 && len(b.palette.values) == 1 && b.palette.values[0] == 0 {
			chunk.biomes[i] = zeroBiomeStorage
			continue
		}
		if i > 0 {
			prev := chunk.biomes[i-1]
			if b == prev {
				continue
			}
			if b.Equal(prev) {
				prev.markShared()
				chunk.biomes[i] = prev
				continue
			}
		}
		for j := range i {
			other := chunk.biomes[j]
			if b == other {
				break
			}
			if b.Equal(other) {
				other.markShared()
				chunk.biomes[i] = other
				break
			}
		}
	}
}

// SubChunk finds the correct SubChunk in the Chunk by a Y value.
func (chunk *Chunk) SubChunk(y int16) *SubChunk {
	return chunk.sub[chunk.SubIndex(y)]
}

// SubIndex returns the sub chunk Y index matching the y value passed.
func (chunk *Chunk) SubIndex(y int16) int16 {
	return (y - int16(chunk.r[0])) >> 4
}

// SubY returns the sub chunk Y value matching the index passed.
func (chunk *Chunk) SubY(index int16) int16 {
	return (index << 4) + int16(chunk.r[0])
}

// HighestFilledSubChunk returns the number of sub chunks up to and including the
// highest sub chunk in the chunk that has any blocks in it. 0 is returned if no
// subchunks have any blocks.
func (chunk *Chunk) HighestFilledSubChunk() uint16 {
	for i, sub := range slices.Backward(chunk.sub) {
		if !sub.Empty() {
			return uint16(i + 1)
		}
	}
	return 0
}
