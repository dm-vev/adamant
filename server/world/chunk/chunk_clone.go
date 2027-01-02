package chunk

import (
	"maps"
	"slices"
)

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
