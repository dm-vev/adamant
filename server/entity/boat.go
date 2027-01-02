package entity

import (
	"math"
	"sync"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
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
	// boatNetworkOffset is the height of the origin of a Bedrock boat above
	// its feet, which the world format and the physics ported from BDS use.
	boatNetworkOffset = 0.375
)

// NewBoat creates a new boat entity with the variant passed.
func NewBoat(opts world.EntitySpawnOpts, variant int) *world.EntityHandle {
	conf := boatConf
	conf.Variant = variant
	return opts.New(entityBoatType, conf)
}

// NewChestBoat creates a new chest boat entity with the variant passed.
func NewChestBoat(opts world.EntitySpawnOpts, variant int) *world.EntityHandle {
	conf := chestBoatConf
	conf.Boat.Variant = variant
	return opts.New(entityChestBoatType, conf)
}

// BoatBehaviourConfig configures boat behaviour.
type boatBehaviourConfig struct {
	Variant       int
	MaxPassengers int
}

// Apply applies the configuration to the entity data.
func (conf boatBehaviourConfig) Apply(data *world.EntityData) {
	data.Data = conf.New()
}

// New creates a new boat behaviour.
func (conf boatBehaviourConfig) New() *boatBehaviour {
	if conf.MaxPassengers <= 0 {
		conf.MaxPassengers = 2
	}
	if conf.MaxPassengers > 2 {
		conf.MaxPassengers = 2
	}
	return &boatBehaviour{
		mc:               &MovementComputer{},
		variant:          int32(conf.Variant),
		maxPassengers:    conf.MaxPassengers,
		sinking:          true,
		rollingDirection: 1,
	}
}

// BoatBehaviour implements the behaviour for boats.
type boatBehaviour struct {
	mc *MovementComputer

	variant       int32
	maxPassengers int

	sinking bool
	inWater bool

	inputStrafe   float64
	inputForward  float64
	deltaRotation float32
	rowTimeLeft   float32
	rowTimeRight  float32
	paddleLeft    bool
	paddleRight   bool

	clientControlled bool
	clientPrevPos    mgl64.Vec3
	clientPrevVel    mgl64.Vec3
	clientPrevRot    cube.Rotation
	hasClientPrev    bool

	passengers [2]*world.EntityHandle

	rollingAmplitude int
	rollingDirection int
	damage           float64
}

// Base returns the base boat behaviour.
func (b *boatBehaviour) Base() *boatBehaviour {
	return b
}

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
		return b.newMovement(e, tx, prevPos, prevVel, prevRot)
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

	return b.newMovement(e, tx, prevPos, prevVel, prevRot)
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

// CanRideTarget reports if the boat can be ridden.
func (b *boatBehaviour) CanRideTarget() bool {
	return true
}

// RiderSeat returns the seat rider takes, as Bedrock's boat and chest boat
// seat riders: one rider sits centred, two sit front and back, and a chest
// boat seats its one rider in front of the chest. A bamboo raft seats riders
// higher.
func (b *boatBehaviour) RiderSeat(rider world.Entity) world.RiderSeat {
	y := -0.2
	if b.variant == boatVariantBamboo {
		y = 0.1
	}
	s := seat{pos: mgl64.Vec3{0, y, 0}, lock: 90, hasLock: true, rotate: -90, hasRotate: true}
	shared := b.maxPassengers == 1 || b.passengerCount() > 1
	if shared {
		s.pos[0] = 0.2
		if b.maxPassengers > 1 && b.seatIndex(rider.H()) == 1 {
			s.pos[0] = -0.6
		}
		if !boatTurnsRider(rider, b.maxPassengers > 1) {
			s.rotate = 0
		}
	}
	return s.riderSeat(rider)
}

// boatVariantBamboo is the boat variant of the bamboo raft.
const boatVariantBamboo = 7

