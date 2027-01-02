package entity

import (
	"math/bits"
	"slices"
	"sort"

	"github.com/dm-vev/adamant/server/world"
)

// This file ports Java's Brain: the memories, sensors and activities of the
// behaviours that drive mobs such as goats, frogs, piglins and villagers.

// activity ports Java's Activity: a set of behaviours a brain runs together.
type activity uint8

const (
	activityCore activity = iota
	activityIdle
	activityWork
	activityPlay
	activityRest
	activityMeet
	activityPanic
	activityRaid
	activityPreRaid
	activityHide
	activityFight
	activityCelebrate
	activityAdmireItem
	activityAvoid
	activityRide
	activityPlayDead
	activityLongJump
	activityRam
	activityTongue
	activitySwim
	activityLaySpawn
	activitySniff
	activityInvestigate
	activityRoar
	activityEmerge
	activityDig
	activityCount
)

const _ = uint8(64 - activityCount)

// prioritizedBehavior pairs a behaviour with the priority it runs at.
type prioritizedBehavior struct {
	priority int
	b        behaviorControl
}

// orderedBehavior pairs a top-level behaviour with its position in the
// priority-sorted schedule so running behaviours stay in exact priority order.
type orderedBehavior struct {
	bh    behaviorControl
	order uint16
}

// activityBehaviors are the behaviours of an activity at a priority.
type activityBehaviors struct {
	activity  activity
	behaviors []orderedBehavior
}

// priorityBehaviors are the behaviours of every activity at a priority.
type priorityBehaviors struct {
	priority   int
	actMask    uint64
	activities []activityBehaviors
}

// activeBehaviorGroup points to a single active (priority, activity) slice so
// Brain.tick skips inactive activities in O(1).
type activeBehaviorGroup struct {
	pbIdx     uint16
	abIdx     uint16
	behaviors []orderedBehavior
}

// sensor ports Java's Sensor: something a brain runs every scanRate ticks
// to remember what is around.
type sensor interface {
	// scanRate is the ticks between scans, 20 if zero.
	scanRate() int
	requires() []memoryType
	doTick(m *Mob, b *brain)
}

type sensorSlot struct {
	s          sensor
	timeToTick int64
}

// Brain ports Java's Brain.
type brain struct {
	// memIdx maps each memoryType to its 1-based slot index in memories (0 = unregistered).
	memIdx [memMemoryTypeCount]uint8
	// memories holds registered memory slots densely by value.
	memories []memorySlot
	// expiringMask tracks registered memories currently holding an expiring value.
	expiringMask [2]uint64
	sensors      []sensorSlot
	// byPriority are the behaviours in ascending order of priority.
	byPriority      []priorityBehaviors
	activeCache     []activeBehaviorGroup
	activeCacheMask uint64
	orderDirty      bool
	runningBuf      []orderedBehavior
	tickBuf         []orderedBehavior

	registeredActs uint64
	requirements   [activityCount][]memoryCondition
	eraseOnStop    map[activity][]memoryType
	coreMask       uint64
	activeMask     uint64
	defaultAct     activity
	// lastScheduleUpdate is the tick the schedule last changed the
	// activity.
	lastScheduleUpdate int64
	started            bool
}

// newBrain returns a brain with the sensors passed, its core activity core
// and its default activity idle.
func newBrain(sensors ...sensor) *brain {
	b := &brain{
		memories:           make([]memorySlot, 0, 16),
		coreMask:           uint64(1) << activityCore,
		defaultAct:         activityIdle,
		lastScheduleUpdate: -9999,
	}
	if len(sensors) > 0 {
		b.sensors = make([]sensorSlot, len(sensors))
		for i, s := range sensors {
			b.sensors[i] = sensorSlot{s: s}
			for _, mem := range s.requires() {
				b.register(mem)
			}
		}
	}
	b.useDefaultActivity()
	return b
}

// start delays the first scan of every sensor by a random part of its
// scan rate, as Sensor.randomlyDelayStart.
func (b *brain) start(m *Mob) {
	if b.started {
		return
	}
	b.started = true
	for i := range b.sensors {
		b.sensors[i].timeToTick = int64(m.Random().NextInt(int32(sensorScanRate(b.sensors[i].s))))
	}
}

func sensorScanRate(s sensor) int {
	if r := s.scanRate(); r > 0 {
		return r
	}
	return 20
}

// isActive reports if an activity runs.
func (b *brain) isActive(a activity) bool { return b.activeMask&(uint64(1)<<a) != 0 }

// activeNonCore returns the activity running beside the core ones.
func (b *brain) activeNonCore() (activity, bool) {
	nonCore := b.activeMask &^ b.coreMask
	if nonCore == 0 {
		return 0, false
	}
	return activity(bits.TrailingZeros64(nonCore)), true
}

