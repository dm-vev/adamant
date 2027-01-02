package entity

import (
	"fmt"
	"math"
	"slices"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl32"
	"github.com/go-gl/mathgl/mgl64"
)

// moveSelf ports Entity.move for a mob moving itself: it collides with blocks,
// steps up onto blocks as high as its step height and is slowed by the
// block it walks on.
func (ai *MobAI) moveSelf(m *Mob, delta mgl64.Vec3) {
	if ai.NoPhysics {
		m.data.Pos = m.data.Pos.Add(delta)
		ai.collidedHorizontally, ai.collidedVertically, ai.onGround = false, false, false
		return
	}
	movement := ai.collide(m, delta)
	if movement.LenSqr() > 1e-7 || delta.LenSqr()-movement.LenSqr() < 1e-7 {
		m.data.Pos = m.data.Pos.Add(movement)
	}
	xCollision := !floatEqual(delta[0], movement[0])
	zCollision := !floatEqual(delta[2], movement[2])
	ai.collidedHorizontally = xCollision || zCollision
	movedVertically := math.Abs(delta[1]) > 0
	if movedVertically {
		ai.collidedVertically = delta[1] != movement[1]
		ai.collidedBelow = ai.collidedVertically && delta[1] < 0
		ai.onGround = ai.collidedBelow
	} else {
		ai.collidedVertically = false
		ai.collidedBelow = false
		if ai.onGround && (delta[0] != 0 || delta[2] != 0) {
			ai.onGround = ai.hasGroundSupport(m)
		}
	}
	if movedVertically && ai.collidedVertically || ai.collidedHorizontally {
		ai.restituteMovement(m, xCollision, zCollision, movement)
	}
	v := m.data.Vel
	factor := blockSpeedFactor(m)
	v[0], v[2] = v[0]*factor, v[2]*factor
	m.data.Vel = v
}

// filterPortalBoxes excludes collision boxes belonging to block.Portal so
// prefetched collision slices match blockBBoxsAround.
func filterPortalBoxes(tx *world.Tx, boxes []cube.BBox) []cube.BBox {
	reg := tx.World().BlockRegistry()
	var out []cube.BBox
	for i, bb := range boxes {
		pos := cube.PosFromVec3(bb.Min())
		if rid, ok := tx.BlockRID(pos); ok {
			flags := reg.BlockFlags(rid)
			if !flags.FullCubeCollision() && !flags.EmptyCollision() {
				if _, isPortal := tx.Block(pos).(block.Portal); isPortal {
					if out == nil {
						out = make([]cube.BBox, i, len(boxes)-1)
						copy(out, boxes[:i])
					}
					continue
				}
			}
		}
		if out != nil {
			out = append(out, bb)
		}
	}
	if out != nil {
		return out
	}
	return boxes
}

// hasGroundSupport reports whether a collision box (or walkable fluid surface)
// sits directly beneath the mob when it moves horizontally with zero Y delta.
func (ai *MobAI) hasGroundSupport(m *Mob) bool {
	box := m.BBox()
	support := box.Extend(mgl64.Vec3{0, -0.01})
	var stackBoxes [8]cube.BBox
	colliders, ok := ai.pre.collisions.boxesAround(m.tx, support, stackBoxes[:0])
	if !ok {
		colliders = blockBBoxsAround(m.tx, support, stackBoxes[:0])
	} else {
		colliders = filterPortalBoxes(m.tx, colliders)
	}
	if ai.hasCap(m, mobCapFluidStander) {
		colliders = fluidSurfaces(m, support, colliders)
	}
	for _, bb := range colliders {
		if box.YOffset(bb, -0.01) > -0.01 {
			return true
		}
	}
	return false
}

