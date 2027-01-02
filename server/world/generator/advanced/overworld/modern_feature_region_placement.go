package overworld

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
)

func (r *featureRegion) freezeTopLayerRegion(origin featurePos) bool {
	registry := r.c.BlockRegistry()
	ice, err := world.ResolveState(registry, world.BlockState{Name: "minecraft:ice"})
	if err != nil {
		panic(err)
	}
	snow, err := world.ResolveState(registry, world.BlockState{Name: "minecraft:snow"})
	if err != nil {
		panic(err)
	}
	snowID := snow.CanonicalID(registry)
	for dx := int32(0); dx < 16; dx++ {
		for dz := int32(0); dz < 16; dz++ {
			x, z := origin.x+dx, origin.z+dz
			y := r.placementHeight(x, z, "MOTION_BLOCKING")
			top, below := featurePos{x, y, z}, featurePos{x, y - 1, z}
			// Source selects the biome at topPos for both predicates, even
			// when the block below belongs to a different vertical biome.
			biome := normalizeResource(r.f.source.BiomeAt(x, y, z))
			if r.biomeShouldFreezeFor(biome, below, false) {
				r.Set(below, ice)
			}
			if !r.f.biomes[biome].hasPrecipitation || r.biomeTemperatureFor(biome, top) >= float32(.15) ||
				y < r.MinY() || y > r.MaxY() || r.blockLight(top) >= 10 {
				continue
			}
			stateID := r.nativeState(top).CanonicalID(registry)
			name, _ := gamedata.BlockStateName(stateID)
			if name != "minecraft:air" && name != "minecraft:cave_air" && name != "minecraft:void_air" && name != "minecraft:snow" {
				continue
			}
			if !world.GenerationBlockCanSurvive(r, snowID, cube.Pos{int(x), int(y), int(z)}) {
				continue
			}
			r.Set(top, snow)
			belowID := r.nativeState(below).CanonicalID(registry)
			if _, exists := gamedata.BlockStateBool(belowID, "snowy"); exists {
				snowyID, err := gamedata.BlockStateWithProperty(belowID, "snowy", true)
				if err != nil {
					panic(err)
				}
				r.SetBlockState(cube.Pos{int(x), int(y - 1), int(z)}, snowyID, 2)
			}
		}
	}
	return true
}

func placeModernDiskRegion(region *featureRegion, config map[string]any, origin featurePos, random *vanilla.Random) bool {
	radius := sampleInt(config["radius"], random)
	halfHeight := int32(featureNumber(config["half_height"]))
	predicate, ok := config["target"].(map[string]any)
	if !ok {
		panic("overworld: malformed disk target predicate")
	}
	var predArena fastPredArena
	predRoot := predArena.compile(predicate)
	placed := false
	// BlockPos.betweenClosed advances X before Z; each column runs top-down.
	for zi := range int(2*radius + 1) {
		dz := int32(zi) - radius
		for xi := range int(2*radius + 1) {
			dx := int32(xi) - radius
			if dx*dx+dz*dz > radius*radius {
				continue
			}
			placedAbove := false
			for yi := range int(2*halfHeight + 1) {
				dy := halfHeight - int32(yi)
				p := featurePos{origin.x + dx, origin.y + dy, origin.z + dz}
				if !predArena.eval(region, p, predRoot) {
					placedAbove = false
					continue
				}
				block, ok := sampleOptionalBlockState(region, p, config["state_provider"], random)
				if !ok {
					continue
				}
				state, actor := region.resolveFeatureBlock(block, p)
				featureSetNativeBlockFlag2(region, p, state, actor)
				if !placedAbove {
					region.markAboveForPostProcessing(p)
				}
				placed = true
				placedAbove = true
			}
		}
	}
	return placed
}

