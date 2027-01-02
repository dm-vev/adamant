package entity

import (
	"github.com/dm-vev/adamant/server/world"
)

// moveTracker returns the tracker of the movement of the entity and the
// ticks between the moves its viewers are shown: world.MoveInterval for a
// mob, which clients carry out over those ticks, and zero for an entity of
// another kind, such as an item or a projectile, shown at once on every
// tick it moves.
func (e *Ent) moveTracker() (*world.MoveTracker, int) {
	if _, ok := e.living().(Living); ok {
		return &e.data.Moves, world.MoveInterval
	}
	return &e.data.Moves, 0
}
