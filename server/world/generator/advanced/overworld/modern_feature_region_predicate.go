package overworld

import (
	"math"
	"strings"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
)

func featureStateHasFluid(c *chunk.Chunk, state world.NativeState) bool {
	for _, rid := range [2]uint32{state.Block, state.Liquid} {
		name, _, ok := c.BlockRegistry().RuntimeIDToState(rid)
		if !ok {
			panic("overworld: unknown runtime ID while checking feature fluid state")
		}
		name = normalizeResource(name)
		if name == "water" || name == "lava" {
			return true
		}
	}
	return false
}

func featureFluidName(region *featureRegion, p featurePos, properties map[string]any) string {
	state := region.nativeState(p)
	registry := region.registry
	if state.Liquid != region.airRID {
		name, fluidProperties, ok := runtimeIDStateView(registry, state.Liquid)
		if !ok {
			panic("overworld: invalid native liquid runtime ID in fluid predicate")
		}
		switch normalizeResource(name) {
		case "water", "flowing_water", "lava", "flowing_lava":
			return featureLiquidFluidName(normalizeResource(name), fluidProperties)
		default:
			panic("overworld: unsupported native liquid in fluid predicate: " + name)
		}
	}
	name, nativeProperties, ok := runtimeIDStateView(registry, state.Block)
	if !ok {
		panic("overworld: invalid native block runtime ID in fluid predicate")
	}
	name = normalizeResource(name)
	switch name {
	case "water", "flowing_water", "lava", "flowing_lava":
		return featureLiquidFluidName(name, nativeProperties)
	case "bubble_column", "kelp", "kelp_plant", "seagrass", "tall_seagrass":
		return "water"
	}
	if properties["waterlogged"] == true {
		return "water"
	}
	return "empty"
}

// runtimeIDStateView resolves a native runtime ID like RuntimeIDToState. The
// properties may be shared with the registry and must not be modified.
func runtimeIDStateView(registry chunk.BlockRegistry, rid uint32) (string, map[string]any, bool) {
	if basic, ok := registry.(*world.BasicBlockRegistry); ok {
		return basic.RuntimeIDToStateView(rid)
	}
	return registry.RuntimeIDToState(rid)
}

func featureLiquidFluidName(name string, properties map[string]any) string {
	depth, ok := properties["liquid_depth"].(int32)
	if !ok {
		panic("overworld: native liquid has no int32 liquid_depth")
	}
	name = strings.TrimPrefix(name, "flowing_")
	if depth != 0 {
		if name == "water" {
			return "flowing_water"
		}
		return "flowing_lava"
	}
	return name
}

func featureFluidTagContains(tag, fluid string) bool {
	switch normalizeResource(strings.TrimPrefix(tag, "#")) {
	case "water", "supports_sugar_cane_adjacently", "entity_floatable":
		return fluid == "water" || fluid == "flowing_water"
	case "lava":
		return fluid == "lava" || fluid == "flowing_lava"
	case "supports_lily_pad", "supports_frogspawn", "bubble_column_can_occupy",
		"axolotl_tries_to_find", "dolphin_tries_to_find", "frog_tries_to_find_land_near":
		return fluid == "water"
	default:
		panic("overworld: unresolved fluid tag #" + normalizeResource(tag))
	}
}

func featureFluidHolderContains(raw any, fluid string) bool {
	matches := func(value string) bool {
		if strings.HasPrefix(value, "#") {
			return featureFluidTagContains(value, fluid)
		}
		name := normalizeResource(value)
		switch name {
		case "empty", "water", "flowing_water", "lava", "flowing_lava":
			return name == fluid
		default:
			panic("overworld: unresolved fluid " + value)
		}
	}
	switch values := raw.(type) {
	case string:
		return matches(values)
	case []any:
		for _, value := range values {
			name, ok := value.(string)
			if !ok {
				panic("overworld: malformed fluid holder set")
			}
			if matches(name) {
				return true
			}
		}
		return false
	default:
		panic("overworld: malformed fluid holder set")
	}
}

func (r *featureRegion) isSolidPos(p featurePos) bool {
	ns := r.nativeState(p)
	if r.isDefaultReg && ns.Liquid == r.airRID && ns.StateID == 0 {
		flags := featureMetaForDefaultRID(ns.Block)
		if flags&featFlagCanonicalErr == 0 {
			return flags&featFlagSolid != 0
		}
	}
	return featureSolid(normalizeResource(r.stateName(p)))
}

