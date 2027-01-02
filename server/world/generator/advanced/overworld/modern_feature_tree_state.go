package overworld

import (
	"fmt"
	"strings"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
)

func treeInt(v any, fallback int32, r *vanilla.Random) int32 {
	if v == nil {
		return fallback
	}
	if p, ok := v.(map[string]any); ok {
		return sampleInt(p, r)
	}
	return int32(featureNumber(v))
}

func treeMap(v any) map[string]any     { m, _ := v.(map[string]any); return m }
func treeName(m map[string]any) string { s, _ := m["type"].(string); return normalizeResource(s) }

func treeAirOrLeaves(region *featureRegion, p featurePos) bool {
	n, _ := region.State(p)
	n = normalizeResource(n)
	return n == "air" || n == "cave_air" || n == "void_air" || treeIsLeaves(n)
}

func treeIsAir(region *featureRegion, p featurePos) bool {
	return featureRegionAir(region, p)
}

func treeIsLeaves(n string) bool { return blockTagContains("leaves", normalizeResource(n)) }

func treeReplaceable(region *featureRegion, p featurePos) bool {
	name := treeSourceStateName(region.nativeState(p).CanonicalID(region.c.BlockRegistry()))
	return treeIsAirName(name) || treeTagContains("#minecraft:replaceable_by_trees", name)
}

func treeCanBeReplaced(region *featureRegion, p featurePos) bool {
	state := region.nativeState(p).CanonicalID(region.c.BlockRegistry())
	shape, err := gamedata.BlockGenerationShapeID(state)
	if err != nil {
		panic(err)
	}
	return shape.Replaceable
}

func treeWaterSource(region *featureRegion, p featurePos) bool {
	return featureFluidTagContains("minecraft:water", featureFluidName(region, p, nil))
}

// A literal is resolved lazily, once for the current tree and registry.
// Axis and waterlogging changes apply to a copy at each position.
type treeLiteral struct {
	provider any
	state    world.NativeState
	resolved bool
}

func treeProvider(raw any) any {
	m, ok := raw.(map[string]any)
	if !ok {
		return raw
	}
	if kind, typed := m["type"].(string); typed && normalizeResource(kind) != "simple" {
		return raw
	}
	return &treeLiteral{provider: raw}
}

func sampleTreeState(region *featureRegion, provider any, p featurePos, r *vanilla.Random) (world.NativeState, world.Block, bool) {
	literal, ok := provider.(*treeLiteral)
	if !ok {
		return region.SampleNativeState(provider, p, r)
	}
	if literal.resolved {
		return literal.state, nil, true
	}
	state, actor, ok := region.SampleNativeState(literal.provider, p, r)
	// Actors may depend on the previous block or liquid at this position.
	if ok && actor == nil {
		literal.state, literal.resolved = state, true
	}
	return state, actor, ok
}

func treeSetFoliage(region *featureRegion, p featurePos, provider any, r *vanilla.Random) bool {
	state, actor, ok := sampleTreeState(region, provider, p, r)
	if !ok {
		return false
	}
	id := state.CanonicalID(region.c.BlockRegistry())
	if _, waterlogged := gamedata.BlockStateBool(id, "waterlogged"); waterlogged {
		state, actor = treeWithProperty(region, state, actor, "waterlogged", treeWaterSource(region, p))
	}
	featureSetNativeBlockFlag19(region, p, state, actor)
	return true
}

func treeAxis(region *featureRegion, p featurePos, provider any, axis string, r *vanilla.Random) bool {
	state, actor, ok := sampleTreeState(region, provider, p, r)
	if !ok {
		return false
	}
	id := state.CanonicalID(region.c.BlockRegistry())
	if _, hasAxis := gamedata.BlockStateString(id, "axis"); axis != "" && hasAxis {
		state, actor = treeWithProperty(region, state, actor, "axis", axis)
	}
	return featureSetNativeBlockFlag19(region, p, state, actor)
}

func treeSetWaterlogged(region *featureRegion, p featurePos, provider any, r *vanilla.Random) bool {
	state, actor, ok := region.SampleNativeState(provider, p, r)
	if !ok {
		return false
	}
	id := state.CanonicalID(region.c.BlockRegistry())
	if _, waterlogged := gamedata.BlockStateBool(id, "waterlogged"); waterlogged {
		state, actor = treeWithProperty(region, state, actor, "waterlogged", treeWaterSource(region, p))
	}
	return featureSetNativeBlockFlag19(region, p, state, actor)
}

func treeWithProperty(region *featureRegion, state world.NativeState, actor world.Block, property string, value any) (world.NativeState, world.Block) {
	id, err := gamedata.BlockStateWithProperty(state.CanonicalID(region.c.BlockRegistry()), property, value)
	if err != nil {
		panic(err)
	}
	next := world.ResolveStateID(region.c.BlockRegistry(), id)
	if actor != nil && next != state {
		name, properties, _ := gamedata.BlockStateFromID(id)
		actor = featureBlock(world.BlockState{Name: name, Properties: properties}).NativeBlock
	}
	return next, actor
}

func treePos(a featurePos, dx, dy, dz int32) featurePos {
	return featurePos{a.x + dx, a.y + dy, a.z + dz}
}

func treeTagContains(tag, name string) bool {
	tag = strings.TrimPrefix(tag, "#")
	return blockTagContains(normalizeResource(tag), normalizeResource(name))
}

func treeFree(region *featureRegion, p featurePos) bool {
	n, _ := region.State(p)
	n = normalizeResource(n)
	return treeReplaceable(region, p) || treeTagContains("#minecraft:logs", n)
}

func treeDirection(index int32) [2]int32 {
	switch index {
	case 0:
		return [2]int32{0, -1}
	case 1:
		return [2]int32{1, 0}
	case 2:
		return [2]int32{0, 1}
	default:
		return [2]int32{-1, 0}
	}
}

func treeSourceStateName(id uint32) string {
	name, ok := gamedata.BlockStateName(id)
	if !ok {
		panic(fmt.Sprintf("overworld: invalid block state ID %d", id))
	}
	return name
}

func treeMinimumRadius(m map[string]any, height, y int32) int32 {
	t := treeName(m)
	switch t {
	case "two_layers_feature_size":
		if y < treeInt(m["limit"], 1, nil) {
			return treeInt(m["lower_size"], 0, nil)
		}
		return treeInt(m["upper_size"], 1, nil)
	case "three_layers_feature_size":
		if y < treeInt(m["limit"], 1, nil) {
			return treeInt(m["lower_size"], 1, nil)
		}
		if y >= height-treeInt(m["upper_limit"], 1, nil) {
			return treeInt(m["upper_size"], 1, nil)
		}
		return treeInt(m["middle_size"], 0, nil)
	default:
		return treeInt(m["size"], 0, nil)
	}
}

func treeSolidRender(region *featureRegion, p featurePos) bool {
	state, err := region.BlockStateID(cube.Pos{int(p.x), int(p.y), int(p.z)})
	if err != nil {
		panic(err)
	}
	shape, err := gamedata.BlockGenerationShapeID(state)
	if err != nil {
		panic(err)
	}
	return shape.SolidRender
}

func treeIsAirName(name string) bool {
	switch normalizeResource(name) {
	case "air", "cave_air", "void_air":
		return true
	}
	return false
}