// boatTurnedFamilies are the entities Bedrock's boats turn sideways in a
// shared seat: their type families appear in the seats' rotate_rider_by.
var boatTurnedFamilies = map[string]bool{
	"minecraft:player": true, "minecraft:blaze": true, "minecraft:creeper": true, "minecraft:enderman": true,
	"minecraft:pillager": true, "minecraft:vindicator": true, "minecraft:evocation_illager": true,
	"minecraft:magma_cube": true, "minecraft:piglin": true, "minecraft:piglin_brute": true,
	"minecraft:skeleton": true, "minecraft:stray": true, "minecraft:wither_skeleton": true, "minecraft:bogged": true,
	"minecraft:parched": true, "minecraft:slime": true, "minecraft:villager": true, "minecraft:villager_v2": true,
	"minecraft:wandering_trader": true, "minecraft:witch": true, "minecraft:zombie": true, "minecraft:husk": true,
	"minecraft:drowned": true, "minecraft:zombie_villager": true, "minecraft:zombie_villager_v2": true,
	"minecraft:zombie_pigman": true,
}

// boatTurnsRider reports whether a boat turns rider sideways in a shared
// seat. Only the boat, not the chest boat, turns happy ghasts.
func boatTurnsRider(rider world.Entity, boat bool) bool {
	id := rider.H().Type().EncodeEntity()
	return boatTurnedFamilies[id] || boat && id == "minecraft:happy_ghast"
}

// reseatPassengers gives every passenger the seat it now takes, after a
// passenger mounted or dismounted.
func (b *boatBehaviour) reseatPassengers(e *Ent, tx *world.Tx) {
	for _, h := range b.passengers[:b.maxPassengers] {
		if h == nil {
			continue
		}
		if passenger, ok := h.Entity(tx); ok {
			reseatRider(passenger, e)
		}
	}
}

