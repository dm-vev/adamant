package overworld

import (
	"sync"
	"sync/atomic"

	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
)

const (
	featFlagComputed uint32 = 1 << iota
	featFlagAir
	featFlagExactAir
	featFlagWorldSurface
	featFlagMotion
	featFlagMushroom
	featFlagBubbleBase
	featFlagStoneOre
	featFlagDeepslateOre
	featFlagBaseStone
	featFlagHeightSpecificOre
	featFlagSolid
	featFlagReplaceable
	featFlagShapeOK
	featFlagCanonicalErr
	featFlagCollisionFull

	featFlagSturdyShift     = 16 // 6 bits: cube.Face 0..5 (bits 16..21)
	featFlagAttachmentShift = 22 // 6 bits: cube.Face 0..5 (bits 22..27)

	featFlagFire               uint32 = 1 << 28
	featFlagSculkReplaceable   uint32 = 1 << 29
	featFlagSculkReplaceableWG uint32 = 1 << 30
	featFlagSculkBehavior      uint32 = 1 << 31
)

var defaultFeatureMeta = sync.OnceValue(func() []atomic.Uint32 {
	return make([]atomic.Uint32, world.DefaultBlockRegistry.BlockCount())
})

var defaultFeatureNames = sync.OnceValue(func() []atomic.Pointer[string] {
	return make([]atomic.Pointer[string], world.DefaultBlockRegistry.BlockCount())
})

func featureMetaForDefaultRID(rid uint32) uint32 {
	table := defaultFeatureMeta()
	if int(rid) >= len(table) {
		return featFlagCanonicalErr
	}
	if flags := table[rid].Load(); flags != 0 {
		return flags
	}
	airRID := world.DefaultBlockRegistry.AirRuntimeID()
	ns := world.NativeState{Block: rid, Liquid: airRID}
	flags := featFlagComputed
	if id := ns.CanonicalID(world.DefaultBlockRegistry); id != 0 {
		if rawName, ok := gamedata.BlockStateName(id); ok {
			name := normalizeResource(rawName)
			s := rawName
			defaultFeatureNames()[rid].Store(&s)
			if name == "air" {
				flags |= featFlagExactAir | featFlagAir
			} else if treeIsAirName(rawName) {
				flags |= featFlagAir
			}
			if name == "brown_mushroom" || name == "red_mushroom" {
				flags |= featFlagMushroom
			}
			if name == "soul_sand" || name == "magma_block" {
				flags |= featFlagBubbleBase
			}
			if blockTagContains("stone_ore_replaceables", name) {
				flags |= featFlagStoneOre
			}
			if blockTagContains("deepslate_ore_replaceables", name) {
				flags |= featFlagDeepslateOre
			}
			if blockTagContains("base_stone_overworld", name) {
				flags |= featFlagBaseStone
			}
			if blockTagContains("height_specific_ore_replaceables", name) {
				flags |= featFlagHeightSpecificOre
			}
			if name == "sculk" || name == "sculk_vein" {
				flags |= featFlagSculkBehavior
			}
			if blockTagContains("fire", name) {
				flags |= featFlagFire
			}
			if blockTagContains("sculk_replaceable", name) {
				flags |= featFlagSculkReplaceable
			}
			if blockTagContains("sculk_replaceable_world_gen", name) {
				flags |= featFlagSculkReplaceableWG
			}
		}
		if shape, err := gamedata.BlockGenerationShapeID(id); err == nil {
			flags |= featFlagShapeOK | (uint32(shape.Sturdy) << featFlagSturdyShift) | (uint32(shape.Attachment) << featFlagAttachmentShift)
			if shape.Replaceable {
				flags |= featFlagReplaceable
			}
			if shape.CollisionFull {
				flags |= featFlagCollisionFull
			}
		}
	}
	if canonical, err := world.CanonicalState(world.DefaultBlockRegistry, ns); err == nil {
		if defaultFeatureNames()[rid].Load() == nil {
			s := canonical.Name
			defaultFeatureNames()[rid].Store(&s)
		}
		name := normalizeResource(canonical.Name)
		if name != "air" && name != "cave_air" && name != "void_air" {
			flags |= featFlagWorldSurface
		}
		if blockTagContains("minecraft:blocks_motion_in_heightmap", name) {
			flags |= featFlagMotion
		}
		if solid, err := gamedata.BlockIsSolid(name); err == nil && solid {
			flags |= featFlagSolid
		} else if err != nil {
			flags |= featFlagCanonicalErr
		}
	} else {
		flags |= featFlagCanonicalErr
	}
	table[rid].Store(flags)
	return flags
}

// State returns the Java state at p. The properties are shared with every
// other read of the same state and must not be modified: copy them first.
func (r *featureRegion) State(p featurePos) (string, map[string]any) {
	state := r.nativeState(p)
	if id := state.CanonicalID(r.registry); id != 0 {
		if name, properties, ok := gamedata.BlockStateView(id); ok {
			return name, properties
		}
	}
	canonicalState, err := world.CanonicalState(r.registry, state)
	if err != nil {
		panic(err)
	}
	return canonicalState.Name, canonicalState.Properties
}

func (r *featureRegion) stateName(p featurePos) string {
	state := r.nativeState(p)
	if r.isDefaultReg && state.Liquid == r.airRID && state.StateID == 0 {
		names := defaultFeatureNames()
		if int(state.Block) < len(names) {
			if ptr := names[state.Block].Load(); ptr != nil {
				return *ptr
			}
			featureMetaForDefaultRID(state.Block)
			if ptr := names[state.Block].Load(); ptr != nil {
				return *ptr
			}
		}
	}
	if id := state.CanonicalID(r.registry); id != 0 {
		if name, ok := gamedata.BlockStateName(id); ok {
			return name
		}
	}
	canonicalState, err := world.CanonicalState(r.registry, state)
	if err != nil {
		panic(err)
	}
	return canonicalState.Name
}

