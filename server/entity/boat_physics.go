package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

const (
	boatSeatOffset        = 1.02001
	boatRiderOffsetXWhen2 = 0.2
	boatPassengerOffsetX  = -0.6
	boatSinkingDepth      = 0.07
	boatSinkingSpeed      = 0.0005
	boatSinkingMaxSpeed   = 0.005
	boatGravity           = 0.04
	boatWaterDrag         = 0.9
)

// Tick ticks the boat behaviour.
func (b *boatBehaviour) Tick(e *Ent, tx *world.Tx) *Movement {
	prevPos, prevVel, prevRot := e.data.Pos, e.data.Vel, e.data.Rot
	if b.hasClientPrev {
		prevPos, prevVel, prevRot = b.clientPrevPos, b.clientPrevVel, b.clientPrevRot
		b.hasClientPrev = false
	}
	prevRowLeft, prevRowRight := b.rowTimeLeft, b.rowTimeRight
	if b.passengers[0] == nil {
		b.inputStrafe, b.inputForward = 0, 0
		b.clientControlled = false
		b.paddleLeft, b.paddleRight = false, false
	}
	if b.rollingAmplitude > 0 {
		b.rollingAmplitude--
	}

	if b.clientControlled {
		b.advanceClientPaddles(e)
		b.updatePassengers(e, tx)
		b.checkPassengersAlive(e, tx)
		if math.Abs(float64(b.rowTimeLeft-prevRowLeft)) > 1e-4 || math.Abs(float64(b.rowTimeRight-prevRowRight)) > 1e-4 {
			b.broadcastState(e, tx)
		}
		return vehicleMovement(b.mc, e, tx, prevPos, prevVel, prevRot)
	}

	pos, vel := e.data.Pos, e.data.Vel
	waterDiff := b.waterLevelDiff(e, tx)
	friction := b.groundFriction(tx, e)

	b.applyInput(e, &vel, friction)
	vel[0] *= friction
	vel[2] *= friction
	b.applyVerticalMotion(&vel, waterDiff)

	dPos, newVel := b.mc.checkCollision(tx, e, pos, vel)
	e.data.Pos = pos.Add(dPos)
	e.data.Vel = newVel
	if b.passengers[0] == nil {
		b.updateRotation(e)
	}
	b.updatePassengers(e, tx)
	b.checkPassengersAlive(e, tx)
	if math.Abs(float64(b.rowTimeLeft-prevRowLeft)) > 1e-4 || math.Abs(float64(b.rowTimeRight-prevRowRight)) > 1e-4 {
		b.broadcastState(e, tx)
	}

	return vehicleMovement(b.mc, e, tx, prevPos, prevVel, prevRot)
}

func (b *boatBehaviour) advanceClientPaddles(e *Ent) {
	speed := math.Hypot(e.data.Vel[0], e.data.Vel[2])
	animSpeed := float32(math.Max(0.01, math.Min(0.08, speed*0.05)))
	if b.paddleLeft {
		b.rowTimeLeft += animSpeed
	} else {
		b.rowTimeLeft = 0
	}
	if b.paddleRight {
		b.rowTimeRight += animSpeed
	} else {
		b.rowTimeRight = 0
	}
}

// Buoyant reports if the boat is buoyant.
func (b *boatBehaviour) Buoyant() bool {
	return true
}

// RowTimeLeft returns the left paddle animation timer metadata.
func (b *boatBehaviour) RowTimeLeft() float32 {
	return b.rowTimeLeft
}

// RowTimeRight returns the right paddle animation timer metadata.
func (b *boatBehaviour) RowTimeRight() float32 {
	return b.rowTimeRight
}

// PaddleLeft reports whether the left paddle is currently rowing.
func (b *boatBehaviour) PaddleLeft() bool {
	return b.paddleLeft
}

// PaddleRight reports whether the right paddle is currently rowing.
func (b *boatBehaviour) PaddleRight() bool {
	return b.paddleRight
}

// setPaddleState updates the left and right paddle states and broadcasts state
// changes to viewers.
func (b *boatBehaviour) setPaddleState(e *Ent, tx *world.Tx, left, right bool) {
	if b.paddleLeft == left && b.paddleRight == right {
		return
	}
	b.paddleLeft = left
	b.paddleRight = right
	if !left {
		b.rowTimeLeft = 0
	}
	if !right {
		b.rowTimeRight = 0
	}
	if tx != nil {
		b.broadcastState(e, tx)
	}
}

