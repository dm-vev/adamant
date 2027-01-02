package overworld

import (
	"fmt"
	"math"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
)

// PlaceValue executes a configured Feature holder, never a PlacedFeature holder.
func (r *featureRegion) PlaceValue(value any, origin featurePos, random *vanilla.Random) bool {
	switch feature := value.(type) {
	case string:
		return r.f.placeConfiguredRegion(r, normalizeResource(feature), origin, random)
	case map[string]any:
		typeName, ok := feature["type"].(string)
		if !ok {
			panic("overworld: inline feature has no type")
		}
		return r.f.placeConfiguredData(r, normalizeResource(typeName), feature, origin, random)
	default:
		panic("overworld: malformed feature reference")
	}
}

// PlacePlacedFeature executes a PlacedFeature holder at an exact structure position.
func (r *featureRegion) PlacePlacedFeature(value any, origin [3]int32, random *vanilla.Random) bool {
	if random == nil {
		panic("overworld: structure feature has no random source")
	}
	position := featurePos{x: origin[0], y: origin[1], z: origin[2]}
	if name, ok := value.(string); ok {
		placed, exists := r.f.placed[normalizeResource(name)]
		if !exists {
			panic("overworld: missing placed feature " + name)
		}
		return r.f.placeWithModifiers(r, placed.feature, placed.modifiers, position, random, "")
	}
	if definition, ok := value.(map[string]any); ok {
		feature, exists := definition["feature"]
		if !exists {
			panic("overworld: inline placed feature has no feature holder")
		}
		return r.f.placeWithModifiers(r, feature, inlinePlacementModifiers(definition["placement"]), position, random, "")
	}
	panic(fmt.Sprintf("overworld: malformed placed-feature holder %T", value))
}

func (f *ModernFeatures) placeConfiguredRegion(region *featureRegion, name string, origin featurePos, random *vanilla.Random) bool {
	normName := normalizeResource(name)
	config, ok := f.configured[normName]
	if !ok {
		panic("overworld: missing configured feature " + name)
	}
	if config.typeName == "ore" {
		region.currentOreName = normName
		placed := placeModernOreRegion(region, config.config, origin, random)
		region.currentOreName = ""
		return placed
	}
	return f.placeConfiguredData(region, config.typeName, config.config, origin, random)
}

