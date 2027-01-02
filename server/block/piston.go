package block

import (
	"math/rand/v2"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

const (
	pistonStateRetracted uint8 = iota
	pistonStateExtending
	pistonStateExtended
	pistonStateRetracting

	pistonMoveStep  float32 = 0.5
	pistonMoveLimit         = 12
)

// Piston is a block that can push blocks when powered.
type Piston struct {
	solid

	Facing cube.Face
	Sticky bool

	Moving       bool
	Powered      bool
	Extending    bool
	Progress     float32
	LastProgress float32
	State        uint8
	NewState     uint8
	Attached     []cube.Pos

	// The circuit-to-actor handoff is transient. NewState in the native actor
	// stays unchanged until movement starts or an attempted extension is blocked.
	requestedState uint8
	hasRequest     bool
	previousState  uint8

	// legacyFacing is set on pistons saved with the facing field earlier
	// versions wrote, when horizontal heads were encoded the other way
	// round: their extended head loads turned back towards the piston.
	legacyFacing bool
}

// BreakInfo ...
func (p Piston) BreakInfo() BreakInfo {
	return newBreakInfo(0.5, alwaysHarvestable, nothingEffective, oneOf(Piston{Sticky: p.Sticky}))
}

// Removed completes carried blocks inside the replacement transaction, as
// native PistonBlockActor::onRemoved does on the server. The detached head is
// left to its neighbour update. A live piston permutation retains its actor.
func (p Piston) Removed(pos cube.Pos, tx *world.Tx, replacement world.Block) {
	if _, same := replacement.(Piston); same {
		return
	}
	direction := p.Facing
	if p.NewState == pistonStateRetracted || p.NewState == pistonStateRetracting {
		direction = direction.Opposite()
	}
	p.restoreMovingBlocks(pos, direction, tx)
}

// UseOnBlock ...
func (p Piston) UseOnBlock(pos cube.Pos, face cube.Face, _ mgl64.Vec3, tx *world.Tx, user item.User, ctx *item.UseContext) bool {
	pos, _, used := firstReplaceable(tx, pos, face, p)
	if !used {
		return false
	}
	p.Facing = placerFacing(user, pos)
	place(tx, pos, p, user, ctx)
	if placed(ctx) {
		tx.ScheduleBlockUpdate(pos, p, 0)
	}
	return placed(ctx)
}

// NeighbourUpdateTick ...
func (p Piston) NeighbourUpdateTick(pos, _ cube.Pos, tx *world.Tx) {
	tx.Redstone().ScheduleUpdate(pos)
}

// NeighbourChanged samples head survival at notification time. Native queues
// a one-GT check only if the changed front cell fails canSurvive at that instant.
func (p Piston) NeighbourChanged(pos, changedNeighbour cube.Pos, tx *world.Tx) {
	if changedNeighbour == pos.Side(p.Facing) && !p.canSurvive(pos, tx) {
		tx.ScheduleBlockUpdate(pos, p, gameTicks(1))
	}
	tx.Redstone().ScheduleUpdate(pos)
}

func (p Piston) canSurvive(pos cube.Pos, tx *world.Tx) bool {
	// BDS 1.26.51 checks only head stickiness here (verified by TestPistonHeadSurvivalMatchesBDS).
	if head, ok := tx.Block(pos.Side(p.Facing)).(PistonHead); ok && head.Sticky == p.Sticky {
		return true
	}
	// The native zero-fraction progress query observes LastProgress in
	// binary32. Retraction and the initial extension step tolerate no head.
	progress := p.LastProgress + (p.Progress-p.LastProgress)*float32(0)
	return p.State == pistonStateRetracting || !(progress > float32(0.0001))
}

// ScheduledTick ...
func (p Piston) ScheduledTick(pos cube.Pos, tx *world.Tx, _ *rand.Rand) {
	if !p.canSurvive(pos, tx) {
		breakBlock(p, pos, tx)
		return
	}
	tx.Redstone().ScheduleUpdate(pos)
}

// RedstonePowerActionUpdate leaves movement to the actor reading PistonConsumer.
func (Piston) RedstonePowerActionUpdate(cube.Pos, *world.Tx, world.RedstoneUpdate) {}

// Tick reads the native consumer on the actor clock, requests a transition,
// then starts it in the following actor pass. Progress advances in the starting
// pass too; the move finishes after the previous progress reaches its endpoint.
func (p Piston) Tick(_ int64, pos cube.Pos, tx *world.Tx) {
	if p.legacyFacing {
		p.legacyFacing = false
		front := pos.Side(p.Facing)
		if head, ok := tx.Block(front).(PistonHead); ok && p.Facing.Axis() != cube.Y && head.Facing == p.Facing.Opposite() {
			tx.SetBlock(front, PistonHead{Facing: p.Facing, Sticky: head.Sticky}, nil)
		}
		tx.SetBlockEntity(pos, p)
	}
	if p.previousState != p.State {
		switch p.State {
		case pistonStateExtending:
			tx.PlaySound(pos.Vec3(), sound.PistonOut{})
			tx.EmitGameEvent(world.GameEventPistonExtend, pos.Vec3Centre(), world.GameEventContext{})
		case pistonStateRetracting:
			tx.PlaySound(pos.Vec3(), sound.PistonIn{})
			tx.EmitGameEvent(world.GameEventPistonContract, pos.Vec3Centre(), world.GameEventContext{})
		}
		p.previousState = p.State
		tx.SetBlockEntity(pos, p)
	}
	if !p.Moving {
		previousPower := p.Powered
		power, _ := tx.Redstone().ConsumerPower(pos)
		p.Powered = power != 0
		if !p.hasRequest && p.NewState != p.State {
			p.requestedState, p.hasRequest = p.NewState, true
		}
		if !p.hasRequest {
			if p.Powered && p.State == pistonStateRetracted {
				p.requestedState, p.hasRequest = pistonStateExtending, true
			} else if !p.Powered && p.State == pistonStateExtended {
				p.requestedState, p.hasRequest = pistonStateRetracting, true
			}
			if p.Powered != previousPower || p.hasRequest {
				tx.SetBlockEntity(pos, p)
			}
			return
		}
		// An extension request can disappear before the following actor pass.
		if p.requestedState == pistonStateExtending && !p.Powered {
			p.NewState = p.State
			p.hasRequest = false
			tx.SetBlockEntity(pos, p)
			return
		}
		if !p.doMove(pos, tx, p.requestedState == pistonStateExtending) {
			p.NewState = p.requestedState
			// A blocked request is saved actor state, not a client animation
			// update. Native sends no repeated PistonArm packets here.
			tx.SetBlockEntity(pos, p)
			return
		}
		live, ok := tx.Block(pos).(Piston)
		if !ok {
			return
		}
		p = live
	}
	p.LastProgress = p.Progress
	if p.Extending && p.LastProgress < 1 {
		p.Progress = min(1, p.Progress+pistonMoveStep)
	} else if !p.Extending && p.LastProgress > 0 {
		p.Progress = max(0, p.Progress-pistonMoveStep)
	}

	p.moveCollidedEntities(pos, tx)
	if p.Progress == p.LastProgress {
		p.finishMove(pos, tx)
		return
	}
	tx.SetBlockEntity(pos, p)
}

func (p Piston) inputPower(pos cube.Pos, tx *world.Tx) int {
	power := 0
	for _, face := range cube.Faces() {
		if face == p.Facing {
			continue
		}
		power = max(power, tx.Redstone().PowerFrom(pos, face))
	}
	return power
}

func (p Piston) store(pos cube.Pos, tx *world.Tx) {
	tx.SetBlock(pos, p, &world.SetOpts{DisableBlockUpdates: true, DisableLiquidDisplacement: true})
}

// EncodeItem ...
func (p Piston) EncodeItem() (name string, meta int16) {
	if p.Sticky {
		return "minecraft:sticky_piston", 0
	}
	return "minecraft:piston", 0
}

// EncodeBlock ...
func (p Piston) EncodeBlock() (string, map[string]any) {
	if p.Sticky {
		return "minecraft:sticky_piston", map[string]any{"facing_direction": pistonFacingDirection(p.Facing)}
	}
	return "minecraft:piston", map[string]any{"facing_direction": pistonFacingDirection(p.Facing)}
}

// pistonFacingDirection returns the facing_direction state Bedrock gives a
// piston whose head points towards face. Bedrock numbers horizontal piston
// directions opposite to every other block: facing_direction 4, west for
// other blocks, is a piston pushing east.
func pistonFacingDirection(face cube.Face) int32 {
	if face.Axis() == cube.Y {
		return int32(face)
	}
	return int32(face.Opposite())
}

func allPistons() (pistons []world.Block) {
	for _, face := range cube.Faces() {
		pistons = append(pistons, Piston{Facing: face, Sticky: false})
		pistons = append(pistons, Piston{Facing: face, Sticky: true})
	}
	return
}
