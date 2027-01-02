package overworld

import (
	"maps"
	"strconv"
	"strings"
	"sync"

	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
	"github.com/dm-vev/adamant/server/world/generator/advanced/internal/structure"
)

// featureStateRID resolves literal non-actor states. Actor-backed states must retain their NativeBlock through SampleNativeState and SetNativeBlock.
func featureStateRID(c *chunk.Chunk, state map[string]any) (world.NativeState, bool) {
	placement, ok := featureStateBlock(state)
	if !ok {
		return world.NativeState{}, false
	}
	if placement.NativeBlock != nil {
		panic("overworld: actor-backed feature state must use SampleNativeState and SetNativeBlock")
	}
	native, err := placement.ResolveNative(c.BlockRegistry())
	if err != nil {
		panic(err)
	}
	return native, true
}

type simpleProp1Key struct {
	name string
	key  string
	val  any
}

var (
	simpleStringBlockCache sync.Map // raw string name -> structure.Block
	simpleProp1BlockCache  sync.Map // simpleProp1Key -> structure.Block
)

func featureStateBlock(value any) (structure.Block, bool) {
	if name, ok := value.(string); ok {
		if cached, ok := simpleStringBlockCache.Load(name); ok {
			return cached.(structure.Block), true
		}
		orig := name
		if !strings.Contains(name, ":") {
			name = "minecraft:" + name
		}
		b := featureBlock(world.BlockState{Name: name})
		if b.NativeBlock == nil {
			simpleStringBlockCache.Store(orig, b)
		}
		return b, true
	}
	state, ok := value.(map[string]any)
	if !ok {
		return structure.Block{}, false
	}
	name, ok := state["id"].(string)
	if !ok {
		return structure.Block{}, false
	}
	var properties map[string]any
	rawProps, hasProps := state["properties"]
	if !hasProps {
		if cached, ok := simpleStringBlockCache.Load(name); ok {
			return cached.(structure.Block), true
		}
		orig := name
		if !strings.Contains(name, ":") {
			name = "minecraft:" + name
		}
		b := featureBlock(world.BlockState{Name: name})
		if b.NativeBlock == nil {
			simpleStringBlockCache.Store(orig, b)
		}
		return b, true
	}
	if hasProps {
		values, ok := rawProps.(map[string]any)
		if !ok {
			panic("overworld: malformed block-state provider")
		}
		if len(values) == 1 {
			for k, rawVal := range values {
				val := parseStatePropValue(rawVal)
				if keyVal, comparable := comparablePropValue(val); comparable {
					ck := simpleProp1Key{name: name, key: k, val: keyVal}
					if cached, ok := simpleProp1BlockCache.Load(ck); ok {
						return cached.(structure.Block), true
					}
					fullName := name
					if !strings.Contains(fullName, ":") {
						fullName = "minecraft:" + fullName
					}
					b := featureBlock(world.BlockState{Name: fullName, Properties: map[string]any{k: val}})
					if b.NativeBlock == nil {
						simpleProp1BlockCache.Store(ck, b)
					}
					return b, true
				}
			}
		}
		properties = make(map[string]any, len(values))
		for key, value := range values {
			properties[key] = parseStatePropValue(value)
		}
	}
	if !strings.Contains(name, ":") {
		name = "minecraft:" + name
	}
	return featureBlock(world.BlockState{Name: name, Properties: properties}), true
}

func parseStatePropValue(value any) any {
	if text, ok := value.(string); ok {
		switch text {
		case "true":
			return true
		case "false":
			return false
		default:
			if n, err := strconv.ParseInt(text, 10, 32); err == nil {
				return int32(n)
			}
		}
	}
	return value
}

func comparablePropValue(value any) (any, bool) {
	switch value.(type) {
	case string, bool, int, int32, int64, float32, float64:
		return value, true
	default:
		return nil, false
	}
}

func featureBlock(state world.BlockState) structure.Block {
	actor, ok, err := structure.NativeBlockForState(state)
	if err != nil {
		panic(err)
	}
	placement := structure.Block{State: state}
	if ok {
		placement.NativeBlock = actor
	}
	return placement
}

