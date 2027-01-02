package overworld

import (
	"fmt"
	"math"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
)

// placeModernTreeFamily dispatches the Java 26.3 tree-shaped configured feature families.
func placeModernTreeFamily(region *featureRegion, typeName string, config map[string]any, origin featurePos, r *vanilla.Random) (bool, bool) {
	switch normalizeResource(typeName) {
	case "tree":
		return true, placeModernTreeRegion(region, config, origin, r)
	case "fallen_tree":
		return true, placeModernFallenTree(region, config, origin, r)
	case "bamboo":
		return true, placeModernBamboo(region, config, origin, r)
	case "huge_brown_mushroom", "huge_red_mushroom":
		return true, placeModernHugeMushroom(region, normalizeResource(typeName), config, origin, r)
	case "huge_fungus":
		return true, placeModernHugeFungus(region, config, origin, r)
	case "root_system":
		return true, placeModernRootSystem(region, config, origin, r)
	default:
		return false, false
	}
}

func placeModernTreeRegion(region *featureRegion, config map[string]any, origin featurePos, r *vanilla.Random) bool {
	trunkPlacer, foliagePlacer := treeMap(config["trunk_placer"]), treeMap(config["foliage_placer"])
	if trunkPlacer == nil || foliagePlacer == nil {
		panic("overworld: malformed tree placer")
	}
	baseHeight := treeInt(trunkPlacer["base_height"], 0, r)
	heightRandA := treeInt(trunkPlacer["height_rand_a"], 0, r)
	heightRandB := treeInt(trunkPlacer["height_rand_b"], 0, r)
	height := baseHeight + r.NextInt(heightRandA+1) + r.NextInt(heightRandB+1)
	root := treeMap(config["root_placer"])
	foliageType := treeName(foliagePlacer)
	foliageHeight := int32(0)
	switch foliageType {
	case "pine_foliage_placer", "cherry_foliage_placer", "poplar_foliage_placer":
		foliageHeight = treeInt(foliagePlacer["height"], 0, r)
	case "spruce_foliage_placer":
		foliageHeight = max(int32(4), height-treeInt(foliagePlacer["trunk_height"], 0, r))
	case "mega_pine_foliage_placer":
		foliageHeight = treeInt(foliagePlacer["crown_height"], 0, r)
	case "jungle_foliage_placer":
		foliageHeight = treeInt(foliagePlacer["height"], 0, r)
	case "blob_foliage_placer", "bush_foliage_placer", "fancy_foliage_placer":
		foliageHeight = treeInt(foliagePlacer["height"], 0, r)
	case "acacia_foliage_placer":
		foliageHeight = 0
	case "dark_oak_foliage_placer":
		foliageHeight = 4
	case "random_spread_foliage_placer":
		foliageHeight = treeInt(foliagePlacer["foliage_height"], 0, r)
	default:
		panic("overworld: unsupported tree foliage placer " + foliageType)
	}
	trunkHeight := height - foliageHeight
	radius := treeInt(foliagePlacer["radius"], 2, r)
	if foliageType == "pine_foliage_placer" {
		radius += r.NextInt(max(trunkHeight+1, int32(1)))
	}
	trunkOrigin := origin
	if root != nil {
		trunkOrigin.y += treeInt(root["trunk_offset_y"], 0, r)
	}
	minY := min(origin.y, trunkOrigin.y)
	maxY := max(origin.y, trunkOrigin.y) + height + 1
	if minY < region.MinY()+1 || maxY > region.MaxY()+1 {
		return false
	}
	minimum := treeMap(config["minimum_size"])
	if minimum == nil {
		minimum = map[string]any{}
	}
	minClipped := treeInt(minimum["min_clipped_height"], -1, r)
	freeHeight := height
	ignoreVines, _ := config["ignore_vines"].(bool)
	for y := int32(0); y <= height+1; y++ {
		rad := treeMinimumRadius(minimum, height, y)
		for x := -rad; x <= rad; x++ {
			for z := -rad; z <= rad; z++ {
				p := treePos(trunkOrigin, x, y, z)
				n, _ := region.State(p)
				n = normalizeResource(n)
				if !treeFree(region, p) || (!ignoreVines && n == "vine") {
					freeHeight = y - 2
					goto clipped
				}
			}
		}
	}
clipped:
	if freeHeight < height && (minClipped < 0 || freeHeight < minClipped) {
		return false
	}
	if freeHeight < 0 {
		return false
	}
	height = freeHeight
	trunks := make([]featurePos, 0, height*2)
	roots := make([]featurePos, 0, 8)
	leaves := make([]featurePos, 0, height*4)
	trunkProvider := treeProvider(config["trunk_provider"])
	trunkType := treeName(trunkPlacer)
	placeLog := func(p featurePos, axis string) bool {
		if p.y < region.MinY() || p.y > region.MaxY() || (!treeReplaceable(region, p) && !(trunkType == "upwards_branching_trunk_placer" && treeTagContains(fmt.Sprint(trunkPlacer["can_grow_through"]), func() string { n, _ := region.State(p); return n }()))) {
			return false
		}
		trunks = append(trunks, p)
		treeAxis(region, p, trunkProvider, axis, r)
		return true
	}
	if root != nil && treeName(root) == "mangrove_root_placer" {
		if !placeMangroveRoots(region, root, origin, trunkOrigin, r, &roots) {
			return false
		}
	}
	var foliageAnchors []treeFoliageAttachment
	switch trunkType {
	case "giant_trunk_placer":
		placeTreeBelowTrunk(region, config["below_trunk_provider"], trunkOrigin, trunkType, r, &trunks)
		foliageAnchors = []treeFoliageAttachment{treeGiantTrunk(region, trunkOrigin, height, placeLog)}
	case "dark_oak_trunk_placer":
		placeTreeBelowTrunk(region, config["below_trunk_provider"], trunkOrigin, trunkType, r, &trunks)
		foliageAnchors = treeDarkOakTrunk(region, trunkOrigin, height, r, placeLog)
	case "straight_trunk_placer":
		placeTreeBelowTrunk(region, config["below_trunk_provider"], trunkOrigin, trunkType, r, &trunks)
		for y := int32(0); y < height; y++ {
			placeLog(treePos(trunkOrigin, 0, y, 0), "")
		}
		foliageAnchors = []treeFoliageAttachment{{pos: treePos(trunkOrigin, 0, height, 0)}}
	case "fancy_trunk_placer":
		placeTreeBelowTrunk(region, config["below_trunk_provider"], trunkOrigin, trunkType, r, &trunks)
		foliageAnchors = treeFancyTrunk(region, trunkOrigin, height, r, placeLog)
	case "upwards_branching_trunk_placer":
		foliageAnchors = treeUpwardsBranchingTrunk(trunkOrigin, height, trunkPlacer, r, placeLog)
	case "bending_trunk_placer":
		// Bending trunks choose their direction before sampling the block below.
		dirs := [4][2]int32{{0, -1}, {1, 0}, {0, 1}, {-1, 0}}
		dir := dirs[r.NextInt(4)]
		placeTreeBelowTrunk(region, config["below_trunk_provider"], trunkOrigin, trunkType, r, &trunks)
		foliageAnchors = treeBendingTrunk(region, trunkOrigin, height, trunkPlacer, r, dir, placeLog)
	case "forking_trunk_placer":
		placeTreeBelowTrunk(region, config["below_trunk_provider"], trunkOrigin, trunkType, r, &trunks)
		foliageAnchors = treeForkingTrunk(trunkOrigin, height, r, placeLog)
	case "poplar_trunk_placer":
		placeTreeBelowTrunk(region, config["below_trunk_provider"], trunkOrigin, trunkType, r, &trunks)
		foliageAnchors = treePoplarTrunk(trunkOrigin, height, trunkPlacer, r, placeLog)
	case "mega_jungle_trunk_placer":
		placeTreeBelowTrunk(region, config["below_trunk_provider"], trunkOrigin, trunkType, r, &trunks)
		foliageAnchors = treeMegaJungleTrunk(region, trunkOrigin, height, r, placeLog)
	case "cherry_trunk_placer":
		placeTreeBelowTrunk(region, config["below_trunk_provider"], trunkOrigin, trunkType, r, &trunks)
		foliageAnchors = treeCherryTrunk(trunkOrigin, height, trunkPlacer, r, placeLog)
	default:
		panic("overworld: unsupported tree trunk placer " + trunkType)
	}
	foliageProvider := treeProvider(config["foliage_provider"])
	leafSet := make(map[featurePos]bool)
	for _, anchor := range foliageAnchors {
		offset := treeInt(foliagePlacer["offset"], 0, r)
		leaves = treeCreateFoliage(region, foliageType, foliagePlacer, foliageProvider, trunkProvider, anchor, foliageHeight, height, radius, offset, r, leaves, leafSet)
	}
	if len(trunks) == 0 && len(leaves) == 0 {
		return false
	}
	var decorationSet treePositionSet
	previousDecorations := region.treeDecorationPositions
	region.treeDecorationPositions = &decorationSet
	placeModernTreeDecorators(region, config["decorators"], trunks, leaves, roots, r)
	region.treeDecorationPositions = previousDecorations
	decorations := decorationSet.appendOrdered(make([]featurePos, 0, decorationSet.size))
	decorationSet.release()
	updateModernLeafDistance(region, trunks, leaves, roots, decorations)
	return true
}

