package entity

import (
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// panicWater ports PanicGoal.lookForWater: the first water block within a
// Manhattan distance of xz horizontally and one vertically, unless the mob
// stands in a block with collision.
func panicWater(tx *world.Tx, pos cube.Pos, xz int) (cube.Pos, bool) {
	if !isPassable(tx, pos) {
		return cube.Pos{}, false
	}
	for distance := 0; distance <= xz+1; distance++ {
		for dy := -1; dy <= 1; dy++ {
			horizontal := distance - absInt(dy)
			if horizontal < 0 || horizontal > xz {
				continue
			}
			for dx := -horizontal; dx <= horizontal; dx++ {
				dz := horizontal - absInt(dx)
				for _, z := range [2]int{dz, -dz} {
					if pathWater(tx, pos.Add(cube.Pos{dx, dy, z})) {
						return pos.Add(cube.Pos{dx, dy, z}), true
					}
					if dz == 0 {
						break
					}
				}
			}
		}
	}
	return cube.Pos{}, false
}

// panicCause reports whether src is in Java's #panic_causes damage type tag.
func panicCause(src world.DamageSource) bool {
	switch src.(type) {
	case AttackDamageSource, SpearDamageSource, MaceSmashDamageSource, ProjectileDamageSource, ExplosionDamageSource,
		WindChargeDamageSource, effect.InstantDamageSource, effect.PoisonDamageSource, effect.WitherDamageSource:
		return true
	}
	return panicEnvironmentalCause(src)
}

// panicEnvironmentalCause reports whether src is in Java's
// #panic_environmental_causes damage type tag.
func panicEnvironmentalCause(src world.DamageSource) bool {
	switch s := src.(type) {
	case LightningDamageSource, FreezeDamageSource, effect.FreezingDamageSource, block.FireDamageSource, block.LavaDamageSource, block.MagmaDamageSource:
		return true
	case block.DamageSource:
		_, cactus := s.Block.(block.Cactus)
		return cactus
	}
	return false
}

// PanicGoal makes a hurt mob run to a random spot nearby, or to water when
// it burns, ported from Java's PanicGoal.
type panicGoal struct {
	goalFlags
	SpeedModifier float64
	// Causes selects the damage the mob panics from, panicCause if nil.
	Causes func(world.DamageSource) bool

	wanted  mgl64.Vec3
	running bool
}

// NewPanicGoal returns a PanicGoal.
func newPanicGoal(speedModifier float64) *panicGoal {
	return &panicGoal{goalFlags: goalFlags{GoalMove}, SpeedModifier: speedModifier}
}

func (g *panicGoal) shouldPanic(m *Mob) bool {
	src := m.LastDamage()
	if src == nil {
		return false
	}
	if g.Causes != nil {
		return g.Causes(src)
	}
	return panicCause(src)
}

func (g *panicGoal) CanUse(m *Mob) bool {
	if !g.shouldPanic(m) {
		return false
	}
	if m.OnFireDuration() > 0 {
		if water, ok := panicWater(m.tx, m.BlockPos(), 5); ok {
			g.wanted = water.Vec3()
			return true
		}
	}
	pos, ok := defaultRandomPos(m, 5, 4)
	if ok {
		g.wanted = pos
	}
	return ok
}

func (g *panicGoal) CanContinueToUse(m *Mob) bool { return !m.AI.nav.IsDone() }

func (g *panicGoal) Start(m *Mob) {
	m.AI.nav.MoveToPos(m, g.wanted[0], g.wanted[1], g.wanted[2], g.SpeedModifier)
	g.running = true
}

func (g *panicGoal) Stop(*Mob) { g.running = false }
