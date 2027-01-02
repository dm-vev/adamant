package overworld

import (
	"sync"

	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/world"
)

var sculkDirections = [...]string{"down", "up", "north", "south", "west", "east"}

const (
	sculkKindOther uint8 = iota
	sculkKindAir
	sculkKindWater
	sculkKindSculk
	sculkKindVein
)

type sculkDefaultData struct {
	vein        [128]world.NativeState
	veinMask    []uint8
	sculk       world.NativeState
	air         world.NativeState
	water       world.NativeState
	sensor      world.NativeState
	sensorWet   world.NativeState
	shrieker    world.NativeState
	shriekerWet world.NativeState
}

var getSculkDefaults = sync.OnceValue(func() *sculkDefaultData {
	reg := world.DefaultBlockRegistry
	d := &sculkDefaultData{
		veinMask: make([]uint8, reg.BlockCount()),
	}
	must := func(name string, props map[string]any) world.NativeState {
		st, err := world.ResolveState(reg, world.BlockState{Name: "minecraft:" + name, Properties: props})
		if err != nil {
			panic(err)
		}
		return st
	}
	d.sculk = must("sculk", nil)
	d.air = must("air", nil)
	d.water = must("water", nil)
	d.sensor = must("sculk_sensor", nil)
	d.sensorWet = must("sculk_sensor", map[string]any{"waterlogged": true})
	d.shrieker = must("sculk_shrieker", map[string]any{"can_summon": true})
	d.shriekerWet = must("sculk_shrieker", map[string]any{"can_summon": true, "waterlogged": true})
	for i := range 128 {
		props := map[string]any{
			"down":        i&1 != 0,
			"up":          i&2 != 0,
			"north":       i&4 != 0,
			"south":       i&8 != 0,
			"west":        i&16 != 0,
			"east":        i&32 != 0,
			"waterlogged": i&64 != 0,
		}
		ns := must("sculk_vein", props)
		d.vein[i] = ns
		if int(ns.Block) < len(d.veinMask) {
			d.veinMask[ns.Block] = 0x80 | uint8(i&63)
		}
	}
	return d
})

func sculkNodeState(region *featureRegion, pos featurePos) (kind, faces uint8, waterlogged bool) {
	if region.isDefaultReg {
		ns := region.nativeState(pos)
		d := getSculkDefaults()
		if ns.Block == region.airRID && ns.Liquid == region.airRID && ns.StateID == 0 {
			return sculkKindAir, 0, false
		}
		if ns == d.sculk {
			return sculkKindSculk, 0, false
		}
		if int(ns.Block) < len(d.veinMask) {
			if m := d.veinMask[ns.Block]; m != 0 {
				f := m & 63
				if ns == d.vein[int(f)] {
					return sculkKindVein, f, false
				}
				if ns == d.vein[int(f)|64] {
					return sculkKindVein, f, true
				}
			}
		}
		if ns.Liquid == region.airRID && ns.StateID == 0 {
			if ns.Block == d.water.Block {
				return sculkKindWater, 0, false
			}
			flags := featureMetaForDefaultRID(ns.Block)
			if flags&featFlagAir != 0 {
				return sculkKindAir, 0, false
			}
			if flags&featFlagSculkBehavior == 0 {
				return sculkKindOther, 0, false
			}
		}
	}
	name, props := region.State(pos)
	switch name {
	case "minecraft:sculk":
		return sculkKindSculk, 0, false
	case "minecraft:sculk_vein":
		return sculkKindVein, sculkAvailableFaces(name, props), props["waterlogged"] == true
	case "minecraft:air", "minecraft:cave_air", "minecraft:void_air":
		return sculkKindAir, 0, false
	case "minecraft:water":
		if featureFluidName(region, pos, props) == "water" {
			return sculkKindWater, 0, false
		}
	}
	return sculkKindOther, 0, false
}

func sculkGrowthState(region *featureRegion, shrieker, wet bool) world.NativeState {
	if region.isDefaultReg {
		d := getSculkDefaults()
		if shrieker {
			if wet {
				return d.shriekerWet
			}
			return d.shrieker
		}
		if wet {
			return d.sensorWet
		}
		return d.sensor
	}
	growth := "sculk_sensor"
	properties := map[string]any{}
	if shrieker {
		growth = "sculk_shrieker"
		properties["can_summon"] = true
	}
	if wet {
		properties["waterlogged"] = true
	}
	return sculkResolveState(region, growth, properties)
}

func sculkSturdyFaceAt(region *featureRegion, pos featurePos, faceIdx int) bool {
	if region.isDefaultReg {
		ns := region.nativeState(pos)
		if ns.Liquid == region.airRID && ns.StateID == 0 {
			flags := featureMetaForDefaultRID(ns.Block)
			if flags&featFlagShapeOK != 0 {
				return flags&(1<<(featFlagSturdyShift+uint(faceIdx))) != 0
			}
		}
	}
	return sculkShapeAt(region, pos).Sturdy&(1<<uint(faceIdx)) != 0
}

