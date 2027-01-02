package overworld

import (
	"maps"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
)

func sculkAttemptSpreadVein(region *featureRegion, pos featurePos, kind, sourceFaces, facings uint8, hasFacings bool) bool {
	if kind == sculkKindSculk || kind == sculkKindVein {
		return sculkSpreadAll(region, pos, kind == sculkKindVein, sourceFaces)
	}
	if !hasFacings {
		return sculkSpreadSameSpace(region, pos, false, 0)
	}
	if facings != 0 {
		if kind != sculkKindAir && kind != sculkKindWater {
			return false
		}
		return sculkRegrowVein(region, pos, facings)
	}
	return sculkSpreadAll(region, pos, false, 0)
}

func sculkSpreadSameSpace(region *featureRegion, pos featurePos, sourceIsVein bool, sourceFaces uint8) bool {
	count := 0
	for i := range 6 {
		if sourceIsVein && sourceFaces&(1<<i) == 0 {
			continue
		}
		for j := range 6 {
			if i>>1 == j>>1 || sourceIsVein && sourceFaces&(1<<j) != 0 {
				continue
			}
			if sculkCanPlaceVein(region, pos, pos, j) && sculkPlaceVein(region, pos, j) {
				count++
			}
		}
	}
	return count > 0
}

func sculkSpreadAll(region *featureRegion, pos featurePos, sourceIsVein bool, sourceFaces uint8) bool {
	count := 0
	for i := range 6 {
		if sourceIsVein && sourceFaces&(1<<i) == 0 {
			continue
		}
		for j := range 6 {
			if i>>1 == j>>1 || sourceIsVein && sourceFaces&(1<<j) != 0 {
				continue
			}
			for kind := range 3 {
				target, face := pos, j
				switch kind {
				case 1:
					target, face = sculkOffsetIdx(pos, j), i
				case 2:
					target, face = sculkOffsetIdx(sculkOffsetIdx(pos, j), i), j^1
				}
				if sculkCanPlaceVein(region, pos, target, face) {
					if sculkPlaceVein(region, target, face) {
						count++
					}
					break
				}
			}
		}
	}
	return count > 0
}

func sculkCanPlaceVein(region *featureRegion, source, target featurePos, faceIdx int) bool {
	if region.isDefaultReg {
		return sculkCanPlaceVeinFast(region, source, target, faceIdx)
	}
	return sculkCanPlaceVeinSlow(region, source, target, faceIdx)
}

func sculkCanPlaceVeinFast(region *featureRegion, source, target featurePos, faceIdx int) bool {
	ns := region.nativeState(target)
	d := getSculkDefaults()
	isVein := false
	if int(ns.Block) < len(d.veinMask) {
		if m := d.veinMask[ns.Block]; m != 0 {
			if ns == d.vein[int(m&63)] || ns == d.vein[int(m&63)|64] {
				if m&uint8(1<<faceIdx) != 0 {
					return false
				}
				isVein = true
			}
		}
	}
	againstPos := sculkOffsetIdx(target, faceIdx)
	ans := region.nativeState(againstPos)
	if ans == d.sculk {
		return false
	}
	oppMask := uint32(1) << (featFlagAttachmentShift + uint(faceIdx^1))
	if ans.Liquid == region.airRID && ans.StateID == 0 {
		aFlags := featureMetaForDefaultRID(ans.Block)
		if namePtr := defaultFeatureNames()[ans.Block].Load(); namePtr != nil {
			if *namePtr == "minecraft:sculk" || *namePtr == "minecraft:sculk_catalyst" || *namePtr == "minecraft:moving_piston" {
				return false
			}
		}
		if absFeatureInt(source.x-target.x)+absFeatureInt(source.y-target.y)+absFeatureInt(source.z-target.z) == 2 {
			if sculkSturdyFaceAt(region, sculkOffsetIdx(source, faceIdx^1), faceIdx) {
				return false
			}
		}
		if !sculkTargetReplaceableFast(region, d, target, ns, isVein) {
			return false
		}
		if aFlags&featFlagShapeOK != 0 {
			return aFlags&oppMask != 0
		}
		return sculkCanAttach(region, target, sculkDirections[faceIdx])
	}
	return sculkCanPlaceVeinSlow(region, source, target, faceIdx)
}

