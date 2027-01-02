package chunk

import (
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

// Block returns the runtime ID of the block at a given x, y and z in a chunk at the given layer. If no
// sub chunk exists at the given y, the block is assumed to be air.
func (chunk *Chunk) Block(x uint8, y int16, z uint8, layer uint8) uint32 {
	sub := chunk.sub[chunk.SubIndex(y)]
	if len(sub.storages) <= int(layer) {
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
	if len(sub.storages) <= int(layer) && block == chunk.air {
		// Air was set at n layer, but there were less than n layers, so there already was air there.
		return
	}
	if len(sub.storages) <= int(layer) {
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
	if len(sub.storages) <= int(layer) {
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

		for len(sub.storages) < int(layer) {
			sub.storages = append(sub.storages, emptyStorage(sub.air))
		}
		if len(sub.storages) == int(layer) {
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
	if runtimeID2 == runtimeID1 {
		index2 = index1
	} else if index2 == -1 {
		index2 = storage.addNew(runtimeID2)
	}
	if index1 < 0 || index2 < 0 {
		return storage, 0, 0
	}
	return storage, uint16(index1), uint16(index2)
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
