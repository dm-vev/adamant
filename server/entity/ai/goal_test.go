package ai

import "testing"

type testMob struct{}

type stageBStaticGoal struct {
	flags       GoalFlag
	canUse      bool
	canContinue bool
	everyTick   bool

	starts int
	stops  int
	ticks  int
}

func (g *stageBStaticGoal) Flags() GoalFlag                { return g.flags }
func (g *stageBStaticGoal) CanUse(*testMob) bool           { return g.canUse }
func (g *stageBStaticGoal) CanContinueToUse(*testMob) bool { return g.canContinue }
func (g *stageBStaticGoal) Start(*testMob)                 { g.starts++ }
func (g *stageBStaticGoal) Stop(*testMob)                  { g.stops++ }
func (g *stageBStaticGoal) Tick(*testMob)                  { g.ticks++ }
func (g *stageBStaticGoal) RequiresUpdateEveryTick() bool  { return g.everyTick }

type stageBDynamicInterruptGoal struct {
	flags         GoalFlag
	canUse        bool
	interruptable bool
	starts        int
	stops         int
}

func (g *stageBDynamicInterruptGoal) Flags() GoalFlag       { return g.flags }
func (g *stageBDynamicInterruptGoal) CanUse(*testMob) bool  { return g.canUse }
func (g *stageBDynamicInterruptGoal) IsInterruptable() bool { return g.interruptable }
func (g *stageBDynamicInterruptGoal) Start(*testMob)        { g.starts++ }
func (g *stageBDynamicInterruptGoal) Stop(*testMob)         { g.stops++ }

type stageBMinimalGoal struct {
	canUse bool
}

func (g *stageBMinimalGoal) Flags() GoalFlag      { return GoalLook }
func (g *stageBMinimalGoal) CanUse(*testMob) bool { return g.canUse }

func TestStageBGoalSelectorFlagsAndHooks(t *testing.T) {
	t.Parallel()
	var s GoalSelector[*testMob, Goal[*testMob]]

	low := &stageBStaticGoal{flags: GoalMove, canUse: true, canContinue: true}
	dyn := &stageBDynamicInterruptGoal{flags: GoalMove, canUse: true, interruptable: false}
	look := &stageBMinimalGoal{canUse: true}

	s.Add(2, low)
	s.Add(1, dyn)
	s.Add(3, look)

	// On first tick, lower priority number `dyn` (priority 1) stops `low`?
	// Goals run in slice order: low starts (flag Move), then dyn sees locked Move -> not higher priority? Wait: dyn has priority 1 < 2, so it pre-empts low.
	// Wait: dyn has interruptable=false initially so once running it cannot be pre-empted until interruptable=true.
	high := &stageBStaticGoal{flags: GoalMove, canUse: false, canContinue: true, everyTick: true}
	s.Add(0, high)

	s.Tick(nil)
	if low.starts != 1 || low.stops != 1 {
		t.Fatalf("low starts/stops = (%d, %d), want (1, 1) after pre-emption by dyn", low.starts, low.stops)
	}
	if dyn.starts != 1 || dyn.stops != 0 {
		t.Fatalf("dyn starts/stops = (%d, %d), want (1, 0)", dyn.starts, dyn.stops)
	}
	if s.runningFlags != (GoalMove | GoalLook) {
		t.Fatalf("runningFlags = %#x, want %#x", s.runningFlags, GoalMove|GoalLook)
	}

	// Non-interruptable dyn blocks even priority-0 high goal.
	high.canUse = true
	s.Tick(nil)
	if high.starts != 0 || dyn.stops != 0 {
		t.Fatalf("non-interruptable dyn was pre-empted: high.starts=%d dyn.stops=%d", high.starts, dyn.stops)
	}

	// Dynamic toggle allows priority-0 high goal to replace dyn, and TickRunning(nil, false) skips non-everyTick goals.
	dyn.interruptable = true
	dyn.canUse = false
	s.Tick(nil)
	if high.starts != 1 || high.ticks != 1 || dyn.stops != 1 {
		t.Fatalf("high failed to pre-empt after interruptable=true: high=(%d,%d) dyn.stops=%d", high.starts, high.ticks, dyn.stops)
	}
	s.TickRunning(nil, false)
	if high.ticks != 2 {
		t.Fatalf("high.ticks = %d, want 2 on everyTick=true", high.ticks)
	}
	if !s.Running(func(g Goal[*testMob]) bool { return g == high }) {
		t.Fatal("expected high to report Running")
	}

	// Disabling GoalLook stops minimal goal `look` without needing an explicit Stop hook.
	s.SetControlFlag(GoalLook, false)
	s.Tick(nil)
	if s.runningFlags != GoalMove {
		t.Fatalf("runningFlags after disabling GoalLook = %#x, want %#x", s.runningFlags, GoalMove)
	}

	// Remove clears locked/runningFlags and stops high.
	s.Remove(nil, func(g Goal[*testMob]) bool { return g == high })
	if high.stops != 1 || s.runningFlags != 0 || s.Running(func(g Goal[*testMob]) bool { return g == high }) {
		t.Fatalf("Remove state invalid: high.stops=%d runningFlags=%#x", high.stops, s.runningFlags)
	}
}
