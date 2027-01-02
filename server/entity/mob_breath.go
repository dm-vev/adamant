package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/go-gl/mathgl/mgl64"
)

// This file ports what LivingEntity.baseTick does to a mob's breath: a mob
// in a solid block suffocates, and one with its eyes under water runs out of
// air and drowns unless it breathes water.

// maxMobAirSupply is LivingEntity.getMaxAirSupply.
const maxMobAirSupply = 300

// ownAirSupply is implemented by the behaviours of water mobs that keep
// their air supply themselves, as WaterAnimal.handleAirSupply does.
type ownAirSupply interface {
	keepsOwnAirSupply()
}

// waterBreather is a mob whose class overrides
// LivingEntity.canBreatheUnderwater, as SulfurCube does.
type waterBreather interface {
	canBreatheUnderwater() bool
}

// mobBreathesWater ports LivingEntity.canBreatheUnderwater and
// MobEffectUtil.hasWaterBreathing.
func mobBreathesWater(m *Mob) bool {
	if entityTypeInTag(m.Self, "can_breathe_under_water") {
		return true
	}
	if c, ok := m.Self.(waterBreather); ok && c.canBreatheUnderwater() {
		return true
	}
	if l, ok := m.Self.(interface {
		Effect(effect.Type) (effect.Effect, bool)
	}); ok {
		if _, ok := l.Effect(effect.WaterBreathing); ok {
			return true
		}
		if _, ok := l.Effect(effect.ConduitPower); ok {
			return true
		}
	}
	return false
}

// mobInWall ports Entity.isInWall: a box 0.8 times the width of the mob at
// its eyes overlaps a block that suffocates.
func mobInWall(m *Mob) bool {
	width := m.Width()
	if _, ok := m.Self.(*Shulker); ok {
		// Shulker.getDefaultDimensions always has width 1; Entity.isInWall uses
		// dimensions.width() rather than the expanded shell bounding box.
		width = 1
	}
	half := width * .8 / 2
	eyeY := m.EyeY()
	minX, maxX := m.data.Pos[0]-half, m.data.Pos[0]+half
	minZ, maxZ := m.data.Pos[2]-half, m.data.Pos[2]+half
	y := int(math.Floor(eyeY))
	for x := int(math.Floor(minX)); x <= int(math.Floor(maxX)); x++ {
		for z := int(math.Floor(minZ)); z <= int(math.Floor(maxZ)); z++ {
			pos := cube.Pos{x, y, z}
			if shape, ok := blockShape(m.tx, pos); ok && shape.CollisionFull && shape.RedstoneConductor {
				return true
			}
		}
	}
	return false
}

// eyeInWater reports if the eyes of a mob are under water, as
// Entity.isEyeInFluid for water.
func eyeInWater(m *Mob) bool {
	eye := mgl64.Vec3{m.data.Pos[0], m.EyeY(), m.data.Pos[2]}
	pos := cube.PosFromVec3(eye)
	l, ok := m.tx.Liquid(pos)
	return ok && l.LiquidType() == "water" && eye[1] < float64(pos.Y())+liquidHeight(m.tx, pos, l)
}
