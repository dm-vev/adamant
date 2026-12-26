package block

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/block/model"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

// WoodDoor is a block that can be used as an openable 1x2 barrier.
type WoodDoor struct {
	transparent
	bass
	sourceWaterDisplacer

	// Wood is the type of wood of the door. This field must have one of the values found in the material
	// package.
	Wood WoodType
	// Facing is the direction that the door opens towards. When closed, the door sits on the side of its
	// block on the opposite direction.
	Facing cube.Direction
	// Open is whether the door is open.
	Open bool
	// Top is whether the block is the top or bottom half of a door.
	Top bool
	// Right is whether the door hinge is on the right side.
	Right bool
}

// FlammabilityInfo ...
func (d WoodDoor) FlammabilityInfo() FlammabilityInfo {
	if !d.Wood.Flammable() {
		return newFlammabilityInfo(0, 0, false)
	}
	return newFlammabilityInfo(0, 0, true)
}

// Model ...
func (d WoodDoor) Model() world.BlockModel {
	return model.Door{Facing: d.Facing, Open: d.Open, Right: d.Right}
}

// NeighbourUpdateTick breaks the door when its other half or the support
// below the lower half is gone, checking only the side the update came from.
func (d WoodDoor) NeighbourUpdateTick(pos, changed cube.Pos, tx *world.Tx) {
	below, above := doorUpdateFrom(pos, changed)
	if d.Top {
		if _, ok := tx.Block(pos.Side(cube.FaceDown)).(WoodDoor); below && !ok {
			breakBlockNoDrops(d, pos, tx)
			return
		}
	} else if support := pos.Side(cube.FaceDown); below && !tx.Block(support).Model().FaceSolid(support, cube.FaceUp, tx) {
		breakBlock(d, pos, tx)
		return
	} else if _, ok := tx.Block(pos.Side(cube.FaceUp)).(WoodDoor); above && !ok {
		breakBlockNoDrops(d, pos, tx)
		return
	}

	tx.Redstone().ScheduleUpdate(pos)
}

// RedstoneEdgeUpdate opens or closes the door when its signal switches.
func (d WoodDoor) RedstoneEdgeUpdate(pos cube.Pos, tx *world.Tx, oldPower, newPower int) (world.Block, bool) {
	signal, switched := doorSignalSwitch(pos, d.Top, tx, oldPower, newPower)
	if !switched || signal == d.Open {
		return d, false
	}
	d.Open = signal
	return d, true
}

func (d WoodDoor) RedstonePowerPostUpdate(pos cube.Pos, tx *world.Tx, _, after world.Block, _, _ int) {
	afterDoor, ok := after.(WoodDoor)
	if !ok {
		return
	}
	d = afterDoor
	otherPos := pos.Side(cube.Face(boolByte(!d.Top)))
	if door, ok := tx.Block(otherPos).(WoodDoor); ok && door.Open != d.Open {
		door.Open = d.Open
		tx.SetBlock(otherPos, door, &world.SetOpts{DisableRedstoneUpdates: true})
	}
	if d.Open {
		tx.PlaySound(pos.Vec3Centre(), sound.DoorOpen{Block: d})
		return
	}
	tx.PlaySound(pos.Vec3Centre(), sound.DoorClose{Block: d})
}

// UseOnBlock handles the directional placing of doors
func (d WoodDoor) UseOnBlock(pos cube.Pos, face cube.Face, _ mgl64.Vec3, tx *world.Tx, user item.User, ctx *item.UseContext) bool {
	if face != cube.FaceUp {
		// Doors can only be placed when clicking the top face.
		return false
	}
	below := pos
	pos = pos.Side(cube.FaceUp)
	if !replaceableWith(tx, pos, d) || !replaceableWith(tx, pos.Side(cube.FaceUp), d) {
		return false
	}
	if !tx.Block(below).Model().FaceSolid(below, cube.FaceUp, tx) {
		return false
	}
	d.Top, d.Open, d.Right = false, false, false
	d.Facing = user.Rotation().Direction()
	left := tx.Block(pos.Side(d.Facing.RotateLeft().Face()))
	right := tx.Block(pos.Side(d.Facing.RotateRight().Face()))
	if _, ok := left.Model().(model.Door); ok {
		d.Right = true
	}
	// The side the door hinge is on can be affected by the blocks to the left and right of the door. In particular,
	// opaque blocks on the right side of the door with transparent blocks on the left side result in a right sided
	// door hinge.
	if diffuser, ok := right.(LightDiffuser); !ok || diffuser.LightDiffusionLevel() != 0 {
		if diffuser, ok := left.(LightDiffuser); ok && diffuser.LightDiffusionLevel() == 0 {
			d.Right = true
		}
	}

	ctx.IgnoreBBox = true
	upperPos := pos.Side(cube.FaceUp)
	_, isPlacer := user.(Placer)
	prev := tx.Block(pos)
	beforeFirst := ctx.CountSub
	place(tx, pos, d, user, ctx)
	if isPlacer && ctx.CountSub == beforeFirst {
		return false
	}
	beforeSecond := ctx.CountSub
	place(tx, upperPos, WoodDoor{Wood: d.Wood, Facing: d.Facing, Top: true, Right: d.Right}, user, ctx)
	if isPlacer && ctx.CountSub == beforeSecond {
		tx.SetBlock(pos, prev, &world.SetOpts{DisableBlockUpdates: true})
		ctx.CountSub = beforeFirst
		return false
	}
	if isPlacer {
		ctx.CountSub = beforeFirst + 1
	}
	return placed(ctx)
}

