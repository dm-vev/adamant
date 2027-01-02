package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// Tick ticks the minecart behaviour.
func (b *minecartBehaviour) Tick(e *Ent, tx *world.Tx) *Movement {
	prevPos, prevVel, prevRot := e.data.Pos, e.data.Vel, e.data.Rot
	if b.activatorPending {
		b.activatorPending = false
		if activator, ok := e.Behaviour().(interface{ Activate(*Ent, *world.Tx, bool) }); ok {
			activator.Activate(e, tx, b.activatorPowered)
		}
	}
	if b.rollingAmplitude > 0 {
		b.rollingAmplitude--
	}

	pos, vel := minecartCentre(e.data.Pos), minecartVec32(e.data.Vel)
	vel[1] = float64(float32(vel[1]) - float32(0.04))

	x, y, z := int(math.Floor(pos[0])), int(math.Floor(pos[1])), int(math.Floor(pos[2]))
	if isRailAt(tx, cube.Pos{x, y - 1, z}) {
		y--
	}
	railPos := cube.Pos{x, y, z}
	rail := tx.Block(railPos)

	if block.IsRail(rail) {
		b.applyNaturalSlowdown(e, &vel)
		pos, vel = b.moveOnRails(e, tx, railPos, rail, pos, vel)
	} else {
		pos, vel = b.moveDerailed(e, tx, pos, vel)
	}

	e.data.Pos, e.data.Vel = minecartFeet(pos), vel
	b.updateRotation(e, prevPos)
	b.updatePassenger(e, tx)
	b.checkPassengerAlive(e, tx)
	b.handleCollisions(e, tx)

	return vehicleMovement(b.mc, e, tx, prevPos, prevVel, prevRot)
}

func (b *minecartBehaviour) updateRotation(e *Ent, prevPos mgl64.Vec3) {
	diffX := prevPos[0] - e.data.Pos[0]
	diffZ := prevPos[2] - e.data.Pos[2]
	yaw := e.data.Rot.Yaw()
	if diffX*diffX+diffZ*diffZ > 0.001 {
		yaw = math.Atan2(diffZ, diffX) * 180 / math.Pi
	}
	if yaw < 0 {
		yaw -= yaw - yaw
	}
	e.data.Rot = cube.Rotation{yaw, 0}
}

func (b *minecartBehaviour) handleCollisions(e *Ent, tx *world.Tx) {
	box := e.H().Type().BBox(e).Translate(e.data.Pos)
	search := box.Grow(1.0)
	collision := box.Grow(0.1)
	for other := range tx.EntitiesWithin(search) {
		if other.H() == e.H() {
			continue
		}
		if b.passenger != nil && other.H() == b.passenger {
			continue
		}
		if r, ok := other.(Rider); ok && r.Riding() == e.H() {
			continue
		}
		otherBox := other.H().Type().BBox(other).Translate(other.Position())
		if !collision.IntersectsWith(otherBox) {
			continue
		}
		b.applyEntityCollision(e, other)
	}
}

func (b *minecartBehaviour) applyEntityCollision(e *Ent, other world.Entity) {
	if gm, ok := other.(interface{ GameMode() world.GameMode }); ok && !gm.GameMode().HasCollision() {
		return
	}
	if isMinecartEntity(other) {
		otherCart, ok := other.(interface {
			Velocity() mgl64.Vec3
			SetVelocity(v mgl64.Vec3)
		})
		if ok {
			b.applyMinecartCollision(e, other, otherCart)
			return
		}
	}
	motiveX := other.Position()[0] - e.data.Pos[0]
	motiveZ := other.Position()[2] - e.data.Pos[2]
	square := motiveX*motiveX + motiveZ*motiveZ
	if square < 1.0e-4 {
		return
	}
	square = math.Sqrt(square)
	motiveX /= square
	motiveZ /= square
	next := 1.0 / square
	if next > 1.0 {
		next = 1.0
	}
	motiveX *= next
	motiveZ *= next
	motiveX *= 0.1
	motiveZ *= 0.1
	motiveX *= 0.5
	motiveZ *= 0.5

	e.data.Vel[0] -= motiveX
	e.data.Vel[2] -= motiveZ
}

