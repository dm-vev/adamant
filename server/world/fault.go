package world

import (
	"fmt"
	"math"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/dm-vev/adamant/internal/faultcheck"
	"github.com/dm-vev/adamant/server/block/cube"
)

// faultState is the panics recovered in the world, the tick guard and the hooks
// of tests.
type faultState struct {
	// faults holds the log of the panics recovered in the world and the
	// offenders quarantined.
	faults faults
	// guard is the tick guard of the transactions of the owner.
	guard tickGuard
	// blockFaults holds the blocks whose ticks panicked.
	blockFaults blockFaults
	// stepFaults holds the subsystems of the tick that panicked, by name.
	stepFaults map[string]*stepFault
	// testTickHook, if not nil, is called by each tick that simulates,
	// before anything else of the world runs: tests make the bookkeeping
	// of the tick panic with it.
	testTickHook func(tx *Tx)
	// testClockHook, if not nil, is called by each tick that advances the
	// clock of the world, under the lock of its settings: a test panics in it.
	testClockHook func()
}

// FaultKind is the code of the game a recovered panic came from.
type FaultKind uint8

const (
	// FaultEntity is a panic of TickerEntity.Tick, of the ticks of an entity
	// before or after the blocks, or of the bookkeeping of the column loop for
	// an entity.
	FaultEntity FaultKind = iota + 1
	// FaultPlayer is a panic of the tick or the controller of a player.
	FaultPlayer
	// FaultBlockEntity is a panic of TickerBlock.Tick.
	FaultBlockEntity
	// FaultScheduledTick is a panic of a scheduled block or fluid tick.
	FaultScheduledTick
	// FaultRandomTick is a panic of a random tick or of precipitation.
	FaultRandomTick
	// FaultNeighbourUpdate is a panic of NeighbourUpdateTicker.
	FaultNeighbourUpdate
	// FaultSubsystem is a panic of a part of the tick of the world, as
	// lightning, the dragon fight, collisions, spawning, raids or redstone.
	FaultSubsystem
	// FaultTransaction is a panic of an Exec, Do or Call callback, of a
	// Tx.Defer callback, or of opening an entity for one.
	FaultTransaction
	// FaultSave is a panic capturing or writing a column.
	FaultSave
	// FaultGeneration is a panic of a generator worker or a light fill.
	FaultGeneration
	// FaultViewer is a panic of a Viewer shown a change of the world.
	FaultViewer
	// FaultFatal is a panic the tick could not blame on anything.
	FaultFatal
)

// String returns the name of the kind, as logs show it.
func (k FaultKind) String() string {
	switch k {
	case FaultEntity:
		return "entity"
	case FaultPlayer:
		return "player"
	case FaultBlockEntity:
		return "block entity"
	case FaultScheduledTick:
		return "scheduled tick"
	case FaultRandomTick:
		return "random tick"
	case FaultNeighbourUpdate:
		return "neighbour update"
	case FaultSubsystem:
		return "subsystem"
	case FaultTransaction:
		return "transaction"
	case FaultSave:
		return "save"
	case FaultGeneration:
		return "generation"
	case FaultViewer:
		return "viewer"
	case FaultFatal:
		return "fatal"
	}
	return fmt.Sprintf("FaultKind(%d)", uint8(k))
}

// Fault is a recovered panic and what it is blamed on.
type Fault struct {
	Kind  FaultKind
	World *World
	// Type is the entity type, the block name or the subsystem the fault is
	// blamed on.
	Type string
	// Pos is the position of the block, or of the block the entity was in.
	Pos cube.Pos
	// Entity is the entity the fault is blamed on, if any.
	Entity *EntityHandle
	// Value is the recovered panic value and Stack the stack of the
	// goroutine that panicked.
	Value any
	Stack []byte
	// Count is how many panics the offender had within FaultWindow, this
	// one included. Quarantined is set once Count reached FaultLimit.
	Count       int
	Quarantined bool
}

