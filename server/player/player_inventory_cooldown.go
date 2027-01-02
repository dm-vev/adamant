package player

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/dm-vev/adamant/server/world"
)

// cooldownState is the cooldowns of the items of the player.
type cooldownState struct {
	cooldowns map[string]time.Time
	// cooldownsMu guards the cooldowns map, which is accessed from gameplay and
	// network goroutines.
	cooldownsMu  sync.Mutex
	hasCooldowns atomic.Bool
}

// cooldownActive reports if the item of the name passed has a cooldown that
// has not run out at the time passed. A cooldown that has is deleted.
func (s *cooldownState) cooldownActive(name string, now time.Time) bool {
	if !s.hasCooldowns.Load() {
		return false
	}
	s.cooldownsMu.Lock()
	deadline, active := s.cooldowns[name]
	if active && now.After(deadline) {
		delete(s.cooldowns, name)
		s.hasCooldowns.Store(len(s.cooldowns) > 0)
		active = false
	}
	s.cooldownsMu.Unlock()
	return active
}

// cooldownSet starts a cooldown of the duration passed for the item of the
// name passed.
func (s *cooldownState) cooldownSet(name string, cooldown time.Duration) {
	s.cooldownsMu.Lock()
	if s.cooldowns == nil {
		s.cooldowns = make(map[string]time.Time)
	}
	s.cooldowns[name] = time.Now().Add(cooldown)
	s.hasCooldowns.Store(true)
	s.cooldownsMu.Unlock()
}

func (s *cooldownState) cooldownClear(name string) {
	s.cooldownsMu.Lock()
	delete(s.cooldowns, name)
	s.hasCooldowns.Store(len(s.cooldowns) > 0)
	s.cooldownsMu.Unlock()
}

// cooldownExpire deletes the cooldowns that have run out at the time passed.
func (s *cooldownState) cooldownExpire(now time.Time) {
	if !s.hasCooldowns.Load() {
		return
	}
	s.cooldownsMu.Lock()
	defer s.cooldownsMu.Unlock()
	for it, ti := range s.cooldowns {
		if now.After(ti) {
			delete(s.cooldowns, it)
		}
	}
	s.hasCooldowns.Store(len(s.cooldowns) > 0)
}

// HasCooldown returns true if the item passed has an active cooldown, meaning it currently cannot be used again. If the
// world.Item passed is nil, HasCooldown always returns false.
func (p *Player) HasCooldown(item world.Item) bool {
	// Encoding a tiered item's identifier may allocate even on a miss.
	if item == nil || !p.hasCooldowns.Load() {
		return false
	}
	name, _ := item.EncodeItem()
	return p.cooldownActive(name, time.Now())
}

// SetCooldown sets a cooldown for an item. A non-positive duration clears it.
// If the world.Item passed is nil, nothing happens.
func (p *Player) SetCooldown(item world.Item, cooldown time.Duration) {
	if item == nil {
		return
	}
	if cooldown <= 0 {
		cooldown = 0
		if p.hasCooldowns.Load() {
			name, _ := item.EncodeItem()
			p.cooldownClear(name)
		}
	} else {
		name, _ := item.EncodeItem()
		p.cooldownSet(name, cooldown)
	}
	p.client().ViewItemCooldown(item, cooldown)
}

// expireCooldowns removes the cooldowns of items that have run out.
func (p *Player) expireCooldowns() {
	if !p.hasCooldowns.Load() {
		return
	}
	p.cooldownExpire(time.Now())
}
