package overworld

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/generator/advanced/internal/structure"
)

func (r *featureRegion) Set(p featurePos, state world.NativeState) bool {
	return r.setWithFlags(p, state, 3)
}

func absFeatureInt(v int32) uint32 {
	if v < 0 {
		return uint32(-int64(v))
	}
	return uint32(v)
}

func (r *featureRegion) withinWriteArea(p featurePos) bool {
	return absFeatureInt(p.x>>4-r.writeOriginX) <= 1 && absFeatureInt(p.z>>4-r.writeOriginZ) <= 1
}

func (r *featureRegion) noteOverlayAndInvalidateHeight(p featurePos, inTarget bool) {
	needOverlayTop := !inTarget
	if needOverlayTop && r.base != nil {
		if h := r.cachedWorldgenHeights(world.ChunkPos{p.x >> 4, p.z >> 4}); h != nil {
			if p.y < int32(h.height[0][(p.x&15)|(p.z&15)<<4]) {
				needOverlayTop = false
			}
		}
	}
	if !needOverlayTop {
		if len(r.columns) == 0 {
			return
		}
		key := featureColumnKey(p.x, p.z)
		if column, ok := r.columns[key]; ok && column.known&^heightmapFrozenKinds != 0 {
			column.known &= heightmapFrozenKinds
			r.columns[key] = column
		}
		return
	}
	key := featureColumnKey(p.x, p.z)
	column, ok := r.columns[key]
	dirty := false
	if !ok || !column.hasOverlay || column.overlayTop < p.y {
		column.overlayTop, column.hasOverlay = p.y, true
		dirty = true
	}
	if column.known&^heightmapFrozenKinds != 0 {
		column.known &= heightmapFrozenKinds
		dirty = true
	}
	if dirty {
		if r.columns == nil {
			r.columns = make(map[uint64]featureColumn, 128)
		}
		r.columns[key] = column
	}
}

func (r *featureRegion) setWithFlags(p featurePos, state world.NativeState, flags int) bool {
	return r.setWithFlagsPrev(p, state, world.NativeState{}, false, flags)
}

func (r *featureRegion) setWithFlagsPrev(p featurePos, state, prev world.NativeState, hasPrev bool, flags int) bool {
	if p.y < r.minY || p.y > r.maxY {
		return false
	}
	if state.Block >= r.blockCount {
		panic("overworld: feature region cannot set unknown primary block runtime ID")
	} else if state.Liquid >= r.blockCount {
		panic("overworld: feature region cannot set unknown liquid runtime ID")
	}
	if !r.withinWriteArea(p) {
		return false
	}
	inTarget := r.inTarget(p)
	recording := r.recordingAt(p)
	recordStruct := recording == nil && r.structureRecording != nil && p.x>>4 == r.writeOriginX && p.z>>4 == r.writeOriginZ
	pos := cube.Pos{int(p.x), int(p.y), int(p.z)}
	if len(r.nativeProjections) != 0 {
		if _, projected := r.nativeProjections[pos]; projected {
			// Check for oversized actor maps while the projection is still present.
			r.removeBlockEntityPayloads(pos)
			delete(r.nativeProjections, pos)
		}
	}
	hasActorAtPos := r.hasBlockActorAt(pos, recording)
	previous := prev
	if !hasPrev && (recording != nil || recordStruct || hasActorAtPos) {
		previous = r.nativeState(p)
	}
	changedBlock := true
	if hasActorAtPos {
		oldID, newID := previous.CanonicalID(r.registry), state.CanonicalID(r.registry)
		oldName, _ := gamedata.BlockStateName(oldID)
		newName, _ := gamedata.BlockStateName(newID)
		changedBlock = oldName != newName
		if oldName == "" && newName == "" {
			changedBlock = previous.Block != state.Block
		}
		if changedBlock {
			r.removeBlockEntityPayloads(pos)
		}
	}
	r.overlay.set(p, state)
	r.noteOverlayAndInvalidateHeight(p, inTarget)
	if inTarget {
		world.SetNativeState(r.c, uint8(p.x&15), int16(p.y), uint8(p.z&15), state)
	}
	if recording != nil {
		recording.write(p, previous, state)
	} else if recordStruct {
		r.structureRecording.writeStruct(p, previous, state)
	}
	if (inTarget || recording != nil) && flags&16 == 0 {
		r.markBlockPostProcessing(p, state)
	}
	if hasActorAtPos && !changedBlock {
		if _, exists := r.blockActorRecords[pos]; exists {
			canonicalState, err := world.CanonicalState(r.registry, state)
			if err != nil {
				panic(err)
			}
			r.refreshTemplateActorState(pos, canonicalState)
		}
	}
	return true
}

