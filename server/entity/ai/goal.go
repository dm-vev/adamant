// Package ai implements mob decision making and navigation.
package ai

import (
	"math/bits"
	"slices"
)

// GoalFlag is a control a goal takes over while it runs, as Java's Goal.Flag.
// Two goals with a flag in common never run at once: the one with the lower
// priority number wins.
type GoalFlag uint8

const (
	GoalMove GoalFlag = 1 << iota
	GoalLook
	GoalJump
	GoalTarget
)

// goalFlagCount is the number of goal flags.
const (
	goalFlagCount = 4
	goalFlagMask  = GoalFlag((1 << goalFlagCount) - 1)
)

// Goal is a goal of a mob, ported from Java's Goal. Besides CanUse, a goal
// may implement the optional methods a Java goal overrides: CanContinueToUse,
// IsInterruptable, Start, Stop, RequiresUpdateEveryTick and Tick.
type Goal[M any] interface {
	// Flags returns the controls the goal takes over.
	Flags() GoalFlag
	// CanUse reports if the goal should start running.
	CanUse(m M) bool
}

type (
	goalContinuer[M any] interface{ CanContinueToUse(m M) bool }
	goalInterruptable    interface{ IsInterruptable() bool }
	goalStarter[M any]   interface{ Start(m M) }
	goalStopper[M any]   interface{ Stop(m M) }
	goalTicker[M any]    interface{ Tick(m M) }
	goalEveryTick        interface{ RequiresUpdateEveryTick() bool }
)

// wrappedGoal is a goal with its priority, pre-resolved optional hooks and
// flags, and whether it runs, as Java's WrappedGoal.
type wrappedGoal[M any, G Goal[M]] struct {
	goal        G
	continuer   goalContinuer[M]
	interrupter goalInterruptable
	starter     goalStarter[M]
	stopper     goalStopper[M]
	ticker      goalTicker[M]
	everyTicker goalEveryTick
	priority    int
	flags       GoalFlag
	running     bool
}

func (w *wrappedGoal[M, G]) canContinue(m M) bool {
	if w.continuer != nil {
		return w.continuer.CanContinueToUse(m)
	}
	return w.goal.CanUse(m)
}

func (w *wrappedGoal[M, G]) isInterruptable() bool {
	if w.interrupter != nil {
		return w.interrupter.IsInterruptable()
	}
	return true
}

func (w *wrappedGoal[M, G]) requiresEveryTick() bool {
	return w.everyTicker != nil && w.everyTicker.RequiresUpdateEveryTick()
}

func (w *wrappedGoal[M, G]) canBeReplacedBy(other *wrappedGoal[M, G]) bool {
	return w.isInterruptable() && other.priority < w.priority
}

func (w *wrappedGoal[M, G]) start(m M) {
	if !w.running {
		w.running = true
		if w.starter != nil {
			w.starter.Start(m)
		}
	}
}

func (w *wrappedGoal[M, G]) stop(m M) {
	if w.running {
		w.running = false
		if w.stopper != nil {
			w.stopper.Stop(m)
		}
	}
}

func (w *wrappedGoal[M, G]) tick(m M) {
	if w.ticker != nil {
		w.ticker.Tick(m)
	}
}

// GoalSelector runs the goals of a mob by priority, ported from Java's
// GoalSelector.
type GoalSelector[M any, G Goal[M]] struct {
	goals          []*wrappedGoal[M, G]
	runningIndices []uint16
	locked         [goalFlagCount]*wrappedGoal[M, G]
	runningFlags   GoalFlag
	disabled       GoalFlag
}

// Add adds a goal with a priority, where a lower number goes first.
func (s *GoalSelector[M, G]) Add(priority int, g G) {
	w := &wrappedGoal[M, G]{
		goal:     g,
		priority: priority,
		flags:    g.Flags(),
	}
	w.continuer, _ = any(g).(goalContinuer[M])
	w.interrupter, _ = any(g).(goalInterruptable)
	w.starter, _ = any(g).(goalStarter[M])
	w.stopper, _ = any(g).(goalStopper[M])
	w.ticker, _ = any(g).(goalTicker[M])
	w.everyTicker, _ = any(g).(goalEveryTick)
	s.goals = append(s.goals, w)
}

// Remove stops and removes the goals for which f returns true.
func (s *GoalSelector[M, G]) Remove(m M, f func(G) bool) {
	kept := s.goals[:0]
	s.runningIndices = s.runningIndices[:0]
	s.runningFlags = 0
	for _, w := range s.goals {
		if f(w.goal) {
			s.clearLocked(w)
			w.stop(m)
			continue
		}
		if w.running {
			s.runningIndices = append(s.runningIndices, uint16(len(kept)))
			s.runningFlags |= w.flags
		}
		kept = append(kept, w)
	}
	clear(s.goals[len(kept):])
	s.goals = kept
}

