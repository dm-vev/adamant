package overworld

import (
	"math"
	"strings"

	"github.com/dm-vev/adamant/server/block/cube"
)

const (
	fpFallback uint8 = iota
	fpTrue
	fpSolid
	fpReplaceable
	fpSturdyFace
	fpAirTag
	fpExactAir
	fpTagFlag
	fpTagName
	fpBlockHolder
	fpNot
	fpAllOf
	fpAnyOf
)

type fastPredNode struct {
	kind       uint8
	face       cube.Face
	childCount uint8
	children   [4]uint8
	offset     [3]int32
	tagFlag    uint32
	tagName    string
	holder     any
	raw        map[string]any
}

type fastPredArena struct {
	nodes [12]fastPredNode
	count uint8
}

func (a *fastPredArena) addFallback(raw map[string]any) uint8 {
	idx := a.count
	a.count++
	a.nodes[idx] = fastPredNode{kind: fpFallback, raw: raw}
	return idx
}

func parsePredOffset(predicate map[string]any) ([3]int32, bool) {
	var offset [3]int32
	raw, exists := predicate["offset"]
	if !exists {
		return offset, true
	}
	values, ok := raw.([]any)
	if !ok || len(values) != 3 {
		return offset, false
	}
	for i, v := range values {
		n, ok := v.(float64)
		if !ok || n < -16 || n > 16 || n != math.Trunc(n) {
			return offset, false
		}
		offset[i] = int32(n)
	}
	return offset, true
}

func (a *fastPredArena) compileList(kind uint8, predicate map[string]any) fastPredNode {
	values, ok := predicate["predicates"].([]any)
	if !ok || len(values) > 4 || int(a.count)+len(values) > len(a.nodes) {
		return fastPredNode{kind: fpFallback, raw: predicate}
	}
	node := fastPredNode{kind: kind, childCount: uint8(len(values))}
	for i, v := range values {
		childMap, ok := v.(map[string]any)
		if !ok {
			return fastPredNode{kind: fpFallback, raw: predicate}
		}
		cIdx := a.compile(childMap)
		if cIdx == 0xFF {
			return fastPredNode{kind: fpFallback, raw: predicate}
		}
		node.children[i] = cIdx
	}
	return node
}

func (a *fastPredArena) compile(predicate map[string]any) uint8 {
	if int(a.count) >= len(a.nodes) {
		return 0xFF
	}
	typeName, ok := predicate["type"].(string)
	if !ok {
		return a.addFallback(predicate)
	}
	kind := normalizeResource(typeName)
	var offset [3]int32
	switch kind {
	case "matching_blocks", "matching_block_tag", "has_sturdy_face", "solid", "replaceable":
		offset, ok = parsePredOffset(predicate)
		if !ok {
			return a.addFallback(predicate)
		}
	}
	idx := a.count
	a.count++
	switch kind {
	case "true":
		a.nodes[idx] = fastPredNode{kind: fpTrue}
	case "solid":
		a.nodes[idx] = fastPredNode{kind: fpSolid, offset: offset}
	case "replaceable":
		a.nodes[idx] = fastPredNode{kind: fpReplaceable, offset: offset}
	case "has_sturdy_face":
		dir, ok := predicate["direction"].(string)
		if !ok {
			a.nodes[idx] = fastPredNode{kind: fpFallback, raw: predicate}
			return idx
		}
		face, ok := parseSturdyFace(dir)
		if !ok {
			a.nodes[idx] = fastPredNode{kind: fpFallback, raw: predicate}
			return idx
		}
		a.nodes[idx] = fastPredNode{kind: fpSturdyFace, face: face, offset: offset}
	case "matching_block_tag":
		tag, ok := predicate["tag"].(string)
		if !ok {
			a.nodes[idx] = fastPredNode{kind: fpFallback, raw: predicate}
			return idx
		}
		a.nodes[idx] = compileTagNode(tag, offset)
	case "matching_blocks":
		holder := predicate["blocks"]
		if s, ok := holder.(string); ok {
			if tag, isTag := strings.CutPrefix(s, "#"); isTag {
				a.nodes[idx] = compileTagNode(tag, offset)
				return idx
			}
			if s == "minecraft:air" || s == "air" {
				a.nodes[idx] = fastPredNode{kind: fpExactAir, offset: offset}
				return idx
			}
		}
		a.nodes[idx] = fastPredNode{kind: fpBlockHolder, holder: holder, offset: offset}
	case "not":
		child, ok := predicate["predicate"].(map[string]any)
		if !ok || int(a.count) >= len(a.nodes) {
			a.nodes[idx] = fastPredNode{kind: fpFallback, raw: predicate}
			return idx
		}
		cIdx := a.compile(child)
		if cIdx == 0xFF {
			a.nodes[idx] = fastPredNode{kind: fpFallback, raw: predicate}
			return idx
		}
		a.nodes[idx] = fastPredNode{kind: fpNot, childCount: 1, children: [4]uint8{cIdx}}
	case "all_of":
		a.nodes[idx] = a.compileList(fpAllOf, predicate)
	case "any_of":
		a.nodes[idx] = a.compileList(fpAnyOf, predicate)
	default:
		a.nodes[idx] = fastPredNode{kind: fpFallback, raw: predicate}
	}
	return idx
}

func parseSturdyFace(direction string) (cube.Face, bool) {
	switch direction {
	case "down":
		return cube.FaceDown, true
	case "up":
		return cube.FaceUp, true
	case "north":
		return cube.FaceNorth, true
	case "south":
		return cube.FaceSouth, true
	case "west":
		return cube.FaceWest, true
	case "east":
		return cube.FaceEast, true
	default:
		return 0, false
	}
}

