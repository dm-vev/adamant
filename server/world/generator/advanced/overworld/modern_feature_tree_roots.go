package overworld

import (
	"fmt"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
)

func placeMangroveRoots(region *featureRegion, root map[string]any, origin, trunkOrigin featurePos, r *vanilla.Random, roots *[]featurePos) bool {
	rootConfig := treeMap(root["mangrove_root_placement"])
	maxLength := treeInt(rootConfig["max_root_length"], 15, r)
	maxWidth := treeInt(rootConfig["max_root_width"], 8, r)
	skew := float32(treeProbability(rootConfig, "random_skew_chance", .2))
	canPlace := func(p featurePos) bool {
		n, _ := region.State(p)
		return treeReplaceable(region, p) || treeTagContains(fmt.Sprint(rootConfig["can_grow_through"]), n)
	}
	for y := origin.y; y < trunkOrigin.y; y++ {
		if !canPlace(featurePos{origin.x, y, origin.z}) {
			return false
		}
	}

	// Source first simulates every direction, and does not place anything until
	// all four simulations succeed. Keep the candidate order identical to its
	// rootPositions list because provider sampling and placement consume RNG.
	rootPositions := make([]featurePos, 0, maxLength*4+5)
	rootPositions = append(rootPositions, treePos(trunkOrigin, 0, -1, 0))
	directions := [4][2]int32{{0, -1}, {1, 0}, {0, 1}, {-1, 0}}
	for _, dir := range directions {
		rootPos := treePos(trunkOrigin, dir[0], 0, dir[1])
		local := make([]featurePos, 0, maxLength+1)
		var simulate func(featurePos, int32) bool
		simulate = func(pos featurePos, layer int32) bool {
			if layer == maxLength || int32(len(local)) > maxLength {
				return false
			}
			width := abs32(pos.x-trunkOrigin.x) + abs32(pos.y-trunkOrigin.y) + abs32(pos.z-trunkOrigin.z)
			below := treePos(pos, 0, -1, 0)
			nextTo := treePos(pos, dir[0], 0, dir[1])
			choices := [2]featurePos{below, featurePos{}}
			count := 1
			if width > maxWidth-3 && width <= maxWidth {
				if r.NextFloat() < skew {
					choices[1] = treePos(nextTo, 0, -1, 0)
					count = 2
				}
			} else if width <= maxWidth {
				if r.NextFloat() < skew {
					choices[0] = below
				} else if r.NextBoolean() {
					choices[0] = nextTo
				}
			}
			for _, candidate := range choices[:count] {
				if canPlace(candidate) {
					local = append(local, candidate)
					if !simulate(candidate, layer+1) {
						return false
					}
				}
			}
			return true
		}
		if !simulate(rootPos, 0) {
			return false
		}
		rootPositions = append(rootPositions, local...)
		rootPositions = append(rootPositions, rootPos)
	}

	above := treeMap(root["above_root_placement"])
	var rootSet treePositionSet
	defer rootSet.release()
	recordRoot := func(pos featurePos) {
		if rootSet.add(pos) {
			*roots = append(*roots, pos)
		}
	}
	for _, p := range rootPositions {
		n, _ := region.State(p)
		muddy := false
		for _, substrate := range asAnySlice(rootConfig["muddy_roots_in"]) {
			if normalizeResource(fmt.Sprint(substrate)) == normalizeResource(n) {
				muddy = true
				break
			}
		}
		if muddy {
			// MangroveRootPlacer's muddy branch directly invokes the setter; it
			// intentionally bypasses canPlaceRoot and above-root placement.
			recordRoot(p)
			treeSetWaterlogged(region, p, rootConfig["muddy_roots_provider"], r)
		} else if canPlace(p) {
			recordRoot(p)
			treeSetWaterlogged(region, p, root["root_provider"], r)
			if len(above) > 0 && r.NextFloat() < float32(treeProbability(above, "above_root_placement_chance", 0)) && treeIsAir(region, treePos(p, 0, 1, 0)) {
				recordRoot(treePos(p, 0, 1, 0))
				treeSetWaterlogged(region, treePos(p, 0, 1, 0), above["above_root_provider"], r)
			}
		}
	}
	return true
}

func rootSystemLevelTest(region *featureRegion, p featurePos, distance, deviation int32) bool {
	if distance <= 0 {
		return true
	}
	dirs := [...]featurePos{{z: 1}, {x: -1}, {z: -1}, {x: 1}}
	for _, dir := range dirs {
		corner := treePos(p, dir.x*distance, 0, dir.z*distance)
		below := treePos(corner, 0, -deviation, 0)
		above := treePos(corner, 0, deviation, 0)
		if treeIsAir(region, below) || !treeIsAir(region, above) {
			return false
		}
	}
	return true
}

