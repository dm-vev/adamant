package entity

import (
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"math"
	"sync"
)

// MovementComputer is used to compute movement of an entity. When constructed, the Gravity of the entity
// the movement is computed for must be passed.
type MovementComputer struct {
	Gravity, Drag     float64
	DragBeforeGravity bool
	// DragAfterMovement applies gravity, moves and resolves collisions, then
	// damps the resulting velocity, as dropped items do on the client.
	DragAfterMovement bool
	NoBlockCollisions bool

	onGround             bool
	collidedHorizontally bool
	collidedVertically   bool
	CollideEntities      bool
	blockSource          world.BlockSource
	nativeCollisions     bool
	nativeMobMovement    bool
	nativeItemMovement   bool
	nativeLastDelta      mgl64.Vec3
	depenetrationBits    uint8
	skipMovement         bool
	nativeBox            cube.BBox32
	nativeBoxPosition    mgl64.Vec3
	nativeBoxSet         bool
	lastMovement         Movement
}

// Movement represents the movement of a world.Entity as a result of a call to MovementComputer.TickMovement. The
// resulting position and velocity can be obtained by calling Position and Velocity. These can be sent to viewers by
// calling Send.
type Movement struct {
	v []world.Viewer
	// releaseTx hands v back to the viewer pool of its world once sent.
	releaseTx            *world.Tx
	e                    world.Entity
	pos, vel, dpos, dvel mgl64.Vec3
	rot                  cube.Rotation
	onGround             bool
	rotChanged           bool
}

var velBroadcastPool = sync.Pool{
	New: func() any { return new(world.Broadcast) },
}

// Send sends the Movement to any viewers watching the entity at the time of the movement. If the position/velocity
// changes were negligible, nothing is sent. The movement of an Ent goes as its world.MoveTracker shows it.
func (m *Movement) Send() {
	if tracked, ok := m.e.(moveTracked); ok {
		m.sendTracked(tracked.moveTracker())
		m.releaseViewers()
		return
	}
	if len(m.v) == 0 {
		m.releaseViewers()
		return
	}
	posChanged := vecDeltaChanged(m.dpos, epsilon)
	velChanged := vecDeltaChanged(m.dvel, epsilon)

	var velB *world.Broadcast
	if velChanged {
		velB = velBroadcastPool.Get().(*world.Broadcast)
		*velB = world.Broadcast{}
	}
	for _, v := range m.v {
		if posChanged || m.rotChanged {
			v.ViewEntityMovement(m.e, m.pos, m.rot, m.onGround)
		}
		if velChanged {
			if bv, ok := v.(world.EntityBroadcastViewer); ok {
				bv.ViewEntityVelocityShared(m.e, m.vel, velB)
			} else {
				v.ViewEntityVelocity(m.e, m.vel)
			}
		}
	}
	if velB != nil {
		*velB = world.Broadcast{}
		velBroadcastPool.Put(velB)
	}
	m.releaseViewers()
}

// sendTracked shows the viewers the move a tracker makes of the movement,
// with moves the ticks of interval apart: the same move to each of them, or
// a teleport.
func (m *Movement) sendTracked(t *world.MoveTracker, interval int) {
	head := m.rot.Yaw()
	if h, ok := m.e.(interface{ HeadYaw() float64 }); ok {
		head = h.HeadYaw()
	}
	moving := vecDeltaChanged(m.dpos, epsilon) || m.rotChanged
	move, teleport := t.Move(m.pos, m.rot, head, m.vel, m.onGround, moving, interval)
	switch {
	case teleport:
		move = t.Absolute(m.pos, m.rot, head, m.onGround)
		fallthrough
	case move != nil:
		for _, v := range m.v {
			v.ViewEntityMove(m.e, move)
		}
		move.Shared = nil
	}
}

func (m *Movement) releaseViewers() {
	if m.releaseTx != nil {
		m.releaseTx.ReleaseViewers(m.v)
		m.releaseTx, m.v = nil, nil
	}
	m.e = nil
}

// Position returns the position as a result of the Movement as an mgl64.Vec3.
func (m *Movement) Position() mgl64.Vec3 {
	return m.pos
}

// Velocity returns the velocity after the Movement as an mgl64.Vec3.
func (m *Movement) Velocity() mgl64.Vec3 {
	return m.vel
}

