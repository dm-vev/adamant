package entity

import "math"

// This file ports the behaviours of net.minecraft.world.entity.ai.behavior
// that brains of many species share.

// uniformInt ports UniformInt: an integer between min and max inclusive.
type uniformInt struct{ min, max int }

func (u uniformInt) sample(m *Mob) int { return u.min + int(m.Random().NextInt(int32(u.max-u.min+1))) }

// behaviorStatus ports Behavior.Status.
type behaviorStatus uint8

const (
	behaviorStopped behaviorStatus = iota
	behaviorRunning
)

// behaviorControl ports Java's BehaviorControl: something a brain starts,
// ticks and stops.
type behaviorControl interface {
	status() behaviorStatus
	tryStart(m *Mob, time int64) bool
	tickOrStop(m *Mob, time int64)
	doStop(m *Mob, time int64)
	requiredMemories() []memoryType
}

// behavior ports Java's Behavior: a behaviour that starts when its entry
// conditions hold, runs for a random duration between minDuration and
// maxDuration while canStillUse allows, and stops. Each hook may be nil.
type behavior struct {
	entry                    []memoryCondition
	minDuration, maxDuration int
	// noTimeout keeps the behaviour from timing out, as behaviours
	// overriding timedOut to return false do.
	noTimeout bool

	checkExtra  func(m *Mob) bool
	start       func(m *Mob, time int64)
	tick        func(m *Mob, time int64)
	stop        func(m *Mob, time int64)
	canStillUse func(m *Mob, time int64) bool

	st           behaviorStatus
	endTimestamp int64
}

func (b *behavior) status() behaviorStatus { return b.st }

func (b *behavior) requiredMemories() []memoryType {
	mems := make([]memoryType, len(b.entry))
	for i, c := range b.entry {
		mems[i] = c.mem
	}
	return mems
}

func (b *behavior) tryStart(m *Mob, time int64) bool {
	if !m.brain().checkAll(b.entry) || b.checkExtra != nil && !b.checkExtra(m) {
		return false
	}
	b.st = behaviorRunning
	minD, maxD := b.minDuration, b.maxDuration
	if minD == 0 && maxD == 0 {
		minD, maxD = 60, 60
	}
	b.endTimestamp = time + int64(minD) + int64(m.Random().NextInt(int32(maxD+1-minD)))
	if b.start != nil {
		b.start(m, time)
	}
	return true
}

func (b *behavior) tickOrStop(m *Mob, time int64) {
	if (b.noTimeout || time <= b.endTimestamp) && b.canStillUse != nil && b.canStillUse(m, time) {
		if b.tick != nil {
			b.tick(m, time)
		}
		return
	}
	b.doStop(m, time)
}

func (b *behavior) doStop(m *Mob, time int64) {
	b.st = behaviorStopped
	if b.stop != nil {
		b.stop(m, time)
	}
}

// oneShot ports Java's OneShot: a behaviour that runs for the tick its
// trigger reports it started.
type oneShot struct {
	mems    []memoryType
	trigger func(m *Mob, time int64) bool
	st      behaviorStatus
}

// newOneShot returns a OneShot that triggers when the conditions hold and
// trigger reports it did something.
func newOneShot(conds []memoryCondition, trigger func(m *Mob, b *brain, time int64) bool) *oneShot {
	mems := make([]memoryType, len(conds))
	for i, c := range conds {
		mems[i] = c.mem
	}
	return &oneShot{mems: mems, trigger: func(m *Mob, time int64) bool {
		b := m.brain()
		return b.checkAll(conds) && trigger(m, b, time)
	}}
}

func (o *oneShot) status() behaviorStatus         { return o.st }
func (o *oneShot) requiredMemories() []memoryType { return o.mems }
func (o *oneShot) tryStart(m *Mob, time int64) bool {
	if o.trigger(m, time) {
		o.st = behaviorRunning
		return true
	}
	return false
}
func (o *oneShot) tickOrStop(m *Mob, time int64) { o.doStop(m, time) }
func (o *oneShot) doStop(*Mob, int64)            { o.st = behaviorStopped }

// weightedBehavior pairs a behaviour with the weight a gate shuffles it by.
type weightedBehavior struct {
	b      behaviorControl
	weight int
}

// gateBehavior ports Java's GateBehavior: behaviours a gate starts in order
// or shuffled, one of them or all, while its entry conditions hold.
type gateBehavior struct {
	entry    []memoryCondition
	erase    []memoryType
	shuffled bool
	runOne   bool
	children []weightedBehavior
	rand     []float64
	st       behaviorStatus
}

// newRunOne ports RunOne: a gate that runs one of its behaviours, picked by
// weight.
func newRunOne(entry []memoryCondition, children ...weightedBehavior) *gateBehavior {
	return &gateBehavior{entry: entry, shuffled: true, runOne: true, children: children}
}

func (g *gateBehavior) status() behaviorStatus { return g.st }

func (g *gateBehavior) requiredMemories() []memoryType {
	var mems []memoryType
	for _, c := range g.entry {
		mems = append(mems, c.mem)
	}
	for _, c := range g.children {
		mems = append(mems, c.b.requiredMemories()...)
	}
	return mems
}