func (b *brain) useDefaultActivity() { b.setActive(b.defaultAct) }

// setActiveIfPossible ports Brain.setActiveActivityIfPossible.
func (b *brain) setActiveIfPossible(a activity) {
	if b.requirementsMet(a) {
		b.setActive(a)
	} else {
		b.useDefaultActivity()
	}
}

// setActiveToFirstValid ports Brain.setActiveActivityToFirstValid.
func (b *brain) setActiveToFirstValid(acts ...activity) {
	for _, a := range acts {
		if b.requirementsMet(a) {
			b.setActive(a)
			return
		}
	}
}

func (b *brain) setActive(a activity) {
	if b.isActive(a) {
		return
	}
	bit := uint64(1) << a
	if len(b.eraseOnStop) > 0 {
		for rem := b.activeMask &^ bit; rem != 0; rem &= rem - 1 {
			old := activity(bits.TrailingZeros64(rem))
			for _, mem := range b.eraseOnStop[old] {
				b.erase(mem)
			}
		}
	}
	b.activeMask = b.coreMask | bit
}

func (b *brain) requirementsMet(a activity) bool {
	return b.registeredActs&(uint64(1)<<a) != 0 && b.checkAll(b.requirements[a])
}

// addActivity adds the behaviours of an activity at priorities counting up
// from priority, as ActivityData.create does.
func (b *brain) addActivity(a activity, priority int, behaviors ...behaviorControl) {
	pairs := make([]prioritizedBehavior, len(behaviors))
	for i, bh := range behaviors {
		pairs[i] = prioritizedBehavior{priority + i, bh}
	}
	b.addActivityWith(a, pairs, nil, nil)
}

// addActivityWith ports Brain.addActivity: the activity runs its behaviours
// at their priorities while the conditions hold, and forgets the memories
// erase when it stops.
func (b *brain) addActivityWith(a activity, pairs []prioritizedBehavior, conds []memoryCondition, erase []memoryType) {
	actBit := uint64(1) << a
	b.registeredActs |= actBit
	b.requirements[a] = conds
	if len(erase) > 0 {
		if b.eraseOnStop == nil {
			b.eraseOnStop = make(map[activity][]memoryType, 2)
		}
		b.eraseOnStop[a] = erase
	}
	for _, p := range pairs {
		for _, mem := range p.b.requiredMemories() {
			b.register(mem)
		}
		i := sort.Search(len(b.byPriority), func(i int) bool { return b.byPriority[i].priority >= p.priority })
		if i == len(b.byPriority) || b.byPriority[i].priority != p.priority {
			b.byPriority = slices.Insert(b.byPriority, i, priorityBehaviors{priority: p.priority})
		}
		pb := &b.byPriority[i]
		pb.actMask |= actBit
		j := slices.IndexFunc(pb.activities, func(ab activityBehaviors) bool { return ab.activity == a })
		if j < 0 {
			pb.activities = append(pb.activities, activityBehaviors{activity: a})
			j = len(pb.activities) - 1
		}
		pb.activities[j].behaviors = append(pb.activities[j].behaviors, orderedBehavior{bh: p.b})
	}
	b.orderDirty = true
}

func (b *brain) syncOrder() {
	var order uint16
	hadRunning := len(b.runningBuf) > 0
	if hadRunning {
		clear(b.runningBuf)
		b.runningBuf = b.runningBuf[:0]
	}
	for pi := range b.byPriority {
		pb := &b.byPriority[pi]
		for ai := range pb.activities {
			ab := &pb.activities[ai]
			for bi := range ab.behaviors {
				ab.behaviors[bi].order = order
				if hadRunning && ab.behaviors[bi].bh.status() == behaviorRunning {
					b.runningBuf = append(b.runningBuf, ab.behaviors[bi])
				}
				order++
			}
		}
	}
	b.orderDirty = false
	b.activeCacheMask = 0
}

func (b *brain) rebuildActiveCache() {
	b.activeCache = b.activeCache[:0]
	mask := b.activeMask
	for pi := range b.byPriority {
		pb := &b.byPriority[pi]
		if pb.actMask&mask == 0 {
			continue
		}
		for ai := range pb.activities {
			ab := &pb.activities[ai]
			if mask&(uint64(1)<<ab.activity) != 0 {
				b.activeCache = append(b.activeCache, activeBehaviorGroup{
					pbIdx:     uint16(pi),
					abIdx:     uint16(ai),
					behaviors: ab.behaviors,
				})
			}
		}
	}
	b.activeCacheMask = mask
}

