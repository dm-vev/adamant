package entity

import "github.com/dm-vev/adamant/server/entity/ai"

// GoalFlag identifies the controls a goal takes over while running.
type GoalFlag = ai.GoalFlag

const (
	GoalMove   = ai.GoalMove
	GoalLook   = ai.GoalLook
	GoalJump   = ai.GoalJump
	GoalTarget = ai.GoalTarget
)

// GoalSelector schedules goals for an entity mob.
type GoalSelector = ai.GoalSelector[*Mob, Goal]

// Goal is a goal of a mob, ported from Java's Goal. Besides CanUse, a goal
// may implement the optional methods a Java goal overrides: CanContinueToUse,
// IsInterruptable, Start, Stop, RequiresUpdateEveryTick and Tick.
type Goal interface {
	// Flags returns the controls the goal takes over.
	Flags() GoalFlag
	// CanUse reports if the goal should start running.
	CanUse(m *Mob) bool
}

// Keep the optional hooks instantiated for *Mob. The implementation
// snapshot checks which concrete goals implement each of these methods.
type (
	goalContinuer     interface{ CanContinueToUse(m *Mob) bool }
	goalInterruptable interface{ IsInterruptable() bool }
	goalStarter       interface{ Start(m *Mob) }
	goalStopper       interface{ Stop(m *Mob) }
	goalTicker        interface{ Tick(m *Mob) }
	goalEveryTick     interface{ RequiresUpdateEveryTick() bool }
)

// goalFlags may be embedded by goals to hold their flags.
type goalFlags struct{ flags GoalFlag }

// Flags ...
func (g *goalFlags) Flags() GoalFlag { return g.flags }

// setFlags replaces the flags of the goal, as Goal.setFlags.
func (g *goalFlags) setFlags(f GoalFlag) { g.flags = f }

// reducedTickDelay halves a tick delay for goals updated every other tick,
// as Goal.reducedTickDelay.
func reducedTickDelay(ticks int) int {
	return (ticks + 1) / 2
}

// adjustedTickDelay returns ticks for a goal updated every tick and the
// reduced delay otherwise, as Goal.adjustedTickDelay.
func adjustedTickDelay(g Goal, ticks int) int {
	if goalRequiresEveryTick(g) {
		return ticks
	}
	return reducedTickDelay(ticks)
}

func goalCanContinue(g Goal, m *Mob) bool {
	if c, ok := g.(goalContinuer); ok {
		return c.CanContinueToUse(m)
	}
	return g.CanUse(m)
}

func goalIsInterruptable(g Goal) bool {
	if i, ok := g.(goalInterruptable); ok {
		return i.IsInterruptable()
	}
	return true
}

func goalRequiresEveryTick(g Goal) bool {
	if e, ok := g.(goalEveryTick); ok {
		return e.RequiresUpdateEveryTick()
	}
	return false
}