// Activate ...
func (d WoodDoor) Activate(pos cube.Pos, _ cube.Face, tx *world.Tx, _ item.User, _ *item.UseContext) bool {
	d.Open = !d.Open
	tx.SetBlock(pos, d, nil)

	otherPos := pos.Side(cube.Face(boolByte(!d.Top)))
	other := tx.Block(otherPos)
	if door, ok := other.(WoodDoor); ok {
		door.Open = d.Open
		tx.SetBlock(otherPos, door, nil)
	}
	if d.Open {
		tx.PlaySound(pos.Vec3Centre(), sound.DoorOpen{Block: d})
		return true
	}
	tx.PlaySound(pos.Vec3Centre(), sound.DoorClose{Block: d})
	return true
}

// BreakInfo ...
func (d WoodDoor) BreakInfo() BreakInfo {
	return newBreakInfo(3, alwaysHarvestable, axeEffective, oneOf(WoodDoor{Wood: d.Wood}))
}

// SideClosed ...
func (d WoodDoor) SideClosed(cube.Pos, cube.Pos, *world.Tx) bool {
	return false
}

// EncodeItem ...
func (d WoodDoor) EncodeItem() (name string, meta int16) {
	if d.Wood == OakWood() {
		return "minecraft:wooden_door", 0
	}
	return "minecraft:" + d.Wood.String() + "_door", 0
}

// EncodeBlock ...
func (d WoodDoor) EncodeBlock() (name string, properties map[string]any) {
	if d.Wood == OakWood() {
		return "minecraft:wooden_door", map[string]any{"minecraft:cardinal_direction": d.Facing.RotateRight().String(), "door_hinge_bit": d.Right, "open_bit": d.Open, "upper_block_bit": d.Top}
	}
	return "minecraft:" + d.Wood.String() + "_door", map[string]any{"minecraft:cardinal_direction": d.Facing.RotateRight().String(), "door_hinge_bit": d.Right, "open_bit": d.Open, "upper_block_bit": d.Top}
}

// allDoors returns a list of all door types
func allDoors() (doors []world.Block) {
	for _, w := range WoodTypes() {
		for i := cube.Direction(0); i <= 3; i++ {
			doors = append(doors, WoodDoor{Wood: w, Facing: i, Open: false, Top: false, Right: false})
			doors = append(doors, WoodDoor{Wood: w, Facing: i, Open: false, Top: true, Right: false})
			doors = append(doors, WoodDoor{Wood: w, Facing: i, Open: true, Top: true, Right: false})
			doors = append(doors, WoodDoor{Wood: w, Facing: i, Open: true, Top: false, Right: false})
			doors = append(doors, WoodDoor{Wood: w, Facing: i, Open: false, Top: false, Right: true})
			doors = append(doors, WoodDoor{Wood: w, Facing: i, Open: false, Top: true, Right: true})
			doors = append(doors, WoodDoor{Wood: w, Facing: i, Open: true, Top: true, Right: true})
			doors = append(doors, WoodDoor{Wood: w, Facing: i, Open: true, Top: false, Right: true})
		}
	}
	return
}

// doorSignalSwitch ports DoorBlock.neighborChanged: a door's signal is the
// power of either half, and the door only opens or closes when that signal
// switches, which Java keeps as its POWERED property. The engine's last
// observed power of each half stands in for it.
func doorSignalSwitch(pos cube.Pos, top bool, tx *world.Tx, oldPower, newPower int) (signal, switched bool) {
	other := pos.Side(cube.Face(boolByte(!top)))
	was := oldPower > 0 || tx.Redstone().ObservedPower(other) > 0
	signal = newPower > 0 || tx.Redstone().Power(other) > 0
	return signal, signal != was
}
