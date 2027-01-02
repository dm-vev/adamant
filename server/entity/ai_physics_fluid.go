package entity

import (
	"fmt"
	"math"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

type mobWallClimber interface {
	climbingWall() bool
}

// mobWaterSlowDown is implemented by behaviours of mobs that swim at another
// speed, as LivingEntity.getWaterSlowDown.
type mobWaterSlowDown interface {
	waterSlowDown() float64
}

// mobFluidStander is implemented by behaviours of mobs that walk on a fluid,
// as Entity.canStandOnFluid: striders on lava.
type mobFluidStander interface {
	canStandOnFluid(l world.Liquid) bool
}

// standsOnFluid reports if the mob may stand on the liquid l.
func standsOnFluid(m *Mob, l world.Liquid) bool {
	return m.AI.hasCap(m, mobCapFluidStander) && m.Behaviour().(mobFluidStander).canStandOnFluid(l)
}

// jumpInLiquid ports Mob.jumpInLiquid: mobs that float swim up slowly, the
// others push off.
func (ai *MobAI) jumpInLiquid(m *Mob, lava bool) {
	if ai.hasCap(m, mobCapJumper) && m.Behaviour().(mobJumper).jumpInLiquid(m, lava) {
		return
	}
	if ai.nav.CanFloat() {
		m.data.Vel[1] += .04
	} else {
		m.data.Vel[1] += .3
	}
}

// travelsInFluid reports if the mob swims rather than walks, as
// LivingEntity.travel decides: it touches water or lava, unless it stands
// on the fluid it is in.
func (ai *MobAI) travelsInFluid(m *Mob) bool {
	if !m.InLiquid() {
		return false
	}
	if !ai.hasCap(m, mobCapFluidStander) {
		return true
	}
	l, ok := m.tx.Liquid(m.BlockPos())
	return !ok || !standsOnFluid(m, l)
}

// travelInFluid ports LivingEntity.travelInFluid.
func (ai *MobAI) travelInFluid(m *Mob, input mgl64.Vec3) {
	falling := m.data.Vel[1] <= 0
	oldY := m.data.Pos[1]
	gravity := ai.effectiveGravity(m)
	if m.InWater() {
		slowDown := .8
		if ai.hasCap(m, mobCapWaterSlowDown) {
			slowDown = m.Behaviour().(mobWaterSlowDown).waterSlowDown()
		}
		ai.moveRelative(m, .02, input)
		ai.moveSelf(m, m.data.Vel)
		v := m.data.Vel
		if ai.collidedHorizontally && onClimbable(m) {
			v[1] = .2
		}
		v = mgl64.Vec3{v[0] * slowDown, v[1] * .8, v[2] * slowDown}
		m.data.Vel = fluidFallingAdjusted(gravity, falling, v)
	} else {
		ai.moveRelative(m, .02, input)
		ai.moveSelf(m, m.data.Vel)
		if ai.lavaHeight <= m.FluidJumpThreshold() {
			v := m.data.Vel
			m.data.Vel = fluidFallingAdjusted(gravity, falling, mgl64.Vec3{v[0] * .5, v[1] * .8, v[2] * .5})
		} else {
			m.data.Vel = m.data.Vel.Mul(.5)
		}
		if gravity != 0 {
			m.data.Vel[1] -= gravity / 4
		}
	}
	v := m.data.Vel
	if ai.collidedHorizontally && boxFreeOfLiquid(m, m.BBox().Translate(mgl64.Vec3{v[0], v[1] + .6 - m.data.Pos[1] + oldY, v[2]})) {
		m.data.Vel[1] = .3
	}
}

// fluidFallingAdjusted ports LivingEntity.getFluidFallingAdjustedMovement.
func fluidFallingAdjusted(gravity float64, falling bool, v mgl64.Vec3) mgl64.Vec3 {
	if gravity == 0 {
		return v
	}
	if falling && math.Abs(v[1]-.005) >= .003 && math.Abs(v[1]-gravity/16) < .003 {
		v[1] = -.003
	} else {
		v[1] -= gravity / 16
	}
	return v
}

// boxFreeOfLiquid reports if no block collides with a box and it holds no
// liquid, as Entity.isFree.
func boxFreeOfLiquid(m *Mob, box cube.BBox) bool {
	if !boxFree(m.tx, box) {
		return false
	}
	minX, minY, minZ := int(math.Floor(box.Min()[0])), int(math.Floor(box.Min()[1])), int(math.Floor(box.Min()[2]))
	maxX, maxY, maxZ := int(math.Ceil(box.Max()[0])), int(math.Ceil(box.Max()[1])), int(math.Ceil(box.Max()[2]))
	for x := minX; x < maxX; x++ {
		for y := minY; y < maxY; y++ {
			for z := minZ; z < maxZ; z++ {
				if _, ok := m.tx.LiquidRID(cube.Pos{x, y, z}); ok {
					return false
				}
			}
		}
	}
	return true
}

// handleOnClimbable ports LivingEntity.handleOnClimbable.
func (ai *MobAI) handleOnClimbable(m *Mob, v mgl64.Vec3) mgl64.Vec3 {
	if !onClimbable(m) {
		return v
	}
	m.data.FallDistance = 0
	return mgl64.Vec3{math.Max(-.15, math.Min(.15, v[0])), math.Max(v[1], -.15), math.Max(-.15, math.Min(.15, v[2]))}
}

// onClimbable ports LivingEntity.onClimbable for mobs: they climb blocks in
// the climbable tag and open trapdoors above ladders, and spiders the walls
// they walk into.
func onClimbable(m *Mob) bool {
	if m.AI.hasCap(m, mobCapWallClimber) && m.Behaviour().(mobWallClimber).climbingWall() {
		return true
	}
	tx := m.tx
	pos := m.BlockPos()
	if rid, ok := tx.BlockRID(pos); ok {
		flags := tx.World().BlockRegistry().BlockFlags(rid)
		if flags.IsClimbable() {
			return true
		}
		if flags.EmptyCollision() || flags.FullCubeCollision() {
			return false
		}
	} else if pos.OutOfBounds(tx.Range()) {
		return false
	}
	b := tx.Block(pos)
	if blockInTag(b, "minecraft:climbable") {
		return true
	}
	if t, ok := b.(block.WoodTrapdoor); ok && t.Open {
		if l, ok := tx.Block(pos.Side(cube.FaceDown)).(block.Ladder); ok && l.Facing == t.Facing {
			return true
		}
	}
	return false
}

// fluidSurfaces adds to colliders the surfaces of the fluid sources within
// box the mob stands on, as LiquidBlock.getCollisionShape gives a mob that
// can stand on a fluid: the bottom half of a source with none of the fluid
// above it, while the mob is above that half.
func fluidSurfaces(m *Mob, box cube.BBox, colliders []cube.BBox) []cube.BBox {
	grown := box.Grow(.25)
	bottom := m.data.Pos[1]
	reg := m.tx.World().BlockRegistry()
	for y := int(math.Floor(grown.Min()[1])); y < int(math.Ceil(grown.Max()[1])); y++ {
		if bottom <= float64(y)+.5-1e-5 {
			continue
		}
		for x := int(math.Floor(grown.Min()[0])); x < int(math.Ceil(grown.Max()[0])); x++ {
			for z := int(math.Floor(grown.Min()[2])); z < int(math.Ceil(grown.Max()[2])); z++ {
				pos := cube.Pos{x, y, z}
				lrid, ok := m.tx.LiquidRID(pos)
				if !ok {
					continue
				}
				kind, depth, falling := reg.LiquidInfo(lrid)
				if kind == liquidKindNone || depth != 8 || falling {
					continue
				}
				if arid, ok := m.tx.LiquidRID(pos.Side(cube.FaceUp)); ok {
					if akind, _, _ := reg.LiquidInfo(arid); akind == kind {
						continue
					}
				}
				l, ok := m.tx.Liquid(pos)
				if !ok || !standsOnFluid(m, l) {
					continue
				}
				colliders = append(colliders, cube.Box(float64(x), float64(y), float64(z), float64(x+1), float64(y)+.5, float64(z+1)))
			}
		}
	}
	return colliders
}

// mobFluidPusher is implemented by behaviours of mobs that override
// Entity.isPushedByFluid.
type mobFluidPusher interface {
	pushedByFluid(m *Mob) bool
}

// updateFluids measures how deep the mob stands in water and lava and pushes
// it along their currents, as Entity.updateFluidInteraction does.
func (ai *MobAI) updateFluids(m *Mob) {
	pushed := true
	if ai.hasCap(m, mobCapFluidPusher) {
		pushed = m.Behaviour().(mobFluidPusher).pushedByFluid(m)
	}
	box := m.BBox()
	c, ok := ai.pre.prefetchedFluids(m.tx, box)
	if !ok {
		c = measureFluids(m.tx, box, pushed)
	} else if verifyPrefetch {
		if live := measureFluids(m.tx, box, true); live != c {
			panic(fmt.Sprintf("prefetched fluids %+v differ from %+v for %v", c, live, box))
		}
		verifiedFluids++
	}
	ai.waterHeight, ai.lavaHeight = c.waterHeight, c.lavaHeight
	if pushed {
		m.data.Vel = c.push(m.tx, m.data.Vel)
	}
}

// liquidHeight ports FlowingFluid.getHeight: a liquid under the same liquid
// fills its block, others amount/9 of it.
func liquidHeight(tx blockReader, pos cube.Pos, l world.Liquid) float64 {
	kind := liquidKindOf(l.LiquidType())
	if kind != liquidKindNone {
		return liquidHeightInfo(tx, tx.World().BlockRegistry(), pos, kind, uint8(max(0, min(8, l.LiquidDepth()))), l.LiquidFalling())
	}
	if above, ok := tx.Liquid(pos.Side(cube.FaceUp)); ok && above.LiquidType() == l.LiquidType() {
		return 1
	}
	if l.LiquidFalling() {
		return 8.0 / 9
	}
	return float64(l.LiquidDepth()) / 9
}