func (g *gateBehavior) tryStart(m *Mob, time int64) bool {
	if !m.brain().checkAll(g.entry) {
		return false
	}
	g.st = behaviorRunning
	if g.shuffled {
		// ShufflingList.shuffle: an entry draws -random^(1/weight), and the
		// lowest go first.
		r := m.Random()
		var stackKeys [16]float64
		var keys []float64
		if len(g.children) <= len(stackKeys) {
			keys = stackKeys[:len(g.children)]
		} else {
			if cap(g.rand) < len(g.children) {
				g.rand = make([]float64, len(g.children))
			}
			keys = g.rand[:len(g.children)]
		}
		for i, c := range g.children {
			keys[i] = -math.Pow(float64(r.NextFloat()), 1/float64(c.weight))
		}
		for i := 1; i < len(g.children); i++ {
			k, ch := keys[i], g.children[i]
			j := i
			for j > 0 && k < keys[j-1] {
				keys[j], g.children[j] = keys[j-1], g.children[j-1]
				j--
			}
			keys[j], g.children[j] = k, ch
		}
	}
	for _, c := range g.children {
		if c.b.status() == behaviorStopped && c.b.tryStart(m, time) && g.runOne {
			break
		}
	}
	return true
}

func (g *gateBehavior) tickOrStop(m *Mob, time int64) {
	running := false
	for _, c := range g.children {
		if c.b.status() == behaviorRunning {
			c.b.tickOrStop(m, time)
		}
		running = running || c.b.status() == behaviorRunning
	}
	if !running {
		g.doStop(m, time)
	}
}

func (g *gateBehavior) doStop(m *Mob, time int64) {
	g.st = behaviorStopped
	for _, c := range g.children {
		if c.b.status() == behaviorRunning {
			c.b.doStop(m, time)
		}
	}
	for _, mem := range g.erase {
		m.brain().erase(mem)
	}
}

// doNothing ports Java's DoNothing: a behaviour that runs for a while and
// does nothing.
type doNothing struct {
	minDuration, maxDuration int
	st                       behaviorStatus
	endTimestamp             int64
}

func newDoNothing(minDuration, maxDuration int) *doNothing {
	return &doNothing{minDuration: minDuration, maxDuration: maxDuration}
}

func (d *doNothing) status() behaviorStatus         { return d.st }
func (d *doNothing) requiredMemories() []memoryType { return nil }
func (d *doNothing) tryStart(m *Mob, time int64) bool {
	d.st = behaviorRunning
	d.endTimestamp = time + int64(d.minDuration) + int64(m.Random().NextInt(int32(d.maxDuration+1-d.minDuration)))
	return true
}
func (d *doNothing) tickOrStop(m *Mob, time int64) {
	if time > d.endTimestamp {
		d.doStop(m, time)
	}
}
func (d *doNothing) doStop(*Mob, int64) { d.st = behaviorStopped }

// newOneShotIf ports BehaviorBuilder.triggerIf: a OneShot that runs when the
// predicate holds.
func newOneShotIf(pred func(m *Mob) bool) *oneShot {
	return newOneShot(nil, func(m *Mob, _ *brain, _ int64) bool { return pred(m) })
}

// newTriggerIf ports BehaviorBuilder.triggerIf with a behaviour: inner runs
// only while pred holds.
func newTriggerIf(pred func(m *Mob) bool, inner *oneShot) *oneShot {
	trigger := inner.trigger
	inner.trigger = func(m *Mob, time int64) bool { return pred(m) && trigger(m, time) }
	return inner
}

// newCountDownCooldownTicks ports CountDownCooldownTicks: a cooldown memory
// counts down to zero and is forgotten.
func newCountDownCooldownTicks(mem memoryType) *behavior {
	return &behavior{
		entry:     []memoryCondition{{mem, memPresent}},
		noTimeout: true,
		canStillUse: func(m *Mob, _ int64) bool {
			v, ok := m.brain().int(mem)
			return ok && v > 0
		},
		tick: func(m *Mob, _ int64) {
			v, _ := m.brain().int(mem)
			m.brain().set(mem, v-1)
		},
		stop: func(m *Mob, _ int64) { m.brain().erase(mem) },
	}
}

// newEraseMemoryIf ports EraseMemoryIf: a mob forgets a memory once pred
// holds.
func newEraseMemoryIf(pred func(m *Mob) bool, mem memoryType) *oneShot {
	return newOneShot([]memoryCondition{{mem, memPresent}}, func(m *Mob, b *brain, _ int64) bool {
		if !pred(m) {
			return false
		}
		b.erase(mem)
		return true
	})
}

// newCopyMemoryWithExpiry ports CopyMemoryWithExpiry: while pred holds, a mob
// copies what one memory holds into another it lacks, for a while.
func newCopyMemoryWithExpiry(pred func(m *Mob) bool, source, target memoryType, duration uniformInt) *oneShot {
	return newOneShot([]memoryCondition{{source, memPresent}, {target, memAbsent}}, func(m *Mob, b *brain, _ int64) bool {
		if !pred(m) {
			return false
		}
		v, _ := b.get(source)
		b.setWithExpiry(target, v, int64(duration.sample(m)))
		return true
	})
}