// check tells tests of the panic of f, which every recovery site of the
// world turns into a fault: one that no test expects fails its package. A
// fault without a value is not of a panic, as a panic value is never nil, but
// one that a test makes up to see the log of faults.
func (f Fault) check() {
	if f.Value == nil {
		return
	}
	faultcheck.ReportStack("world "+f.Kind.String()+" "+f.Type, f.Value, f.Stack)
}

const (
	// FaultLimit panics of one offender within FaultWindow ticks quarantine
	// it: it no longer ticks, but is still saved.
	FaultLimit = 3
	// FaultWindow is the window, in ticks, that FaultLimit counts panics
	// in: 60 seconds.
	FaultWindow = 1200
)

// newFault returns a fault of kind for the recovered value r, with the
// stack of the calling goroutine, which is that of the panic in a deferred
// function.
func newFault(kind FaultKind, r any) Fault {
	return Fault{Kind: kind, Value: r, Stack: debug.Stack()}
}

// panicSite returns the function that panicked, when called by a function
// deferred while panicking: the first function below the panic that is not
// of the runtime.
func panicSite() string {
	var pcs [48]uintptr
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs[:])])
	panicking := false
	for {
		fr, more := frames.Next()
		if panicking && !strings.HasPrefix(fr.Function, "runtime.") {
			return fr.Function
		}
		if fr.Function == "runtime.gopanic" {
			panicking = true
		}
		if !more {
			return "unknown"
		}
	}
}

// faultCount counts the panics of one offender within FaultWindow ticks of
// the first one it counted.
type faultCount struct {
	n     uint8
	since int64
}

// add counts a panic at tick and returns how many panics it counted in
// the window, this one included. The count starts again once FaultWindow
// ticks passed since the first panic of the window.
func (c *faultCount) add(tick int64) int {
	if c.n == 0 || tick-c.since >= FaultWindow || tick < c.since {
		c.n, c.since = 0, tick
	}
	if c.n < math.MaxUint8 {
		c.n++
	}
	return int(c.n)
}

// count sets the Count and Quarantined of f from c, counting a panic at
// tick, and returns whether the offender is to be quarantined.
func (c *faultCount) count(f *Fault, tick int64) bool {
	f.Count = c.add(tick)
	f.Quarantined = f.Count >= FaultLimit
	return f.Quarantined
}

// stepFaultLimit is how many ticks in a row a subsystem of the tick may
// panic in before the world fails.
const stepFaultLimit = 20

// stepFault is what a world keeps of the panics of a subsystem of its
// tick: the last tick it panicked in, and how many ticks in a row up to it.
type stepFault struct {
	tick  int64
	ticks int
}

// step runs f, the subsystem name of the tick at tick, and reports whether
// it ended without a panic. A panic ends the subsystem for this tick and is
// blamed on it. Once it panicked in stepFaultLimit ticks in a row, the world
// fails: what it is part of, the world, is what breaks.
func (w *World) step(tx *Tx, tick int64, name string, f func(tx *Tx)) (ok bool) {
	defer func() {
		if r := recover(); r != nil {
			w.stepPanicked(tick, name, r)
		}
	}()
	f(tx)
	return true
}

// stepPanicked blames the panic r of the subsystem name at tick on it,
// failing the world once it panicked in stepFaultLimit ticks in a row.
func (w *World) stepPanicked(tick int64, name string, r any) {
	f := newFault(FaultSubsystem, r)
	f.Type = name
	w.faults.mu.Lock()
	s := w.stepFaults[name]
	if s == nil {
		if w.stepFaults == nil {
			w.stepFaults = make(map[string]*stepFault)
		}
		s = &stepFault{}
		w.stepFaults[name] = s
	}
	// Several failures in one tick contribute one tick to the streak.
	if s.ticks == 0 || tick != s.tick {
		if tick != s.tick+1 {
			s.ticks = 0
		}
		s.tick, s.ticks = tick, s.ticks+1
	}
	f.Count = s.ticks
	w.faults.mu.Unlock()
	w.reportFault(f, quarantineKey{})
	if f.Count >= stepFaultLimit {
		w.fail(f)
	}
}