func sculkWaterFluid(region *featureRegion, pos featurePos, properties map[string]any) bool {
	if region.isDefaultReg && properties == nil {
		ns := region.nativeState(pos)
		if ns.Liquid == region.airRID && ns.StateID == 0 {
			if ns.Block == region.airRID {
				return false
			}
			d := getSculkDefaults()
			if ns.Block == d.water.Block {
				return true
			}
			if featureMetaForDefaultRID(ns.Block)&featFlagExactAir != 0 {
				return false
			}
		}
	}
	return featureFluidName(region, pos, properties) == "water"
}

func sculkIsReplaceableWorldGen(region *featureRegion, pos featurePos) bool {
	if region.isDefaultReg {
		ns := region.nativeState(pos)
		if ns.Liquid == region.airRID && ns.StateID == 0 {
			return featureMetaForDefaultRID(ns.Block)&featFlagSculkReplaceableWG != 0
		}
	}
	return blockTagContains("sculk_replaceable_world_gen", normalizeResource(region.stateName(pos)))
}

func sculkIsReplaceable(region *featureRegion, pos featurePos) bool {
	if region.isDefaultReg {
		ns := region.nativeState(pos)
		if ns.Liquid == region.airRID && ns.StateID == 0 {
			return featureMetaForDefaultRID(ns.Block)&featFlagSculkReplaceable != 0
		}
	}
	return blockTagContains("sculk_replaceable", normalizeResource(region.stateName(pos)))
}

func sculkAvailableFaces(name string, props map[string]any) uint8 {
	if name != "minecraft:sculk_vein" {
		return 0
	}
	var faces uint8
	for i, direction := range sculkDirections {
		if props[direction] == true {
			faces |= 1 << i
		}
	}
	return faces
}

func sculkCanAttach(region *featureRegion, pos featurePos, face string) bool {
	idx := sculkDirectionIdx(face)
	against := sculkOffsetIdx(pos, idx)
	oppIdx := idx ^ 1
	if region.isDefaultReg {
		ns := region.nativeState(against)
		if ns.Liquid == region.airRID && ns.StateID == 0 {
			flags := featureMetaForDefaultRID(ns.Block)
			if flags&featFlagShapeOK != 0 {
				return flags&(1<<(featFlagAttachmentShift+uint(oppIdx))) != 0
			}
		}
	}
	return sculkShapeAt(region, against).Attachment&(1<<uint(oppIdx)) != 0
}

func sculkCollisionFull(region *featureRegion, pos featurePos) bool {
	if region.isDefaultReg {
		ns := region.nativeState(pos)
		if ns.Liquid == region.airRID && ns.StateID == 0 {
			flags := featureMetaForDefaultRID(ns.Block)
			if flags&featFlagShapeOK != 0 {
				return flags&featFlagCollisionFull != 0
			}
		}
	}
	return sculkShapeAt(region, pos).CollisionFull
}

// sculkShapeAt returns the generation shape of the state at pos, looked up by
// its state ID where it has one.
func sculkShapeAt(region *featureRegion, pos featurePos) gamedata.GenerationShape {
	if id := region.StateID(pos); id != 0 {
		return sculkShapeOf(region, id, "", nil)
	}
	name, props := region.State(pos)
	return sculkShapeOf(region, 0, name, props)
}

// sculkShapeOf returns the generation shape of state ID id, or of name and
// props for a state without an ID.
func sculkShapeOf(region *featureRegion, id uint32, name string, props map[string]any) gamedata.GenerationShape {
	var shape gamedata.GenerationShape
	var err error
	if id != 0 {
		shape, err = gamedata.BlockGenerationShapeID(id)
	} else {
		shape, err = gamedata.BlockGenerationShape(normalizeResource(name), props)
	}
	if err != nil {
		panic(err)
	}
	return shape
}

func sculkResolveState(region *featureRegion, name string, props map[string]any) world.NativeState {
	state, err := world.ResolveState(region.c.BlockRegistry(), world.BlockState{Name: "minecraft:" + name, Properties: props})
	if err != nil {
		panic(err)
	}
	return state
}

func sculkDirectionIdx(d string) int {
	for i, v := range sculkDirections {
		if d == v {
			return i
		}
	}
	panic("overworld: invalid sculk direction")
}

func sculkOffsetIdx(p featurePos, dirIdx int) featurePos {
	switch dirIdx {
	case 0:
		p.y--
	case 1:
		p.y++
	case 2:
		p.z--
	case 3:
		p.z++
	case 4:
		p.x--
	case 5:
		p.x++
	default:
		panic("overworld: invalid sculk direction")
	}
	return p
}
