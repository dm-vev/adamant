package entity

import (
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/google/uuid"
)

const (
	// newbornAge is the twenty minutes of growth remaining at birth, in ticks.
	newbornAge = -24000
	// loveDuration is how long an animal stays in love after being fed.
	loveDuration = 600
)

// newbornAt skips natural spawn initialisation and starts the offspring
// at its parent's feet with zero rotation.
func newbornAt(parent world.Entity) world.EntitySpawnOpts {
	return world.EntitySpawnOpts{Position: parent.Position(), SpawnReason: "BREEDING", SpawnFinalized: true}
}

// setMobAge only needs the species' age field and the transaction in which
// viewers see the change between baby and adult.
func setMobAge(m interface {
	world.Entity
	ageTicks() *int
	currentTx() *world.Tx
}, ticks int) {
	age := m.ageTicks()
	wasBaby := *age < 0
	*age = ticks
	if wasBaby != (ticks < 0) {
		world.BroadcastEntityState(m.currentTx(), m)
	}
}

// readMobGrowth restores the state stored alongside Age. Each species
// decides how to interpret legacy IsBaby tags.
func readMobGrowth(tags map[string]any, state interface {
	decodeNBT(map[string]any)
}) int {
	state.decodeNBT(tags)
	return int(nbtconv.Int32(tags, "Age"))
}

// writeMobGrowth adds the species age and growth state to its extra tags.
func writeMobGrowth(tags map[string]any, age int, state interface {
	encodeNBT(map[string]any) map[string]any
}) map[string]any {
	if tags == nil {
		tags = make(map[string]any)
	}
	tags["Age"] = int32(age)
	return state.encodeNBT(tags)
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
