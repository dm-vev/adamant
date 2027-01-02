package block

import (
	"math"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func (p Piston) moveCollidedEntities(pos cube.Pos, tx *world.Tx) {
	step := math.Abs(float64(p.Progress - p.LastProgress))
	if step == 0 {
		return
	}
	// Native normal-piston retraction does not move collided entities.
	if !p.Extending && !p.Sticky {
		return
	}
	pushDir := p.Facing
	if !p.Extending {
		pushDir = pushDir.Opposite()
	}
	for _, basePos := range p.Attached {
		movingPos := basePos.Side(pushDir)
		mb, ok := tx.Block(movingPos).(MovingBlock)
		if !ok {
			continue
		}
		p.moveMovingBlockEntities(mb, movingPos, pushDir, tx)
	}
	// The head follows the facing axis even when the push direction reverses.
	armBox := cube.Box(0, 0, 0, 1, 1, 1).Translate(pos.Vec3()).Translate(faceOffset(p.Facing, float64(p.Progress)))
	p.moveEntitiesInBox(armBox, p.Facing, tx, nil, p.movementSource(pos, tx), false)
}

func (p Piston) moveMovingBlockEntities(mb MovingBlock, pos cube.Pos, dir cube.Face, tx *world.Tx) {
	var carried map[*world.EntityHandle]struct{}
	source := p.movementSource(mb.PistonPos, tx)
	if dir.Axis() != cube.Y {
		old := p
		old.Progress = old.LastProgress
		for _, box := range movingBlockBoxes(mb, pos, old, dir, tx) {
			lo, hi := box.Min(), box.Max()
			lo[1], hi[1] = hi[1], float64(float32(hi[1])+float32(.05))
			top := cube.Box(lo[0], lo[1], lo[2], hi[0], hi[1], hi[2])
			for e := range tx.EntitiesWithin(top.Grow(1)) {
				body := e.H().Type().BBox(e).Translate(e.Position())
				point := e.Position()
				// Native checks the body's feet against the top surface. A
				// tall actor intersecting the slab from the side is not a rider.
				if !body.IntersectsWith(top) || body.Min()[1] < lo[1] || point[0] < lo[0] || point[0] > hi[0] || point[2] < lo[2] || point[2] > hi[2] {
					continue
				}
				if pushEntityByPiston(e, dir, .5, source) {
					if carried == nil {
						carried = make(map[*world.EntityHandle]struct{})
					}
					carried[e.H()] = struct{}{}
				}
			}
		}
	}
	_, slime := mb.Moving.(Slime)
	for _, box := range movingBlockBoxes(mb, pos, p, dir, tx) {
		p.moveEntitiesInBox(box, dir, tx, carried, source, slime)
	}
}

func (p Piston) moveEntitiesInBox(box cube.BBox, dir cube.Face, tx *world.Tx, excluded map[*world.EntityHandle]struct{}, source world.BlockSource, slime bool) {
	search := box.Grow(1)
	for e := range tx.EntitiesWithin(search) {
		body := e.H().Type().BBox(e).Translate(e.Position())
		if !body.IntersectsWith(box) {
			continue
		}
		axis := 0
		switch dir.Axis() {
		case cube.Y:
			axis = 1
		case cube.Z:
			axis = 2
		}
		direction := faceOffset(dir, 1)
		var distance float32
		if direction[axis] > 0 {
			distance = float32(box.Max()[axis]) - float32(body.Min()[axis])
		} else {
			distance = float32(body.Max()[axis]) - float32(box.Min()[axis])
		}
		if distance > 0 {
			// Native slime contact sets motion before checking whether this
			// actor was already carried by the moving block's top surface.
			if v, ok := e.(velocityEntity); ok && slime {
				v.SetVelocity(direction)
			}
			if _, carried := excluded[e.H()]; carried {
				continue
			}
			pushEntityByPiston(e, dir, float64(distance), source)
		}
	}
}

func movingBlockBoxes(mb MovingBlock, pos cube.Pos, piston Piston, _ cube.Face, tx *world.Tx) []cube.BBox {
	return movingBlockContactBoxes(mb, pos, &piston, tx)
}

func movingBlockContactBoxes(mb MovingBlock, pos cube.Pos, piston *Piston, source world.BlockSource) []cube.BBox {
	_, nested := mb.Moving.(MovingBlock)
	if mb.Moving == nil || nested {
		return []cube.BBox{pistonCollisionBox(cube.Box(0, 0, 0, 1, 1, 1), pos)}
	}
	// Native asks the wrapped block for its world collision AABB at floored
	// positions for LastProgress and Progress, then encloses both shapes. It
	// does not continuously translate the shape by fractional progress.
	var bounds cube.BBox
	found := false
	progresses := [2]float32{}
	if piston != nil {
		progresses = [2]float32{piston.LastProgress, piston.Progress}
	}
	for _, progress := range progresses {
		var offset mgl64.Vec3
		if piston != nil {
			if mb.Expanding {
				progress -= 1
			}
			offset = faceOffset(piston.Facing, float64(progress))
		}
		var cell cube.Pos
		for axis := range 3 {
			cell[axis] = int(math.Floor(float64(float32(pos[axis]) + float32(offset[axis]))))
		}
		for _, box := range mb.Moving.Model().BBox(cell, source) {
			box = pistonCollisionBox(box, cell)
			if !found {
				bounds, found = box, true
				continue
			}
			lo, hi := bounds.Min(), bounds.Max()
			for axis := range 3 {
				lo[axis] = min(lo[axis], box.Min()[axis])
				hi[axis] = max(hi[axis], box.Max()[axis])
			}
			bounds = cube.Box(lo[0], lo[1], lo[2], hi[0], hi[1], hi[2])
		}
	}
	if !found {
		return nil
	}
	return []cube.BBox{bounds}
}

// Native collision-shape getters add integer cell coordinates in binary32.
func pistonCollisionBox(box cube.BBox, pos cube.Pos) cube.BBox {
	lo, hi := box.Min(), box.Max()
	for axis := range 3 {
		lo[axis] = float64(float32(pos[axis]) + float32(lo[axis]))
		hi[axis] = float64(float32(pos[axis]) + float32(hi[axis]))
	}
	return cube.Box(lo[0], lo[1], lo[2], hi[0], hi[1], hi[2])
}

// Native moveEntityLastProgress temporarily uses LastProgress while resolving
// the actor move. Supply that view without changing the live actor or its clock.
func (p Piston) movementSource(pos cube.Pos, tx *world.Tx) world.BlockSource {
	p.Progress = p.LastProgress
	return pistonMovementSource{tx: tx, pos: pos, piston: p}
}

type pistonMovementSource struct {
	tx     *world.Tx
	pos    cube.Pos
	piston Piston
}

func (s pistonMovementSource) Block(pos cube.Pos) world.Block {
	if pos == s.pos {
		return s.piston
	}
	return s.tx.Block(pos)
}

func pushEntityByPiston(e world.Entity, dir cube.Face, distance float64, source world.BlockSource) bool {
	delta := faceOffset(dir, distance)
	if mover, ok := e.(interface {
		MoveByPiston(mgl64.Vec3, world.BlockSource)
	}); ok {
		mover.MoveByPiston(delta, source)
		return true
	}
	if mover, ok := e.(interface {
		Move(deltaPos mgl64.Vec3, deltaYaw, deltaPitch float64)
	}); ok {
		mover.Move(delta, 0, 0)
		return true
	}
	if traveller, ok := e.(interface {
		Teleport(pos mgl64.Vec3)
	}); ok {
		traveller.Teleport(e.Position().Add(delta))
		return true
	}
	if mover, ok := e.(interface {
		SetVelocity(v mgl64.Vec3)
		Velocity() mgl64.Vec3
	}); ok {
		mover.SetVelocity(mover.Velocity().Add(delta))
		return true
	}
	return false
}

func faceOffset(face cube.Face, distance float64) mgl64.Vec3 {
	switch face {
	case cube.FaceDown:
		return mgl64.Vec3{0, -distance}
	case cube.FaceUp:
		return mgl64.Vec3{0, distance}
	case cube.FaceNorth:
		return mgl64.Vec3{0, 0, -distance}
	case cube.FaceSouth:
		return mgl64.Vec3{0, 0, distance}
	case cube.FaceWest:
		return mgl64.Vec3{-distance}
	case cube.FaceEast:
		return mgl64.Vec3{distance}
	default:
		return mgl64.Vec3{}
	}
}