// Rotation returns the rotation, yaw and pitch, of the entity after the Movement.
func (m *Movement) Rotation() cube.Rotation {
	return m.rot
}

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
			if f, ok := tx.Block(below).(interface{ Friction() float64 }); ok {
				friction = float32(f.Friction())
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

// zeroVec3 is a mgl64.Vec3 with zero values.
var zeroVec3 mgl64.Vec3

// epsilon is the epsilon used for thresholds for change used for change in position and velocity.
const epsilon = 0.001

// maxCollisionSpan caps the per-axis block span sampled during collision queries.
const maxCollisionSpan = 64

func isFiniteFloat(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func isFiniteVec3(v mgl64.Vec3) bool {
	return isFiniteFloat(v[0]) && isFiniteFloat(v[1]) && isFiniteFloat(v[2])
}

func vecDeltaChanged(v mgl64.Vec3, threshold float64) bool {
	if !isFiniteVec3(v) {
		return false
	}
	return !v.ApproxEqualThreshold(zeroVec3, threshold)
}

func clampCollisionAxis(lo, hi int) (int, int) {
	if hi <= lo {
		return lo, lo
	}
	if int64(hi)-int64(lo) > maxCollisionSpan {
		return lo, lo + maxCollisionSpan
	}
	return lo, hi
}

func rotationChanged(rot, prev cube.Rotation) bool {
	const rotationEpsilon = 0.01
	if math.Abs(rot.Yaw()-prev.Yaw()) > rotationEpsilon {
		return true
	}
	return math.Abs(rot.Pitch()-prev.Pitch()) > rotationEpsilon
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
		if f, ok := tx.Block(cube.PosFromVec3(pos).Side(cube.FaceDown)).(interface {
			Friction() float64
		}); ok {
			if c.nativeCollisions {
				friction = float64(float32(friction) * float32(f.Friction()))
			} else {
				friction *= f.Friction()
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
	var stackBlocks [32]cube.BBox
	var blocks []cube.BBox
	if !c.NoBlockCollisions {
		source := c.blockSource
		if source == nil {
			source = tx
		}
		blocks = blockBBoxsAround(source, entityBBox.Extend(vel), stackBlocks[:0])
	}
	var entities []cube.BBox
	if c.CollideEntities {
		entities = entityBBoxsAround(tx, e, entityBBox.Extend(vel))
	}

	if !mgl64.FloatEqualThreshold(deltaY, 0, epsilon) {
		// First we move the entity BBox on the Y axis.
		for _, blockBBox := range blocks {
			deltaY = entityBBox.YOffset(blockBBox, deltaY)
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
	c.collidedHorizontally = !mgl64.FloatEqual(deltaX, vel[0]) || !mgl64.FloatEqual(deltaZ, vel[2])
	c.collidedVertically = !mgl64.FloatEqual(deltaY, vel[1])
	if !mgl64.FloatEqual(deltaX, vel[0]) {
		vel[0] = 0
	}
	if !mgl64.FloatEqual(deltaY, vel[1]) {
		// The entity either hit the ground or hit the ceiling.
		if vel[1] < 0 {
			// The entity was going down, so we can assume it is now on the ground.
			c.onGround = true
		}
		vel[1] = 0
	}
	if !mgl64.FloatEqual(deltaZ, vel[2]) {
		vel[2] = 0
	}
	if c.CollideEntities {
		entityBBoxPool.Put(entities[:0]) //nolint:staticcheck // SA6002: boxing the slice costs 24 bytes, less than the boxes it reuses; pointers would change every caller of entityBBoxsAround.
	}
	return mgl64.Vec3{deltaX, deltaY, deltaZ}, vel
}

// blockBBoxsAround appends the collision boxes of all blocks around box to buf and returns the resulting slice.
func blockBBoxsAround(source world.BlockSource, box cube.BBox, buf []cube.BBox) []cube.BBox {
	grown := box.Grow(0.25)
	minV, maxV := grown.Min(), grown.Max()
	if !isFiniteVec3(minV) || !isFiniteVec3(maxV) {
		return buf
	}
	minX, minY, minZ := int(math.Floor(minV[0])), int(math.Floor(minV[1])), int(math.Floor(minV[2]))
	// The maximum bounds are exclusive: A block starting exactly at the box's
	// maximum cannot collide with it.
	maxX, maxY, maxZ := int(math.Ceil(maxV[0])), int(math.Ceil(maxV[1])), int(math.Ceil(maxV[2]))
	minX, maxX = clampCollisionAxis(minX, maxX)
	minY, maxY = clampCollisionAxis(minY, maxY)
	minZ, maxZ = clampCollisionAxis(minZ, maxZ)

	if tx, ok := source.(*world.Tx); ok {
		return blockBBoxsAroundTx(tx, minX, minY, minZ, maxX, maxY, maxZ, buf)
	}
	if rv, ok := source.(*world.ReadView); ok {
		return blockBBoxsAroundView(rv, minX, minY, minZ, maxX, maxY, maxZ, buf)
	}
	for y := minY; y < maxY; y++ {
		for x := minX; x < maxX; x++ {
			for z := minZ; z < maxZ; z++ {
				pos := cube.Pos{x, y, z}
				b := source.Block(pos)
				if _, isPortal := b.(block.Portal); isPortal {
					continue
				}
				boxes := b.Model().BBox(pos, source)
				if len(boxes) == 0 {
					continue
				}
				offset := mgl64.Vec3{float64(x), float64(y), float64(z)}
				for _, bb := range boxes {
					buf = append(buf, bb.Translate(offset))
				}
			}
		}
	}
	return buf
}

func blockBBoxsAroundTx(tx *world.Tx, minX, minY, minZ, maxX, maxY, maxZ int, buf []cube.BBox) []cube.BBox {
	reg := tx.World().BlockRegistry()
	rng := tx.Range()
	minY = max(minY, rng[0])
	maxY = min(maxY, rng[1]+1)
	minX, maxX = clampCollisionAxis(minX, maxX)
	minY, maxY = clampCollisionAxis(minY, maxY)
	minZ, maxZ = clampCollisionAxis(minZ, maxZ)
	for y := minY; y < maxY; y++ {
		fy := float64(y)
		for x := minX; x < maxX; x++ {
			fx := float64(x)
			for z := minZ; z < maxZ; z++ {
				pos := cube.Pos{x, y, z}
				rid, ok := tx.BlockRID(pos)
				if ok {
					flags := reg.BlockFlags(rid)
					if flags.EmptyCollision() {
						continue
					}
					if flags.FullCubeCollision() {
						fz := float64(z)
						buf = append(buf, cube.Box(fx, fy, fz, fx+1, fy+1, fz+1))
						continue
					}
				}
				b := tx.Block(pos)
				if !ok && !pos.OutOfBounds(rng) {
					// In a region phase, Block returns void air for unowned or unsettled
					// columns without loading them, so BlockRID remains false.
					// Treat those cells as solid so mobs cannot fall through missing columns.
					if _, nowLoaded := tx.BlockRID(pos); !nowLoaded {
						fz := float64(z)
						buf = append(buf, cube.Box(fx, fy, fz, fx+1, fy+1, fz+1))
						continue
					}
				}
				if _, isPortal := b.(block.Portal); isPortal {
					continue
				}
				boxes := b.Model().BBox(pos, tx)
				if len(boxes) == 0 {
					continue
				}
				offset := mgl64.Vec3{fx, fy, float64(z)}
				for _, bb := range boxes {
					buf = append(buf, bb.Translate(offset))
				}
			}
		}
	}
	return buf
}

func blockBBoxsAroundView(v *world.ReadView, minX, minY, minZ, maxX, maxY, maxZ int, buf []cube.BBox) []cube.BBox {
	reg := v.World().BlockRegistry()
	rng := v.Range()
	minY = max(minY, rng[0])
	maxY = min(maxY, rng[1]+1)
	minX, maxX = clampCollisionAxis(minX, maxX)
	minY, maxY = clampCollisionAxis(minY, maxY)
	minZ, maxZ = clampCollisionAxis(minZ, maxZ)
	for y := minY; y < maxY; y++ {
		fy := float64(y)
		for x := minX; x < maxX; x++ {
			fx := float64(x)
			for z := minZ; z < maxZ; z++ {
				pos := cube.Pos{x, y, z}
				rid, ok := v.BlockRID(pos)
				if !ok {
					continue
				}
				flags := reg.BlockFlags(rid)
				if flags.EmptyCollision() {
					continue
				}
				if flags.FullCubeCollision() {
					fz := float64(z)
					buf = append(buf, cube.Box(fx, fy, fz, fx+1, fy+1, fz+1))
					continue
				}
				b := v.Block(pos)
				if _, isPortal := b.(block.Portal); isPortal {
					continue
				}
				boxes := b.Model().BBox(pos, v)
				if len(boxes) == 0 {
					continue
				}
				offset := mgl64.Vec3{fx, fy, float64(z)}
				for _, bb := range boxes {
					buf = append(buf, bb.Translate(offset))
				}
			}
		}
	}
	return buf
}

// blockReader reads blocks and liquids: a world transaction, or the read
// view of a world during a parallel phase of its owner.
type blockReader interface {
	world.BlockSource
	World() *world.World
	BlockRID(pos cube.Pos) (uint32, bool)
	LiquidRID(pos cube.Pos) (uint32, bool)
	Liquid(pos cube.Pos) (world.Liquid, bool)
	MayContainLiquid(lo, hi cube.Pos) bool
}

var (
	_ blockReader = (*world.Tx)(nil)
	_ blockReader = (*world.ReadView)(nil)
)

// entityBBoxPool caches scratch slices used while expanding collision boxes around an entity during movement
// resolution when checking collisions with other living entities.
var entityBBoxPool = sync.Pool{
	New: func() any {
		return make([]cube.BBox, 0, 8)
	},
}

// entityBBoxsAround returns all entity bounding boxes around the entity passed, using the BBox passed to make a
// prediction of what entities need to have their BBox returned.
func entityBBoxsAround(tx *world.Tx, self world.Entity, box cube.BBox) []cube.BBox {
	if _, ok := self.(Living); !ok {
		return entityBBoxPool.Get().([]cube.BBox)[:0]
	}
	expanded := box.Grow(0.5)
	entityBBoxs := entityBBoxPool.Get().([]cube.BBox)
	entityBBoxs = entityBBoxs[:0]
	for e := range tx.EntitiesWithin(expanded) {
		if e == self {
			continue
		}
		l, ok := e.(Living)
		if !ok || l.Dead() {
			continue
		}
		entityBBoxs = append(entityBBoxs, e.H().Type().BBox(e).Translate(e.Position()))
	}
	return entityBBoxs
}