// Running reports if a goal for which f returns true is running.
func (s *GoalSelector[M, G]) Running(f func(G) bool) bool {
	for _, idx := range s.runningIndices {
		w := s.goals[idx]
		if w.running && f(w.goal) {
			return true
		}
	}
	return false
}

// SetControlFlag enables or disables the goals that take over a flag.
func (s *GoalSelector[M, G]) SetControlFlag(flag GoalFlag, enabled bool) {
	if enabled {
		s.disabled &^= flag
	} else {
		s.disabled |= flag
	}
}

func (s *GoalSelector[M, G]) canReplaceAll(w *wrappedGoal[M, G]) bool {
	overlap := w.flags & s.runningFlags & goalFlagMask
	if overlap == 0 {
		return true
	}
	for overlap != 0 {
		i := bits.TrailingZeros8(uint8(overlap))
		overlap &^= 1 << i
		if locked := s.locked[i]; locked != nil && !locked.canBeReplacedBy(w) {
			return false
		}
	}
	return true
}

func (s *GoalSelector[M, G]) clearLocked(w *wrappedGoal[M, G]) {
	for mask := w.flags & goalFlagMask; mask != 0; {
		i := bits.TrailingZeros8(uint8(mask))
		mask &^= 1 << i
		if s.locked[i] == w {
			s.locked[i] = nil
		}
	}
	s.runningFlags &^= w.flags
}

func (s *GoalSelector[M, G]) stopRunning(w *wrappedGoal[M, G], m M) {
	s.clearLocked(w)
	w.stop(m)
	for i, idx := range s.runningIndices {
		if s.goals[idx] == w {
			s.runningIndices = slices.Delete(s.runningIndices, i, i+1)
			break
		}
	}
}

func (s *GoalSelector[M, G]) insertRunningIndex(idx uint16) {
	pos := len(s.runningIndices)
	for pos > 0 && s.runningIndices[pos-1] > idx {
		pos--
	}
	if pos == len(s.runningIndices) {
		s.runningIndices = append(s.runningIndices, idx)
		return
	}
	if s.runningIndices[pos] == idx {
		return
	}
	s.runningIndices = slices.Insert(s.runningIndices, pos, idx)
}

// Tick stops the goals that may no longer run, starts the goals that may
// and ticks the goals that run, as GoalSelector.tick.
func (s *GoalSelector[M, G]) Tick(m M) {
	kept := s.runningIndices[:0]
	for _, idx := range s.runningIndices {
		w := s.goals[idx]
		if !w.running {
			continue
		}
		if w.flags&s.disabled != 0 || !w.canContinue(m) {
			s.clearLocked(w)
			w.stop(m)
			continue
		}
		kept = append(kept, idx)
	}
	s.runningIndices = kept
	for i := 0; i < len(s.goals); i++ {
		w := s.goals[i]
		if w.running || w.flags&s.disabled != 0 || !s.canReplaceAll(w) || !w.goal.CanUse(m) {
			continue
		}
		for mask := w.flags & goalFlagMask; mask != 0; {
			bit := bits.TrailingZeros8(uint8(mask))
			mask &^= 1 << bit
			if locked := s.locked[bit]; locked != nil && locked != w {
				s.stopRunning(locked, m)
			}
			s.locked[bit] = w
		}
		s.runningFlags |= w.flags
		s.insertRunningIndex(uint16(i))
		w.start(m)
	}
	s.TickRunning(m, true)
}

// TickRunning ticks the running goals, or only those that need every tick
// unless all is set, as GoalSelector.tickRunningGoals.
func (s *GoalSelector[M, G]) TickRunning(m M, all bool) {
	for _, idx := range s.runningIndices {
		w := s.goals[idx]
		if w.running && (all || w.requiresEveryTick()) {
			w.tick(m)
		}
	}
}

// Len returns the number of registered goals.
func (s *GoalSelector[M, G]) Len() int { return len(s.goals) }

// At returns the goal at insertion index i and whether it is running.
func (s *GoalSelector[M, G]) At(i int) (G, bool) {
	w := s.goals[i]
	return w.goal, w.running
}

// CanStart reports whether the controls needed by goal i are available.
// This may call the current owners' IsInterruptable hooks.
func (s *GoalSelector[M, G]) CanStart(i int) bool {
	w := s.goals[i]
	return w.flags&s.disabled == 0 && s.canReplaceAll(w)
}