func placeModernSpringRegion(region *featureRegion, config map[string]any, p featurePos, _ *vanilla.Random) bool {
	validRaw, ok := config["valid_blocks"]
	if !ok {
		panic("overworld: malformed spring valid blocks")
	}
	valid := func(pos featurePos) bool {
		name, _ := gamedata.BlockStateName(region.nativeState(pos).CanonicalID(region.c.BlockRegistry()))
		return featureBlockHolderContains(validRaw, name)
	}
	if !valid(featurePos{p.x, p.y + 1, p.z}) || config["requires_block_below"] != false && !valid(featurePos{p.x, p.y - 1, p.z}) {
		return false
	}
	name, _ := gamedata.BlockStateName(region.nativeState(p).CanonicalID(region.c.BlockRegistry()))
	if !treeIsAirName(name) && !featureBlockHolderContains(validRaw, name) {
		return false
	}
	rock, holes := int32(0), int32(0)
	for _, d := range [5]featurePos{{x: -1}, {x: 1}, {z: -1}, {z: 1}, {y: -1}} {
		neighbor := featurePos{p.x + d.x, p.y + d.y, p.z + d.z}
		name, _ := gamedata.BlockStateName(region.nativeState(neighbor).CanonicalID(region.c.BlockRegistry()))
		if featureBlockHolderContains(validRaw, name) {
			rock++
		}
		if treeIsAirName(name) {
			holes++
		}
	}
	wantRock, wantHole := int32(4), int32(1)
	if value, exists := config["rock_count"]; exists {
		wantRock = int32(featureNumber(value))
	}
	if value, exists := config["hole_count"]; exists {
		wantHole = int32(featureNumber(value))
	}
	if rock != wantRock || holes != wantHole {
		return false
	}
	fluid, ok := config["state"].(map[string]any)
	if !ok {
		panic("overworld: malformed spring fluid state")
	}
	fluidType, ok := fluid["id"].(string)
	if !ok {
		panic("overworld: malformed spring fluid type")
	}
	var properties map[string]any
	if value, exists := fluid["properties"]; exists {
		var valid bool
		properties, valid = value.(map[string]any)
		if !valid {
			panic("overworld: malformed spring fluid properties")
		}
	}
	id, err := world.FluidLegacyBlock(fluidType, properties)
	if err != nil {
		panic(err)
	}
	region.setWithFlags(p, world.ResolveStateID(region.c.BlockRegistry(), id), 2)
	region.scheduleTick(chunk.ScheduledTick{
		Pos: cube.Pos{int(p.x), int(p.y), int(p.z)}, Kind: chunk.FluidTick, Type: world.NormaliseBlockName(fluidType),
	})
	return true
}

func placeModernBlockColumnRegion(region *featureRegion, config map[string]any, origin featurePos, random *vanilla.Random) bool {
	direction, ok := config["direction"].(string)
	if !ok {
		panic("overworld: malformed block column direction")
	}
	var dx, dy, dz int32
	switch direction {
	case "down":
		dy = -1
	case "up":
		dy = 1
	case "north":
		dz = -1
	case "south":
		dz = 1
	case "west":
		dx = -1
	case "east":
		dx = 1
	default:
		panic("overworld: unsupported block column direction " + direction)
	}
	layers, ok := config["layers"].([]any)
	if !ok {
		panic("overworld: malformed block column layers")
	}
	var heights [8]int32
	layerHeights := heights[:]
	if len(layers) > len(heights) {
		layerHeights = make([]int32, len(layers))
	} else {
		layerHeights = layerHeights[:len(layers)]
	}
	totalHeight := int32(0)
	for i, raw := range layers {
		layer, ok := raw.(map[string]any)
		if !ok {
			panic("overworld: malformed block column layer")
		}
		layerHeights[i] = sampleInt(layer["height"], random)
		if layerHeights[i] < 0 {
			panic("overworld: negative block column layer height")
		}
		totalHeight += layerHeights[i]
	}
	if totalHeight == 0 {
		return false
	}
	allowed, ok := config["allowed_placement"].(map[string]any)
	if !ok {
		panic("overworld: malformed block column predicate")
	}
	next := featurePos{origin.x + dx, origin.y + dy, origin.z + dz}
	validHeight := int32(0)
	for range totalHeight {
		if !featurePredicate(region, next, allowed) {
			break
		}
		validHeight++
		next.x += dx
		next.y += dy
		next.z += dz
	}
	if validHeight < totalHeight {
		amount := totalHeight - validHeight
		prioritizeTip := config["prioritize_tip"] == true
		start, step, end := len(layerHeights)-1, -1, -1
		if prioritizeTip {
			start, step, end = 0, 1, len(layerHeights)
		}
		for i := start; i != end && amount > 0; i += step {
			remove := layerHeights[i]
			if remove > amount {
				remove = amount
			}
			layerHeights[i] -= remove
			amount -= remove
		}
	}
	p := origin
	for i, raw := range layers {
		layer := raw.(map[string]any)
		for range layerHeights[i] {
			state, actor, ok := region.SampleNativeState(layer["provider"], p, random)
			if !ok {
				panic("overworld: unresolved block column provider")
			}
			featureSetNativeBlockFlag2(region, p, state, actor)
			p.x += dx
			p.y += dy
			p.z += dz
		}
	}
	return true
}