// Variant returns the wood of the boat by Bedrock's number, which the world
// format saves and Bedrock clients are sent.
func (b *boatBehaviour) Variant() int32 {
	return b.variant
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

// Passenger returns the controlling passenger handle.
func (b *boatBehaviour) Passenger() *world.EntityHandle {
	return b.passengers[0]
}

// Mount mounts a passenger on the boat.
func (b *boatBehaviour) Mount(e *Ent, tx *world.Tx, passenger world.Entity) bool {
	if passenger == nil || b.Full() {
		return false
	}
	if b.waterLevelDiff(e, tx) < -0.2 {
		return false
	}
	if r, ok := passenger.(Rider); ok && r.Riding() != nil {
		return false
	}
	seat := b.firstEmptySeat()
	if seat < 0 {
		return false
	}
	b.passengers[seat] = passenger.H()
	if seat == 0 {
		b.clientControlled = false
	}
	if r, ok := passenger.(Rider); ok {
		seatRider(r, e)
	}
	b.reseatPassengers(e, tx)
	b.updatePassengers(e, tx)
	b.broadcastLink(e, tx, passenger.H(), b.linkTypeForSeat(seat), true)
	b.broadcastState(e, tx)
	b.broadcastPassengerState(tx, passenger.H())
	return true
}

// Dismount removes a passenger from the boat.
func (b *boatBehaviour) Dismount(e *Ent, tx *world.Tx, passenger world.Entity) {
	if passenger == nil {
		return
	}
	b.dismountHandle(e, tx, passenger.H())
}

// DismountAll dismounts all passengers from the boat.
func (b *boatBehaviour) DismountAll(e *Ent, tx *world.Tx) {
	for i := 0; i < b.maxPassengers; i++ {
		if h := b.passengers[i]; h != nil {
			b.dismountHandle(e, tx, h)
		}
	}
}

// RollingAmplitude returns the rolling amplitude metadata.
func (b *boatBehaviour) RollingAmplitude() int {
	return b.rollingAmplitude
}

// RollingDirection returns the rolling direction metadata.
func (b *boatBehaviour) RollingDirection() int {
	return b.rollingDirection
}

// Damage returns the accumulated boat damage metadata.
func (b *boatBehaviour) Damage() float64 {
	return b.damage
}

// Hurt applies damage and returns true if the boat should break.
func (b *boatBehaviour) Hurt(amount float64) bool {
	if b.rollingDirection == 0 {
		b.rollingDirection = 1
	}
	b.rollingDirection *= -1
	b.rollingAmplitude = 9
	b.damage += amount * 10
	return b.damage > 40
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
	if inputUp {
		b.rowTimeLeft += animationSpeed
		b.rowTimeRight += animationSpeed
	} else if inputDown {
		b.rowTimeLeft -= animationSpeed
		b.rowTimeRight -= animationSpeed
	} else {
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
		if waterDiff > 0.5 {
			vel[1] -= boatGravity
		} else if vel[1] < -0.005 {
			vel[1] = math.Min(-0.005, vel[1]+0.02)
		} else if vel[1]-boatSinkingSpeed >= -0.005 {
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

func (b *boatBehaviour) checkPassengersAlive(e *Ent, tx *world.Tx) {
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
		if l, ok := passenger.(Living); ok && l.Dead() {
			b.dismountHandle(e, tx, h)
		}
	}
}

func (b *boatBehaviour) dismountHandle(e *Ent, tx *world.Tx, passenger *world.EntityHandle) {
	seat := b.seatIndex(passenger)
	if seat < 0 {
		return
	}
	oldType := b.linkTypeForSeat(seat)
	b.passengers[seat] = nil
	if seat == 0 {
		b.clientControlled = false
		b.paddleLeft, b.paddleRight = false, false
		b.inputStrafe, b.inputForward = 0, 0
	}

	if ent, ok := passenger.Entity(tx); ok {
		if r, ok := ent.(Rider); ok {
			r.SetRiding(nil)
		}
	}
	b.broadcastLink(e, tx, passenger, oldType, false)

	if seat == 0 && b.maxPassengers > 1 && b.passengers[1] != nil {
		promoted := b.passengers[1]
		b.passengers[0] = promoted
		b.passengers[1] = nil
		b.broadcastLink(e, tx, promoted, LinkPassenger, false)
		b.broadcastLink(e, tx, promoted, LinkRider, true)
		b.broadcastPassengerState(tx, promoted)
	}

	b.reseatPassengers(e, tx)
	b.broadcastState(e, tx)
	b.broadcastPassengerState(tx, passenger)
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

func (b *boatBehaviour) passengerCount() int {
	count := 0
	for i := 0; i < b.maxPassengers; i++ {
		if b.passengers[i] != nil {
			count++
		}
	}
	return count
}

// Full reports if every seat of the boat is taken.
func (b *boatBehaviour) Full() bool {
	return b.passengerCount() >= b.maxPassengers
}

func (b *boatBehaviour) firstEmptySeat() int {
	for i := 0; i < b.maxPassengers; i++ {
		if b.passengers[i] == nil {
			return i
		}
	}
	return -1
}

func (b *boatBehaviour) seatIndex(handle *world.EntityHandle) int {
	if handle == nil {
		return -1
	}
	for i := 0; i < b.maxPassengers; i++ {
		if b.passengers[i] == handle {
			return i
		}
	}
	return -1
}

func (b *boatBehaviour) linkTypeForSeat(seat int) LinkType {
	if seat == 0 {
		return LinkRider
	}
	return LinkPassenger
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

func (b *boatBehaviour) broadcastLink(e *Ent, tx *world.Tx, passenger *world.EntityHandle, linkType LinkType, mounted bool) {
	viewers := tx.Viewers(e.data.Pos)
	for _, v := range viewers {
		if linkViewer, ok := v.(interface {
			ViewEntityLinkType(ridden, rider *world.EntityHandle, linkType LinkType, mounted bool)
		}); ok {
			linkViewer.ViewEntityLinkType(e.H(), passenger, linkType, mounted)
			continue
		}
		if linkViewer, ok := v.(interface {
			ViewEntityLink(ridden, rider *world.EntityHandle, mounted bool)
		}); ok {
			linkViewer.ViewEntityLink(e.H(), passenger, mounted)
		}
	}
	tx.ReleaseViewers(viewers)
}

func (b *boatBehaviour) broadcastState(e *Ent, tx *world.Tx) {
	world.BroadcastEntityState(tx, e)
}

func (b *boatBehaviour) broadcastPassengerState(tx *world.Tx, passenger *world.EntityHandle) {
	if passenger == nil {
		return
	}
	ent, ok := passenger.Entity(tx)
	if !ok {
		return
	}
	world.BroadcastEntityState(tx, ent)
}

func (b *boatBehaviour) newMovement(e *Ent, tx *world.Tx, prevPos, prevVel mgl64.Vec3, prevRot cube.Rotation) *Movement {
	viewers := tx.Viewers(prevPos)
	return &Movement{
		v:          viewers,
		releaseTx:  tx,
		e:          e,
		pos:        e.data.Pos,
		vel:        e.data.Vel,
		dpos:       e.data.Pos.Sub(prevPos),
		dvel:       e.data.Vel.Sub(prevVel),
		rot:        e.data.Rot,
		onGround:   b.mc.onGround,
		rotChanged: rotationChanged(e.data.Rot, prevRot),
	}
}

// Boat is the base boat entity.
type Boat struct {
	*Ent
}

// Only regular boats suppress the jump control of their riders.
func (*Boat) preventsRiderJump() bool      { return true }
func (*ChestBoat) preventsRiderJump() bool { return false }

func (b *Boat) base() *boatBehaviour {
	return boatBaseBehaviour(b.Behaviour())
}

// JavaEntityID returns the Java entity type of the boat, which names its wood
// like the boat item does.
func (b *Boat) CanonicalEntityID() string {
	id, _ := item.Boat{Variant: item.BoatVariantFromInt(int(b.base().Variant()))}.EncodeItem()
	return id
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

// ControlsVehicle reports if the passenger controls this boat.
func (b *Boat) ControlsVehicle(passenger world.Entity) bool {
	if passenger == nil {
		return false
	}
	beh := b.base()
	if beh == nil || beh.passengers[0] == nil {
		return false
	}
	return beh.passengers[0] == passenger.H()
}

// Interact handles interaction with the boat.
func (b *Boat) Interact(tx *world.Tx, user item.User, _ *item.UseContext) bool {
	return b.Mount(tx, user)
}

// Mount adds passenger to the boat if a seat is free.
func (b *Boat) Mount(tx *world.Tx, passenger world.Entity) bool {
	if beh := b.base(); beh != nil {
		return beh.Mount(b.Ent, tx, passenger)
	}
	return false
}

// Dismount dismounts a passenger from the boat.
func (b *Boat) Dismount(tx *world.Tx, passenger world.Entity) {
	if beh := b.base(); beh != nil {
		beh.Dismount(b.Ent, tx, passenger)
	}
}

// Destroy destroys the boat.
func (b *Boat) Destroy(tx *world.Tx, src world.DamageSource, causer world.Entity) bool {
	beh := b.base()
	if beh == nil {
		_ = b.CloseIn(tx)
		return true
	}
	damage := minecartDamageFromSource(src, causer)
	if damage >= 40 || beh.Hurt(damage) {
		beh.DismountAll(b.Ent, tx)
		if canDropMinecart(causer, tx.World()) {
			stack := item.NewStack(item.Boat{Variant: item.BoatVariantFromInt(int(beh.variant))}, 1)
			tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: b.Position()}, stack))
		}
		_ = b.CloseIn(tx)
		return true
	}
	beh.broadcastState(b.Ent, tx)
	return true
}

// Links returns the active links for the boat.
func (b *Boat) Links() []Link {
	beh := b.base()
	if beh == nil {
		return nil
	}
	links := make([]Link, 0, beh.maxPassengers)
	if beh.passengers[0] != nil {
		links = append(links, Link{Ridden: b.H(), Rider: beh.passengers[0], Type: LinkRider, RiderInitiated: true})
	}
	if beh.maxPassengers > 1 && beh.passengers[1] != nil {
		links = append(links, Link{Ridden: b.H(), Rider: beh.passengers[1], Type: LinkPassenger, RiderInitiated: true})
	}
	return links
}

func boatBaseBehaviour(data any) *boatBehaviour {
	switch b := data.(type) {
	case *boatBehaviour:
		return b
	case interface{ base() *boatBehaviour }:
		return b.base()
	default:
		return nil
	}
}

// BoatType is a world.EntityType implementation for boats.
var entityBoatType boatType

type boatType struct{}

func (boatType) Open(tx *world.Tx, handle *world.EntityHandle, data *world.EntityData) world.Entity {
	return &Boat{Ent: &Ent{tx: tx, handle: handle, data: data}}
}

func (boatType) EncodeEntity() string   { return "minecraft:boat" }
func (boatType) NetworkOffset() float64 { return boatNetworkOffset }
func (boatType) BBox(world.Entity) cube.BBox {
	return cube.Box(-0.7, 0, -0.7, 0.7, 0.455, 0.7)
}

func (boatType) DecodeNBT(m map[string]any, data *world.EntityData) {
	conf := boatConf
	beh := conf.New()
	if v, ok := m["Variant"]; ok {
		beh.variant = readNBTInt(v)
	}
	data.Data = beh
}

func (boatType) EncodeNBT(data *world.EntityData) map[string]any {
	b := boatBaseBehaviour(data.Data)
	if b == nil {
		return map[string]any{}
	}
	return map[string]any{"Variant": b.variant}
}

var boatConf = boatBehaviourConfig{MaxPassengers: 2}

// ChestBoatBehaviourConfig configures chest boat behaviour.
type chestBoatBehaviourConfig struct {
	Boat boatBehaviourConfig
	Size int
}

// Apply applies the configuration to the entity data.
func (conf chestBoatBehaviourConfig) Apply(data *world.EntityData) {
	data.Data = conf.New()
}

// New creates a new chest boat behaviour.
func (conf chestBoatBehaviourConfig) New() *ChestBoatBehaviour {
	if conf.Size <= 0 {
		conf.Size = 27
	}
	conf.Boat.MaxPassengers = 1
	base := conf.Boat.New()
	b := &ChestBoatBehaviour{
		boatBehaviour: base,
		containerSize: int32(conf.Size),
		viewerMu:      new(sync.RWMutex),
		viewers:       make(map[block.ContainerViewer]struct{}, 1),
	}
	b.inv = inventory.New(conf.Size, func(slot int, _, after item.Stack) {
		b.viewerMu.RLock()
		defer b.viewerMu.RUnlock()
		for viewer := range b.viewers {
			viewer.ViewSlotChange(slot, after)
		}
	})
	return b
}

// ChestBoatBehaviour implements behaviour for chest boats.
type ChestBoatBehaviour struct {
	*boatBehaviour

	inv *inventory.Inventory

	viewerMu *sync.RWMutex
	viewers  map[block.ContainerViewer]struct{}

	containerSize int32
}

// Base returns the base boat behaviour.
func (b *ChestBoatBehaviour) base() *boatBehaviour {
	return b.boatBehaviour
}

// Inventory returns the chest boat inventory.
func (b *ChestBoatBehaviour) Inventory() *inventory.Inventory {
	return b.inv
}

// ContainerKind returns ContainerChestBoat, the kind of container the chest
// of a chest boat is.
func (b *ChestBoatBehaviour) ContainerKind() ContainerKind {
	return ContainerChestBoat
}

// ContainerSize returns the container size metadata value.
func (b *ChestBoatBehaviour) ContainerSize() int32 {
	return b.containerSize
}

// ContainerStrengthModifier returns the container strength metadata value.
func (b *ChestBoatBehaviour) ContainerStrengthModifier() int32 {
	return 0
}

// AddViewer adds an inventory viewer.
func (b *ChestBoatBehaviour) AddViewer(v block.ContainerViewer) {
	b.viewerMu.Lock()
	b.viewers[v] = struct{}{}
	b.viewerMu.Unlock()
}

// RemoveViewer removes an inventory viewer.
func (b *ChestBoatBehaviour) RemoveViewer(v block.ContainerViewer) {
	b.viewerMu.Lock()
	delete(b.viewers, v)
	b.viewerMu.Unlock()
}

// ChestBoat is a chest boat entity.
type ChestBoat struct {
	*Boat
}

func (b *ChestBoat) chest() *ChestBoatBehaviour {
	if beh, ok := b.Behaviour().(*ChestBoatBehaviour); ok {
		return beh
	}
	return nil
}

// JavaEntityID returns the Java entity type of the chest boat, which names its
// wood like the chest boat item does.
func (b *ChestBoat) CanonicalEntityID() string {
	id, _ := item.ChestBoat{Variant: item.BoatVariantFromInt(int(b.base().Variant()))}.EncodeItem()
	return id
}

// Interact handles interaction with a chest boat.
func (b *ChestBoat) Interact(tx *world.Tx, user item.User, ctx *item.UseContext) bool {
	beh := b.chest()
	if beh == nil {
		return false
	}
	if sneaking, ok := user.(interface{ Sneaking() bool }); ok && sneaking.Sneaking() {
		if opener, ok := user.(ContainerOpener); ok {
			opener.OpenEntityContainer(b, beh.Inventory(), beh.ContainerKind(), tx)
			return true
		}
		return false
	}
	return b.Boat.Interact(tx, user, ctx)
}

// Destroy destroys the chest boat.
func (b *ChestBoat) Destroy(tx *world.Tx, src world.DamageSource, causer world.Entity) bool {
	beh := b.chest()
	if beh == nil {
		_ = b.CloseIn(tx)
		return true
	}
	damage := minecartDamageFromSource(src, causer)
	if damage >= 40 || beh.Hurt(damage) {
		for _, stack := range beh.inv.Clear() {
			if stack.Empty() {
				continue
			}
			tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: b.Position()}, stack))
		}
		beh.DismountAll(b.Ent, tx)
		if canDropMinecart(causer, tx.World()) {
			stack := item.NewStack(item.ChestBoat{Variant: item.BoatVariantFromInt(int(beh.variant))}, 1)
			tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: b.Position()}, stack))
		}
		_ = b.CloseIn(tx)
		return true
	}
	beh.broadcastState(b.Ent, tx)
	return true
}

