package structure

import (
	"fmt"
	"maps"
	"strings"

	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
)

func compileRuleProcessor(config map[string]any, env ProcessorEnvironment) (Processor, error) {
	rawRules, ok := config["rules"].([]any)
	if !ok {
		return Processor{}, fmt.Errorf("rule processor has no rules")
	}
	rules := make([]struct {
		config, input, location map[string]any
		state                   world.BlockState
	}, len(rawRules))
	for i, raw := range rawRules {
		rule, ok := raw.(map[string]any)
		if !ok {
			return Processor{}, fmt.Errorf("malformed processor rule")
		}
		input, _ := rule["input_predicate"].(map[string]any)
		location, _ := rule["location_predicate"].(map[string]any)
		var err error
		rules[i].config = rule
		rules[i].input, err = compileStateRule(input)
		if err != nil {
			return Processor{}, err
		}
		rules[i].location, err = compileStateRule(location)
		if err != nil {
			return Processor{}, err
		}
		rules[i].state, err = decodeOutputState(rule["output_state"])
		if err != nil {
			return Processor{}, err
		}
	}
	return processor(func(ctx ProcessContext, b Block) (Block, bool, error) {
		// Rule predicates and loot share a stream seeded at the current block,
		// independent of both the settings and decorator streams.
		localRandom := vanilla.NewLegacyRandom(blockPositionSeed(b.Pos))
		random := &localRandom
		for _, compiled := range rules {
			rule := compiled.config
			if !testBlockRule(compiled.input, b, random) || !testLocationRule(compiled.location, ctx, env, random) || !testPositionRule(rule["position_predicate"], ctx, random) {
				continue
			}
			b.State = compiled.state
			if outputNBT, ok := rule["output_nbt"].(map[string]any); ok {
				b.NBT = mergeNBT(b.NBT, outputNBT)
			}
			if modifier, ok := rule["block_entity_modifier"].(map[string]any); ok {
				kind := strings.TrimPrefix(stringConfigValue(modifier["type"]), "minecraft:")
				if kind != "append_loot" {
					return b, false, fmt.Errorf("unsupported block entity modifier %q", kind)
				}
				lootTable := stringConfigValue(modifier["loot_table"])
				if lootTable == "" {
					return b, false, fmt.Errorf("append_loot modifier has no loot_table")
				}
				b.NBT = mergeNBT(b.NBT, map[string]any{"LootTable": lootTable, "LootTableSeed": random.NextLong()})
			}
			return b, true, nil
		}
		return b, true, nil
	}), nil
}

func testBlockRule(predicate map[string]any, b Block, r *vanilla.Random) bool {
	return testStateRule(predicate, b.State, b.Pos, r)
}

// compileStateRule replaces encoded states with immutable, default-completed
// values once per processor, rather than allocating property maps per block.
// Only modified predicate paths are copied; the resource remains unchanged.
func compileStateRule(predicate map[string]any) (map[string]any, error) {
	if predicate == nil {
		return nil, nil
	}
	kind := strings.TrimPrefix(stringConfigValue(predicate["predicate_type"]), "minecraft:")
	switch kind {
	case "blockstate_match", "random_blockstate_match":
		state, err := decodeOutputState(predicate["block_state"])
		if err != nil {
			return nil, err
		}
		compiled := maps.Clone(predicate)
		compiled["block_state"] = state
		return compiled, nil
	case "all_of", "any_of":
		children, ok := predicate["rules"].([]any)
		if !ok {
			return nil, fmt.Errorf("%s predicate has no rules", kind)
		}
		compiledChildren := make([]any, len(children))
		for i, raw := range children {
			child, ok := raw.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("malformed %s child predicate", kind)
			}
			compiled, err := compileStateRule(child)
			if err != nil {
				return nil, err
			}
			compiledChildren[i] = compiled
		}
		compiled := maps.Clone(predicate)
		compiled["rules"] = compiledChildren
		return compiled, nil
	case "not":
		child, ok := predicate["rule"].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("not predicate has no rule")
		}
		compiledChild, err := compileStateRule(child)
		if err != nil {
			return nil, err
		}
		compiled := maps.Clone(predicate)
		compiled["rule"] = compiledChild
		return compiled, nil
	case "always_true", "block_match", "random_block_match", "height_match", "tag_match":
		return predicate, nil
	default:
		return nil, fmt.Errorf("unsupported rule predicate %q", kind)
	}
}