func (r *featureRegion) hasSturdyFacePos(p featurePos, face cube.Face) bool {
	state := r.nativeState(p)
	if r.isDefaultReg && state.Liquid == r.airRID && state.StateID == 0 {
		flags := featureMetaForDefaultRID(state.Block)
		if flags&featFlagShapeOK != 0 {
			return flags&(1<<(featFlagSturdyShift+uint(face))) != 0
		}
	}
	if id := state.CanonicalID(r.registry); id != 0 {
		shape, err := gamedata.BlockGenerationShapeID(id)
		if err != nil {
			panic(err)
		}
		return shape.Sturdy&(1<<uint(face)) != 0
	}
	canonicalState, err := world.CanonicalState(r.registry, state)
	if err != nil {
		panic(err)
	}
	shape, err := gamedata.BlockGenerationShape(normalizeResource(canonicalState.Name), canonicalState.Properties)
	if err != nil {
		panic(err)
	}
	return shape.Sturdy&(1<<uint(face)) != 0
}

func (r *featureRegion) isReplaceablePos(p featurePos) bool {
	state := r.nativeState(p)
	if r.isDefaultReg && state.Liquid == r.airRID && state.StateID == 0 {
		flags := featureMetaForDefaultRID(state.Block)
		if flags&featFlagShapeOK != 0 {
			return flags&featFlagReplaceable != 0
		}
	}
	shape, err := gamedata.BlockGenerationShapeID(state.CanonicalID(r.registry))
	if err != nil {
		panic(err)
	}
	return shape.Replaceable
}

func (r *featureRegion) matchesBlockTag(p featurePos, tag string) bool {
	normTag := normalizeResource(tag)
	var flag uint32
	switch normTag {
	case "air":
		return r.isAirPos(p)
	case "stone_ore_replaceables":
		flag = featFlagStoneOre
	case "deepslate_ore_replaceables":
		flag = featFlagDeepslateOre
	case "base_stone_overworld":
		flag = featFlagBaseStone
	case "height_specific_ore_replaceables":
		flag = featFlagHeightSpecificOre
	}
	if flag != 0 && r.isDefaultReg {
		ns := r.nativeState(p)
		if ns.Liquid == r.airRID && ns.StateID == 0 {
			return featureMetaForDefaultRID(ns.Block)&flag != 0
		}
	}
	return blockTagContains(normTag, normalizeResource(r.stateName(p)))
}

func (r *featureRegion) matchesBlockHolder(p featurePos, holder any) bool {
	if s, ok := holder.(string); ok {
		if tag, isTag := strings.CutPrefix(s, "#"); isTag {
			return r.matchesBlockTag(p, tag)
		}
		if (s == "minecraft:air" || s == "air") && r.isDefaultReg {
			ns := r.nativeState(p)
			if ns.Liquid == r.airRID && ns.StateID == 0 {
				if ns.Block == r.airRID {
					return true
				}
				return featureMetaForDefaultRID(ns.Block)&featFlagExactAir != 0
			}
		}
	}
	return featureBlockHolderContains(holder, normalizeResource(r.stateName(p)))
}

func featureSolid(name string) bool {
	solid, err := gamedata.BlockIsSolid(name)
	if err != nil {
		panic(err)
	}
	return solid
}

func featureBlockHolderContains(holder any, name string) bool {
	name = normalizeResource(name)
	switch values := holder.(type) {
	case string:
		if tag, ok := strings.CutPrefix(values, "#"); ok {
			return blockTagContains(tag, name)
		}
		return name == normalizeResource(values)
	case []any:
		for _, value := range values {
			if name == normalizeResource(value.(string)) {
				return true
			}
		}
		return false
	default:
		panic("overworld: malformed block holder set")
	}
}

func featurePredicateVector(raw any) [3]int32 {
	values, ok := raw.([]any)
	if !ok || len(values) != 3 {
		panic("overworld: malformed block predicate vector")
	}
	var vector [3]int32
	for i, value := range values {
		n, ok := value.(float64)
		if !ok || n < -16 || n > 16 || n != math.Trunc(n) {
			panic("overworld: invalid block predicate vector")
		}
		vector[i] = int32(n)
	}
	return vector
}

func featureBiomeHolderContains(holder any, biome string) bool {
	biome = normalizeResource(biome)
	switch values := holder.(type) {
	case string:
		if tag, ok := strings.CutPrefix(values, "#"); ok {
			match, err := gamedata.BiomeTagContains(tag, biome)
			if err != nil {
				panic(err)
			}
			return match
		}
		return biome == normalizeResource(values)
	case []any:
		for _, value := range values {
			if biome == normalizeResource(value.(string)) {
				return true
			}
		}
		return false
	default:
		panic("overworld: malformed biome holder set")
	}
}
