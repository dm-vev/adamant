package entity

import (
	"sync"

	"github.com/dm-vev/adamant/server/ecs"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

// entityDeath is what is remembered of a mob that died. Java keeps a dying
// mob in the world for the twenty ticks of its death animation, in which the
// brains that remember it see it dead, while a mob here leaves the world as
// it dies.
type entityDeath struct {
	typ    world.EntityType
	pos    mgl64.Vec3
	player bool
	tick   int64
}

// deathTime is LivingEntity.DEATH_DURATION, how long a dying mob stays.
const deathTime = 20

type deathQueueEntry struct {
	id   uuid.UUID
	tick int64
}

type worldRecentDeaths struct {
	mu    sync.RWMutex
	byID  map[uuid.UUID]entityDeath
	queue []deathQueueEntry
	head  int
}

var (
	recentDeathsMu  sync.RWMutex
	recentDeathsKey = ecs.NewKey[*worldRecentDeaths]("entity:recent_deaths")
)

func ensureWorldRecentDeaths(tx *world.Tx) *worldRecentDeaths {
	if tx == nil || tx.World() == nil {
		return nil
	}
	comps := tx.World().Components()
	recentDeathsMu.RLock()
	r, ok := ecs.Get(comps, recentDeathsKey)
	recentDeathsMu.RUnlock()
	if ok {
		return r
	}
	recentDeathsMu.Lock()
	defer recentDeathsMu.Unlock()
	if r, ok := ecs.Get(comps, recentDeathsKey); ok {
		return r
	}
	r = &worldRecentDeaths{byID: make(map[uuid.UUID]entityDeath)}
	ecs.Set(comps, recentDeathsKey, r)
	return r
}

func (r *worldRecentDeaths) evictExpired(now int64) {
	for r.head < len(r.queue) && now-r.queue[r.head].tick > deathTime {
		entry := r.queue[r.head]
		r.head++
		if cur, ok := r.byID[entry.id]; ok && cur.tick == entry.tick {
			delete(r.byID, entry.id)
		}
	}
	if r.head > 0 && (r.head == len(r.queue) || r.head >= 1024) {
		remaining := copy(r.queue, r.queue[r.head:])
		clear(r.queue[remaining:])
		r.queue = r.queue[:remaining]
		r.head = 0
	}
}

// recordDeath remembers a mob that died for the twenty ticks it would take
// to leave the world.
func recordDeath(tx *world.Tx, e world.Entity) {
	r := ensureWorldRecentDeaths(tx)
	if r == nil {
		return
	}
	now := tx.CurrentTick()
	id := e.H().UUID()
	d := entityDeath{typ: e.H().Type(), pos: e.Position(), player: isPlayerEntity(e), tick: now}
	r.mu.Lock()
	r.evictExpired(now)
	r.byID[id] = d
	r.queue = append(r.queue, deathQueueEntry{id: id, tick: now})
	r.mu.Unlock()
}

// recentDeath returns how the entity with the UUID passed died, if it died
// in the last twenty ticks.
func recentDeath(tx *world.Tx, id uuid.UUID) (entityDeath, bool) {
	if tx == nil || tx.World() == nil {
		return entityDeath{}, false
	}
	recentDeathsMu.RLock()
	r, ok := ecs.Get(tx.World().Components(), recentDeathsKey)
	recentDeathsMu.RUnlock()
	if !ok {
		return entityDeath{}, false
	}
	now := tx.CurrentTick()
	r.mu.RLock()
	d, ok := r.byID[id]
	r.mu.RUnlock()
	if !ok || now-d.tick > deathTime {
		return entityDeath{}, false
	}
	return d, true
}