func (b *brain) insertRunning(ob orderedBehavior) {
	n := len(b.runningBuf)
	if n == 0 || b.runningBuf[n-1].order < ob.order {
		b.runningBuf = append(b.runningBuf, ob)
		return
	}
	i := 0
	for i < n && b.runningBuf[i].order < ob.order {
		i++
	}
	if i < n && b.runningBuf[i].order == ob.order {
		return
	}
	b.runningBuf = append(b.runningBuf, orderedBehavior{})
	copy(b.runningBuf[i+1:], b.runningBuf[i:])
	b.runningBuf[i] = ob
}

func (b *brain) startBehaviors(m *Mob, time int64) {
	if b.activeCacheMask != b.activeMask {
		b.rebuildActiveCache()
	}
	startMask := b.activeMask
	for _, grp := range b.activeCache {
		for _, ob := range grp.behaviors {
			if ob.bh.status() == behaviorStopped && ob.bh.tryStart(m, time) && ob.bh.status() == behaviorRunning {
				b.insertRunning(ob)
			}
		}
		if b.activeMask != startMask {
			b.startBehaviorsFrom(m, time, int(grp.pbIdx), int(grp.abIdx)+1)
			return
		}
	}
}

func (b *brain) startBehaviorsFrom(m *Mob, time int64, startPB, startAB int) {
	for pi := startPB; pi < len(b.byPriority); pi++ {
		pb := &b.byPriority[pi]
		if pb.actMask&b.activeMask == 0 {
			startAB = 0
			continue
		}
		for ai := startAB; ai < len(pb.activities); ai++ {
			ab := &pb.activities[ai]
			if !b.isActive(ab.activity) {
				continue
			}
			for _, ob := range ab.behaviors {
				if ob.bh.status() == behaviorStopped && ob.bh.tryStart(m, time) && ob.bh.status() == behaviorRunning {
					b.insertRunning(ob)
				}
			}
		}
		startAB = 0
	}
}

// tick ports Brain.tick: memories run out, sensors scan, and behaviours of
// the active activities start and tick.
func (b *brain) tick(m *Mob) {
	b.start(m)
	if b.orderDirty {
		b.syncOrder()
	}
	if b.expiringMask[0]|b.expiringMask[1] != 0 {
		b.tickExpiringMemories()
	}
	for i := range b.sensors {
		s := &b.sensors[i]
		if s.timeToTick--; s.timeToTick <= 0 {
			s.timeToTick = int64(sensorScanRate(s.s))
			s.s.doTick(m, b)
		}
	}
	time := m.tx.CurrentTick()
	b.startBehaviors(m, time)
	if len(b.runningBuf) == 0 {
		return
	}
	b.tickBuf = append(b.tickBuf[:0], b.runningBuf...)
	for _, ob := range b.tickBuf {
		ob.bh.tickOrStop(m, time)
	}
	clear(b.tickBuf)
	b.tickBuf = b.tickBuf[:0]
	n := 0
	for _, ob := range b.runningBuf {
		if ob.bh.status() == behaviorRunning {
			b.runningBuf[n] = ob
			n++
		}
	}
	clear(b.runningBuf[n:])
	b.runningBuf = b.runningBuf[:n]
}

// stopAll ports Brain.stopAll.
func (b *brain) stopAll(m *Mob) {
	if len(b.runningBuf) == 0 {
		return
	}
	time := m.tx.CurrentTick()
	b.tickBuf = append(b.tickBuf[:0], b.runningBuf...)
	clear(b.runningBuf)
	b.runningBuf = b.runningBuf[:0]
	for _, ob := range b.tickBuf {
		if ob.bh.status() == behaviorRunning {
			ob.bh.doStop(m, time)
		}
	}
	clear(b.tickBuf)
	b.tickBuf = b.tickBuf[:0]
}

// mobBrain is implemented by the behaviours of mobs driven by a brain.
type mobBrain interface {
	brain() *brain
}

// Brain returns the brain of the mob, nil if it has none.
func (m *Mob) brain() *brain {
	if m.AI.caps == 0 {
		m.AI.initCaps(m)
	}
	if m.AI.capsBrain != nil {
		return m.AI.capsBrain.brain()
	}
	return nil
}

// brainMobOf returns the mob of an entity driven by a brain, if it is one.
func brainMobOf(e world.Entity) (*Mob, bool) {
	m, ok := mobOf(e)
	if !ok || m.brain() == nil {
		return nil, false
	}
	return m, true
}

// copyAngerTo transfers the AngryAt memory only between mobs with brains
// and only when the destination has registered that memory.
func (m *Mob) copyAngerTo(to world.Entity) {
	if m.brain() == nil {
		return
	}
	if dst, ok := brainMobOf(to); ok {
		if v, ok := m.brain().get(memAngryAt); ok && dst.brain().check(memAngryAt, memRegistered) {
			dst.brain().set(memAngryAt, v)
		}
	}
}