func compileTagNode(tag string, offset [3]int32) fastPredNode {
	norm := normalizeResource(tag)
	if norm == "air" {
		return fastPredNode{kind: fpAirTag, offset: offset}
	}
	if flag := classifyOreTagName(norm); flag != 0 {
		return fastPredNode{kind: fpTagFlag, tagFlag: flag, tagName: norm, offset: offset}
	}
	return fastPredNode{kind: fpTagName, tagName: norm, offset: offset}
}

func (a *fastPredArena) eval(region *featureRegion, p featurePos, idx uint8) bool {
	n := &a.nodes[idx]
	switch n.kind {
	case fpTrue:
		return true
	case fpSolid:
		return region.isSolidPos(featurePos{p.x + n.offset[0], p.y + n.offset[1], p.z + n.offset[2]})
	case fpReplaceable:
		return region.isReplaceablePos(featurePos{p.x + n.offset[0], p.y + n.offset[1], p.z + n.offset[2]})
	case fpSturdyFace:
		return region.hasSturdyFacePos(featurePos{p.x + n.offset[0], p.y + n.offset[1], p.z + n.offset[2]}, n.face)
	case fpAirTag:
		return region.isAirPos(featurePos{p.x + n.offset[0], p.y + n.offset[1], p.z + n.offset[2]})
	case fpExactAir:
		q := featurePos{p.x + n.offset[0], p.y + n.offset[1], p.z + n.offset[2]}
		if region.isDefaultReg {
			ns := region.nativeState(q)
			if ns.Liquid == region.airRID && ns.StateID == 0 {
				return ns.Block == region.airRID || featureMetaForDefaultRID(ns.Block)&featFlagExactAir != 0
			}
		}
		return normalizeResource(region.stateName(q)) == "air"
	case fpTagFlag:
		q := featurePos{p.x + n.offset[0], p.y + n.offset[1], p.z + n.offset[2]}
		if region.isDefaultReg {
			ns := region.nativeState(q)
			if ns.Liquid == region.airRID && ns.StateID == 0 {
				return featureMetaForDefaultRID(ns.Block)&n.tagFlag != 0
			}
		}
		return blockTagContains(n.tagName, normalizeResource(region.stateName(q)))
	case fpTagName:
		q := featurePos{p.x + n.offset[0], p.y + n.offset[1], p.z + n.offset[2]}
		return blockTagContains(n.tagName, normalizeResource(region.stateName(q)))
	case fpBlockHolder:
		q := featurePos{p.x + n.offset[0], p.y + n.offset[1], p.z + n.offset[2]}
		return featureBlockHolderContains(n.holder, normalizeResource(region.stateName(q)))
	case fpNot:
		return !a.eval(region, p, n.children[0])
	case fpAllOf:
		for i := uint8(0); i < n.childCount; i++ {
			if !a.eval(region, p, n.children[i]) {
				return false
			}
		}
		return true
	case fpAnyOf:
		for i := uint8(0); i < n.childCount; i++ {
			if a.eval(region, p, n.children[i]) {
				return true
			}
		}
		return false
	default:
		return featurePredicate(region, p, n.raw)
	}
}

func environmentScanSingle(region *featureRegion, origin featurePos, modifier map[string]any, minY, maxY int32, out []featurePos) []featurePos {
	direction, ok := modifier["direction_of_search"].(string)
	if !ok {
		panic("overworld: malformed environment_scan direction")
	}
	var step int32
	switch direction {
	case "up":
		step = 1
	case "down":
		step = -1
	default:
		panic("overworld: unsupported environment_scan direction " + direction)
	}
	target, ok := modifier["target_condition"].(map[string]any)
	if !ok {
		panic("overworld: malformed environment_scan target condition")
	}
	allowed, hasAllowed := modifier["allowed_search_condition"].(map[string]any)
	if _, exists := modifier["allowed_search_condition"]; exists && !hasAllowed {
		panic("overworld: malformed environment_scan allowed condition")
	}
	maxStepsValue, ok := modifier["max_steps"].(float64)
	if !ok || maxStepsValue < 1 || maxStepsValue > 32 || maxStepsValue != math.Trunc(maxStepsValue) {
		panic("overworld: malformed environment_scan max_steps")
	}
	maxSteps := int32(maxStepsValue)
	var allowedArena fastPredArena
	var allowedRoot uint8
	if hasAllowed {
		allowedRoot = allowedArena.compile(allowed)
		if !allowedArena.eval(region, origin, allowedRoot) {
			return out
		}
	}
	var targetArena fastPredArena
	targetRoot := targetArena.compile(target)
	pos := origin
	found, outside := false, false
	for range maxSteps {
		if targetArena.eval(region, pos, targetRoot) {
			out = append(out, pos)
			found = true
			break
		}
		pos.y += step
		if pos.y < minY || pos.y >= maxY {
			outside = true
			break
		}
		if hasAllowed && !allowedArena.eval(region, pos, allowedRoot) {
			break
		}
	}
	if !found && !outside && targetArena.eval(region, pos, targetRoot) {
		out = append(out, pos)
	}
	return out
}

func environmentScanPlacement(region *featureRegion, in []featurePos, modifier map[string]any, minY, maxY int32) []featurePos {
	out := make([]featurePos, 0, len(in))
	for _, origin := range in {
		out = environmentScanSingle(region, origin, modifier, minY, maxY, out)
	}
	return out
}