func sampleBlockState(region *featureRegion, p featurePos, provider any, r *vanilla.Random) (structure.Block, bool) {
	provider = resolveStateProvider(provider)
	state, ok := provider.(map[string]any)
	if !ok {
		panic("overworld: malformed block state provider")
	}
	if typeName, ok := state["type"].(string); ok {
		switch normalizeResource(typeName) {
		case "simple":
			return featureStateBlock(state["state"])
		case "copy_properties":
			block, ok := sampleBlockState(region, p, state["source"], r)
			if !ok {
				return structure.Block{}, false
			}
			id := featureBlockStateID(block)
			next, err := gamedata.BlockStateWithPropertiesOf(id, region.nativeState(p).CanonicalID(region.c.BlockRegistry()))
			if err != nil {
				panic(err)
			}
			return featureBlockWithStateID(block, id, next), true
		case "weighted":
			entries, ok := state["entries"].([]any)
			if !ok {
				panic("overworld: malformed weighted state provider")
			}
			total := int32(0)
			for _, raw := range entries {
				entry := raw.(map[string]any)
				weight := intProviderValue(entry["weight"])
				if weight < 0 || total > int32(2147483647)-weight {
					panic("overworld: invalid block state weight")
				}
				total += weight
			}
			if total <= 0 {
				panic("overworld: empty weighted block state provider")
			}
			n := r.NextInt(total)
			for _, raw := range entries {
				entry := raw.(map[string]any)
				weight := intProviderValue(entry["weight"])
				if n < weight {
					return featureStateBlock(entry["data"])
				}
				n -= weight
			}
			panic("overworld: weighted block state selection escaped its total")
		case "random_block":
			if block, ok := sampleRandomBlockState(state["blocks"], r); ok {
				return block, true
			}
			name, properties := region.State(p)
			return featureBlock(world.BlockState{Name: name, Properties: maps.Clone(properties)}), true
		case "rotated":
			direction, explicit := state["direction"].(string)
			if !explicit {
				direction = [...]string{"down", "up", "north", "south", "west", "east"}[r.NextInt(6)]
			}
			block, ok := sampleBlockState(region, p, state["state"], r)
			if !ok {
				return structure.Block{}, false
			}
			id := featureBlockStateID(block)
			next := id
			if gamedata.BlockStateHasEnumValue(id, "axis", "y") {
				axis := "y"
				switch direction {
				case "east", "west":
					axis = "x"
				case "north", "south":
					axis = "z"
				}
				var err error
				next, err = gamedata.BlockStateWithProperty(next, "axis", axis)
				if err != nil {
					panic(err)
				}
			}
			fullFacing := gamedata.BlockStateHasEnumValue(id, "facing", "up")
			horizontalFacing := direction != "up" && direction != "down" && gamedata.BlockStateHasEnumValue(id, "facing", "north") && !gamedata.BlockStateHasEnumValue(id, "facing", "down")
			if fullFacing || horizontalFacing {
				var err error
				next, err = gamedata.BlockStateWithProperty(next, "facing", direction)
				if err != nil {
					panic(err)
				}
			}
			return featureBlockWithStateID(block, id, next), true
		case "randomized_int":
			property, ok := state["property"].(string)
			if !ok {
				panic("overworld: malformed randomized_int provider")
			}
			block, ok := sampleBlockState(region, p, state["source"], r)
			if !ok {
				return structure.Block{}, false
			}
			id := featureBlockStateID(block)
			if _, integer := gamedata.BlockStateInt(id, property); !integer {
				return block, true
			}
			next, err := gamedata.BlockStateWithProperty(id, property, sampleInt(state["values"], r))
			if err != nil {
				panic(err)
			}
			return featureBlockWithStateID(block, id, next), true
		case "noise", "noise_threshold", "dual_noise":
			return sampleNoiseStateProvider(p, state, r)
		case "rule_based":
			if sampled, ok := sampleRuleState(region, p, state, r); ok {
				return sampled, true
			}
			name, properties := region.State(p)
			return featureBlock(world.BlockState{Name: name, Properties: maps.Clone(properties)}), true
		default:
			panic("overworld: unsupported block state provider " + normalizeResource(typeName))
		}
	}
	return featureStateBlock(state)
}