func treeCreateFoliage(region *featureRegion, typ string, placer map[string]any, foliageProvider, trunkProvider any, attachment treeFoliageAttachment, foliageHeight, treeHeight, radius, offset int32, r *vanilla.Random, leaves []featurePos, placed map[featurePos]bool) []featurePos {
	center := attachment.pos
	double := attachment.doubleTrunk
	h := foliageHeight + attachment.foliageHeightOffset
	row := func(rad, dy int32) {
		leaves = treeFoliageRow(region, typ, placer, foliageProvider, center, rad, dy, double, r, placed, leaves)
	}
	switch typ {
	case "blob_foliage_placer":
		for yo := offset; yo >= offset-h; yo-- {
			rad := max(radius+attachment.radiusOffset-1-yo/2, int32(0))
			row(rad, yo)
		}
	case "bush_foliage_placer":
		for yo := offset; yo >= offset-h; yo-- {
			rad := max(radius+attachment.radiusOffset-1-yo, int32(0))
			row(rad, yo)
		}
	case "fancy_foliage_placer":
		for yo := offset; yo >= offset-foliageHeight; yo-- {
			rad := radius
			if yo != offset && yo != offset-foliageHeight {
				rad++
			}
			row(rad, yo)
		}
	case "acacia_foliage_placer":
		center.y += offset
		leaves = treeFoliageRow(region, typ, placer, foliageProvider, center, radius+attachment.radiusOffset, -1-h, double, r, placed, leaves)
		leaves = treeFoliageRow(region, typ, placer, foliageProvider, center, max(radius-1, int32(0)), -h, double, r, placed, leaves)
		leaves = treeFoliageRow(region, typ, placer, foliageProvider, center, max(radius+attachment.radiusOffset-1, int32(0)), 0, double, r, placed, leaves)
	case "pine_foliage_placer":
		curr := int32(0)
		for yo := offset; yo >= offset-h; yo-- {
			leaves = treeFoliageRow(region, typ, placer, foliageProvider, center, curr, yo, double, r, placed, leaves)
			if curr >= 1 && yo == offset-h+1 {
				curr--
			} else if curr < radius+attachment.radiusOffset {
				curr++
			}
		}
	case "spruce_foliage_placer":
		curr, maxRadius, minRadius := int32(r.NextInt(2)), int32(1), int32(0)
		for yo := offset; yo >= -h; yo-- {
			leaves = treeFoliageRow(region, typ, placer, foliageProvider, center, curr, yo, double, r, placed, leaves)
			if curr >= maxRadius {
				curr = minRadius
				minRadius = 1
				maxRadius = min(maxRadius+1, radius+attachment.radiusOffset)
			} else {
				curr++
			}
		}
	case "mega_pine_foliage_placer":
		center.y += offset
		previous := int32(0)
		for yy := center.y - h; yy <= center.y; yy++ {
			yo := center.y - yy
			smooth := radius + attachment.radiusOffset + int32(math.Floor(float64(float32(yo)/float32(h)*3.5)))
			rad := smooth
			if yo > 0 && smooth == previous && yy&1 == 0 {
				rad++
			}
			leaves = treeFoliageRow(region, typ, placer, foliageProvider, featurePos{center.x, yy, center.z}, rad, 0, double, r, placed, leaves)
			previous = smooth
		}
	case "jungle_foliage_placer":
		leafHeight := h
		if !double {
			leafHeight = 1 + r.NextInt(2) + attachment.foliageHeightOffset
		}
		for yo := offset; yo >= offset-leafHeight; yo-- {
			row(radius+attachment.radiusOffset+1-yo, yo)
		}
	case "dark_oak_foliage_placer":
		center.y += offset
		if double {
			leaves = treeFoliageRow(region, typ, placer, foliageProvider, center, radius+2, -1, true, r, placed, leaves)
			leaves = treeFoliageRow(region, typ, placer, foliageProvider, center, radius+3, 0, true, r, placed, leaves)
			leaves = treeFoliageRow(region, typ, placer, foliageProvider, center, radius+2, 1, true, r, placed, leaves)
			if r.NextBoolean() {
				leaves = treeFoliageRow(region, typ, placer, foliageProvider, center, radius, 2, true, r, placed, leaves)
			}
		} else {
			leaves = treeFoliageRow(region, typ, placer, foliageProvider, center, radius+2, -1, false, r, placed, leaves)
			leaves = treeFoliageRow(region, typ, placer, foliageProvider, center, radius+1, 0, false, r, placed, leaves)
		}
	case "random_spread_foliage_placer":
		attempts := treeInt(placer["leaf_placement_attempts"], 0, r)
		for range attempts {
			p := featurePos{center.x + r.NextInt(radius) - r.NextInt(radius), center.y + r.NextInt(foliageHeight) - r.NextInt(foliageHeight), center.z + r.NextInt(radius) - r.NextInt(radius)}
			var ok bool
			leaves, ok = treeTryPlaceLeaf(region, p, foliageProvider, r, placed, leaves)
			_ = ok
		}
	case "cherry_foliage_placer":
		center.y += offset
		current := radius + attachment.radiusOffset - 1
		row(current-2, h-3)
		row(current-1, h-4)
		for y := h - 5; y >= 0; y-- {
			row(current, y)
		}
		leaves = treeCherryHangingRows(region, placer, foliageProvider, center, current, -1, double, r, placed, leaves)
		leaves = treeCherryHangingRows(region, placer, foliageProvider, center, current-1, -2, double, r, placed, leaves)
	case "poplar_foliage_placer":
		center.y += offset
		current := radius + attachment.radiusOffset - 1
		flip := r.NextBoolean()
		for _, v := range [][2]int32{{current - 2, h - 1}, {current - 1, h - 2}, {current - 1, h - 3}} {
			leaves = treePoplarRow(region, placer, foliageProvider, v[0], v[1], h, center, flip, double, r, placed, leaves)
		}
		for y := h - 4; y >= 1; y-- {
			leaves = treePoplarRow(region, placer, foliageProvider, current, y, h, center, flip, double, r, placed, leaves)
		}
		leaves = treePoplarReplaceLogs(region, placer, foliageProvider, trunkProvider, current, h-4, h, center, flip, double, r, placed, leaves)
		leaves = treePoplarRow(region, placer, foliageProvider, current-1, 0, h, center, flip, double, r, placed, leaves)
		leaves = treePoplarRow(region, placer, foliageProvider, max(int32(1), min(current-2, int32(2))), -1, h, center, flip, double, r, placed, leaves)
	default:
		panic("overworld: unsupported tree foliage placer " + typ)
	}
	return leaves
}