func (b *minecartBehaviour) applyMinecartCollision(e *Ent, other world.Entity, otherCart interface {
	Velocity() mgl64.Vec3
	SetVelocity(v mgl64.Vec3)
}) {
	motiveX := other.Position()[0] - e.data.Pos[0]
	motiveZ := other.Position()[2] - e.data.Pos[2]
	square := motiveX*motiveX + motiveZ*motiveZ
	if square < 1.0e-4 {
		return
	}
	square = math.Sqrt(square)
	motiveX /= square
	motiveZ /= square
	next := 1.0 / square
	if next > 1.0 {
		next = 1.0
	}
	motiveX *= next
	motiveZ *= next
	motiveX *= 0.1
	motiveZ *= 0.1
	motiveX *= 0.5
	motiveZ *= 0.5

	vector := mgl64.Vec3{motiveX, 0, motiveZ}
	if vector.LenSqr() < 1e-12 {
		return
	}
	vector = vector.Normalize()
	yaw := e.data.Rot.Yaw() * math.Pi / 180
	if math.IsNaN(yaw) || math.IsInf(yaw, 0) {
		return
	}
	vec := mgl64.Vec3{math.Cos(yaw), 0, math.Sin(yaw)}.Normalize()
	densityXZ := math.Abs(vector.Dot(vec))
	if math.IsNaN(densityXZ) || densityXZ < 0.8 {
		return
	}
	otherVel := otherCart.Velocity()
	motX := otherVel[0] + e.data.Vel[0]
	motZ := otherVel[2] + e.data.Vel[2]

	otherType := minecartEntityTypeID(other.H().Type().EncodeEntity())
	selfType := minecartEntityTypeID(e.H().Type().EncodeEntity())
	if otherType == 2 && selfType != 2 {
		e.data.Vel[0] *= 0.2
		e.data.Vel[2] *= 0.2
		e.data.Vel[0] += otherVel[0] - motiveX
		e.data.Vel[2] += otherVel[2] - motiveZ

		otherVel[0] *= 0.95
		otherVel[2] *= 0.95
		otherCart.SetVelocity(otherVel)
		return
	}
	if otherType != 2 && selfType == 2 {
		otherVel[0] *= 0.2
		otherVel[2] *= 0.2
		otherVel[0] += e.data.Vel[0] + motiveX
		otherVel[2] += e.data.Vel[2] + motiveZ
		otherCart.SetVelocity(otherVel)

		e.data.Vel[0] *= 0.95
		e.data.Vel[2] *= 0.95
		return
	}

	motX /= 2
	motZ /= 2

	e.data.Vel[0] *= 0.2
	e.data.Vel[2] *= 0.2
	e.data.Vel[0] += motX - motiveX
	e.data.Vel[2] += motZ - motiveZ

	otherVel[0] *= 0.2
	otherVel[2] *= 0.2
	otherVel[0] += motX + motiveX
	otherVel[2] += motZ + motiveZ
	otherCart.SetVelocity(otherVel)
}

func isMinecartEntity(e world.Entity) bool {
	return minecartEntityTypeID(e.H().Type().EncodeEntity()) != -1
}

func minecartEntityTypeID(entityID string) int {
	switch entityID {
	case "minecraft:minecart":
		return 0
	case "minecraft:chest_minecart":
		return 1
	case "minecraft:furnace_minecart":
		return 2
	case "minecraft:tnt_minecart":
		return 3
	case "minecraft:hopper_minecart":
		return 5
	default:
		return -1
	}
}

// vehicleMovement uses the boat or minecart's own movement buffer. Ent.Tick
// releases it before the next tick. If a caller still has a pending movement,
// keep its viewer slice and position intact until it is sent.
func vehicleMovement(mc *MovementComputer, e *Ent, tx *world.Tx, prevPos, prevVel mgl64.Vec3, prevRot cube.Rotation) *Movement {
	m := &mc.lastMovement
	if m.releaseTx != nil {
		m = new(Movement)
	}
	*m = Movement{
		v:          tx.Viewers(prevPos),
		releaseTx:  tx,
		e:          e,
		pos:        e.data.Pos,
		vel:        e.data.Vel,
		dpos:       e.data.Pos.Sub(prevPos),
		dvel:       e.data.Vel.Sub(prevVel),
		rot:        e.data.Rot,
		onGround:   mc.onGround,
		rotChanged: rotationChanged(e.data.Rot, prevRot),
	}
	return m
}

func isRailAt(tx *world.Tx, pos cube.Pos) bool {
	return block.IsRail(tx.Block(pos))
}

func clamp(v, min, max float64) float64 {
	if v < min {
		return min
	}
	if v > max {
		return max
	}
	return v
}