// StateID returns the canonical Java state ID at p, or zero for a native
// state without one.
func (r *featureRegion) StateID(p featurePos) uint32 {
	return r.nativeState(p).CanonicalID(r.registry)
}

// featureColumnKey packs the column x, z for the maps of a region.
func featureColumnKey(x, z int32) uint64 {
	return uint64(uint32(x)) | uint64(uint32(z))<<32
}

func (r *featureRegion) nativeState(p featurePos) world.NativeState {
	if p.y < r.minY || p.y > r.maxY {
		return r.f.source.BaseState(p.x, p.y, p.z)
	}
	if state, ok := r.overlay.get(p); ok {
		return state
	}
	if r.inTarget(p) {
		b, l, id := r.c.Native(uint8(p.x&15), int16(p.y), uint8(p.z&15))
		return world.NativeState{Block: b, Liquid: l, StateID: id}
	}
	return r.baseState(p)
}

// baseState returns the state of the base terrain at p.
func (r *featureRegion) baseState(p featurePos) world.NativeState {
	if r.base == nil && r.baseChunksSrc == nil {
		return r.f.source.BaseState(p.x, p.y, p.z)
	}
	pos := world.ChunkPos{p.x >> 4, p.z >> 4}
	c := r.lastBase
	if c == nil || r.lastBasePos != pos {
		c = r.baseChunkSlow(pos)
	}
	if c == nil || p.y < r.lastBaseMinY || p.y > r.lastBaseMaxY {
		return r.f.source.BaseState(p.x, p.y, p.z)
	}
	b, l, id := c.Native(uint8(p.x&15), int16(p.y), uint8(p.z&15))
	return world.NativeState{Block: b, Liquid: l, StateID: id}
}

func (r *featureRegion) fetchBaseChunk(pos world.ChunkPos) *chunk.Chunk {
	if r.base != nil {
		return r.base.baseChunk(pos)
	}
	if r.baseChunksSrc != nil {
		return r.baseChunksSrc.BaseChunk(pos)
	}
	return nil
}

// baseChunk returns the base chunk at pos, looking it up in the source once
// for the region.
func (r *featureRegion) baseChunk(pos world.ChunkPos) *chunk.Chunk {
	if r.lastBase != nil && r.lastBasePos == pos {
		return r.lastBase
	}
	return r.baseChunkSlow(pos)
}

func (r *featureRegion) baseChunkSlow(pos world.ChunkPos) *chunk.Chunk {
	var c *chunk.Chunk
	if r.baseGridValid {
		gx, gz := uint32(pos[0]-r.baseGridOriginX), uint32(pos[1]-r.baseGridOriginZ)
		if gx < 5 && gz < 5 {
			idx := gx*5 + gz
			c = r.baseGrid[idx]
			if c == nil {
				c = r.fetchBaseChunk(pos)
				if c == nil {
					return nil
				}
				r.baseGrid[idx] = c
			}
			cr := c.Range()
			r.lastBasePos, r.lastBase, r.lastBaseMinY, r.lastBaseMaxY = pos, c, int32(cr[0]), int32(cr[1])
			return c
		}
	}
	var ok bool
	c, ok = r.baseChunks[pos]
	if !ok {
		c = r.fetchBaseChunk(pos)
		if c == nil {
			return nil
		}
		if r.baseChunks == nil {
			r.baseChunks = make(map[world.ChunkPos]*chunk.Chunk)
		}
		r.baseChunks[pos] = c
	}
	cr := c.Range()
	r.lastBasePos, r.lastBase, r.lastBaseMinY, r.lastBaseMaxY = pos, c, int32(cr[0]), int32(cr[1])
	return c
}

func (r *featureRegion) Block(p featurePos) world.Block {
	state := r.nativeState(p)
	registry, ok := r.registry.(world.BlockRegistry)
	if !ok {
		panic("overworld: feature region registry cannot resolve native blocks")
	}
	block, found := registry.BlockByRuntimeID(state.Block)
	if !found {
		panic("overworld: feature region encountered unknown primary block runtime ID")
	}
	return block
}

func (r *featureRegion) baseBlockName(p featurePos) string {
	state := r.nativeState(p)
	if r.isDefaultReg {
		name, _, found := world.DefaultBlockRegistry.RuntimeIDToStateView(state.Block)
		if !found {
			panic("overworld: feature region encountered unknown primary block runtime ID")
		}
		return name
	}
	name, _ := r.Block(p).EncodeBlock()
	return name
}

func (r *featureRegion) Height(x, z int32, oceanFloor bool) int32 {
	return r.f.source.BaseHeight(x, z, oceanFloor)
}

func (r *featureRegion) MinY() int32 { return r.minY }
func (r *featureRegion) MaxY() int32 { return r.maxY }

func (r *featureRegion) isAirPos(p featurePos) bool {
	ns := r.nativeState(p)
	if r.isDefaultReg && ns.Liquid == r.airRID && ns.StateID == 0 {
		if ns.Block == r.airRID {
			return true
		}
		return featureMetaForDefaultRID(ns.Block)&featFlagAir != 0
	}
	name, _ := gamedata.BlockStateName(ns.CanonicalID(r.registry))
	return treeIsAirName(name)
}
