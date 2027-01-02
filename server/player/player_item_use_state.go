package player

import (
	"time"

	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

// itemUseState is the item the player is using and the hook it fishes with.
type itemUseState struct {
	usingItem                bool
	usingOffHand             bool
	blockingDelayTicks       int64
	usingSince               time.Time
	usingTicks               int64
	usingStack               item.Stack
	kineticRecent            map[*world.EntityHandle]int64
	usingSlot                uint32
	itemUseTick              int64
	itemUseCompleteTick      int64
	itemUseCompletedStack    item.Stack
	itemUseCompletedSlot     uint32
	itemUseRecentlyCompleted bool
	fishingHook              *world.EntityHandle
}

// useBegin records the start of the use of the stack held in the slot passed.
func (s *itemUseState) useBegin(stack item.Stack, slot uint32) {
	s.usingItem = true
	s.usingSince = time.Now()
	s.usingTicks = 0
	s.usingStack = stack
	if _, ok := stack.Item().(item.KineticWeapon); ok {
		if s.kineticRecent == nil {
			s.kineticRecent = make(map[*world.EntityHandle]int64)
		}
		clear(s.kineticRecent)
	}
	s.usingSlot = slot
	s.itemUseRecentlyCompleted = false
}

// useFinish ends the use of the item and forgets what was used.
func (s *itemUseState) useFinish() {
	s.usingItem = false
	s.usingOffHand = false
	s.usingTicks = 0
	s.usingStack = item.Stack{}
	clear(s.kineticRecent)
}

// useMarkCompleted remembers that the use of the stack held in the slot passed
// completed in the tick of the last use tick.
func (s *itemUseState) useMarkCompleted(held item.Stack, slot uint32) {
	s.itemUseCompleteTick = s.itemUseTick
	s.itemUseCompletedStack = held
	s.itemUseCompletedSlot = slot
	s.itemUseRecentlyCompleted = true
}

// useMatches reports whether the stack in use is the stack passed, held in the
// slot passed.
func (s *itemUseState) useMatches(slot uint32, stack item.Stack) bool {
	return s.usingSlot == slot && s.usingStack.Equal(stack)
}

// useRecentlyCompleted reports whether the use of the stack passed, held in the
// slot passed, completed within the last two ticks. A completion that no
// longer matches, or has aged, is forgotten.
func (s *itemUseState) useRecentlyCompleted(slot uint32, stack item.Stack) bool {
	if !s.itemUseRecentlyCompleted {
		return false
	}
	if s.itemUseCompletedSlot != slot || !s.itemUseCompletedStack.Equal(stack) {
		s.itemUseRecentlyCompleted = false
		return false
	}
	if ticks := s.itemUseTick - s.itemUseCompleteTick; ticks >= 0 && ticks <= 2 {
		// Ignore the completion packet that commonly follows server-side completion within 100ms.
		return true
	}
	s.itemUseRecentlyCompleted = false
	return false
}

// useElapsed returns the duration the item has been in use: the longer of the
// time and of the ticks.
func (s *itemUseState) useElapsed() time.Duration {
	return max(time.Since(s.usingSince)+time.Second/20, time.Duration(s.usingTicks)*time.Second/20)
}

// useCountTick counts a tick of the use of the item, which is the tick passed.
func (s *itemUseState) useCountTick(current int64) {
	s.itemUseTick = current
	s.usingTicks++
}

func bundleHasLockedItem(b item.Bundle, stack item.Stack) bool {
	return bundleHasLockedItemDepth(b, stack, 0)
}

func bundleHasLockedItemDepth(b item.Bundle, stack item.Stack, depth int) bool {
	if depth > 16 {
		return false
	}
	for _, s := range b.Contents(stack).Items {
		if s.Locked() {
			return true
		}
		if nested, ok := s.Item().(item.Bundle); ok && bundleHasLockedItemDepth(nested, s, depth+1) {
			return true
		}
	}
	return false
}

func (p *Player) tickItemUse(current int64) {
	p.useCountTick(current)
	offHand := p.usingOffHand
	active := p.heldItem(offHand)
	if !p.itemUseMatches(active) {
		p.cancelItemUse()
		return
	}
	switch usable := active.Item().(type) {
	case item.Consumable:
		if current%4 == 0 {
			p.broadcastAction(entity.EatAction{})
		}
		p.tryConsumeItem(usable, active)
	case item.Chargeable:
		p.tryChargeItem(usable)
	case item.KineticWeapon:
		p.tryKineticWeapon(usable)
	case item.UseTickable:
		if bundle, ok := usable.(item.Bundle); ok && bundleHasLockedItem(bundle, active) {
			p.cancelItemUse()
			return
		}
		started := p.usingSince
		updated := usable.UseTick(p.tx, p, active, int(p.usingTicks))
		if !p.usingItem || p.usingSince != started {
			return
		}
		if !active.Equal(updated) {
			if !p.itemUseMatches(p.heldItem(offHand)) {
				p.cancelItemUse()
				return
			}
			if offHand {
				p.SetHeldItems(p.heldItem(false), updated)
			} else {
				p.SetHeldItems(updated, p.heldItem(true))
			}
		}
		if updated.Empty() {
			p.cancelItemUse()
			return
		}
		p.usingStack = updated
		if duration := usable.UseDurationTicks(); duration > 0 && p.usingTicks >= int64(duration) {
			p.completeItemUse()
		}
	}
}