// restituteMovement ports Entity.restituteMovementAfterCollisions: a mob
// keeps as much of its speed against what it ran into as its bounciness,
// and falling onto a bouncy block, such as slime or a bed, as much as the
// bouncier of the two, less the gravity and drag of the part of the tick it
// moved for.
func (ai *MobAI) restituteMovement(m *Mob, xCollision, zCollision bool, movement mgl64.Vec3) {
	restitution := ai.Bounciness
	cur := m.data.Vel
	after := cur
	if xCollision {
		after[0] = -cur[0] * restitution
	}
	if zCollision {
		after[2] = -cur[2] * restitution
	}
	if ai.collidedVertically {
		gravity := ai.effectiveGravity(m)
		if ai.collidedBelow {
			if -cur[1] <= gravity {
				restitution = 0
			} else {
				effectPos := cube.PosFromVec3(m.data.Pos.Sub(mgl64.Vec3{0, .2}))
				if rid, ok := m.tx.BlockRID(effectPos); ok && m.tx.World().BlockRegistry().BlockFlags(rid).IsHoneyBlock() {
					restitution = 0
				} else {
					effect := m.tx.Block(effectPos)
					if _, honey := effect.(block.HoneyBlock); honey {
						restitution = 0
					} else {
						restitution = math.Max(restitution, blockBounceRestitution(effect))
					}
				}
			}
		}
		gravityCompensation, drag := 0.0, 1.0
		if restitution > 0 {
			portion := movement[1] / cur[1]
			gravityCompensation = portion * gravity
			drag = 1 + (ai.airDrag(m)-1)*portion
		}
		after[1] = (gravityCompensation - cur[1]) * drag * restitution
	}
	m.data.Vel = after
}

// blockBounceRestitution ports Block.getBounceRestitution: slime bounces a
// mob back as fast as it fell, beds and shelf mushrooms three quarters.
func blockBounceRestitution(b world.Block) float64 {
	switch b.(type) {
	case block.Slime:
		return 1
	case block.Bed, block.ShelfMushroom:
		return .75
	}
	return 0
}

// floatEqual ports Mth.equal.
func floatEqual(a, b float64) bool { return math.Abs(b-a) < 1e-5 }

// collide ports Entity.collide: the movement of the mob through the blocks
// around it, stepping up onto those as high as its step height.
func (ai *MobAI) collide(m *Mob, movement mgl64.Vec3) mgl64.Vec3 {
	if movement == (mgl64.Vec3{}) && ai.onGround {
		return movement
	}
	box := m.BBox()
	if movement[0] == 0 && movement[2] == 0 && movement[1] < 0 && !ai.hasCap(m, mobCapFluidStander) {
		minY := box.Min()[1]
		if minY == math.Floor(minY) {
			floorPos := cube.Pos{int(math.Floor(box.Min()[0])), int(minY) - 1, int(math.Floor(box.Min()[2]))}
			if rid, ok := m.tx.BlockRID(floorPos); ok && m.tx.World().BlockRegistry().BlockFlags(rid).FullCubeCollision() {
				return mgl64.Vec3{}
			}
		}
	}
	step := ai.StepHeight
	if ai.ridden {
		// LivingEntity.getMaxUpStep: a mob a player steers steps up a block.
		step = math.Max(step, 1)
	}
	area := box.Extend(movement)
	if movement[0] != 0 || movement[2] != 0 {
		area = area.Extend(mgl64.Vec3{0, step})
	}
	var stackBoxes [32]cube.BBox
	colliders, ok := ai.pre.collisions.boxesAround(m.tx, area, stackBoxes[:0])
	if !ok {
		colliders = blockBBoxsAround(m.tx, area, stackBoxes[:0])
	} else {
		colliders = filterPortalBoxes(m.tx, colliders)
		if verifyPrefetch {
			var liveStack [32]cube.BBox
			if live := blockBBoxsAround(m.tx, area, liveStack[:0]); !slices.Equal(live, colliders) {
				panic(fmt.Sprintf("prefetched collisions %v differ from %v for %v", slices.Clone(colliders), slices.Clone(live), area))
			}
			verifiedCollisions++
		}
	}
	if ai.hasCap(m, mobCapFluidStander) {
		colliders = fluidSurfaces(m, area, colliders)
	}
	result := movement
	if movement.LenSqr() != 0 {
		result = collideWithBoxes(movement, box, colliders)
	}
	xCollision, yCollision, zCollision := movement[0] != result[0], movement[1] != result[1], movement[2] != result[2]
	groundAfter := yCollision && movement[1] < 0
	if step <= 0 || (!groundAfter && !ai.onGround) || (!xCollision && !zCollision) {
		return result
	}
	grounded := box
	if groundAfter {
		grounded = box.Translate(mgl64.Vec3{0, result[1]})
	}
	skip := result[1]
	var candBuf [16]float64
	candidates := candBuf[:0]
	for _, bb := range colliders {
		for _, coord := range [2]float64{bb.Min()[1], bb.Max()[1]} {
			rel := coord - grounded.Min()[1]
			if rel < 0 || rel == skip || rel > step || slices.Contains(candidates, rel) {
				continue
			}
			candidates = append(candidates, rel)
		}
	}
	slices.Sort(candidates)
	for _, height := range candidates {
		stepped := collideWithBoxes(mgl64.Vec3{movement[0], height, movement[2]}, grounded, colliders)
		if stepped[0]*stepped[0]+stepped[2]*stepped[2] > result[0]*result[0]+result[2]*result[2] {
			return stepped.Sub(mgl64.Vec3{0, box.Min()[1] - grounded.Min()[1]})
		}
	}
	return result
}

