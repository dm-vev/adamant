package world

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/player/chat"
	"github.com/google/uuid"
)

// Sleeper represents an entity that can sleep.
type Sleeper interface {
	Entity

	Name() string
	UUID() uuid.UUID

	Messaget(t chat.Translation, a ...any)
	SendSleepingIndicator(sleeping, max int)

	Sleep(pos cube.Pos)
	Sleeping() (cube.Pos, bool)
	Wake()
}

// tryAdvanceDay attempts to advance the day of the world, by first ensuring that all sleepers are sleeping, and then
// updating the time of day.
func (ticker) tryAdvanceDay(tx *Tx, timeCycle bool) {
	sleepers := tx.Sleepers()
	if !tx.IsDarkOutside() {
		return
	}

	for s := range sleepers {
		sleeping := false
		if !tx.ActOn(s, func() { _, sleeping = s.Sleeping() }) {
			continue
		}
		if !sleeping {
			// We can't advance the time - not everyone is sleeping.
			return
		}
	}

	// Waking a sleeper is its own: a panic of it is blamed on the sleeper, and
	// the others still wake.
	for s := range sleepers {
		tx.ActOn(s, s.Wake)
	}

	totalTime := tx.w.Time()
	if timeCycle {
		dayTime := totalTime % TimeFull
		tx.w.SetTime(totalTime + TimeFull - dayTime)
	}
	tx.w.StopRaining()
}
