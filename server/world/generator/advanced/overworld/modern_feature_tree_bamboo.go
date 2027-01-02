package overworld

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
)

var modernBambooStateIDs = func() [5]uint32 {
	var ids [5]uint32
	var err error
	ids[0], err = gamedata.BlockStateID("minecraft:bamboo", nil)
	if err != nil {
		panic(err)
	}
	ids[1], err = gamedata.BlockStateWithProperty(ids[0], "age", 1)
	if err != nil {
		panic(err)
	}
	ids[3], err = gamedata.BlockStateWithProperty(ids[1], "leaves", "large")
	if err != nil {
		panic(err)
	}
	ids[2], err = gamedata.BlockStateWithProperty(ids[3], "stage", 1)
	if err != nil {
		panic(err)
	}
	ids[4], err = gamedata.BlockStateWithProperty(ids[1], "leaves", "small")
	if err != nil {
		panic(err)
	}
	return ids
}()

func placeModernBamboo(region *featureRegion, config map[string]any, origin featurePos, r *vanilla.Random) bool {
	registry := region.c.BlockRegistry()
	isEmpty := func(p featurePos) bool {
		name, _ := gamedata.BlockStateName(region.nativeState(p).CanonicalID(registry))
		return name == "minecraft:air" || name == "minecraft:cave_air" || name == "minecraft:void_air"
	}
	if !isEmpty(origin) {
		return false
	}
	if !world.GenerationBlockCanSurvive(region, modernBambooStateIDs[0], cube.Pos{int(origin.x), int(origin.y), int(origin.z)}) {
		return true
	}
	height := int32(r.NextInt(12) + 5)
	if r.NextFloat() < float32(config["probability"].(float64)) {
		radius := int32(r.NextInt(4) + 1)
		podzolID, err := gamedata.BlockStateID("minecraft:podzol", nil)
		if err != nil {
			panic(err)
		}
		podzol := world.ResolveStateID(registry, podzolID)
		for x := -radius; x <= radius; x++ {
			for z := -radius; z <= radius; z++ {
				if x*x+z*z > radius*radius {
					continue
				}
				p := treePos(origin, x, 0, z)
				p.y = region.placementHeight(p.x, p.z, "WORLD_SURFACE") - 1
				name, _ := gamedata.BlockStateName(region.nativeState(p).CanonicalID(registry))
				if treeTagContains("#minecraft:beneath_bamboo_podzol_replaceable", name) {
					region.setWithFlags(p, podzol, 2)
				}
			}
		}
	}
	trunk := world.ResolveStateID(registry, modernBambooStateIDs[1])
	grown := int32(0)
	for range height {
		p := treePos(origin, 0, grown, 0)
		if !isEmpty(p) {
			break
		}
		region.setWithFlags(p, trunk, 2)
		grown++
	}
	if grown >= 3 {
		region.setWithFlags(treePos(origin, 0, grown, 0), world.ResolveStateID(registry, modernBambooStateIDs[2]), 2)
		region.setWithFlags(treePos(origin, 0, grown-1, 0), world.ResolveStateID(registry, modernBambooStateIDs[3]), 2)
		region.setWithFlags(treePos(origin, 0, grown-2, 0), world.ResolveStateID(registry, modernBambooStateIDs[4]), 2)
	}
	return true
}