// collideWithBoxes ports Entity.collideWithShapes: the movement on the Y
// axis first, then on the axis the box moves furthest on.
func collideWithBoxes(movement mgl64.Vec3, box cube.BBox, boxes []cube.BBox) mgl64.Vec3 {
	if len(boxes) == 0 {
		return movement
	}
	var resolved mgl64.Vec3
	axes := [3]int{1, 0, 2}
	if math.Abs(movement[0]) < math.Abs(movement[2]) {
		axes = [3]int{1, 2, 0}
	}
	for _, axis := range axes {
		d := movement[axis]
		if d == 0 {
			continue
		}
		moved := box.Translate(resolved)
		for _, bb := range boxes {
			switch axis {
			case 0:
				d = moved.XOffset(bb, d)
			case 1:
				d = moved.YOffset(bb, d)
			case 2:
				d = moved.ZOffset(bb, d)
			}
		}
		resolved[axis] = d
	}
	return resolved
}

// tickChangedBlock ports the end of LivingEntity.baseTick: a mob that moved
// into another block runs the LOCATION_CHANGED effects of its enchantments,
// of which Frost Walker freezes water while it stands on the ground.
func (ai *MobAI) tickChangedBlock(m *Mob) {
	pos := cube.PosFromVec3(m.data.Pos)
	if ai.lastBlockPosSet && pos == ai.lastBlockPos {
		return
	}
	ai.lastBlockPos, ai.lastBlockPosSet = pos, true
	if ai.onGround && m.data.Riding == nil {
		FrostWalk(m.tx, m.Self, m.data.Pos)
	}
}

