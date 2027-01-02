package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/google/uuid"
)

// feed applies a horse or llama food's healing, growth, temper and love effects.
func (b *mountBase) feed(m *Mount, user item.User, heal float64, grow, temper int, love bool) bool {
	used := false
	if love && b.tamed && b.ageTicks == 0 && b.canFallInLove() {
		used = true
		b.setInLove(m, user)
	}
	if m.Health() < m.MaxHealth() && heal > 0 {
		m.Heal(heal, FoodHealingSource{})
		used = true
	}
	if b.canAgeUp() && grow > 0 {
		ageUp(m, grow, false)
		used = true
	}
	if temper > 0 && (used || !b.tamed) && b.temper < b.species.maxTemper {
		b.modifyTemper(temper)
		used = true
	}
	if used {
		m.tx.EmitGameEvent(world.GameEventEat, m.Position(), world.GameEventContext{Source: m})
	}
	return used
}

// canAgeUp ports AgeableMob.canAgeUp: a baby that is not age locked, unless
// it is a skeleton or zombie horse.
func (b *mountBase) canAgeUp() bool {
	return b.ageTicks < 0 && !b.breeding.ageLocked && b.species != skeletonHorseType && b.species != zombieHorseType
}

// canFallInLove ports Animal.canFallInLove, which zombie horses and camel
// husks deny.
func (b *mountBase) canFallInLove() bool {
	return b.breeding.inLove <= 0 && b.species != zombieHorseType && b.species != camelHuskType && b.species != skeletonHorseType
}

// setInLove ports Animal.setInLove.
func (b *mountBase) setInLove(m *Mount, user item.User) {
	b.breeding.inLove = loveDuration
	if p, ok := user.(interface{ UUID() uuid.UUID }); ok {
		b.breeding.loveCause = p.UUID()
	}
	viewBreederAction(m, LoveHeartsAction{})
	viewBreederState(m)
}

// canParent ports AbstractHorse.canParent: a tamed adult at full health
// that nothing rides and that is in love.
func (b *mountBase) canParent(m *Mount) bool {
	return !b.vehicle() && b.tamed && b.ageTicks >= 0 && m.Health() >= m.MaxHealth() && b.breeding.InLove()
}

func (m *Mount) matesWith(partner breeder) bool {
	other, ok := partner.(interface{ mount() *Mount })
	if !ok {
		return false
	}
	o := other.mount()
	return m.mountData().canMate(o) && m.b().canParent(m) && o.b().canParent(o)
}

// mount returns the mount of a species wrapper.
func (m *Mount) mount() *Mount { return m }

// Attribute ranges of AbstractHorse.setOffspringAttributes.
var (
	horseHealthRange = [2]float64{15, 15 + 7 + 8}
	horseJumpRange   = [2]float64{.4, .4 + .2*3}
	horseSpeedRange  = [2]float64{.45 * .25, (.45 + .3*3) * .25}
)

func (m *Mount) breedOffspring(_ *world.Tx, partner breeder) *world.EntityHandle {
	o := partner.(interface{ mount() *Mount }).mount()
	c := m.mountData().offspring(m, o, randomOf(m.tx, m))
	c.AgeTicks = babyStartAge
	return c.spawn(babyAt(m))
}

// inheritedMountConfig mixes the parents' attributes before the family
// chooses the offspring's markings or strength.
func inheritedMountConfig(kind uint8, m, o *Mount, r *vanilla.Random) mountConfig {
	b, ob := m.b(), o.b()
	c := defaultMountConfig(kind)
	c.MaxHealth = offspringAttribute(r, m.MaxHealth(), o.MaxHealth(), horseHealthRange)
	c.Health = c.MaxHealth
	c.JumpStrength = offspringAttribute(r, b.jumpStrength, ob.jumpStrength, horseJumpRange)
	c.Speed = offspringAttribute(r, b.movementSpeed, ob.movementSpeed, horseSpeedRange)

	return c
}

// offspringAttribute ports AbstractHorse.createOffspringAttribute: the
// average of the parents, spread by their difference plus 15% of the range
// either way and reflected back into the range.
func offspringAttribute(rng *vanilla.Random, a, b float64, r [2]float64) float64 {
	a, b = max(r[0], min(a, r[1])), max(r[0], min(b, r[1]))
	margin := .15 * (r[1] - r[0])
	spread := math.Abs(a-b) + margin*2
	quality := (rng.NextDouble()+rng.NextDouble()+rng.NextDouble())/3 - .5
	v := (a+b)/2 + spread*quality
	switch {
	case v > r[1]:
		return r[1] - (v - r[1])
	case v < r[0]:
		return r[0] + (r[0] - v)
	}
	return v
}

// horseMaxHealth ports AbstractHorse.generateMaxHealth.
func horseMaxHealth(random *vanilla.Random) float64 {
	return float64(15 + random.NextInt(8) + random.NextInt(9))
}