func featureBlockStateID(block structure.Block) uint32 {
	id, err := gamedata.BlockStateID(block.State.Name, block.State.Properties)
	if err != nil {
		panic(err)
	}
	return id
}

func featureBlockWithStateID(block structure.Block, previous, next uint32) structure.Block {
	if previous == next {
		return block
	}
	name, properties, ok := gamedata.BlockStateFromID(next)
	if !ok {
		panic("overworld: invalid sampled block state")
	}
	return featureBlock(world.BlockState{Name: name, Properties: properties})
}

func sampleRandomBlockState(value any, r *vanilla.Random) (structure.Block, bool) {
	switch blocks := value.(type) {
	case string:
		if strings.HasPrefix(blocks, "#") {
			names := blockTagNames(normalizeResource(strings.TrimPrefix(blocks, "#")))
			if len(names) == 0 {
				return structure.Block{}, false
			}
			return featureStateBlock(names[r.NextInt(int32(len(names)))])
		}
		r.NextInt(1)
		return featureStateBlock(blocks)
	case []any:
		if len(blocks) == 0 {
			return structure.Block{}, false
		}
		return featureStateBlock(blocks[r.NextInt(int32(len(blocks)))])
	default:
		panic("overworld: malformed random_block holder set")
	}
}

func sampleOptionalBlockState(region *featureRegion, p featurePos, provider any, r *vanilla.Random) (structure.Block, bool) {
	provider = resolveStateProvider(provider)
	if state, ok := provider.(map[string]any); ok {
		if kind, _ := state["type"].(string); normalizeResource(kind) == "rule_based" {
			return sampleRuleState(region, p, state, r)
		} else if normalizeResource(kind) == "random_block" {
			return sampleRandomBlockState(state["blocks"], r)
		}
	}
	return sampleBlockState(region, p, provider, r)
}

func sampleRuleState(region *featureRegion, p featurePos, state map[string]any, r *vanilla.Random) (structure.Block, bool) {
	rules, ok := state["rules"].([]any)
	if !ok {
		panic("overworld: malformed rule_based provider")
	}
	for _, raw := range rules {
		rule, ok := raw.(map[string]any)
		if !ok {
			panic("overworld: malformed rule_based rule")
		}
		predicate, ok := rule["if_true"].(map[string]any)
		if !ok {
			panic("overworld: malformed rule_based predicate")
		}
		if featurePredicate(region, p, predicate) {
			then, exists := rule["then"]
			if !exists {
				panic("overworld: rule_based rule has no then provider")
			}
			if sampled, ok := sampleOptionalBlockState(region, p, then, r); ok {
				return sampled, true
			}
		}
	}
	if fallback, exists := state["fallback"]; exists {
		return sampleOptionalBlockState(region, p, fallback, r)
	}
	return structure.Block{}, false
}

func cloneFeatureProperties(properties map[string]any) map[string]any {
	clone := make(map[string]any, len(properties))
	for key, value := range properties {
		clone[key] = value
	}
	return clone
}

func blockTagNames(tag string) []string {
	names, err := gamedata.BlockTagMembers(tag)
	if err != nil {
		panic(err)
	}
	for i := range names {
		names[i] = normalizeResource(names[i])
	}
	return names
}

func blockTagContains(tag, blockName string) bool {
	matches, err := gamedata.BlockTagContains(tag, blockName)
	if err != nil {
		panic(err)
	}
	return matches
}

// featureBlockTagContainsID reports whether the block of state ID id is in a
// block tag. A zero ID, a state without a source block, is in no tag.
func featureBlockTagContainsID(tag string, id uint32) bool {
	matches, err := gamedata.BlockTagContainsID(tag, id)
	if err != nil {
		panic(err)
	}
	return matches
}

type modernOreTarget struct {
	rid       world.NativeState
	actor     world.Block
	predicate map[string]any
}