func sculkTargetReplaceableFast(region *featureRegion, d *sculkDefaultData, target featurePos, ns world.NativeState, isVein bool) bool {
	if ns.Liquid == region.airRID && ns.StateID == 0 {
		if ns.Block == region.airRID || ns.Block == d.water.Block || isVein {
			return true
		}
		flags := featureMetaForDefaultRID(ns.Block)
		if flags&featFlagFire != 0 {
			return false
		}
		if namePtr := defaultFeatureNames()[ns.Block].Load(); namePtr != nil {
			n := normalizeResource(*namePtr)
			if n == "lava" || n == "flowing_lava" || n == "flowing_water" {
				return false
			}
		}
		return flags&featFlagReplaceable != 0 || flags&featFlagAir != 0
	}
	fluid := featureFluidName(region, target, nil)
	if fluid != "empty" && fluid != "water" {
		return false
	}
	targetID := ns.CanonicalID(region.registry)
	if targetID != 0 && featureBlockTagContainsID("fire", targetID) {
		return false
	}
	name, props := region.State(target)
	if name == "minecraft:air" || name == "minecraft:cave_air" || name == "minecraft:void_air" || name == "minecraft:sculk_vein" || (name == "minecraft:water" && fluid == "water") {
		return true
	}
	return sculkShapeOf(region, targetID, name, props).Replaceable
}

func sculkCanPlaceVeinSlow(region *featureRegion, source, target featurePos, faceIdx int) bool {
	face := sculkDirections[faceIdx]
	name, properties := region.State(target)
	if name == "minecraft:sculk_vein" && properties[face] == true {
		return false
	}
	against := region.stateName(sculkOffsetIdx(target, faceIdx))
	switch against {
	case "minecraft:sculk", "minecraft:sculk_catalyst", "minecraft:moving_piston":
		return false
	}
	if absFeatureInt(source.x-target.x)+absFeatureInt(source.y-target.y)+absFeatureInt(source.z-target.z) == 2 {
		if sculkSturdyFaceAt(region, sculkOffsetIdx(source, faceIdx^1), faceIdx) {
			return false
		}
	}
	fluid := featureFluidName(region, target, properties)
	if fluid != "empty" && fluid != "water" {
		return false
	}
	targetID := region.StateID(target)
	if targetID != 0 {
		if featureBlockTagContainsID("fire", targetID) {
			return false
		}
	} else if blockTagContains("fire", normalizeResource(name)) {
		return false
	}
	replaceable := name == "minecraft:air" || name == "minecraft:cave_air" || name == "minecraft:void_air" || name == "minecraft:sculk_vein" || (name == "minecraft:water" && fluid == "water")
	if !replaceable {
		replaceable = sculkShapeOf(region, targetID, name, properties).Replaceable
	}
	if !replaceable {
		return false
	}
	return sculkCanAttach(region, target, face)
}

func sculkPlaceVein(region *featureRegion, pos featurePos, faceIdx int) bool {
	if region.isDefaultReg {
		kind, faces, wl := sculkNodeState(region, pos)
		var state world.NativeState
		d := getSculkDefaults()
		if kind == sculkKindVein {
			idx := int(faces | (1 << uint(faceIdx)))
			if wl {
				idx |= 64
			}
			state = d.vein[idx]
		} else {
			idx := 1 << uint(faceIdx)
			if sculkWaterFluid(region, pos, nil) {
				idx |= 64
			}
			state = d.vein[idx]
		}
		region.markPostProcessing(cube.Pos{int(pos.x), int(pos.y), int(pos.z)})
		return region.setWithFlags(pos, state, 2)
	}
	face := sculkDirections[faceIdx]
	name, props := region.State(pos)
	if name == "minecraft:sculk_vein" {
		props = maps.Clone(props)
		props[face] = true
	} else {
		props = map[string]any{face: true}
		if sculkWaterFluid(region, pos, nil) {
			props["waterlogged"] = true
		}
	}
	region.markPostProcessing(cube.Pos{int(pos.x), int(pos.y), int(pos.z)})
	return region.setWithFlags(pos, sculkResolveState(region, "sculk_vein", props), 2)
}