func (f *ModernFeatures) placeConfiguredData(region *featureRegion, typeName string, data map[string]any, origin featurePos, random *vanilla.Random) bool {
	config := modernFeatureConfig{typeName: typeName, config: data}
	switch config.typeName {
	case "no_op":
		return true
	case "void_start_platform":
		return placeModernVoidStartPlatform(region, origin)
	case "bonus_chest":
		return placeModernBonusChest(region, origin, random)
	case "sculk_patch":
		return placeModernSculkPatch(region, config.config, origin, random)
	case "template":
		return placeModernTemplateFeature(region, config.config, origin, random)
	case "end_gateway":
		return placeModernEndGateway(region, config.config, origin)
	case "end_island":
		return placeModernEndIsland(region, origin, random)
	case "end_platform":
		return placeModernEndPlatform(region, origin)
	case "end_podium":
		return placeModernEndPodium(region, config.config, origin)
	case "end_spike":
		return placeModernEndSpike(region, config.config, origin, random)
	case "chorus_plant":
		return placeModernChorusPlant(region, origin, random)
	case "sequence":
		features, ok := config.config["features"].([]any)
		if !ok {
			return region.PlacePlacedFeature(config.config["features"], [3]int32{origin.x, origin.y, origin.z}, random)
		}
		if len(features) == 0 {
			panic("overworld: malformed sequence feature")
		}
		for _, child := range features {
			if !region.PlacePlacedFeature(child, [3]int32{origin.x, origin.y, origin.z}, random) {
				return false
			}
		}
		return true
	case "random_boolean_selector":
		feature := config.config["feature_false"]
		if random.NextBoolean() {
			feature = config.config["feature_true"]
		}
		return region.PlacePlacedFeature(feature, [3]int32{origin.x, origin.y, origin.z}, random)
	case "simple_random_selector":
		features, ok := config.config["features"].([]any)
		if !ok {
			random.NextInt(1)
			return region.PlacePlacedFeature(config.config["features"], [3]int32{origin.x, origin.y, origin.z}, random)
		}
		if len(features) == 0 {
			panic("overworld: malformed simple random selector")
		}
		return region.PlacePlacedFeature(features[random.NextInt(int32(len(features)))], [3]int32{origin.x, origin.y, origin.z}, random)
	case "random_selector":
		features, ok := config.config["features"].([]any)
		if !ok {
			panic("overworld: malformed random selector")
		}
		for _, raw := range features {
			entry := raw.(map[string]any)
			chance := float32(entry["chance"].(float64))
			if random.NextFloat() < chance {
				return region.PlacePlacedFeature(entry["feature"], [3]int32{origin.x, origin.y, origin.z}, random)
			}
		}
		return region.PlacePlacedFeature(config.config["default"], [3]int32{origin.x, origin.y, origin.z}, random)
	case "weighted_random_selector":
		features, ok := config.config["features"].([]any)
		if !ok {
			panic("overworld: malformed weighted random selector")
		}
		total := int64(0)
		for _, raw := range features {
			weight := intProviderValue(raw.(map[string]any)["weight"])
			if weight < 0 {
				panic("overworld: negative weighted random selector weight")
			}
			total += int64(weight)
		}
		if total == 0 {
			return false
		}
		if total > math.MaxInt32 {
			panic("overworld: weighted random selector weight sum exceeds int32")
		}
		choice := random.NextInt(int32(total))
		for _, raw := range features {
			entry := raw.(map[string]any)
			weight := intProviderValue(entry["weight"])
			if choice < weight {
				value, ok := entry["data"]
				if !ok {
					panic("overworld: weighted selector entry has no data")
				}
				return region.PlacePlacedFeature(value, [3]int32{origin.x, origin.y, origin.z}, random)
			}
			choice -= weight
		}
	case "overlay":
		features, ok := config.config["features"].([]any)
		if !ok {
			return region.PlacePlacedFeature(config.config["features"], [3]int32{origin.x, origin.y, origin.z}, random)
		}
		if len(features) == 0 {
			panic("overworld: malformed overlay feature")
		}
		placed := false
		for _, feature := range features {
			placed = region.PlacePlacedFeature(feature, [3]int32{origin.x, origin.y, origin.z}, random) || placed
		}
		return placed
	case "simple_block":
		placement, ok := sampleOptionalBlockState(region, origin, config.config["to_place"], random)
		if !ok {
			return false
		}
		sourceState := featureBlockStateID(placement)
		return world.PlaceGenerationSimpleBlock(region, sourceState,
			cube.Pos{int(origin.x), int(origin.y), int(origin.z)}, config.config["schedule_tick"] == true)
	case "freeze_top_layer":
		return region.freezeTopLayerRegion(origin)
	case "ore":
		return placeModernOreRegion(region, config.config, origin, random)
	case "tree", "fallen_tree", "huge_brown_mushroom", "huge_red_mushroom", "huge_fungus", "bamboo", "root_system":
		handled, placed := placeModernTreeFamily(region, config.typeName, config.config, origin, random)
		if handled {
			return placed
		}
	case "geode", "large_dripstone", "speleothem", "speleothem_cluster", "vegetation_patch", "waterlogged_vegetation_patch", "multiface_growth", "lake", "monster_room", "fossil", "spike", "iceberg", "blue_ice", "netherrack_replace_blobs", "scattered_ore", "delta_feature", "random_neighbor_spread", "underwater_magma":
		handled, placed := placeModernCaveFamily(region, config.typeName, config.config, origin, random)
		if handled {
			return placed
		}
		handled, placed = placeModernIceFamily(region, config.typeName, config.config, origin, random)
		if handled {
			return placed
		}
	case "disk":
		return placeModernDiskRegion(region, config.config, origin, random)
	case "stepped_column_cluster":
		return placeModernSteppedColumnCluster(region, config.config, origin, random)
	case "single_block_pillar":
		return placeModernSingleBlockPillar(region, config.config, origin, random)
	case "projected_random_patchy_square":
		return placeModernProjectedPatchySquare(region, config.config, origin, random)
	case "block_blob", "block_pile", "fill_layer", "replace_single_block":
		if handled, placed := placeModernTerrainMisc(region, config.typeName, config.config, origin, random); handled {
			return placed
		}
	case "coral_tree", "coral_claw":
		if handled, placed := placeModernGrowthMisc(region, config.typeName, config.config, origin, random); handled {
			return placed
		}
	case "vines":
		return placeModernVines(region, origin)
	case "spring_feature":
		return placeModernSpringRegion(region, config.config, origin, random)
	case "block_column":
		return placeModernBlockColumnRegion(region, config.config, origin, random)
	default:
		panic("overworld: unsupported configured feature " + config.typeName)
	}
	panic("overworld: feature family failed to claim " + config.typeName)
}