func updateModernLeafDistance(region *featureRegion, trunks, leaves, roots, decorations []featurePos) {
	if len(trunks) == 0 {
		return
	}
	positionCount := len(trunks) + len(leaves) + len(roots) + len(decorations)
	minX, maxX := trunks[0].x, trunks[0].x
	minY, maxY := trunks[0].y, trunks[0].y
	minZ, maxZ := trunks[0].z, trunks[0].z
	for _, positions := range [...][]featurePos{trunks[1:], leaves, roots, decorations} {
		for _, p := range positions {
			minX, maxX = min(minX, p.x), max(maxX, p.x)
			minY, maxY = min(minY, p.y), max(maxY, p.y)
			minZ, maxZ = min(minZ, p.z), max(maxZ, p.z)
		}
	}
	low := cube.Pos{int(minX), int(minY), int(minZ)}
	size := [3]int{int(maxX-minX) + 1, int(maxY-minY) + 1, int(maxZ-minZ) + 1}
	occupied := make(map[featurePos]struct{}, positionCount)
	filled := make([]cube.Pos, 0, positionCount)
	for _, positions := range [...][]featurePos{roots, decorations} {
		for _, p := range positions {
			if _, full := occupied[p]; !full {
				occupied[p] = struct{}{}
				filled = append(filled, cube.Pos{int(p.x), int(p.y), int(p.z)})
			}
		}
	}

	var buckets [7]treePositionSet
	defer releaseTreePositionSets(&buckets)
	logPositions := make([]featurePos, 0, len(trunks))
	seenLogs := make(map[featurePos]struct{}, len(trunks))
	for _, p := range trunks {
		if _, exists := seenLogs[p]; !exists {
			seenLogs[p] = struct{}{}
			logPositions = append(logPositions, p)
		}
	}
	for _, p := range vegetationPatchHashSetOrder(logPositions) {
		buckets[0].add(p)
	}
	faceOffsets := [...]featurePos{{0, -1, 0}, {0, 1, 0}, {0, 0, -1}, {0, 0, 1}, {-1, 0, 0}, {1, 0, 0}}
	distance := 0
	for {
		for distance < 7 {
			pos, ok := buckets[distance].popFirst()
			if !ok {
				break
			}
			if pos.x < minX || pos.x > maxX || pos.y < minY || pos.y > maxY || pos.z < minZ || pos.z > maxZ {
				continue
			}
			if _, full := occupied[pos]; !full {
				occupied[pos] = struct{}{}
				filled = append(filled, cube.Pos{int(pos.x), int(pos.y), int(pos.z)})
			}
			if distance != 0 {
				pos3 := cube.Pos{int(pos.x), int(pos.y), int(pos.z)}
				stateID, err := region.BlockStateID(pos3)
				if err != nil {
					panic(err)
				}
				updated, err := gamedata.BlockStateWithProperty(stateID, "distance", distance)
				if err != nil {
					panic(err)
				}
				region.SetBlockState(pos3, updated, 19)
			}
			for _, offset := range faceOffsets {
				neighbor := treePos(pos, offset.x, offset.y, offset.z)
				if neighbor.x < minX || neighbor.x > maxX || neighbor.y < minY || neighbor.y > maxY || neighbor.z < minZ || neighbor.z > maxZ {
					continue
				}
				if _, full := occupied[neighbor]; full {
					continue
				}
				stateID, err := region.BlockStateID(cube.Pos{int(neighbor.x), int(neighbor.y), int(neighbor.z)})
				if err != nil {
					panic(err)
				}
				neighborDistance, hasDistance := gamedata.BlockStateInt(stateID, "distance")
				if treeTagContains("prevents_nearby_leaf_decay", treeSourceStateName(stateID)) {
					neighborDistance, hasDistance = 0, true
				}
				if !hasDistance {
					continue
				}
				next := min(int(neighborDistance), distance+1)
				if next < 7 {
					buckets[next].add(neighbor)
					distance = min(distance, next)
				}
			}
		}
		if distance >= 7 {
			break
		}
		distance++
	}
	world.UpdateGenerationShapeAtEdge(region, low, size, filled, 3)
}