func featureSetNativeBlockFlag2(region *featureRegion, p featurePos, state world.NativeState, actor world.Block) bool {
	if !region.setWithFlags(p, state, 2) {
		return false
	}
	if actor != nil {
		region.recordTemplateActor(structure.Block{Pos: [3]int32{p.x, p.y, p.z}, NativeBlock: actor})
	}
	return true
}

func featureSetNativeBlockFlag19(region *featureRegion, p featurePos, state world.NativeState, actor world.Block) bool {
	if !region.setWithFlags(p, state, 19) {
		return false
	}
	if actor != nil {
		region.recordTemplateActor(structure.Block{Pos: [3]int32{p.x, p.y, p.z}, NativeBlock: actor})
	}
	return true
}

func (r *featureRegion) SetNativeBlock(p featurePos, state world.NativeState, actor world.Block) bool {
	if !r.Set(p, state) {
		return false
	}
	if actor != nil {
		r.recordTemplateActor(structure.Block{
			Pos:         [3]int32{p.x, p.y, p.z},
			NativeBlock: actor,
		})
	}
	return true
}

func (r *featureRegion) SampleNativeState(provider any, p featurePos, random *vanilla.Random) (world.NativeState, world.Block, bool) {
	placement, ok := sampleBlockState(r, p, provider, random)
	if !ok {
		return world.NativeState{}, nil, false
	}
	state, actor := r.resolveFeatureBlock(placement, p)
	return state, actor, true
}

func (r *featureRegion) resolveFeatureBlock(placement structure.Block, p featurePos) (world.NativeState, world.Block) {
	var state world.NativeState
	var err error
	if placement.NativeBlock == nil {
		state, err = placement.ResolveNative(r.registry)
	} else {
		state, err = placement.ResolveNative(r.registry, r.nativeState(p))
	}
	if err != nil {
		panic(err)
	}
	return state, placement.NativeBlock
}

func (r *featureRegion) markBlockPostProcessing(p featurePos, state world.NativeState) {
	if r.isDefaultReg && state.Liquid == r.airRID && state.StateID == 0 {
		flags := featureMetaForDefaultRID(state.Block)
		if flags&(featFlagMushroom|featFlagBubbleBase) == 0 {
			return
		}
		if flags&featFlagMushroom != 0 {
			r.markPostProcessing(cube.Pos{int(p.x), int(p.y), int(p.z)})
			return
		}
		above := featurePos{p.x, p.y + 1, p.z}
		if !r.isAirPos(above) {
			r.markPostProcessing(cube.Pos{int(above.x), int(above.y), int(above.z)})
		}
		return
	}
	id := state.CanonicalID(r.registry)
	if id == 0 {
		// Native-only placements, including flowing-fluid palette variants,
		// have no Java block callback. They retain their native capabilities.
		return
	}
	name, ok := gamedata.BlockStateName(id)
	if !ok {
		panic("overworld: feature write has an invalid canonical identity")
	}
	switch normalizeResource(name) {
	case "brown_mushroom", "red_mushroom":
		r.markPostProcessing(cube.Pos{int(p.x), int(p.y), int(p.z)})
	case "soul_sand", "magma_block":
		above := featurePos{p.x, p.y + 1, p.z}
		if !r.isAirPos(above) {
			r.markPostProcessing(cube.Pos{int(above.x), int(above.y), int(above.z)})
		}
	}
}

func (r *featureRegion) markAboveForPostProcessing(p featurePos) {
	for offset := int32(1); offset <= 2; offset++ {
		marked := featurePos{p.x, p.y + offset, p.z}
		if r.isAirPos(marked) {
			return
		}
		r.markPostProcessing(cube.Pos{int(marked.x), int(marked.y), int(marked.z)})
	}
}
