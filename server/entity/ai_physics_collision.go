package entity

import (
	"fmt"
	"math"
	"slices"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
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

// hasGroundSupport reports whether a collision box (or walkable fluid surface)
// sits directly beneath the mob when it moves horizontally with zero Y delta.
func (ai *MobAI) hasGroundSupport(m *Mob) bool {
	box := m.BBox()
	support := box.Extend(mgl64.Vec3{0, -0.01})
	var stackBoxes [8]cube.BBox
	colliders, ok := ai.pre.collisions.boxesAround(m.tx, support, stackBoxes[:0])
	if !ok {
		colliders = blockBBoxsAround(m.tx, support, stackBoxes[:0])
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
	} else if verifyPrefetch {
		var liveStack [32]cube.BBox
		if live := blockBBoxsAround(m.tx, area, liveStack[:0]); !slices.Equal(live, colliders) {
			panic(fmt.Sprintf("prefetched collisions %v differ from %v for %v", slices.Clone(colliders), slices.Clone(live), area))
		}
		verifiedCollisions++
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
	if step <= 0 || !(groundAfter || ai.onGround) || !(xCollision || zCollision) {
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