// clientMoveVehicle applies a client-driven vehicle position and rotation update
// after validating bounds, speed, chunk readiness, and solid block entry.
func (b *boatBehaviour) clientMoveVehicle(e *Ent, tx *world.Tx, pos mgl64.Vec3, rot cube.Rotation, onGround bool) (mgl64.Vec3, cube.Rotation, bool) {
	if !isFiniteVec3(pos) || !isFiniteFloat(rot.Yaw()) || !isFiniteFloat(rot.Pitch()) {
		return e.data.Pos, e.data.Rot, false
	}
	if math.Abs(pos[0]) > 3e7 || math.Abs(pos[2]) > 3e7 || math.Abs(pos[1]) > 2e7 {
		return e.data.Pos, e.data.Rot, false
	}
	if tx != nil {
		if w := tx.World(); w != nil && !w.WithinBorder(cube.PosFromVec3(pos)) {
			return e.data.Pos, e.data.Rot, false
		}
		if loaded, ready := tx.ChunkState(world.ChunkPosition(cube.PosFromVec3(pos))); loaded && !ready {
			return e.data.Pos, e.data.Rot, false
		}
	}
	delta := pos.Sub(e.data.Pos)
	if delta.LenSqr() > 100.0 {
		return e.data.Pos, e.data.Rot, false
	}
	if b.entersNewSolidBlock(tx, e.data.Pos, pos) {
		return e.data.Pos, e.data.Rot, false
	}
	if !b.hasClientPrev {
		b.clientPrevPos = e.data.Pos
		b.clientPrevVel = e.data.Vel
		b.clientPrevRot = e.data.Rot
		b.hasClientPrev = true
	}
	e.data.Pos = pos
	e.data.Vel = delta
	e.data.Rot = cube.Rotation{rot.Yaw(), 0}
	b.mc.onGround = onGround
	b.clientControlled = true
	if tx != nil {
		b.waterLevelDiff(e, tx)
		b.updatePassengers(e, tx)
	}
	return e.data.Pos, e.data.Rot, true
}

func (b *boatBehaviour) entersNewSolidBlock(tx *world.Tx, from, to mgl64.Vec3) bool {
	if tx == nil {
		return false
	}
	// Vanilla Java's AbstractBoat is 1.375 wide; deflating by 0.0625 matches
	// ServerGamePacketListenerImpl.handleMoveVehicle's noCollision check.
	shape := cube.Box(-0.6875, 0, -0.6875, 0.6875, 0.455, 0.6875).Grow(-0.0625)
	before := shape.Translate(from)
	after := shape.Translate(to)
	if after.Width() <= 0 || after.Height() <= 0 || after.Length() <= 0 {
		return false
	}
	low, high := cube.PosFromVec3(after.Min()), cube.PosFromVec3(after.Max())
	reg := tx.World().BlockRegistry()
	for x := low[0]; x <= high[0]; x++ {
		for y := low[1]; y <= high[1]; y++ {
			for z := low[2]; z <= high[2]; z++ {
				pos := cube.Pos{x, y, z}
				rid, loaded := tx.BlockRID(pos)
				if !loaded {
					continue
				}
				flags := reg.BlockFlags(rid)
				if flags.EmptyCollision() {
					continue
				}
				if flags.FullCubeCollision() {
					bb := cube.Box(float64(x), float64(y), float64(z), float64(x+1), float64(y+1), float64(z+1))
					if bb.IntersectsWith(after) && !bb.IntersectsWith(before) {
						return true
					}
					continue
				}
				blk, ok := tx.BlockLoaded(pos)
				if !ok {
					continue
				}
				if _, isLily := blk.(block.LilyPad); isLily {
					continue
				}
				for _, bb := range blk.Model().BBox(pos, tx) {
					wbb := bb.Translate(pos.Vec3())
					if wbb.IntersectsWith(after) && !wbb.IntersectsWith(before) {
						return true
					}
				}
			}
		}
	}
	return false
}

// SetVehicleInput updates the input used to control the boat.
func (b *boatBehaviour) SetVehicleInput(strafe, forward float64) {
	b.inputStrafe = strafe
	b.inputForward = forward
}

