package overworld

import (
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/generator/advanced/internal/structure"
)

type fastOreTarget struct {
	rid           world.NativeState
	actor         world.Block
	predicate     map[string]any
	tagFlag       uint32
	heightTagFlag uint32
	heightMin     int32
	heightMax     int32
}

func classifyOreTagName(tag string) uint32 {
	switch normalizeResource(tag) {
	case "stone_ore_replaceables":
		return featFlagStoneOre
	case "deepslate_ore_replaceables":
		return featFlagDeepslateOre
	case "base_stone_overworld":
		return featFlagBaseStone
	case "height_specific_ore_replaceables":
		return featFlagHeightSpecificOre
	default:
		return 0
	}
}

func classifyOreTagMatch(rule map[string]any) uint32 {
	typeName, _ := rule["predicate_type"].(string)
	if normalizeResource(typeName) != "tag_match" {
		return 0
	}
	tag, _ := rule["tag"].(string)
	return classifyOreTagName(tag)
}

func classifyOreRule(rule map[string]any) (tagFlag, heightTagFlag uint32, heightMin, heightMax int32) {
	if flag := classifyOreTagMatch(rule); flag != 0 {
		return flag, 0, 0, 0
	}
	typeName, _ := rule["predicate_type"].(string)
	if normalizeResource(typeName) != "any_of" {
		return 0, 0, 0, 0
	}
	branches, ok := rule["rules"].([]any)
	if !ok || len(branches) != 2 {
		return 0, 0, 0, 0
	}
	b0, ok0 := branches[0].(map[string]any)
	b1, ok1 := branches[1].(map[string]any)
	if !ok0 || !ok1 || normalizeResource(stringValue(b0["predicate_type"])) != "all_of" || normalizeResource(stringValue(b1["predicate_type"])) != "all_of" {
		return 0, 0, 0, 0
	}
	r0, ok0 := b0["rules"].([]any)
	r1, ok1 := b1["rules"].([]any)
	if !ok0 || !ok1 || len(r0) != 2 || len(r1) != 2 {
		return 0, 0, 0, 0
	}
	r00, _ := r0[0].(map[string]any)
	r01, _ := r0[1].(map[string]any)
	r10, _ := r1[0].(map[string]any)
	r11, _ := r1[1].(map[string]any)
	hFlag := classifyOreTagMatch(r00)
	if hFlag == 0 || normalizeResource(stringValue(r01["predicate_type"])) != "height_match" {
		return 0, 0, 0, 0
	}
	if normalizeResource(stringValue(r10["predicate_type"])) != "not" {
		return 0, 0, 0, 0
	}
	negInner, _ := r10["rule"].(map[string]any)
	if classifyOreTagMatch(negInner) != hFlag {
		return 0, 0, 0, 0
	}
	baseFlag := classifyOreTagMatch(r11)
	if baseFlag == 0 {
		return 0, 0, 0, 0
	}
	return baseFlag, hFlag, int32(featureNumber(r01["min_inclusive"])), int32(featureNumber(r01["max_inclusive"]))
}

func (r *featureRegion) isOreAirExposed(x, y, z int32) bool {
	for _, offset := range [6]featurePos{{y: -1}, {y: 1}, {z: -1}, {z: 1}, {x: -1}, {x: 1}} {
		if r.isAirPos(featurePos{x + offset.x, y + offset.y, z + offset.z}) {
			return true
		}
	}
	return false
}

type cachedOreTargetSet struct {
	targets      []fastOreTarget
	allFastTags  bool
	combinedMask uint32
}

func (r *featureRegion) resolveOreTargets(targets []any, origin featurePos, buf *[2]fastOreTarget) ([]fastOreTarget, bool, uint32) {
	if r.currentOreName != "" {
		if r.lastOreName == r.currentOreName {
			return r.lastOreTargets[:r.lastOreCount], r.lastOreAllFast, r.lastOreMask
		}
		if r.isDefaultReg {
			if cached, ok := r.f.oreTargets.Load(r.currentOreName); ok {
				c := cached.(cachedOreTargetSet)
				return c.targets, c.allFastTags, c.combinedMask
			}
		}
	}
	oreTargets := buf[:0]
	if len(targets) > len(buf) {
		oreTargets = make([]fastOreTarget, 0, len(targets))
	}
	allFastTags := true
	cacheable := r.currentOreName != ""
	var combinedMask uint32
	for _, raw := range targets {
		entry := raw.(map[string]any)
		placement, ok := featureStateBlock(entry["state"])
		if !ok {
			panic("overworld: malformed ore target state")
		}
		state, actor := r.resolveFeatureBlock(placement, origin)
		if actor != nil {
			cacheable = false
		}
		predicate, ok := entry["target"].(map[string]any)
		if !ok {
			panic("overworld: malformed ore target predicate")
		}
		tagFlag, hFlag, hMin, hMax := classifyOreRule(predicate)
		if tagFlag == 0 {
			allFastTags = false
		}
		combinedMask |= tagFlag | hFlag
		oreTargets = append(oreTargets, fastOreTarget{rid: state, actor: actor, predicate: predicate, tagFlag: tagFlag, heightTagFlag: hFlag, heightMin: hMin, heightMax: hMax})
	}
	if cacheable {
		if r.isDefaultReg {
			copied := make([]fastOreTarget, len(oreTargets))
			copy(copied, oreTargets)
			r.f.oreTargets.Store(r.currentOreName, cachedOreTargetSet{targets: copied, allFastTags: allFastTags, combinedMask: combinedMask})
		}
		if len(oreTargets) <= len(r.lastOreTargets) {
			r.lastOreName = r.currentOreName
			r.lastOreCount = len(oreTargets)
			r.lastOreAllFast = allFastTags
			r.lastOreMask = combinedMask
			copy(r.lastOreTargets[:], oreTargets)
		}
	}
	return oreTargets, allFastTags, combinedMask
}

func (r *featureRegion) placeOreVoxel(p featurePos, oreTargets []fastOreTarget, allFastTags bool, combinedMask uint32, discard float32, random *vanilla.Random) bool {
	ns := r.nativeState(p)
	useFast := r.isDefaultReg && ns.Liquid == r.airRID && ns.StateID == 0
	var fastMeta uint32
	if useFast {
		if ns.Block == r.airRID && allFastTags {
			return false
		}
		fastMeta = featureMetaForDefaultRID(ns.Block)
		if allFastTags && fastMeta&combinedMask == 0 {
			return false
		}
	}
	var stateID uint32
	hasStateID := false
	for _, target := range oreTargets {
		if useFast && target.tagFlag != 0 {
			if target.heightTagFlag != 0 && fastMeta&target.heightTagFlag != 0 {
				if p.y < target.heightMin || p.y > target.heightMax {
					continue
				}
			} else if fastMeta&target.tagFlag == 0 {
				continue
			}
		} else {
			if !hasStateID {
				stateID = ns.CanonicalID(r.registry)
				hasStateID = true
			}
			if !featureRuleMatches(p, target.predicate, stateID, random) {
				continue
			}
		}
		if discard > 0 && (discard >= 1 || random.NextFloat() < discard) && r.isOreAirExposed(p.x, p.y, p.z) {
			continue
		}
		if r.setWithFlagsPrev(p, target.rid, ns, true, 16) && target.actor != nil {
			r.recordTemplateActor(structure.Block{Pos: [3]int32{p.x, p.y, p.z}, NativeBlock: target.actor})
		}
		return true
	}
	return false
}
