package entity

import (
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/particle"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

// BreedGoal and AnimalMakeLove share the same partner selection rules,
// growth timers and species-specific hooks.

// parentAgeAfterBreeding is Animal.PARENT_AGE_AFTER_BREEDING: parents
// cannot fall in love again for 5 minutes.
const parentAgeAfterBreeding = 6000

// breeding is the love and growth state Java's Animal and AgeableMob keep.
// The age itself is kept by the species, as negative ticks until a baby grows
// up or positive ticks until a parent may breed again.
type breeding struct {
	inLove, forcedAge, forcedAgeTimer int
	loveCause                         uuid.UUID
	// ageLocked keeps a baby from growing up, as a golden dandelion does.
	ageLocked    bool
	ageLockTimer int
	// partner and loveTime are the state of the running BreedGoal.
	partner  *world.EntityHandle
	loveTime int
}

// breeder is a mob that breeds like a Java Animal.
type breeder interface {
	Living
	// InLove reports whether the animal is in love, looking for a partner.
	InLove() bool
	currentTx() *world.Tx
	breedingState() *breeding
	// ageTicks returns the species' age field.
	ageTicks() *int
	// breedingFood reports whether the stack is in the species' food tag.
	breedingFood(stack item.Stack) bool
	// breedOffspring returns the baby of the breeder and its partner, ported
	// from getBreedOffspring, or nil if none is born.
	breedOffspring(tx *world.Tx, partner breeder) *world.EntityHandle
}

// mateChecker is a breeder with conditions beyond both partners being of the
// same type and in love, such as tamed cats and wolves.
type mateChecker interface {
	canMateWith(partner breeder) bool
}

// childSpawner is a breeder that replaces spawning the offspring entity, as
// the sniffer laying an egg does.
type childSpawner interface {
	spawnChildFromBreeding(tx *world.Tx, partner breeder)
}

// InLove reports whether the animal is in love, looking for a partner.
func (b *breeding) InLove() bool { return b.inLove > 0 }

// ageUp ports AgeableMob.ageUp: the age moves the seconds passed towards
// adulthood. Forced growth from feeding is remembered and becomes the
// cooldown of the grown-up animal.
func ageUp(a breeder, seconds int, forced bool) {
	b, age := a.breedingState(), a.ageTicks()
	old := *age
	setAge(a, min(0, *age+seconds*20))
	if forced {
		b.forcedAge += *age - old
		if b.forcedAgeTimer == 0 {
			b.forcedAgeTimer = 40
		}
	}
	if *age == 0 {
		setAge(a, b.forcedAge)
	}
}

// setAge sets the age of the breeder, updating viewers when it grows up or
// becomes a baby.
func setAge(a breeder, v int) {
	age := a.ageTicks()
	wasBaby := *age < 0
	*age = v
	if wasBaby != (v < 0) {
		viewBreederState(a)
	}
}

// tickAgeing ports the ageing of AgeableMob.aiStep and the love countdown of
// Animal.aiStep.
func tickAgeing(a breeder, tx *world.Tx) {
	b, age := a.breedingState(), a.ageTicks()
	if b.forcedAgeTimer > 0 {
		if b.forcedAgeTimer%4 == 0 {
			tx.AddParticle(a.Position().Add(mgl64.Vec3{0, 0.5}), particle.BoneMeal{})
		}
		b.forcedAgeTimer--
	}
	if b.ageLockTimer > 0 {
		if b.ageLockTimer%2 == 0 {
			tx.AddParticle(a.Position().Add(mgl64.Vec3{0, a.H().Type().BBox(a).Height() + 0.2}), particle.MobGrowth{Paused: b.ageLocked})
		}
		b.ageLockTimer--
	}
	if !a.Dead() {
		if *age < 0 && !b.ageLocked {
			setAge(a, *age+1)
		} else if *age > 0 {
			setAge(a, *age-1)
		}
	}
	if *age != 0 {
		b.inLove = 0
	}
	if b.inLove > 0 {
		if b.inLove--; b.inLove == 0 {
			viewBreederState(a)
		}
	}
}

// resetLove ends the love mode of an animal, as being hurt does.
func resetLove(a breeder) {
	b := a.breedingState()
	if b.inLove > 0 {
		b.inLove = 0
		viewBreederState(a)
	}
}

// breedGoalStarter is a breeder whose BreedGoal has conditions to start
// beyond finding a partner, like pandas that need bamboo nearby.
type breedGoalStarter interface {
	canStartBreeding(tx *world.Tx) bool
}

// freePartner ports BreedGoal.getFreePartner: the nearest animal that the
// breeder can mate with and is not panicking.
func freePartner(a breeder, tx *world.Tx) breeder {
	box := a.H().Type().BBox(a).Translate(a.Position()).Grow(8)
	var best breeder
	bestDist := 0.0
	for e := range tx.EntitiesWithin(box.Grow(2)) {
		p, ok := e.(breeder)
		if !ok || !canMate(a, p) || panicking(p) || !p.H().Type().BBox(p).Translate(p.Position()).IntersectsWith(box) {
			continue
		}
		if d := a.Position().Sub(p.Position()).LenSqr(); best == nil || d < bestDist {
			best, bestDist = p, d
		}
	}
	return best
}

// canMate ports Animal.canMate: two different animals of the same type that
// are both in love, plus any conditions of the species. Species that override
// canMate entirely, like horses mating with donkeys, decide themselves.
func canMate(a, partner breeder) bool {
	if partner.H() == a.H() || partner.Dead() {
		return false
	}
	if m, ok := a.(crossBreeder); ok {
		return m.matesWith(partner)
	}
	if partner.H().Type() != a.H().Type() {
		return false
	}
	if c, ok := a.(mateChecker); ok && !c.canMateWith(partner) {
		return false
	}
	return a.breedingState().InLove() && partner.breedingState().InLove()
}

// crossBreeder is a breeder that picks its partners itself, like horses
// that mate with donkeys.
type crossBreeder interface {
	matesWith(partner breeder) bool
}

// panicking reports whether a breeder is fleeing from danger.
func panicking(a breeder) bool {
	p, ok := a.(interface{ Panicking() bool })
	return ok && p.Panicking()
}

// breed ports Animal.spawnChildFromBreeding: the baby appears at the
// breeder, after which both parents rest.
func breed(a, partner breeder, tx *world.Tx) {
	if s, ok := a.(childSpawner); ok {
		s.spawnChildFromBreeding(tx, partner)
		return
	}
	child := a.breedOffspring(tx, partner)
	finishBreeding(a, partner, tx)
	if child != nil {
		tx.AddEntity(child)
	}
}

// finishBreeding ports Animal.finalizeSpawnChildFromBreeding: both parents
// stop being in love and cannot breed for 5 minutes, and an experience orb
// worth 1 to 7 appears while mobs drop loot.
func finishBreeding(a, partner breeder, tx *world.Tx) {
	setAge(a, parentAgeAfterBreeding)
	setAge(partner, parentAgeAfterBreeding)
	resetLove(a)
	resetLove(partner)
	viewBreederAction(a, LoveHeartsAction{})
	if tx.World().GameRuleBool("mob_drops") {
		for _, orb := range NewExperienceOrbs(tx, a.Position(), 1+randInt(randomOf(tx, a), 7)) {
			tx.AddEntity(orb)
		}
	}
}

func viewBreederAction(a breeder, action world.EntityAction) {
	world.BroadcastEntityAction(a.currentTx(), a, action)
}

func viewBreederState(a breeder) {
	world.BroadcastEntityState(a.currentTx(), a)
}

// feedBreeder ports Animal.mobInteract and AgeableMob.mobInteract: food puts
// an adult that can fall in love in love when a player feeds it and lets a
// growing baby grow up a tenth of its remaining time faster, and a golden
// dandelion pauses or resumes the growth of a baby. The item is used up.
func feedBreeder(a breeder, user item.User, ctx *item.UseContext) bool {
	held, _ := user.HeldItems()
	if ctx == nil || held.Empty() {
		return false
	}
	b, age := a.breedingState(), a.ageTicks()
	if a.breedingFood(held) {
		player, isPlayer := user.(interface{ UUID() uuid.UUID })
		isPlayer = isPlayer && user.H() != nil && user.H().Type().EncodeEntity() == "minecraft:player"
		switch {
		case *age == 0 && b.inLove <= 0 && isPlayer && fallsInLove(a):
			ctx.SubtractFromCount(1)
			b.inLove, b.loveCause = loveDuration, player.UUID()
			viewBreederAction(a, LoveHeartsAction{})
			viewBreederState(a)
			return true
		case *age < 0 && !b.ageLocked:
			ctx.SubtractFromCount(1)
			ageUp(a, int(float32(-*age/20)*0.1), true)
			return true
		}
	}
	if itemNamed(held, "minecraft:golden_dandelion") && *age < 0 && b.ageLockTimer == 0 {
		// AgeableMob.setAgeLockedData: the baby starts growing anew.
		b.ageLocked, b.ageLockTimer = !b.ageLocked, 40
		setAge(a, newbornAge)
		ctx.SubtractFromCount(1)
		a.currentTx().PlaySound(a.Position(), sound.MobGrowth{Paused: b.ageLocked})
		return true
	}
	return false
}

// fallsInLove ports Animal.canFallInLove beyond not being in love yet, which
// species like hoglins restrict further.
func fallsInLove(a breeder) bool {
	c, ok := a.(interface{ canFallInLove() bool })
	return !ok || c.canFallInLove()
}