// AddViewer adds an inventory viewer for the chest boat.
func (b *ChestBoat) AddViewer(v block.ContainerViewer) {
	if beh := b.chest(); beh != nil {
		beh.AddViewer(v)
	}
}

// RemoveViewer removes an inventory viewer for the chest boat.
func (b *ChestBoat) RemoveViewer(v block.ContainerViewer) {
	if beh := b.chest(); beh != nil {
		beh.RemoveViewer(v)
	}
}

// ChestBoatType is a world.EntityType implementation for chest boats.
var entityChestBoatType chestBoatType

type chestBoatType struct{}

func (chestBoatType) Open(tx *world.Tx, handle *world.EntityHandle, data *world.EntityData) world.Entity {
	return &ChestBoat{Boat: &Boat{Ent: &Ent{tx: tx, handle: handle, data: data}}}
}

func (chestBoatType) EncodeEntity() string   { return "minecraft:chest_boat" }
func (chestBoatType) NetworkOffset() float64 { return boatNetworkOffset }
func (chestBoatType) BBox(world.Entity) cube.BBox {
	return cube.Box(-0.7, 0, -0.7, 0.7, 0.455, 0.7)
}

func (chestBoatType) DecodeNBT(m map[string]any, data *world.EntityData) {
	conf := chestBoatConf
	beh := conf.New()
	if v, ok := m["Variant"]; ok {
		beh.variant = readNBTInt(v)
	}
	nbtconv.InvFromNBT(beh.inv, nbtconv.Slice(m, "Items"), m)
	data.Data = beh
}

func (chestBoatType) EncodeNBT(data *world.EntityData) map[string]any {
	beh, ok := data.Data.(*ChestBoatBehaviour)
	if !ok {
		return map[string]any{}
	}
	return map[string]any{
		"Variant": beh.variant,
		"Items":   nbtconv.InvToNBT(beh.inv),
	}
}

var chestBoatConf = chestBoatBehaviourConfig{
	Boat: boatBehaviourConfig{MaxPassengers: 1},
	Size: 27,
}