func sculkRegrowVein(region *featureRegion, pos featurePos, faces uint8) bool {
	if region.isDefaultReg {
		var mask uint8
		for i, face := range sculkDirections {
			if faces&(1<<i) != 0 && sculkCanAttach(region, pos, face) {
				mask |= 1 << uint(i)
			}
		}
		if mask == 0 {
			return false
		}
		idx := int(mask)
		if sculkWaterFluid(region, pos, nil) {
			idx |= 64
		}
		region.Set(pos, getSculkDefaults().vein[idx])
		return true
	}
	properties := make(map[string]any, 7)
	any := false
	for i, face := range sculkDirections {
		if faces&(1<<i) != 0 && sculkCanAttach(region, pos, face) {
			properties[face] = true
			any = true
		}
	}
	if !any {
		return false
	}
	if sculkWaterFluid(region, pos, nil) {
		properties["waterlogged"] = true
	}
	region.Set(pos, sculkResolveState(region, "sculk_vein", properties))
	return true
}

func sculkAttemptPlaceSculk(region *featureRegion, pos featurePos, faces uint8, random *vanilla.Random) bool {
	order := [6]int{0, 1, 2, 3, 4, 5}
	for i := 5; i > 0; i-- {
		j := int(random.NextInt(int32(i + 1)))
		order[i], order[j] = order[j], order[i]
	}
	var sculkState world.NativeState
	if region.isDefaultReg {
		sculkState = getSculkDefaults().sculk
	} else {
		sculkState = sculkResolveState(region, "sculk", nil)
	}
	for _, support := range order {
		if faces&(1<<uint(support)) == 0 {
			continue
		}
		supportPos := sculkOffsetIdx(pos, support)
		if !sculkIsReplaceableWorldGen(region, supportPos) {
			continue
		}
		if !region.Set(supportPos, sculkState) {
			continue
		}
		sculkSpreadAll(region, supportPos, false, 0)
		skip := support ^ 1
		for dir := range 6 {
			if dir == skip {
				continue
			}
			p := sculkOffsetIdx(supportPos, dir)
			kind, pFaces, pWL := sculkNodeState(region, p)
			if kind == sculkKindVein {
				sculkOnDischarged(region, p, pFaces, pWL)
			}
		}
		return true
	}
	return false
}

func sculkOnDischarged(region *featureRegion, pos featurePos, faces uint8, waterlogged bool) {
	kept := faces
	for i := range 6 {
		if faces&(1<<uint(i)) != 0 {
			kind, _, _ := sculkNodeState(region, sculkOffsetIdx(pos, i))
			if kind == sculkKindSculk {
				kept &^= 1 << uint(i)
			}
		}
	}
	if kept == 0 {
		if sculkWaterFluid(region, pos, nil) {
			if region.isDefaultReg {
				region.Set(pos, getSculkDefaults().water)
			} else {
				region.Set(pos, sculkResolveState(region, "water", nil))
			}
		} else if region.isDefaultReg {
			region.Set(pos, getSculkDefaults().air)
		} else {
			region.Set(pos, sculkResolveState(region, "air", nil))
		}
		return
	}
	if region.isDefaultReg {
		idx := int(kept)
		if waterlogged {
			idx |= 64
		}
		region.Set(pos, getSculkDefaults().vein[idx])
		return
	}
	props := make(map[string]any, 7)
	for i, d := range sculkDirections {
		props[d] = kept&(1<<uint(i)) != 0
	}
	if waterlogged {
		props["waterlogged"] = true
	}
	region.Set(pos, sculkResolveState(region, "sculk_vein", props))
}
