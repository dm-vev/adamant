package entity

import (
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
)

// registerGoals ports AbstractHorse.registerGoals with the
// addBehaviourGoals of the horse species: skeleton horses neither float,
// panic nor follow food, and zombie horses do not panic.
func (b *equineBehaviour) registerGoals(m *Mob) {
	ai := m.AI
	ai.Goals.Add(1, &runAroundLikeCrazyGoal{goalFlags: goalFlags{GoalMove}, mount: &b.mountBase})
	ai.Goals.Add(2, newBreedGoal(1))
	ai.Goals.Add(4, newFollowParentGoal(1))
	ai.Goals.Add(6, newWaterAvoidingRandomStrollGoal(.7))
	ai.Goals.Add(7, newLookAtPlayerGoal(6))
	ai.Goals.Add(8, newRandomLookAroundGoal())
	if b.species.rears {
		ai.Goals.Add(9, &randomStandGoal{mount: b, nextStand: -400})
	}
	switch b.species {
	case skeletonHorseType:
		ai.Goals.Add(1, &skeletonTrapGoal{mount: b})
	case zombieHorseType:
		ai.Goals.Add(0, newFloatGoal(m))
		ai.Goals.Add(3, newTemptGoal(1.25, (&Mount{Ent: m.Ent}).breedingFood, false))
	default:
		ai.Goals.Add(0, newFloatGoal(m))
		// AbstractHorse.MountPanicGoal: a horse a mob steers does not panic.
		b.panic = newPanicGoal(1.2)
		b.panic.Causes = func(src world.DamageSource) bool { return !b.mobControlled() && panicCause(src) }
		ai.Goals.Add(1, b.panic)
		ai.Goals.Add(3, newTemptGoal(1.25, func(s item.Stack) bool {
			return itemNamed(s, "minecraft:golden_carrot", "minecraft:golden_apple", "minecraft:enchanted_golden_apple")
		}, false))
	}
}

// waterSlowDown ports getWaterSlowDown: skeleton horses swim faster.
func (b *equineBehaviour) waterSlowDown() float64 {
	if b.species == skeletonHorseType {
		return .96
	}
	return .8
}

// randomStandGoal ports RandomStandGoal: every 20 seconds and more often the
// longer it waited, a horse rears up one time in ten.
type randomStandGoal struct {
	goalFlags
	mount     *equineBehaviour
	nextStand int
}

func (g *randomStandGoal) CanUse(m *Mob) bool {
	g.nextStand++
	if g.nextStand <= 0 || int(m.Random().NextInt(1000)) >= g.nextStand {
		return false
	}
	g.nextStand = -400
	return !g.mount.immobile() && m.Random().NextInt(10) == 0
}

func (g *randomStandGoal) Start(m *Mob) {
	g.mount.standIfPossible(&Mount{Ent: m.Ent})
	m.tx.PlaySound(m.data.Pos, sound.Event{Name: "ambient", Entity: m.H().Type().EncodeEntity()})
}

func (g *randomStandGoal) CanContinueToUse(*Mob) bool { return false }

func (g *randomStandGoal) RequiresUpdateEveryTick() bool { return true }
