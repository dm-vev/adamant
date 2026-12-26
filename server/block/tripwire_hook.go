package block

import (
	"math/rand/v2"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// TripwireHook is a redstone component that detects a tripwire line.
type TripwireHook struct {
	empty
	transparent

	Facing   cube.Direction
	Attached bool
	Powered  bool
}

// BreakInfo ...
func (t TripwireHook) BreakInfo() BreakInfo {
	return newBreakInfo(0, alwaysHarvestable, nothingEffective, oneOf(TripwireHook{}))
}

// UseOnBlock ...
func (t TripwireHook) UseOnBlock(pos cube.Pos, face cube.Face, _ mgl64.Vec3, tx *world.Tx, user item.User, ctx *item.UseContext) bool {
	pos, face, used := firstReplaceable(tx, pos, face, t)
	if !used {
		return false
	}
	if face.Axis() == cube.Y {
		return false
	}
	if !tx.Block(pos.Side(face.Opposite())).Model().FaceSolid(pos.Side(face.Opposite()), face, tx) {
		return false
	}
	t.Facing = face.Direction()
	place(tx, pos, t, user, ctx)
	return placed(ctx)
}

// NeighbourUpdateTick ...
func (t TripwireHook) NeighbourUpdateTick(pos, _ cube.Pos, tx *world.Tx) {
	attachedPos := pos.Side(t.Facing.Opposite().Face())
	if !tx.Block(attachedPos).Model().FaceSolid(attachedPos, t.Facing.Face(), tx) {
		breakBlock(t, pos, tx)
		return
	}
}

// Placed runs the hook's initial line scan. Ordinary neighbour notifications
// only validate its support; a command removing string does not rescan a line.
func (t TripwireHook) Placed(pos cube.Pos, tx *world.Tx, previous world.Block) {
	if _, same := previous.(TripwireHook); !same {
		// Native setup clears the authored powered bit before calculateState
		// reads its previous flags and selects sounds/vibrations.
		if t.Powered {
			t.Powered = false
			tx.SetBlock(pos, t, nil)
		}
		updateTripwireLine(pos, t, tx)
	}
}

// ScheduledTick is the ten-tick recheck requested by a changed string.
func (t TripwireHook) ScheduledTick(pos cube.Pos, tx *world.Tx, _ *rand.Rand) {
	updateTripwireLine(pos, t, tx)
}

func (t TripwireHook) RedstonePower(cube.Pos, *world.Tx, cube.Face) int {
	if t.Powered {
		return 15
	}
	return 0
}

// RedstoneProducerPower matches native setupRedstoneComponent, which always
// seeds a hook's pending producer at zero. calculateState can only update an
// already registered producer, even when the visible hook is powered.
func (TripwireHook) RedstoneProducerPower() int { return 0 }

func (t TripwireHook) RedstoneProducerOutput(power int) world.Block {
	t.Powered = power != 0
	return t
}

func (t TripwireHook) RedstoneStrongPower(_ cube.Pos, _ *world.Tx, face cube.Face) int {
	if !t.Powered {
		return 0
	}
	if face == t.Facing.Opposite().Face() {
		return 15
	}
	return 0
}

// EncodeItem ...
func (TripwireHook) EncodeItem() (name string, meta int16) {
	return "minecraft:tripwire_hook", 0
}

// EncodeBlock ...
func (t TripwireHook) EncodeBlock() (string, map[string]any) {
	return "minecraft:tripwire_hook", map[string]any{
		"attached_bit": boolByte(t.Attached),
		"direction":    int32(horizontalDirection(t.Facing)),
		"powered_bit":  boolByte(t.Powered),
	}
}

func allTripwireHooks() (hooks []world.Block) {
	for _, facing := range cube.Directions() {
		for _, attached := range []bool{false, true} {
			for _, powered := range []bool{false, true} {
				hooks = append(hooks, TripwireHook{Facing: facing, Attached: attached, Powered: powered})
			}
		}
	}
	return
}
