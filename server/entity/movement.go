package entity

import (
	"sync"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// TickMovement performs a movement tick on an entity. Velocity is applied and changed according to the values
// of its Drag and Gravity.
// The new position of the entity after movement is returned.
// The resulting Movement can be sent to viewers by calling Movement.Send.
func (c *MovementComputer) TickMovement(e world.Entity, pos, vel mgl64.Vec3, rot, prevRot cube.Rotation, tx *world.Tx) *Movement {
	viewers := tx.Viewers(pos)
	if rider, ok := e.(Rider); ok && rider.Riding() != nil {
		if vehicle, loaded := rider.Riding().Entity(tx); loaded {
			if living, ok := vehicle.(Living); ok && living.Dead() {
				rider.SetRiding(nil)
			} else if positioner, ok := vehicle.(passengerPositioner); ok {
				passenger, _ := e.H().Entity(tx)
				next := positioner.PassengerPosition(passenger)
				c.lastMovement = Movement{v: viewers, releaseTx: tx, e: e,
					pos: next, dpos: next.Sub(pos), dvel: vel.Mul(-1), rot: rot, rotChanged: rotationChanged(rot, prevRot)}
				return &c.lastMovement
			}
		} else {
			rider.SetRiding(nil)
		}
	}

	velBefore := vel
	if !isFiniteVec3(pos) {
		c.lastMovement = Movement{v: viewers, releaseTx: tx, e: e,
			pos: pos, vel: zeroVec3, rot: rot, onGround: c.onGround, rotChanged: rotationChanged(rot, prevRot)}
		return &c.lastMovement
	}
	if !isFiniteVec3(vel) {
		vel = zeroVec3
	}
	if c.nativeCollisions {
		for axis := range 3 {
			vel[axis] = float64(float32(vel[axis]))
		}
	}
	if c.skipMovement {
		c.lastMovement = Movement{v: viewers, releaseTx: tx, e: e,
			pos: pos, vel: vel, rot: rot, onGround: c.onGround, rotChanged: rotationChanged(rot, prevRot)}
		return &c.lastMovement
	}
	var mobFriction float32
	if c.nativeMobMovement {
		// Mob travel moves with the existing velocity. Friction is sampled
		// from the previous on-ground state, before resolving that movement.
		mobFriction = .91
		if c.onGround {
			friction := float32(.6)
			// Native ground travel samples the block at AABB.minY - 0.1,
			// including the initial on-ground state of an airborne actor.
			feet := e.H().Type().BBox(e).Translate(pos).Min()[1]
			below := cube.PosFromVec3(mgl64.Vec3{pos[0], float64(float32(feet) - float32(.1)), pos[2]})
			if b, loaded := tx.BlockLoaded(below); loaded {
				if f, ok := b.(interface{ Friction() float64 }); ok {
					friction = float32(f.Friction())
				}
			}
			mobFriction *= friction
		}
	} else if c.DragAfterMovement {
		if c.nativeCollisions {
			vel[1] = float64(float32(vel[1]) - float32(c.Gravity))
		} else {
			vel[1] -= c.Gravity
		}
	} else {
		vel = c.applyHorizontalForces(tx, pos, c.applyVerticalForces(vel))
	}
	dPos, vel := c.CheckCollision(tx, e, pos, vel)
	if c.nativeMobMovement {
		vel[0] = float64(float32(vel[0]) * mobFriction)
		vel[2] = float64(float32(vel[2]) * mobFriction)
		vel[1] = float64((float32(vel[1]) - float32(c.Gravity)) * (1 - float32(c.Drag)))
	} else if c.DragAfterMovement {
		vel = c.applyHorizontalForces(tx, pos.Add(dPos), vel)
		if c.nativeCollisions {
			vel[1] = float64(float32(vel[1]) * (1 - float32(c.Drag)))
		} else {
			vel[1] *= 1 - c.Drag
		}
	}
	next := pos.Add(dPos)
	if c.nativeCollisions {
		for axis := range 3 {
			next[axis] = float64(float32(next[axis]))
		}
		dPos = next.Sub(pos)
	}
	if c.nativeMobMovement {
		c.nativeLastDelta = dPos
	}

	c.lastMovement = Movement{v: viewers, releaseTx: tx, e: e,
		pos: next, vel: vel, dpos: dPos, dvel: vel.Sub(velBefore),
		rot: rot, onGround: c.onGround, rotChanged: rotationChanged(rot, prevRot),
	}
	return &c.lastMovement
}

// OnGround checks if the entity that this computer calculates is currently on the ground.
func (c *MovementComputer) OnGround() bool {
	return c.onGround
}

// CollidedHorizontally reports if the last tick movement hit a horizontal surface.
func (c *MovementComputer) CollidedHorizontally() bool {
	return c.collidedHorizontally
}

// CollidedVertically reports if the last tick movement hit a vertical surface.
func (c *MovementComputer) CollidedVertically() bool {
	return c.collidedVertically
}

// applyVerticalForces applies gravity and drag on the Y axis, based on the Gravity and Drag values set.
func (c *MovementComputer) applyVerticalForces(vel mgl64.Vec3) mgl64.Vec3 {
	if c.DragBeforeGravity {
		vel[1] *= 1 - c.Drag
	}
	vel[1] -= c.Gravity
	if !c.DragBeforeGravity {
		vel[1] *= 1 - c.Drag
	}
	return vel
}

// applyHorizontalForces applies friction to the velocity based on the Drag value, reducing it on the X and Z axes.
func (c *MovementComputer) applyHorizontalForces(tx *world.Tx, pos, vel mgl64.Vec3) mgl64.Vec3 {
	friction := 1 - c.Drag
	if c.nativeCollisions {
		friction = float64(1 - float32(c.Drag))
	}
	// ItemActor::postNormalTick also applies block friction after a vertical
	// collision whose resulting Y velocity is nonpositive. This includes a
	// ceiling hit with zero Y velocity while the actor is not on the ground.
	if c.onGround || c.nativeItemMovement && c.collidedVertically && vel[1] <= 0 {
		var blockFriction float64
		hasBlockFriction := false
		if b, loaded := tx.BlockLoaded(cube.PosFromVec3(pos).Side(cube.FaceDown)); loaded {
			if f, ok := b.(interface{ Friction() float64 }); ok {
				blockFriction = f.Friction()
				hasBlockFriction = true
			}
		}
		if hasBlockFriction {
			if c.nativeCollisions {
				friction = float64(float32(friction) * float32(blockFriction))
			} else {
				friction *= blockFriction
			}
		} else {
			if c.nativeCollisions {
				friction = float64(float32(friction) * float32(.6))
			} else {
				friction *= .6
			}
		}
	}
	if c.nativeCollisions {
		vel[0] = float64(float32(vel[0]) * float32(friction))
		vel[2] = float64(float32(vel[2]) * float32(friction))
	} else {
		vel[0] *= friction
		vel[2] *= friction
	}
	return vel
}

// CheckCollision handles the collision of the entity with blocks, adapting the velocity of the entity if it
// happens to collide with a block.
// The final velocity and the Vec3 that the entity should move is returned.
func (c *MovementComputer) CheckCollision(tx *world.Tx, e world.Entity, pos, vel mgl64.Vec3) (mgl64.Vec3, mgl64.Vec3) {
	return c.checkCollision(tx, e, pos, vel)
}

func (c *MovementComputer) checkCollision(tx *world.Tx, e world.Entity, pos, vel mgl64.Vec3) (mgl64.Vec3, mgl64.Vec3) {
	if c.nativeCollisions {
		return c.checkNativeCollision(tx, e, pos, vel)
	}
	if !isFiniteVec3(pos) || !isFiniteVec3(vel) {
		return zeroVec3, zeroVec3
	}
	deltaX, deltaY, deltaZ := vel[0], vel[1], vel[2]

	// Entities only ever have a single bounding box.
	entityBBox := e.H().Type().BBox(e).Translate(pos)
	if !isFiniteVec3(entityBBox.Min()) || !isFiniteVec3(entityBBox.Max()) {
		return zeroVec3, zeroVec3
	}
	sweep := entityBBox.Extend(vel)
	var stackBlocks [32]cube.BBox
	var blocks []cube.BBox
	if !c.NoBlockCollisions {
		source := c.blockSource
		if source == nil {
			source = tx
		}
		blocks = blockBBoxsAround(source, sweep, stackBlocks[:0])
	}
	var entities []cube.BBox
	var scratch *[]cube.BBox
	if c.CollideEntities {
		var stackEntities [8]cube.BBox
		entities, scratch = entityBBoxsAround(tx, e, sweep, stackEntities[:0])
	}

	// Offsets only shorten motion in its original direction. Once an axis
	// reaches zero the remaining boxes cannot change it.
	if !mgl64.FloatEqualThreshold(deltaY, 0, epsilon) {
		// First we move the entity BBox on the Y axis.
		for _, blockBBox := range blocks {
			deltaY = entityBBox.YOffset(blockBBox, deltaY)
			if deltaY == 0 {
				break
			}
		}
		for _, colliderBBox := range entities {
			deltaY = entityBBox.YOffset(colliderBBox, deltaY)
		}
		entityBBox = entityBBox.Translate(mgl64.Vec3{0, deltaY})
	}
	if !mgl64.FloatEqualThreshold(deltaX, 0, epsilon) {
		// Then on the X axis.
		for _, blockBBox := range blocks {
			deltaX = entityBBox.XOffset(blockBBox, deltaX)
			if deltaX == 0 {
				break
			}
		}
		for _, colliderBBox := range entities {
			deltaX = entityBBox.XOffset(colliderBBox, deltaX)
		}
		entityBBox = entityBBox.Translate(mgl64.Vec3{deltaX})
	}
	if !mgl64.FloatEqualThreshold(deltaZ, 0, epsilon) {
		// And finally on the Z axis.
		for _, blockBBox := range blocks {
			deltaZ = entityBBox.ZOffset(blockBBox, deltaZ)
			if deltaZ == 0 {
				break
			}
		}
		for _, colliderBBox := range entities {
			deltaZ = entityBBox.ZOffset(colliderBBox, deltaZ)
		}
	}
	if !mgl64.FloatEqual(vel[1], 0) {
		// The Y velocity of the entity is currently not 0, meaning it is moving either up or down. We can
		// then assume the entity is not currently on the ground.
		c.onGround = false
	}
	hitX, hitZ := !mgl64.FloatEqual(deltaX, vel[0]), !mgl64.FloatEqual(deltaZ, vel[2])
	c.collidedHorizontally = hitX || hitZ
	c.collidedVertically = !mgl64.FloatEqual(deltaY, vel[1])
	if hitX {
		vel[0] = 0
	}
	if c.collidedVertically {
		// The entity either hit the ground or hit the ceiling.
		if vel[1] < 0 {
			// The entity was going down, so we can assume it is now on the ground.
			c.onGround = true
		}
		vel[1] = 0
	}
	if hitZ {
		vel[2] = 0
	}
	if scratch != nil {
		entityBBoxPool.Put(scratch)
	}
	return mgl64.Vec3{deltaX, deltaY, deltaZ}, vel
}

// Only crowded sweeps borrow storage. Pool the pointer to avoid boxing a slice.
var entityBBoxPool = sync.Pool{
	New: func() any {
		boxes := make([]cube.BBox, 0, 16)
		return &boxes
	},
}

// entityBBoxsAround appends the living entity boxes around the swept box to buf.
func entityBBoxsAround(tx *world.Tx, self world.Entity, box cube.BBox, buf []cube.BBox) ([]cube.BBox, *[]cube.BBox) {
	if _, ok := self.(Living); !ok {
		return buf, nil
	}
	var overflow *[]cube.BBox
	expanded := box.Grow(0.5)
	for e := range tx.EntitiesWithin(expanded) {
		if e == self {
			continue
		}
		l, ok := e.(Living)
		if !ok || l.Dead() {
			continue
		}
		bb := e.H().Type().BBox(e).Translate(e.Position())
		if len(buf) < cap(buf) {
			buf = append(buf, bb)
			continue
		}
		if overflow == nil {
			overflow = entityBBoxPool.Get().(*[]cube.BBox)
			*overflow = append((*overflow)[:0], buf...)
		}
		*overflow = append(*overflow, bb)
	}
	if overflow != nil {
		return *overflow, overflow
	}
	return buf, nil
}