// checkNativeCollision resolves a MovementComputer sweep using the client's
// single-precision collision bounds and depenetration rules.
func (c *MovementComputer) checkNativeCollision(tx *world.Tx, e world.Entity, pos, vel mgl64.Vec3) (mgl64.Vec3, mgl64.Vec3) {
	body := e.H().Type().BBox(e).Translate(pos)
	query := body.Extend(vel)
	lo, hi := query.Min(), query.Max()
	// MoveCollisionSystem includes support below the requested sweep and a
	// small overhead margin even for a purely horizontal move. Excluding a
	// touching floor lets depenetration incorrectly resolve through it.
	lo[1] = min(lo[1], float64(float32(body.Min()[1])+(-float32(.2)-float32(math.Abs(float64(float32(vel[1])))))))
	hi[1] = max(hi[1], float64(float32(body.Max()[1])+float32(.08)))
	query = cube.Box(lo[0], lo[1], lo[2], hi[0], hi[1], hi[2])
	to32 := func(b cube.BBox) cube.BBox32 {
		lo, hi := b.Min(), b.Max()
		return cube.Box32(float32(lo[0]), float32(lo[1]), float32(lo[2]), float32(hi[0]), float32(hi[1]), float32(hi[2]))
	}
	var stackBoxes [32]cube.BBox
	var boxes []cube.BBox
	if !c.NoBlockCollisions {
		source := c.blockSource
		if source == nil {
			source = tx
		}
		boxes = nativeBlockBBoxsAround(source, query, tx.Range(), stackBoxes[:0])
	}
	var stackObstacles [32]cube.BBox32
	obstacles := stackObstacles[:0]
	for _, box := range boxes {
		if box.IntersectsWith(query) {
			obstacles = append(obstacles, to32(box))
		}
	}
	requested := mgl32.Vec3{float32(vel[0]), float32(vel[1]), float32(vel[2])}
	result := pistonSweep([]mgl32.Vec3{{0, requested[1], 0}, {requested[0], 0, 0}, {0, 0, requested[2]}},
		to32(body), obstacles, nativeDepenetrationLimits(c.depenetrationBits, false, mgl32.Vec3{}, nil))
	// UpdateDepenetration remembers consecutive penetrating moves. Items do
	// not use PushTowardsClosestSpace; item escape owns bit 3 independently.
	if result.penetration >= .000001 {
		if c.depenetrationBits&2 != 0 {
			c.depenetrationBits |= 4
		}
		c.depenetrationBits |= 2
	} else {
		c.depenetrationBits &= 0x19
	}
	delta := vel
	var next mgl64.Vec3
	for axis := range 3 {
		centre := (result.shape.Min()[axis] + result.shape.Max()[axis]) * float32(.5)
		next[axis] = float64(centre)
		if axis == 1 {
			if c.nativeMobMovement {
				next[axis] = float64(result.shape.Min()[axis])
			} else {
				offset := float32(.125)
				if entityType, ok := e.H().Type().(interface{ NetworkOffset() float64 }); ok {
					offset = float32(entityType.NetworkOffset())
				}
				next[axis] = float64(centre - offset)
			}
		}
		delta[axis] = next[axis] - pos[axis]
		if result.move[axis] != requested[axis] {
			vel[axis] = 0
		}
	}
	c.nativeBox, c.nativeBoxPosition, c.nativeBoxSet = result.shape, next, true
	c.collidedHorizontally = result.move[0] != requested[0] || result.move[2] != requested[2]
	c.collidedVertically = result.move[1] != requested[1]
	if requested[1] != 0 {
		c.onGround = c.collidedVertically && requested[1] < 0
	}
	return delta, vel
}

// nativeBlockBBoxsAround follows BlockSource's collision fetch cell order and
// binary32 bounds. Moving blocks may expose shapes one cell outside their
// stored position, so the ordinary quarter-block movement margin is too small.
func nativeBlockBBoxsAround(source world.BlockSource, query cube.BBox, bounds cube.Range, buf []cube.BBox) []cube.BBox {
	lo, hi := query.Min(), query.Max()
	var first, last cube.Pos
	for axis := range 3 {
		first[axis] = int(math.Floor(float64(float32(lo[axis]) - 1)))
		last[axis] = int(math.Floor(float64(float32(hi[axis]) + 1)))
	}
	first[1], last[1] = max(first[1], bounds[0]), min(last[1], bounds[1])
	tx, isTx := source.(*world.Tx)
	var reg world.BlockRegistry
	if isTx {
		reg = tx.World().BlockRegistry()
	}
	for x := first[0]; x <= last[0]; x++ {
		for z := first[2]; z <= last[2]; z++ {
			for y := first[1]; y <= last[1]; y++ {
				pos := cube.Pos{x, y, z}
				if isTx {
					if rid, ok := tx.BlockRID(pos); ok {
						flags := reg.BlockFlags(rid)
						if flags.EmptyCollision() {
							continue
						}
						if flags.FullCubeCollision() {
							fx, fy, fz := float32(x), float32(y), float32(z)
							buf = append(buf, cube.Box(float64(fx), float64(fy), float64(fz), float64(fx+1), float64(fy+1), float64(fz+1)))
							continue
						}
					}
				}
				for _, shape := range source.Block(pos).Model().BBox(pos, source) {
					lo, hi := shape.Min(), shape.Max()
					valid := true
					for axis := range 3 {
						lo[axis] = float64(float32(pos[axis]) + float32(lo[axis]))
						hi[axis] = float64(float32(pos[axis]) + float32(hi[axis]))
						valid = valid && lo[axis] < hi[axis]
					}
					if !valid {
						continue
					}
					buf = append(buf, cube.Box(lo[0], lo[1], lo[2], hi[0], hi[1], hi[2]))
				}
			}
		}
	}
	return buf
}

