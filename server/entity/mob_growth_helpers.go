package entity

import (
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/world"
)

// newbornAge is the twenty minutes of growth remaining at birth, in ticks.
const newbornAge = -24000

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
