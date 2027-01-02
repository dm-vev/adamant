package overworld

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
)

func placeModernFallenTree(region *featureRegion, config map[string]any, origin featurePos, r *vanilla.Random) bool {
	provider := config["trunk_provider"]
	if state, actor, ok := region.SampleNativeState(provider, origin, r); ok {
		region.SetNativeBlock(origin, state, actor)
	}
	region.markAboveForPostProcessing(origin)
	placeModernTreeDecorators(region, config["stump_decorators"], []featurePos{origin}, nil, nil, r)

	directions := [...]featurePos{{0, 0, -1}, {1, 0, 0}, {0, 0, 1}, {-1, 0, 0}}
	direction := directions[r.NextInt(4)]
	length := treeInt(config["log_length"], 0, r) - 2
	dist := int32(2 + r.NextInt(2))
	start := treePos(origin, direction.x*dist, 0, direction.z*dist)
	start.y++
	for range 6 {
		if treeReplaceable(region, start) && fallenSturdyUp(region, treePos(start, 0, -1, 0)) {
			break
		}
		start.y--
	}

	valid := true
	pos := start
	gap := 0
	for range length {
		if !treeReplaceable(region, pos) {
			valid = false
			break
		}
		if !fallenSturdyUp(region, treePos(pos, 0, -1, 0)) {
			gap++
			if gap > 2 {
				valid = false
				break
			}
		} else {
			gap = 0
		}
		pos = treePos(pos, direction.x, 0, direction.z)
	}

	if valid {
		positions := make([]featurePos, 0, max(length, int32(0)))
		pos = start
		for range length {
			state, actor, ok := region.SampleNativeState(provider, pos, r)
			if ok {
				state = fallenSidewaysState(region, state, direction)
				region.SetNativeBlock(pos, state, actor)
			}
			region.markAboveForPostProcessing(pos)
			positions = append(positions, pos)
			pos = treePos(pos, direction.x, 0, direction.z)
		}
		placeModernTreeDecorators(region, config["log_decorators"], treeDecoratorPositions(positions), nil, nil, r)
	}
	return true
}

func fallenSturdyUp(region *featureRegion, support featurePos) bool {
	id := region.nativeState(support).CanonicalID(region.c.BlockRegistry())
	shape, err := gamedata.BlockGenerationShapeID(id)
	if err != nil {
		panic(err)
	}
	return shape.Sturdy&(1<<uint(cube.FaceUp)) != 0
}

func fallenSidewaysState(region *featureRegion, state world.NativeState, direction featurePos) world.NativeState {
	id := state.CanonicalID(region.c.BlockRegistry())
	if !gamedata.BlockStateHasEnumValue(id, "axis", "y") {
		return state
	}
	axis := "z"
	if direction.x != 0 {
		axis = "x"
	}
	id, err := gamedata.BlockStateWithProperty(id, "axis", axis)
	if err != nil {
		panic(err)
	}
	return world.ResolveStateID(region.c.BlockRegistry(), id)
}
