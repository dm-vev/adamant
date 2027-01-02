package entity

import (
	"math"
	"math/bits"
	"slices"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// memoryType ports Java's MemoryModuleType: a thing a brain remembers.
type memoryType uint8

const (
	memHome memoryType = iota
	memJobSite
	memPotentialJobSite
	memMeetingPoint
	memNearestLivingEntities
	memNearestVisibleLivingEntities
	memNearestVisiblePlayer
	memNearestVisibleAttackablePlayer
	memNearestPlayers
	memWalkTarget
	memLookTarget
	memAttackTarget
	memAttackCoolingDown
	memInteractionTarget
	memBreedTarget
	memRideTarget
	memPath
	memNearestBed
	memHurtBy
	memHurtByEntity
	memAvoidTarget
	memNearestHostile
	memNearestAttackable
	memHidingPlace
	memHeardBellTime
	memCantReachWalkTargetSince
	memGolemDetectedRecently
	memDangerDetectedRecently
	memLastSlept
	memLastWoken
	memLastWorkedAtPoi
	memNearestVisibleAdult
	memNearestVisibleWantedItem
	memNearestVisibleNemesis
	memPlayDeadTicks
	memTemptingPlayer
	memTemptationCooldownTicks
	memGazeCooldownTicks
	memLongJumpCooldownTicks
	memLongJumpMidJump
	memHasHuntingCooldown
	memRamCooldownTicks
	memRamTarget
	memIsInWater
	memIsPregnant
	memIsPanicking
	memTransportItemsCooldownTicks
	memChargeCooldownTicks
	memAttackTargetCooldown
	memAngryAt
	memUniversalAnger
	memAdmiringItem
	memTimeTryingToReachAdmireItem
	memDisableWalkToAdmireItem
	memAdmiringDisabled
	memHuntedRecently
	memCelebrateLocation
	memDancing
	memNearestVisibleHuntableHoglin
	memNearestVisibleBabyHoglin
	memNearestTargetablePlayerNotWearingGold
	memNearbyAdultPiglins
	memNearestVisibleAdultPiglins
	memNearestVisibleAdultHoglins
	memNearestVisibleAdultPiglin
	memNearestVisibleZombified
	memVisibleAdultPiglinCount
	memVisibleAdultHoglinCount
	memNearestPlayerHoldingWantedItem
	memAteRecently
	memNearestRepellent
	memPacified
	memRoarTarget
	memDisturbanceLocation
	memRecentProjectile
	memIsSniffing
	memIsEmerging
	memRoarSoundDelay
	memDigCooldown
	memRoarSoundCooldown
	memSniffCooldown
	memTouchCooldown
	memVibrationCooldown
	memSonicBoomCooldown
	memSonicBoomSoundCooldown
	memSonicBoomSoundDelay
	memLikedPlayer
	memLikedNoteblockPosition
	memLikedNoteblockCooldownTicks
	memItemPickupCooldownTicks
	memSnifferExploredPositions
	memSnifferSniffingTarget
	memSnifferDigging
	memSnifferHappy
	memBreezeJumpCooldown
	memBreezeShoot
	memBreezeShootCharging
	memBreezeShootRecovering
	memBreezeShootCooldown
	memBreezeJumpInhaling
	memBreezeJumpTarget
	memBreezeLeavingWater
	memSecondaryJobSite
	memNearestVisibleWantedItemHolder
	memVisibleVillagerBabies
	memNearestVisibleAttackableHoglin
	memLastHurtBy
	memUnreachableTongueTargets
	memDoorsToClose
	memSpearStatus
	memSpearEngageTime
	memSpearChargePosition
	memSpearFleeingTime
	memSpearFleeingPosition
	memVisitedBlockPositions
	memUnreachableTransportBlockPositions
	memNearestVisibleAttackablePlayers
	memMemoryTypeCount
)

const (
	_ = uint8(128 - memMemoryTypeCount)
	_ = uint8(255 - memMemoryTypeCount)
)

// memoryStatus ports Java's MemoryStatus: the state a memory must be in for
// a behaviour or activity to run.
type memoryStatus uint8

const (
	memPresent memoryStatus = iota
	memAbsent
	memRegistered
)

// memoryCondition pairs a memory with the status it must be in.
type memoryCondition struct {
	mem    memoryType
	status memoryStatus
}

// neverExpire is the time to live of a memory that does not expire.
const neverExpire = math.MaxInt64

// memorySlot ports Java's MemorySlot: a remembered value, if any, and the
// ticks it is remembered for.
type memorySlot struct {
	value any
	ttl   int64
}

func (s *memorySlot) set(v any, ttl int64) { s.value, s.ttl = v, ttl }
func (s *memorySlot) clear()               { s.value, s.ttl = nil, neverExpire }

func (b *brain) setExpiringBit(mem memoryType) {
	b.expiringMask[mem>>6] |= uint64(1) << (mem & 63)
}

func (b *brain) clearExpiringBit(mem memoryType) {
	b.expiringMask[mem>>6] &^= uint64(1) << (mem & 63)
}

func (b *brain) register(mem memoryType) {
	if b.memIdx[mem] == 0 {
		b.memories = append(b.memories, memorySlot{ttl: neverExpire})
		b.memIdx[mem] = uint8(len(b.memories))
	}
}

// copyMemoryFrom copies a registered memory slot (value and remaining TTL) from old.
func (b *brain) copyMemoryFrom(old *brain, mem memoryType) {
	idx := old.memIdx[mem]
	if idx == 0 {
		return
	}
	src := old.memories[idx-1]
	b.register(mem)
	b.memories[b.memIdx[mem]-1] = src
	if src.value != nil && src.ttl != neverExpire {
		b.setExpiringBit(mem)
	} else {
		b.clearExpiringBit(mem)
	}
}

// has reports if the brain remembers a value of the memory.
func (b *brain) has(mem memoryType) bool { return b.check(mem, memPresent) }

// check ports Brain.checkMemory.
func (b *brain) check(mem memoryType, status memoryStatus) bool {
	idx := b.memIdx[mem]
	if idx == 0 {
		return false
	}
	switch status {
	case memPresent:
		return b.memories[idx-1].value != nil
	case memAbsent:
		return b.memories[idx-1].value == nil
	}
	return true
}

// checkAll reports if every condition holds.
func (b *brain) checkAll(conds []memoryCondition) bool {
	for _, c := range conds {
		if !b.check(c.mem, c.status) {
			return false
		}
	}
	return true
}

// get returns the value of a memory, if the brain remembers one.
func (b *brain) get(mem memoryType) (any, bool) {
	if idx := b.memIdx[mem]; idx != 0 {
		if v := b.memories[idx-1].value; v != nil {
			return v, true
		}
	}
	return nil, false
}

// clearMemories forgets every memory, as Brain.clearMemories.
func (b *brain) clearMemories() {
	for i := range b.memories {
		b.memories[i].clear()
	}
	b.expiringMask = [2]uint64{}
}

// erase forgets a memory.
func (b *brain) erase(mem memoryType) {
	if idx := b.memIdx[mem]; idx != 0 {
		b.memories[idx-1].clear()
		b.clearExpiringBit(mem)
	}
}

// set remembers a value of a memory, or forgets it if v is nil or an empty
// slice, as Brain.setMemory.
func (b *brain) set(mem memoryType, v any) { b.setWithExpiry(mem, v, neverExpire) }

// setWithExpiry remembers a value of a memory for ttl ticks.
func (b *brain) setWithExpiry(mem memoryType, v any, ttl int64) {
	idx := b.memIdx[mem]
	if idx == 0 {
		return
	}
	s := &b.memories[idx-1]
	if v == nil || emptyMemoryValue(v) {
		s.clear()
		b.clearExpiringBit(mem)
		return
	}
	s.set(v, ttl)
	if ttl != neverExpire {
		b.setExpiringBit(mem)
	} else {
		b.clearExpiringBit(mem)
	}
}

func emptyMemoryValue(v any) bool {
	switch v := v.(type) {
	case []*world.EntityHandle:
		return len(v) == 0
	case *world.EntityHandle:
		return v == nil
	}
	return false
}

// timeUntilExpiry returns the ticks the memory is remembered for.
func (b *brain) timeUntilExpiry(mem memoryType) int64 {
	if idx := b.memIdx[mem]; idx != 0 {
		return b.memories[idx-1].ttl
	}
	return 0
}

// entity returns the entity a memory holds, if it is in the world.
func (b *brain) entity(m *Mob, mem memoryType) world.Entity {
	v, ok := b.get(mem)
	if !ok {
		return nil
	}
	h, ok := v.(*world.EntityHandle)
	if !ok {
		return nil
	}
	e, ok := h.Entity(m.tx)
	if !ok {
		return nil
	}
	return e
}

// setEntity remembers an entity, or forgets the memory if e is nil.
func (b *brain) setEntity(mem memoryType, e world.Entity) {
	if e == nil {
		b.erase(mem)
		return
	}
	b.set(mem, e.H())
}

// int returns the integer a memory holds.
func (b *brain) int(mem memoryType) (int, bool) {
	v, ok := b.get(mem)
	if !ok {
		return 0, false
	}
	i, ok := v.(int)
	return i, ok
}

func (b *brain) tickExpiringMemories() {
	for word := range 2 {
		for rem := b.expiringMask[word]; rem != 0; rem &= rem - 1 {
			mem := memoryType(word*64 + bits.TrailingZeros64(rem))
			s := &b.memories[b.memIdx[mem]-1]
			if s.value == nil || s.ttl == neverExpire {
				b.clearExpiringBit(mem)
				continue
			}
			if s.ttl <= 0 {
				s.clear()
				b.clearExpiringBit(mem)
				continue
			}
			s.ttl--
		}
	}
}

// positionTracker ports Java's PositionTracker: where a mob walks or looks.
type positionTracker interface {
	currentPosition(tx *world.Tx) mgl64.Vec3
	currentBlockPos(tx *world.Tx) cube.Pos
	visibleBy(m *Mob) bool
}

// blockPosTracker ports Java's BlockPosTracker.
type blockPosTracker struct {
	pos    cube.Pos
	centre mgl64.Vec3
}

func newBlockPosTracker(pos cube.Pos) blockPosTracker {
	return blockPosTracker{pos: pos, centre: pos.Vec3Centre()}
}

func newVecTracker(v mgl64.Vec3) blockPosTracker {
	return blockPosTracker{pos: cube.PosFromVec3(v), centre: v}
}

func (t blockPosTracker) currentPosition(*world.Tx) mgl64.Vec3 { return t.centre }
func (t blockPosTracker) currentBlockPos(*world.Tx) cube.Pos   { return t.pos }
func (t blockPosTracker) visibleBy(*Mob) bool                  { return true }

// entityTracker ports Java's EntityTracker: an entity, at its eyes if
// trackEye, and at the block of its eyes if targetEye.
type entityTracker struct {
	h                   *world.EntityHandle
	trackEye, targetEye bool
	// last is where the entity was last seen, for when it left the world.
	last mgl64.Vec3
}

func newEntityTracker(e world.Entity, trackEye bool) *entityTracker {
	return &entityTracker{h: e.H(), trackEye: trackEye, last: e.Position()}
}

func (t *entityTracker) entity(tx *world.Tx) world.Entity {
	e, ok := t.h.Entity(tx)
	if !ok {
		return nil
	}
	t.last = e.Position()
	return e
}

func (t *entityTracker) currentPosition(tx *world.Tx) mgl64.Vec3 {
	e := t.entity(tx)
	if e == nil {
		return t.last
	}
	if t.trackEye {
		return mgl64.Vec3{e.Position()[0], entityEyeY(e), e.Position()[2]}
	}
	return e.Position()
}

func (t *entityTracker) currentBlockPos(tx *world.Tx) cube.Pos {
	e := t.entity(tx)
	if e == nil {
		return cube.PosFromVec3(t.last)
	}
	if t.targetEye {
		return cube.PosFromVec3(mgl64.Vec3{e.Position()[0], entityEyeY(e), e.Position()[2]})
	}
	return cube.PosFromVec3(e.Position())
}

func (t *entityTracker) visibleBy(m *Mob) bool {
	e := t.entity(m.tx)
	if e == nil {
		return false
	}
	if _, living := e.(Living); !living {
		return true
	}
	return entityAlive(e) && brainCanSee(m, e)
}

// walkTarget ports Java's WalkTarget.
type walkTarget struct {
	target      positionTracker
	speed       float64
	closeEnough int
}

// nearestVisibleLiving ports Java's NearestVisibleLivingEntities: the living
// entities near a mob, nearest first, and which of them it can see.
type nearestVisibleLiving struct {
	entities []*world.EntityHandle
	seen     map[*world.EntityHandle]bool
	mob      *world.EntityHandle
}

// visible reports if the mob sees the entity, as Sensor.isEntityTargetable
// decides it once per scan.
func (n *nearestVisibleLiving) visible(m *Mob, e world.Entity) bool {
	if v, ok := n.seen[e.H()]; ok {
		return v
	}
	c := forNonCombat()
	c.rangeLimit = m.AI.FollowRange
	if v, ok := m.brain().get(memAttackTarget); ok && v == e.H() {
		c.ignoreInvis = true
	}
	v := c.test(m, e)
	if n.seen == nil {
		n.seen = make(map[*world.EntityHandle]bool, min(len(n.entities), 8))
	}
	n.seen[e.H()] = v
	return v
}

// findClosest returns the nearest entity the mob sees for which filter
// returns true.
func (n *nearestVisibleLiving) findClosest(m *Mob, filter func(world.Entity) bool) world.Entity {
	for _, h := range n.entities {
		e, ok := h.Entity(m.tx)
		if ok && filter(e) && n.visible(m, e) {
			return e
		}
	}
	return nil
}

// findAll returns every entity the mob sees for which filter returns true.
func (n *nearestVisibleLiving) findAll(m *Mob, filter func(world.Entity) bool) []world.Entity {
	var out []world.Entity
	for _, h := range n.entities {
		e, ok := h.Entity(m.tx)
		if ok && filter(e) && n.visible(m, e) {
			out = append(out, e)
		}
	}
	return out
}

// contains reports if the mob sees the entity among those near it.
func (n *nearestVisibleLiving) contains(m *Mob, e world.Entity) bool {
	return slices.Contains(n.entities, e.H()) && n.visible(m, e)
}

// visibleLiving returns what the brain of the mob remembers seeing.
func visibleLiving(m *Mob) *nearestVisibleLiving {
	v, ok := m.brain().get(memNearestVisibleLivingEntities)
	if !ok {
		return nil
	}
	return v.(*nearestVisibleLiving)
}

// brainCanSee ports BehaviorUtils.canSee: the mob remembers seeing the
// entity.
func brainCanSee(m *Mob, e world.Entity) bool {
	v := visibleLiving(m)
	return v != nil && v.contains(m, e)
}

// setWalkAndLookTarget ports BehaviorUtils.setWalkAndLookTargetMemories.
func setWalkAndLookTarget(m *Mob, target positionTracker, speed float64, closeEnough int) {
	b := m.brain()
	b.set(memLookTarget, target)
	b.set(memWalkTarget, walkTarget{target: target, speed: speed, closeEnough: closeEnough})
}
