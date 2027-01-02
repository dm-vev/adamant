package block

import (
	"math/rand/v2"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/particle"
	"github.com/go-gl/mathgl/mgl64"
)

// PistonHead is the collision block placed in front of an extended piston.
type PistonHead struct {
	solid
	transparent

	Facing cube.Face
	Sticky bool
}

// Model exposes the three native collision parts at the parent actor's
// current animation position. A head without a piston actor has no collision.
func (p PistonHead) Model() world.BlockModel { return pistonHeadModel{head: p} }

type pistonHeadModel struct{ head PistonHead }

func (m pistonHeadModel) BBox(pos cube.Pos, source world.BlockSource) []cube.BBox {
	if source == nil {
		return nil
	}
	back := pos.Side(m.head.Facing.Opposite())
	p, ok := source.Block(back).(Piston)
	if !ok {
		return nil
	}
	progress := p.LastProgress + (p.Progress - p.LastProgress)
	direction := faceOffset(m.head.Facing, 1)
	var anchor mgl64.Vec3
	for axis := range 3 {
		anchor[axis] = float64(float32(back[axis]) + float32(direction[axis])*progress)
	}
	boxes := make([]cube.BBox, 0, 3)
	for _, shape := range pistonHeadCollisionParts(m.head.Facing) {
		lo, hi := shape.Min(), shape.Max()
		for axis := range 3 {
			lo[axis] = float64(float32(anchor[axis]) + float32(lo[axis]))
			hi[axis] = float64(float32(anchor[axis]) + float32(hi[axis]))
		}
		if lo[0] < hi[0] && lo[1] < hi[1] && lo[2] < hi[2] {
			boxes = append(boxes, cube.Box(lo[0], lo[1], lo[2], hi[0], hi[1], hi[2]).Translate(pos.Vec3().Mul(-1)))
		}
	}
	return boxes
}

func (pistonHeadModel) FaceSolid(cube.Pos, cube.Face, world.BlockSource) bool { return true }

func pistonHeadCollisionParts(face cube.Face) [3]cube.BBox {
	axis := 0
	switch face.Axis() {
	case cube.Y:
		axis = 1
	case cube.Z:
		axis = 2
	}
	tailLo, tailHi := mgl64.Vec3{5.0 / 16, 5.0 / 16, 5.0 / 16}, mgl64.Vec3{11.0 / 16, 11.0 / 16, 11.0 / 16}
	rodLo, rodHi := mgl64.Vec3{3.0 / 8, 3.0 / 8, 3.0 / 8}, mgl64.Vec3{5.0 / 8, 5.0 / 8, 5.0 / 8}
	plateLo, plateHi := mgl64.Vec3{}, mgl64.Vec3{1, 1, 1}
	rodLo[axis], rodHi[axis] = .25, .75
	if faceOffset(face, 1)[axis] > 0 {
		tailLo[axis], tailHi[axis], plateLo[axis] = -.25, .25, .75
	} else {
		tailLo[axis], tailHi[axis], plateHi[axis] = .75, 1.25, .25
	}
	return [3]cube.BBox{
		cube.Box(tailLo[0], tailLo[1], tailLo[2], tailHi[0], tailHi[1], tailHi[2]),
		cube.Box(rodLo[0], rodLo[1], rodLo[2], rodHi[0], rodHi[1], rodHi[2]),
		cube.Box(plateLo[0], plateLo[1], plateLo[2], plateHi[0], plateHi[1], plateHi[2]),
	}
}

// BreakInfo ...
func (p PistonHead) BreakInfo() BreakInfo {
	return newBreakInfo(0.5, alwaysHarvestable, nothingEffective, simpleDrops())
}

// PlayerWillDestroy removes the base before the head's destruction particles
// when a creative player breaks the head. Survival uses the queued survival
// check, so its head particles precede the base's particles instead.
func (p PistonHead) PlayerWillDestroy(pos cube.Pos, tx *world.Tx, source world.DamageSource) {
	damage, ok := source.(world.EntityDamageSource)
	if !ok {
		return
	}
	player, ok := damage.SourceEntity().(interface{ GameMode() world.GameMode })
	if !ok || !player.GameMode().CreativeInventory() {
		return
	}
	back := pos.Side(p.Facing.Opposite())
	if base, ok := tx.Block(back).(Piston); ok {
		tx.AddParticle(back.Vec3Centre(), particle.BlockBreak{Block: base})
		tx.SetBlock(back, nil, nil)
	}
}

// NeighbourChanged queues a survival recheck while the current actor state is
// still observable. A later repair may make the queued check harmless.
func (p PistonHead) NeighbourChanged(pos, _ cube.Pos, tx *world.Tx) {
	if !p.canSurvive(pos, tx) {
		tx.ScheduleBlockUpdate(pos, p, gameTicks(1))
	}
}

func (p PistonHead) canSurvive(pos cube.Pos, tx *world.Tx) bool {
	back := pos.Side(p.Facing.Opposite())
	b, loaded := tx.BlockLoaded(back)
	if !loaded {
		return true
	}
	base, ok := b.(Piston)
	return ok && base.Facing == p.Facing && (base.State == pistonStateExtending ||
		base.State == pistonStateExtended && base.NewState == pistonStateExtended)
}

// ScheduledTick removes an unsupported head without destruction particles.
func (p PistonHead) ScheduledTick(pos cube.Pos, tx *world.Tx, _ *rand.Rand) {
	if !p.canSurvive(pos, tx) {
		tx.SetBlock(pos, nil, nil)
	}
}

// EncodeBlock ...
func (p PistonHead) EncodeBlock() (string, map[string]any) {
	if p.Sticky {
		return "minecraft:sticky_piston_arm_collision", map[string]any{"facing_direction": pistonFacingDirection(p.Facing)}
	}
	return "minecraft:piston_arm_collision", map[string]any{"facing_direction": pistonFacingDirection(p.Facing)}
}

func allPistonHeads() (heads []world.Block) {
	for _, face := range cube.Faces() {
		heads = append(heads, PistonHead{Facing: face, Sticky: false})
		heads = append(heads, PistonHead{Facing: face, Sticky: true})
	}
	return
}
