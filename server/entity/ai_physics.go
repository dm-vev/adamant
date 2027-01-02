package entity

import (
	"math"
	"sync"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/block/model"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// mobAIBehaviour is implemented by the behaviours of mobs driven by a MobAI.
type mobAIBehaviour interface {
	mobAI() *MobAI
}

// mobAI returns the MobAI of the entity and the entity itself, if its
// behaviour has one.
func (e *Ent) mobAI() (*MobAI, *Ent) {
	if b, ok := e.data.Data.(mobAIBehaviour); ok {
		return b.mobAI(), e
	}
	return nil, e
}

// MobAI returns the MobAI driving the entity, or nil if its behaviour has none.
func (e *Ent) MobAI() *MobAI {
	if e == nil || e.data == nil || e.data.Data == nil {
		return nil
	}
	ai, _ := e.mobAI()
	return ai
}

// mobMotion is the part of a mob's movement that Ent needs outside Tick.
// The behaviour still supplies the concrete AI for the public MobAI method.
type mobMotion interface {
	prepareMovement(tx *world.Tx)
	prefetch(e *Ent, self world.Entity, v *world.ReadView)
	teleported(pos mgl64.Vec3)
	headRotation() (yaw float64, started bool)
}

func (e *Ent) mobMotion() mobMotion {
	if ai, _ := e.mobAI(); ai != nil {
		return ai
	}
	return nil
}

// HeadYaw returns the yaw of the head of the entity, which is that of its
// body unless a MobAI turns it.
func (e *Ent) HeadYaw() float64 {
	if motion := e.mobMotion(); motion != nil {
		if yaw, started := motion.headRotation(); started {
			return yaw
		}
	}
	return e.data.Rot.Yaw()
}

// moveTracked is an entity whose movement its viewers are shown by a
// world.MoveTracker, as BDS shows that of an actor.
type moveTracked interface {
	moveTracker() (t *world.MoveTracker, interval int)
}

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
				boxes := blockCollisionBoxes(source.Block(pos), pos, source)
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

// These models depend only on their encoded state. Build their local boxes
// once, in model order. The sweep translates copies, never the shared boxes.
var stairBoxes = func() map[model.Stair][]cube.BBox {
	boxes := make(map[model.Stair][]cube.BBox)
	for _, facing := range cube.Directions() {
		for corner := model.StairCornerNone; corner <= model.StairCornerOuterRight; corner++ {
			for _, upsideDown := range []bool{false, true} {
				stair := model.Stair{Facing: facing, Corner: corner, UpsideDown: upsideDown}
				boxes[stair] = stair.BBox(cube.Pos{}, nil)
			}
		}
	}
	return boxes
}()

var woodFenceBoxes = func() map[model.Fence][]cube.BBox {
	boxes := make(map[model.Fence][]cube.BBox)
	for mask := range 16 {
		fence := model.Fence{Wood: true, North: mask&1 != 0, East: mask&2 != 0, South: mask&4 != 0, West: mask&8 != 0}
		boxes[fence] = fence.BBox(cube.Pos{}, nil)
	}
	return boxes
}()

// blockCollisionBoxes keeps simple models concrete and uses the original
// model lookup for dynamic shapes and unknown stair states.
func blockCollisionBoxes(b world.Block, pos cube.Pos, source world.BlockSource) []cube.BBox {
	switch v := b.(type) {
	case block.Portal:
		return nil
	case block.Slab:
		return v.Model().BBox(pos, source)
	case block.Carpet:
		return v.Model().BBox(pos, source)
	case block.Stairs:
		if boxes := stairBoxes[v.Model().(model.Stair)]; boxes != nil {
			return boxes
		}
	case block.WoodFence:
		return woodFenceBoxes[v.Model().(model.Fence)]
	}
	return b.Model().BBox(pos, source)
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
				b, loaded := tx.BlockLoaded(pos)
				if !loaded {
					continue
				}
				boxes := blockCollisionBoxes(b, pos, tx)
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
				boxes := blockCollisionBoxes(v.Block(pos), pos, v)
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