func placeModernHugeFungus(region *featureRegion, config map[string]any, origin featurePos, r *vanilla.Random) bool {
	base, ok := featureStateBlock(config["valid_base_block"])
	if !ok {
		panic("overworld: malformed huge fungus valid_base_block")
	}
	below := region.nativeState(treePos(origin, 0, -1, 0)).CanonicalID(region.c.BlockRegistry())
	belowName := treeSourceStateName(below)
	if normalizeResource(belowName) != normalizeResource(base.State.Name) {
		return false
	}
	total := int32(4 + r.NextInt(10))
	if r.NextInt(12) == 0 {
		total *= 2
	}
	planted, _ := config["planted"].(bool)
	if !planted && origin.y+total+1 >= region.f.source.GenerationDepth() {
		return false
	}
	huge := !planted && r.NextFloat() < .06
	var literals [3]struct {
		state world.NativeState
		actor world.Block
	}
	for i, key := range [...]string{"stem_state", "hat_state", "decor_state"} {
		placement, ok := featureStateBlock(config[key])
		if !ok {
			panic("overworld: malformed huge fungus " + key)
		}
		state, err := placement.ResolveNative(region.c.BlockRegistry())
		if err != nil {
			panic(err)
		}
		literals[i].state, literals[i].actor = state, placement.NativeBlock
	}
	hatName := normalizeResource(treeSourceStateName(literals[1].state.CanonicalID(region.c.BlockRegistry())))
	region.setWithFlags(origin, world.ResolveStateID(region.c.BlockRegistry(), modernFungusStateIDs[0]), 260)
	stemRadius := int32(0)
	if huge {
		stemRadius = 1
	}
	for dx := -stemRadius; dx <= stemRadius; dx++ {
		for dz := -stemRadius; dz <= stemRadius; dz++ {
			corner := huge && abs32(dx) == stemRadius && abs32(dz) == stemRadius
			for dy := range total {
				p := treePos(origin, dx, dy, dz)
				if !treeIsFungusReplaceable(config, p, region, true) {
					continue
				}
				if planted {
					fungusDestroyIfCovered(region, p)
					region.SetNativeBlock(p, literals[0].state, literals[0].actor)
				} else if corner {
					if r.NextFloat() < .1 {
						region.SetNativeBlock(p, literals[0].state, literals[0].actor)
					}
				} else {
					region.SetNativeBlock(p, literals[0].state, literals[0].actor)
				}
			}
		}
	}
	hatHeight := min(int32(r.NextInt(1+total/3)+5), total)
	hatStart := total - hatHeight
	for dy := hatStart; dy <= total; dy++ {
		radius := int32(2)
		if dy >= total-r.NextInt(3) {
			radius = 1
		}
		if hatHeight > 8 && dy < hatStart+4 {
			radius = 3
		}
		if huge {
			radius++
		}
		for dx := -radius; dx <= radius; dx++ {
			for dz := -radius; dz <= radius; dz++ {
				edgeX := dx == -radius || dx == radius
				edgeZ := dz == -radius || dz == radius
				inside := !edgeX && !edgeZ && dy != total
				corner := edgeX && edgeZ
				hatBottom := dy < hatStart+3
				p := treePos(origin, dx, dy, dz)
				if !treeIsFungusReplaceable(config, p, region, false) {
					continue
				}
				if planted {
					fungusDestroyIfCovered(region, p)
				}
				if hatBottom {
					if !inside {
						placeFungusHatDrop(region, p, hatName, literals[1].state, literals[1].actor, r)
					}
					continue
				}
				decorChance, hatChance, vineChance := float32(.0005), float32(.98), float32(0)
				if inside {
					decorChance, hatChance = .1, .2
				} else if corner {
					decorChance, hatChance = .01, .7
				}
				if hatName == "nether_wart_block" {
					vineChance = .07
					if inside {
						vineChance = .1
					} else if corner {
						vineChance = .083
					}
				}
				if r.NextFloat() < decorChance {
					region.SetNativeBlock(p, literals[2].state, literals[2].actor)
				} else if r.NextFloat() < hatChance {
					region.SetNativeBlock(p, literals[1].state, literals[1].actor)
					if r.NextFloat() < vineChance {
						placeWeepingVines(region, p, r)
					}
				}
			}
		}
	}
	return true
}