func (b *boatBehaviour) applyInput(e *Ent, vel *mgl64.Vec3, friction float64) {
	inputLeft := b.inputStrafe > 0.35
	inputRight := b.inputStrafe < -0.35
	inputUp := b.inputForward > 0.35
	inputDown := b.inputForward < -0.35

	delta := float32(1)
	if inputDown {
		delta = 0.1
	}
	if inputLeft {
		b.deltaRotation -= delta
	} else if inputRight {
		b.deltaRotation += delta
	}
	b.deltaRotation *= float32(friction)
	b.deltaRotation = float32(clamp(float64(b.deltaRotation), -5, 5))
	e.data.Rot = cube.Rotation{e.data.Rot.Yaw() + float64(b.deltaRotation), 0}

	speed := math.Sqrt(vel[0]*vel[0] + vel[2]*vel[2])
	animationSpeed := float32(math.Max(0.01, math.Min(0.08, speed*0.05)))
	b.paddleLeft = inputUp || inputDown || inputRight
	b.paddleRight = inputUp || inputDown || inputLeft
	switch {
	case inputUp:
		b.rowTimeLeft += animationSpeed
		b.rowTimeRight += animationSpeed
	case inputDown:
		b.rowTimeLeft -= animationSpeed
		b.rowTimeRight -= animationSpeed
	default:
		if !inputLeft {
			b.rowTimeLeft = 0
		}
		if !inputRight {
			b.rowTimeRight = 0
		}
	}

	acceleration := 0.0
	if inputRight != inputLeft && !inputUp && !inputDown {
		acceleration += 0.005
	}
	if inputUp {
		acceleration += 0.04
	} else if inputDown {
		acceleration -= 0.005
	}
	rad := (e.data.Rot.Yaw() - 90) * math.Pi / 180
	vel[0] += -math.Sin(rad) * acceleration
	vel[2] += math.Cos(rad) * acceleration
}

func (b *boatBehaviour) applyVerticalMotion(vel *mgl64.Vec3, waterDiff float64) {
	if !b.inWater {
		vel[1] -= boatGravity
		b.sinking = true
		return
	}
	if waterDiff > boatSinkingDepth && !b.sinking {
		b.sinking = true
	} else if waterDiff < -boatSinkingDepth && b.sinking {
		b.sinking = false
	}

	if waterDiff < -boatSinkingDepth {
		vel[1] = math.Min(0.05, vel[1]+0.005)
	} else if waterDiff < 0 || !b.sinking {
		if vel[1] > boatSinkingMaxSpeed {
			vel[1] = math.Max(vel[1]-0.02, boatSinkingMaxSpeed)
		} else {
			vel[1] += boatSinkingSpeed
		}
	}

	if waterDiff > boatSinkingDepth || b.sinking {
		switch {
		case waterDiff > 0.5:
			vel[1] -= boatGravity
		case vel[1] < -0.005:
			vel[1] = math.Min(-0.005, vel[1]+0.02)
		case vel[1]-boatSinkingSpeed >= -0.005:
			vel[1] -= boatSinkingSpeed
		}
	}
}

func (b *boatBehaviour) updateRotation(e *Ent) {
	horizontal := mgl64.Vec3{e.data.Vel[0], 0, e.data.Vel[2]}
	if horizontal.LenSqr() <= 1.0e-4 {
		return
	}
	yaw := math.Atan2(horizontal[2], horizontal[0])*180/math.Pi + 90
	e.data.Rot = cube.Rotation{yaw, 0}
}

func (b *boatBehaviour) updatePassengers(e *Ent, tx *world.Tx) {
	count := b.passengerCount()
	for i := 0; i < b.maxPassengers; i++ {
		h := b.passengers[i]
		if h == nil {
			continue
		}
		passenger, ok := h.Entity(tx)
		if !ok {
			b.passengers[i] = nil
			continue
		}
		offset := rotateBoatOffset(boatSeatVector(i, count), e.data.Rot.Yaw())
		target := e.data.Pos.Add(offset)
		if mover, ok := passenger.(interface {
			Move(deltaPos mgl64.Vec3, deltaYaw, deltaPitch float64)
			Position() mgl64.Vec3
		}); ok {
			mover.Move(target.Sub(mover.Position()), 0, 0)
		}
	}
}