// pistonClipResult follows the client ClipCollideResult. The penetration
// threshold is selected by the caller, separately from shape clipping.
type pistonClipResult struct {
	penetration            float32
	clipped, depenetrating mgl32.Vec3
	axis                   int
}

func pistonClipCollide(obstacle, body cube.BBox32, velocity mgl32.Vec3) pistonClipResult {
	result := pistonClipResult{clipped: velocity, depenetrating: velocity}
	low, high := obstacle.Min(), obstacle.Max()
	for axis := range 3 {
		if low[axis] >= high[axis] {
			return result
		}
	}
	var depth, sign mgl32.Vec3
	separated, separationAxis, gap := 0, 0, float32(0)
	for axis := range 3 {
		right := pistonSnapContact(body.Max()[axis] - low[axis])
		left := pistonSnapContact(high[axis] - body.Min()[axis])
		if right <= 0 || left <= 0 {
			separated++
			if separated > 1 {
				return result
			}
			separationAxis = axis
			if right <= 0 {
				gap, sign[axis] = right, -1
			} else {
				gap, sign[axis] = left, 1
			}
			continue
		}
		depth[axis] = min(right, left)
		sign[axis] = 1
		if left > right {
			sign[axis] = -1
		}
	}
	if separated != 0 {
		if gap-velocity[separationAxis]*sign[separationAxis] > 0 {
			result.depenetrating[separationAxis] = gap * sign[separationAxis]
			result.clipped[separationAxis] = result.depenetrating[separationAxis]
		}
		return result
	}
	axis := 0
	if depth[0] > depth[1] {
		axis = 1
	}
	if depth[axis] > depth[2] {
		axis = 2
	}
	result.penetration = depth[axis]
	result.axis = axis
	push := depth[axis] * sign[axis]
	if push > 0 {
		result.depenetrating[axis] = max(push, velocity[axis])
	} else {
		result.depenetrating[axis] = min(push, velocity[axis])
	}
	return result
}

func pistonSnapContact(value float32) float32 {
	if value >= -float32(.000001) && value <= float32(.000001) {
		return 0
	}
	return value
}

type pistonSweepResult struct {
	move        mgl32.Vec3
	penetration float32
	shape       cube.BBox32
}

func pistonSweep(moves []mgl32.Vec3, body cube.BBox32, obstacles []cube.BBox32, limits mgl32.Vec3) pistonSweepResult {
	result := pistonSweepResult{shape: body}
	for _, move := range moves {
		for n := len(obstacles) - 1; n >= 0; n-- {
			clip := pistonClipCollide(obstacles[n], result.shape, move)
			if limits[clip.axis] < clip.penetration {
				move = clip.clipped
			} else {
				move = clip.depenetrating
			}
			result.penetration += clip.penetration
		}
		result.shape = result.shape.Translate(move)
		result.move = result.move.Add(move)
	}
	return result
}

// nativeDepenetrationLimits follows ConfigureDepenetration (0x9027730).
// Component minima and temporary overrides are applied after the policy.
func nativeDepenetrationLimits(bits uint8, oneWayBlocks bool, minimum mgl32.Vec3, override *mgl32.Vec3) mgl32.Vec3 {
	limits := mgl32.Vec3{1, 1, 1}
	if bits&8 == 0 && (oneWayBlocks || bits&0x15 != 0) {
		limits = mgl32.Vec3{}
	}
	for axis := range 3 {
		limits[axis] = max(limits[axis], minimum[axis])
		if override != nil {
			limits[axis] = max(limits[axis], override[axis])
		}
	}
	return limits
}