func placeModernOreRegion(region *featureRegion, config map[string]any, origin featurePos, random *vanilla.Random) bool {
	size := int32(featureNumber(config["size"]))
	targets, ok := config["targets"].([]any)
	if !ok || size < 0 || size > 64 {
		panic("overworld: malformed ore configuration")
	}
	// OreFeature samples the entire ellipsoid chain before examining blocks.
	// The source codec caps size at 64; both scratch buffers fit on the stack.
	angle := random.NextFloat() * float32(math.Pi)
	spread := float32(size) / 8
	maxRadius := int32(math.Ceil(float64((float32(size)/16*2 + 1) / 2)))
	startX := float64(origin.x) + math.Sin(float64(angle))*float64(spread)
	endX := float64(origin.x) - math.Sin(float64(angle))*float64(spread)
	startZ := float64(origin.z) + math.Cos(float64(angle))*float64(spread)
	endZ := float64(origin.z) - math.Cos(float64(angle))*float64(spread)
	startY := float64(origin.y + random.NextInt(3) - 2)
	endY := float64(origin.y + random.NextInt(3) - 2)
	horizontalRadius := int32(math.Ceil(float64(spread))) + maxRadius
	xStart, yStart, zStart := origin.x-horizontalRadius, origin.y-2-maxRadius, origin.z-horizontalRadius
	sizeXZ, sizeY := 2*horizontalRadius, 2*(2+maxRadius)
	belowSurface := region.base != nil && yStart <= region.worldgenHeight(origin.x, origin.z, 3)
	for x := xStart; x <= xStart+sizeXZ && !belowSurface; x++ {
		for z := zStart; z <= zStart+sizeXZ; z++ {
			if yStart <= region.placementHeightFast(x, z, "OCEAN_FLOOR_WG") {
				belowSurface = true
				break
			}
		}
	}
	if !belowSurface {
		return false
	}
	var targetBuffer [2]fastOreTarget
	oreTargets, allFastTags, combinedMask := region.resolveOreTargets(targets, origin, &targetBuffer)
	var spheres [64]struct{ x, y, z, radius float64 }
	for i := int32(0); i < size; i++ {
		step := float32(i) / float32(size)
		t := float64(step)
		scale := random.NextDouble() * float64(size) / 16
		sphere := &spheres[i]
		sphere.x = startX + t*(endX-startX)
		sphere.y = startY + t*(endY-startY)
		sphere.z = startZ + t*(endZ-startZ)
		sphere.radius = (float64(vanilla.Sin(float64(float32(math.Pi)*step))+1)*scale + 1) / 2
	}
	for i := int32(0); i < size-1; i++ {
		if spheres[i].radius <= 0 {
			continue
		}
		for j := i + 1; j < size; j++ {
			if spheres[j].radius <= 0 {
				continue
			}
			dx, dy, dz := spheres[i].x-spheres[j].x, spheres[i].y-spheres[j].y, spheres[i].z-spheres[j].z
			dr := spheres[i].radius - spheres[j].radius
			if dr*dr > dx*dx+dy*dy+dz*dz {
				if dr > 0 {
					spheres[j].radius = -1
				} else {
					spheres[i].radius = -1
				}
			}
		}
	}
	// Maximum source bounding volume: 26*14*26 bits for a size-64 vein.
	var tested [148]uint64
	discard := float32(number(config["discard_chance_on_air_exposure"]))
	placed := false
	minRegionY, maxRegionY := region.minY, region.maxY
	writeMinX, writeMaxX := (region.writeOriginX-1)<<4, (region.writeOriginX+2)<<4-1
	writeMinZ, writeMaxZ := (region.writeOriginZ-1)<<4, (region.writeOriginZ+2)<<4-1
	zStride := sizeXZ * sizeY
	for i := int32(0); i < size; i++ {
		sphere := &spheres[i]
		radius := sphere.radius
		if radius < 0 {
			continue
		}
		minX := max(int32(math.Floor(sphere.x-radius)), xStart)
		minY := max(int32(math.Floor(sphere.y-radius)), yStart)
		minZ := max(int32(math.Floor(sphere.z-radius)), zStart)
		maxX := min(max(int32(math.Floor(sphere.x+radius)), minX), writeMaxX)
		maxY := min(max(int32(math.Floor(sphere.y+radius)), minY), maxRegionY)
		maxZ := min(max(int32(math.Floor(sphere.z+radius)), minZ), writeMaxZ)
		minX, minY, minZ = max(minX, writeMinX), max(minY, minRegionY), max(minZ, writeMinZ)
		for x := minX; x <= maxX; x++ {
			dx := (float64(x) + .5 - sphere.x) / radius
			dx2 := dx * dx
			if dx2 >= 1 {
				continue
			}
			for y := minY; y <= maxY; y++ {
				dy := (float64(y) + .5 - sphere.y) / radius
				dx2dy2 := dx2 + dy*dy
				if dx2dy2 >= 1 {
					continue
				}
				xyIdx := x - xStart + (y-yStart)*sizeXZ
				for z := minZ; z <= maxZ; z++ {
					index := xyIdx + (z-zStart)*zStride
					word, bit := index>>6, uint64(1)<<uint(index&63)
					if tested[word]&bit != 0 {
						continue
					}
					dz := (float64(z) + .5 - sphere.z) / radius
					if dx2dy2+dz*dz >= 1 {
						continue
					}
					tested[word] |= bit
					if region.placeOreVoxel(featurePos{x, y, z}, oreTargets, allFastTags, combinedMask, discard, random) {
						placed = true
					}
				}
			}
		}
	}
	return placed
}