func testStateRule(predicate map[string]any, state world.BlockState, pos [3]int32, r *vanilla.Random) bool {
	if predicate == nil {
		return true
	}
	typeName, _ := predicate["predicate_type"].(string)
	typeName = strings.TrimPrefix(typeName, "minecraft:")
	switch typeName {
	case "always_true":
		return true
	case "block_match":
		return world.NormaliseBlockName(stringConfigValue(predicate["block"])) == world.NormaliseBlockName(state.Name)
	case "random_block_match":
		if world.NormaliseBlockName(stringConfigValue(predicate["block"])) != world.NormaliseBlockName(state.Name) {
			return false
		}
		return r.NextFloat() < asFloat32(predicate["probability"])
	case "blockstate_match", "random_blockstate_match":
		expected, ok := predicate["block_state"].(world.BlockState)
		if !ok || expected.Name != world.NormaliseBlockName(state.Name) || !equalProperties(expected.Properties, gamedata.BlockPropertiesWithDefaults(state.Name, state.Properties)) {
			return false
		}
		if typeName == "random_blockstate_match" {
			return r.NextFloat() < asFloat32(predicate["probability"])
		}
		return true
	case "height_match":
		y := int(pos[1])
		return intConfigValue(predicate["min_inclusive"]) <= y && y <= intConfigValue(predicate["max_inclusive"])
	case "tag_match":
		match, err := gamedata.BlockTagContains(stringConfigValue(predicate["tag"]), world.NormaliseBlockName(state.Name))
		return err == nil && match
	case "all_of", "any_of":
		rules, ok := predicate["rules"].([]any)
		if !ok {
			return false
		}
		for _, raw := range rules {
			child, ok := raw.(map[string]any)
			if !ok {
				return false
			}
			matched := testStateRule(child, state, pos, r)
			if typeName == "all_of" && !matched {
				return false
			}
			if typeName == "any_of" && matched {
				return true
			}
		}
		return typeName == "all_of"
	case "not":
		child, ok := predicate["rule"].(map[string]any)
		return ok && !testStateRule(child, state, pos, r)
	default:
		return false
	}
}

func testPositionRule(raw any, ctx ProcessContext, r *vanilla.Random) bool {
	if raw == nil {
		return true
	}
	predicate, ok := raw.(map[string]any)
	if !ok {
		return false
	}
	kind := strings.TrimPrefix(stringConfigValue(predicate["predicate_type"]), "minecraft:")
	if kind == "always_true" {
		return true
	}
	if kind != "axis_aligned_linear_pos" && kind != "linear_pos" {
		return false
	}
	dx, dy, dz := ctx.Position[0]-ctx.Origin[0], ctx.Position[1]-ctx.Origin[1], ctx.Position[2]-ctx.Origin[2]
	distance := absInt32(dx) + absInt32(dy) + absInt32(dz)
	if kind == "axis_aligned_linear_pos" {
		axis := strings.TrimPrefix(stringConfigValue(predicate["axis"]), "minecraft:")
		if axis == "" {
			axis = "y"
		}
		index, ok := map[string]int{"x": 0, "y": 1, "z": 2}[axis]
		if !ok {
			return false
		}
		distance = absInt32(ctx.Position[index] - ctx.Origin[index])
	}
	minDistance, maxDistance := int32(intConfigValue(predicate["min_dist"])), int32(intConfigValue(predicate["max_dist"]))
	if maxDistance <= minDistance {
		return false
	}
	t := float32(distance-minDistance) / float32(maxDistance-minDistance)
	t = max(0, min(1, t))
	probability := asFloat32(predicate["min_chance"]) + (asFloat32(predicate["max_chance"])-asFloat32(predicate["min_chance"]))*t
	return r.NextFloat() <= probability
}

func testLocationRule(predicate map[string]any, ctx ProcessContext, env ProcessorEnvironment, random *vanilla.Random) bool {
	if predicate == nil {
		return true
	}
	typeName, _ := predicate["predicate_type"].(string)
	switch strings.TrimPrefix(typeName, "minecraft:") {
	case "always_true":
		return true
	}
	if env.BaseBlock == nil {
		return false
	}
	native := env.BaseBlock(ctx.Position[0], ctx.Position[1], ctx.Position[2])
	if native == nil {
		return false
	}
	nativeState, err := world.ResolveBlock(world.DefaultBlockRegistry, native)
	if err != nil {
		return false
	}
	state, err := world.CanonicalState(world.DefaultBlockRegistry, nativeState)
	if err != nil {
		return false
	}
	return testStateRule(predicate, state, ctx.Position, random)
}

func absInt32(value int32) int32 {
	if value < 0 {
		return -value
	}
	return value
}

func decodeOutputState(value any) (world.BlockState, error) {
	var state world.BlockState
	switch encoded := value.(type) {
	case string:
		state.Name = encoded
	case map[string]any:
		state.Name, _ = encoded["id"].(string)
		properties, _ := encoded["properties"].(map[string]any)
		state.Properties = world.DecodeStateProperties(properties)
	default:
		return state, fmt.Errorf("invalid processor block state %T", value)
	}
	if state.Name == "" {
		return state, fmt.Errorf("processor block state has no id")
	}
	state.Name = world.NormaliseBlockName(state.Name)
	state.Properties = gamedata.BlockPropertiesWithDefaults(state.Name, state.Properties)
	return state, nil
}

func mergeNBT(a, b map[string]any) map[string]any {
	out := make(map[string]any, len(a)+len(b))
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}
