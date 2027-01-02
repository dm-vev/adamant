package overworld

import (
	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
)

func placeModernHugeMushroom(region *featureRegion, typeName string, config map[string]any, origin featurePos, r *vanilla.Random) bool {
	height := int32(r.NextInt(3) + 4)
	if r.NextInt(12) == 0 {
		height *= 2
	}
	radius := int32(2)
	if value, exists := config["foliage_radius"]; exists {
		radius = intProviderValue(value)
	}
	if origin.y < region.MinY()+1 || origin.y+height+1 > region.MaxY() {
		return false
	}
	if !featurePredicate(region, treePos(origin, 0, -1, 0), treeMap(config["can_place_on"])) {
		return false
	}
	red := typeName == "huge_red_mushroom"
	for y := range height + 1 {
		rad := int32(0)
		// isValidPosition passes (-1, -1) to the variant method. The red
		// implementation consequently returns radius zero for every scan row.
		if !red && y > 3 {
			rad = radius
		}
		for x := -rad; x <= rad; x++ {
			for z := -rad; z <= rad; z++ {
				p := treePos(origin, x, y, z)
				name, _ := gamedata.BlockStateName(region.nativeState(p).CanonicalID(region.c.BlockRegistry()))
				if name != "minecraft:air" && name != "minecraft:cave_air" && name != "minecraft:void_air" && !treeIsLeaves(name) {
					return false
				}
			}
		}
	}
	if red {
		for y := height - 3; y <= height; y++ {
			rad := radius
			if y == height {
				rad = radius - 1
			}
			for x := -rad; x <= rad; x++ {
				for z := -rad; z <= rad; z++ {
					edgeX := x == -rad || x == rad
					edgeZ := z == -rad || z == rad
					if y < height && edgeX == edgeZ {
						continue
					}
					p := treePos(origin, x, y, z)
					state, actor, ok := region.SampleNativeState(config["cap_provider"], origin, r)
					if ok {
						state = mushroomCapWithProperties(region, state, true, x, z, radius, y >= height-1)
						mushroomPlaceSample(region, p, state, actor)
					}
				}
			}
		}
	} else {
		for x := -radius; x <= radius; x++ {
			for z := -radius; z <= radius; z++ {
				if (x == -radius || x == radius) && (z == -radius || z == radius) {
					continue
				}
				p := treePos(origin, x, height, z)
				state, actor, ok := region.SampleNativeState(config["cap_provider"], origin, r)
				if ok {
					state = mushroomCapWithProperties(region, state, false, x, z, radius, false)
					mushroomPlaceSample(region, p, state, actor)
				}
			}
		}
	}
	for y := range height {
		p := treePos(origin, 0, y, 0)
		state, actor, ok := region.SampleNativeState(config["stem_provider"], origin, r)
		if ok {
			mushroomPlaceSample(region, p, state, actor)
		}
	}
	return true
}

func mushroomPlaceSample(region *featureRegion, p featurePos, state world.NativeState, actor world.Block) bool {
	name, _ := gamedata.BlockStateName(region.nativeState(p).CanonicalID(region.c.BlockRegistry()))
	if name != "minecraft:air" && name != "minecraft:cave_air" && name != "minecraft:void_air" && !treeTagContains("#minecraft:replaceable_by_mushrooms", name) {
		return false
	}
	return region.SetNativeBlock(p, state, actor)
}

var mushroomCapFaces = [...]string{"west", "east", "north", "south", "up"}

func mushroomCapWithProperties(region *featureRegion, state world.NativeState, red bool, x, z, radius int32, up bool) world.NativeState {
	registry := region.c.BlockRegistry()
	id := state.CanonicalID(registry)
	count := 4
	if red {
		count = 5
	}
	for i := range count {
		if _, ok := gamedata.BlockStateBool(id, mushroomCapFaces[i]); !ok {
			return state
		}
	}
	var values [5]bool
	if red {
		center := radius - 2
		values = [5]bool{x < -center, x > center, z < -center, z > center, up}
	} else {
		edgeX, edgeZ := x == -radius || x == radius, z == -radius || z == radius
		values = [5]bool{
			x == -radius || edgeZ && x == 1-radius,
			x == radius || edgeZ && x == radius-1,
			z == -radius || edgeX && z == 1-radius,
			z == radius || edgeX && z == radius-1,
		}
	}
	for i := range count {
		var err error
		id, err = gamedata.BlockStateWithProperty(id, mushroomCapFaces[i], values[i])
		if err != nil {
			panic(err)
		}
	}
	return world.ResolveStateID(registry, id)
}

var modernFungusStateIDs = func() [5]uint32 {
	var ids [5]uint32
	for i, name := range [...]string{"minecraft:air", "minecraft:weeping_vines_plant"} {
		id, err := gamedata.BlockStateID(name, nil)
		if err != nil {
			panic(err)
		}
		ids[i] = id
	}
	head, err := gamedata.BlockStateID("minecraft:weeping_vines", nil)
	if err != nil {
		panic(err)
	}
	for i := range 3 {
		ids[i+2], err = gamedata.BlockStateWithProperty(head, "age", i+23)
		if err != nil {
			panic(err)
		}
	}
	return ids
}()

func placeFungusHatDrop(region *featureRegion, p featurePos, hatName string, hatState world.NativeState, actor world.Block, r *vanilla.Random) {
	below := region.nativeState(treePos(p, 0, -1, 0)).CanonicalID(region.c.BlockRegistry())
	if normalizeResource(treeSourceStateName(below)) == hatName {
		region.SetNativeBlock(p, hatState, actor)
	} else if float64(r.NextFloat()) < .15 {
		region.SetNativeBlock(p, hatState, actor)
		if hatName == "nether_wart_block" && r.NextInt(11) == 0 {
			placeWeepingVines(region, p, r)
		}
	}
}

func treeIsFungusReplaceable(config map[string]any, p featurePos, region *featureRegion, checkPlants bool) bool {
	id := region.nativeState(p).CanonicalID(region.c.BlockRegistry())
	shape, err := gamedata.BlockGenerationShapeID(id)
	if err != nil {
		panic(err)
	}
	return shape.Replaceable || checkPlants && featurePredicate(region, p, treeMap(config["replaceable_blocks"]))
}

func placeWeepingVines(region *featureRegion, origin featurePos, r *vanilla.Random) {
	p := treePos(origin, 0, -1, 0)
	if !featureRegionAir(region, p) {
		return
	}
	height := int32(r.NextInt(5) + 1)
	if r.NextInt(7) == 0 {
		height *= 2
	}
	for y := range height + 1 {
		at := treePos(p, 0, -y, 0)
		if !featureRegionAir(region, at) {
			continue
		}
		if y == height || !featureRegionAir(region, treePos(at, 0, -1, 0)) {
			id := modernFungusStateIDs[2+r.NextInt(3)]
			region.setWithFlags(at, world.ResolveStateID(region.c.BlockRegistry(), id), 2)
			break
		}
		region.setWithFlags(at, world.ResolveStateID(region.c.BlockRegistry(), modernFungusStateIDs[1]), 2)
	}
}

func fungusDestroyIfCovered(region *featureRegion, p featurePos) {
	if featureRegionAir(region, treePos(p, 0, -1, 0)) || featureRegionAir(region, p) {
		return
	}
	region.setWithFlags(p, world.ResolveStateID(region.c.BlockRegistry(), modernFungusStateIDs[0]), 3)
}