func (b *boatBehaviour) waterLevelDiff(e *Ent, tx *world.Tx) float64 {
	box := e.H().Type().BBox(e).Translate(e.data.Pos)
	minV, maxV := box.Min(), box.Max()
	minX, minY, minZ := int(math.Floor(minV[0])), int(math.Floor(minV[1])), int(math.Floor(minV[2]))
	maxX, maxY, maxZ := int(math.Ceil(maxV[0])), int(math.Ceil(maxV[1])), int(math.Ceil(maxV[2]))

	maxEntityY := box.Min()[1] + boatNetworkOffset
	diffY := math.MaxFloat64
	found := false

	for x := minX; x <= maxX; x++ {
		for y := minY; y <= maxY; y++ {
			for z := minZ; z <= maxZ; z++ {
				liquid, ok := tx.Liquid(cube.Pos{x, y, z})
				if !ok || liquid.LiquidType() != "water" {
					continue
				}
				level := float64(y) + liquidSurfaceHeight(liquid)
				if d := maxEntityY - level; d < diffY {
					diffY = d
				}
				found = true
			}
		}
	}
	b.inWater = found
	if !found {
		return math.MaxFloat64
	}
	return diffY
}

func liquidSurfaceHeight(liquid world.Liquid) float64 {
	if liquid.LiquidFalling() {
		return 1
	}
	depth := liquid.LiquidDepth()
	if depth < 1 {
		depth = 1
	}
	if depth > 8 {
		depth = 8
	}
	return float64(depth) / 8
}

func (b *boatBehaviour) groundFriction(tx *world.Tx, e *Ent) float64 {
	if b.inWater {
		return boatWaterDrag
	}
	box := e.H().Type().BBox(e).Translate(e.data.Pos)
	min, max := box.Min(), box.Max()
	under := cube.Box(min[0], min[1]-0.001, min[2], max[0], min[1], max[2])
	friction, count := 0.0, 0
	for x := int(math.Floor(min[0])); x < int(math.Ceil(max[0])); x++ {
		for z := int(math.Floor(min[2])); z < int(math.Ceil(max[2])); z++ {
			pos := cube.Pos{x, int(math.Floor(min[1] - 0.001)), z}
			block := tx.Block(pos)
			supported := false
			for _, collision := range block.Model().BBox(pos, tx) {
				if collision.Translate(mgl64.Vec3{float64(x), float64(pos[1]), float64(z)}).IntersectsWith(under) {
					supported = true
					break
				}
			}
			if !supported {
				continue
			}
			value := 0.6
			if f, ok := block.(interface{ Friction() float64 }); ok {
				value = f.Friction()
			}
			friction += value
			count++
		}
	}
	if count == 0 {
		return 0.6
	}
	return friction / float64(count)
}

func boatSeatVector(seat, count int) mgl64.Vec3 {
	x := 0.0
	if count > 1 {
		if seat == 0 {
			x = boatRiderOffsetXWhen2
		} else {
			x = boatPassengerOffsetX
		}
	}
	return mgl64.Vec3{x, boatSeatOffset, 0}
}

func rotateBoatOffset(offset mgl64.Vec3, yaw float64) mgl64.Vec3 {
	rad := (yaw - 90) * math.Pi / 180
	sin, cos := math.Sin(rad), math.Cos(rad)
	x := offset[0]*cos - offset[2]*sin
	z := offset[0]*sin + offset[2]*cos
	return mgl64.Vec3{x, offset[1], z}
}

// SetVehicleInput updates the input used by the boat.
func (b *Boat) SetVehicleInput(strafe, forward float64) {
	if beh := b.base(); beh != nil {
		beh.SetVehicleInput(strafe, forward)
	}
}

// ClientMoveVehicle moves the boat to pos and rot as reported by its
// controlling passenger's client.
func (b *Boat) ClientMoveVehicle(tx *world.Tx, pos mgl64.Vec3, rot cube.Rotation, onGround bool) (mgl64.Vec3, cube.Rotation, bool) {
	if beh := b.base(); beh != nil {
		return beh.clientMoveVehicle(b.Ent, tx, pos, rot, onGround)
	}
	return b.Position(), b.Rotation(), false
}

// SetPaddleState updates the boat's paddle animation state.
func (b *Boat) SetPaddleState(tx *world.Tx, left, right bool) {
	if beh := b.base(); beh != nil {
		beh.setPaddleState(b.Ent, tx, left, right)
	}
}