func placeModernRootSystem(region *featureRegion, config map[string]any, origin featurePos, r *vanilla.Random) bool {
	if !treeIsAir(region, origin) {
		return false
	}
	column := origin
	maxHeight := int32(featureNumber(config["root_column_max_height"]))
	levelDistance := int32(featureNumber(config["level_test_distance"]))
	maxDeviation := int32(featureNumber(config["max_level_deviation"]))
	requiredSpace := int32(featureNumber(config["required_vertical_space_for_tree"]))
	allowedWater := int32(featureNumber(config["allowed_vertical_water_for_tree"]))
	for range maxHeight {
		column.y++
		if region.Height(column.x, column.z, false) < column.y {
			break
		}
		if !rootSystemAllowedTreePosition(region, column, treeMap(config["allowed_tree_position"])) ||
			!rootSystemSpace(region, column, requiredSpace, allowedWater) ||
			!rootSystemLevelTest(region, column, levelDistance, maxDeviation) {
			continue
		}
		below := treePos(column, 0, -1, 0)
		if featureFluidTagContains("minecraft:lava", featureFluidName(region, below, nil)) || !featureRegionSolid(region, below) {
			break
		}
		if !region.PlacePlacedFeature(config["feature"], [3]int32{column.x, column.y, column.z}, r) {
			continue
		}
		// Java passes originY + candidateOffset - 1 as targetHeight and
		// places the exclusive range [originY, targetHeight).
		targetHeight := column.y - 1
		rootRadius := int32(featureNumber(config["root_radius"]))
		rootAttempts := int32(featureNumber(config["root_placement_attempts"]))
		for rootY := origin.y; rootY < targetHeight; rootY++ {
			for range rootAttempts {
				x := origin.x + r.NextInt(rootRadius) - r.NextInt(rootRadius)
				z := origin.z + r.NextInt(rootRadius) - r.NextInt(rootRadius)
				p := featurePos{x, rootY, z}
				if rootSystemReplaceable(region, p, config["root_replaceable"]) {
					state, actor, ok := region.SampleNativeState(config["root_state_provider"], p, r)
					if ok {
						featureSetNativeBlockFlag2(region, p, state, actor)
					}
				}
			}
		}
		rootSystemHangingRoots(region, config, origin, r)
		return true
	}
	return true
}

func rootSystemAllowedTreePosition(region *featureRegion, p featurePos, predicate map[string]any) bool {
	return featurePredicate(region, p, predicate)
}

func rootSystemSpace(region *featureRegion, p featurePos, height, water int32) bool {
	for i := int32(1); i <= height; i++ {
		at := treePos(p, 0, i, 0)
		if featureRegionAir(region, at) {
			continue
		}
		if i+1 > water {
			return false
		}
		native := region.nativeState(at)
		if !featureFluidTagContains("minecraft:water", featureFluidName(region, at, nil)) &&
			!world.BlockStateHasWaterFluid(native.CanonicalID(region.c.BlockRegistry())) {
			return false
		}
	}
	return true
}

func rootSystemReplaceable(region *featureRegion, p featurePos, raw any) bool {
	name, _ := gamedata.BlockStateName(region.nativeState(p).CanonicalID(region.c.BlockRegistry()))
	return featureBlockHolderContains(raw, name)
}

func rootSystemHangingRoots(region *featureRegion, config map[string]any, origin featurePos, r *vanilla.Random) {
	radius := int32(featureNumber(config["hanging_root_radius"]))
	span := int32(featureNumber(config["hanging_roots_vertical_span"]))
	for range int32(featureNumber(config["hanging_root_placement_attempts"])) {
		p := featurePos{
			origin.x + r.NextInt(radius) - r.NextInt(radius),
			origin.y + r.NextInt(span) - r.NextInt(span),
			origin.z + r.NextInt(radius) - r.NextInt(radius),
		}
		if !treeIsAir(region, p) {
			continue
		}
		state, actor, ok := region.SampleNativeState(config["hanging_root_state_provider"], p, r)
		if !ok {
			continue
		}
		id := state.CanonicalID(region.c.BlockRegistry())
		if !world.GenerationBlockCanSurvive(region, id, cube.Pos{int(p.x), int(p.y), int(p.z)}) {
			continue
		}
		support := treePos(p, 0, 1, 0)
		shape, err := gamedata.BlockGenerationShapeID(region.nativeState(support).CanonicalID(region.c.BlockRegistry()))
		if err != nil {
			panic(err)
		}
		if shape.Sturdy&(1<<uint(cube.FaceDown)) != 0 {
			featureSetNativeBlockFlag2(region, p, state, actor)
		}
	}
}