func featurePredicate(region *featureRegion, p featurePos, predicate map[string]any) bool {
	typeName, ok := predicate["type"].(string)
	if !ok {
		panic("overworld: block predicate without type")
	}
	kind := normalizeResource(typeName)
	switch kind {
	case "matching_blocks", "matching_block_tag", "matching_fluids", "has_sturdy_face", "solid", "replaceable", "would_survive", "inside_world_bounds":
		if raw, exists := predicate["offset"]; exists {
			offset := featurePredicateVector(raw)
			p.x += offset[0]
			p.y += offset[1]
			p.z += offset[2]
		}
	}
	switch kind {
	case "true":
		return true
	case "inside_world_bounds":
		return p.y >= region.minY && p.y <= region.maxY
	case "height_range":
		seaLevel := region.f.source.SeaLevel()
		minY := featureBound(predicate["min_inclusive"], region.minY, region.maxY+1, seaLevel)
		maxY := featureBound(predicate["max_inclusive"], region.minY, region.maxY+1, seaLevel)
		return float64(p.y) >= minY && float64(p.y) <= maxY
	case "would_survive":
		return featureWouldSurvive(region, p, predicate["state"])
	case "all_of", "any_of":
		values, ok := predicate["predicates"].([]any)
		if !ok {
			panic("overworld: malformed compound block predicate")
		}
		all := kind == "all_of"
		for _, value := range values {
			match := featurePredicate(region, p, value.(map[string]any))
			if match != all {
				return !all
			}
		}
		return all
	case "not":
		child, ok := predicate["predicate"].(map[string]any)
		if !ok {
			panic("overworld: malformed negated block predicate")
		}
		return !featurePredicate(region, p, child)
	case "matching_biomes":
		return featureBiomeHolderContains(predicate["biomes"], region.f.source.BiomeAt(p.x, p.y, p.z))
	case "replaceable":
		return region.isReplaceablePos(p)
	case "unobstructed":
		// WorldGenRegion's entity queries are empty. EntityGetter therefore
		// accepts the unit shape; Source also deliberately ignores offset.
		return true
	case "volume_match":
		minimum := featurePredicateVector(predicate["min"])
		maximum := featurePredicateVector(predicate["max"])
		if minimum[0] > maximum[0] || minimum[1] > maximum[1] || minimum[2] > maximum[2] {
			panic("overworld: volume_match min bound exceeds max bound")
		}
		match, ok := predicate["match"].(map[string]any)
		if !ok {
			panic("overworld: malformed volume_match predicate")
		}
		for x := minimum[0]; x <= maximum[0]; x++ {
			for z := minimum[2]; z <= maximum[2]; z++ {
				for y := minimum[1]; y <= maximum[1]; y++ {
					if !featurePredicate(region, featurePos{p.x + x, p.y + y, p.z + z}, match) {
						return false
					}
				}
			}
		}
		return true
	case "solid":
		return region.isSolidPos(p)
	case "matching_blocks":
		return region.matchesBlockHolder(p, predicate["blocks"])
	case "matching_block_tag":
		tag, ok := predicate["tag"].(string)
		if !ok {
			panic("overworld: malformed matching_block_tag predicate")
		}
		return region.matchesBlockTag(p, tag)
	case "has_sturdy_face":
		direction, ok := predicate["direction"].(string)
		if !ok {
			panic("overworld: malformed has_sturdy_face predicate direction")
		}
		var face cube.Face
		switch direction {
		case "down":
			face = cube.FaceDown
		case "up":
			face = cube.FaceUp
		case "north":
			face = cube.FaceNorth
		case "south":
			face = cube.FaceSouth
		case "west":
			face = cube.FaceWest
		case "east":
			face = cube.FaceEast
		default:
			panic("overworld: unsupported has_sturdy_face direction " + direction)
		}
		return region.hasSturdyFacePos(p, face)
	case "matching_fluids":
		fluids, exists := predicate["fluids"]
		if !exists {
			panic("overworld: matching_fluids predicate has no fluid holder set")
		}
		_, properties := region.State(p)
		return featureFluidHolderContains(fluids, featureFluidName(region, p, properties))
	default:
		panic("overworld: unsupported block predicate " + normalizeResource(typeName))
	}
}
