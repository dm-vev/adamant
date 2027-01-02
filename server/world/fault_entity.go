package world

import (
	"fmt"

	"github.com/dm-vev/adamant/server/block/cube"
)

// tickGuard is the guard of a transaction ticking entities: the owner's, or
// a region's, as each region has its own transaction.
type tickGuard struct {
	// ticking is the innermost entity whose behaviour runs, nil between
	// entities.
	ticking *EntityHandle
}

// guard returns the tick guard of tx.
func (tx *Tx) guard() *tickGuard {
	if r := tx.region; r != nil {
		return &r.guard
	}
	return &tx.w.guard
}

// FailingViewer is a Viewer told when it panicked as it was shown a change
// of the world, as the changes of the blocks of a column. A session closes
// its connection. A Viewer that is not one is left as it is once the panic
// was logged.
type FailingViewer interface {
	Viewer
	// ViewFailed is called on the owner of the world, after the panic of
	// the viewer was logged.
	ViewFailed()
}

// view shows v a change of the world through f, blaming a panic of f on v
// (viewerPanicked) instead of on the tick that showed it.
func (w *World) view(v Viewer, f func(v Viewer)) {
	defer func() {
		if r := recover(); r != nil {
			w.viewerPanicked(v, r)
		}
	}()
	f(v)
}

// viewerPanicked blames the panic r of the viewer v on it, and tells it if
// it is a FailingViewer. It is called by a function deferred while v
// panics, so that the fault has the stack of the panic.
func (w *World) viewerPanicked(v Viewer, r any) {
	f := newFault(FaultViewer, r)
	f.Type = fmt.Sprintf("%T", v)
	w.reportFault(f, quarantineKey{})
	fv, ok := v.(FailingViewer)
	if !ok {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			g := newFault(FaultViewer, r)
			g.Type = fmt.Sprintf("%T", v)
			w.reportFault(g, quarantineKey{})
		}
	}()
	fv.ViewFailed()
}

// TickFaulter is an entity that handles a panic of its own tick or of its
// controller, instead of being quarantined. Player implements it by
// disconnecting with an internal error, which saves it.
type TickFaulter interface {
	// TickPanicked is called with the fault of the panic, on the owner of
	// the world, after it was logged.
	TickPanicked(tx *Tx, f Fault)
}

// blameEntity counts the fault f, of a panic at tick, against the entity
// of handle, quarantining it once it reached FaultLimit, and reports it. An
// entity that is a TickFaulter handles the fault itself instead, on the
// owner: at once in a transaction of the owner, after the phase in one of
// a region.
func (w *World) blameEntity(tx *Tx, tick int64, handle *EntityHandle, f Fault) {
	state := handle.state
	if state == nil {
		w.reportFault(f, quarantineKey{})
		return
	}
	if _, ok := state.ent.(TickFaulter); ok {
		f.World = w
		if f.Type == "minecraft:player" {
			f.Kind = FaultPlayer
		}
		w.reportFault(f, quarantineKey{})
		tx.deferToOwner(func(tx *Tx) {
			if handle.state != state {
				// It left the world in the meantime.
				return
			}
			w.tickPanicked(tx, handle, state, f)
		})
		return
	}
	if state.faults.count(&f, tick) {
		state.quarantined = true
	}
	w.reportFault(f, quarantineKey{entity: handle})
}

// ActOn runs f, in which a step of the tick of the world acts on the entity
// e alone, as waking a sleeper or pushing a mob does, and reports whether f
// ended without a panic. A panic of f is blamed on e, as one of its own
// tick: a player is disconnected (D2), and another entity counts towards
// its quarantine (D1). The step goes on with its next entity. An entity in
// quarantine is not acted on, and ActOn returns false for it.
func (tx *Tx) ActOn(e Entity, f func()) (ok bool) {
	handle := e.H()
	state := handle.state
	if state != nil && state.quarantined {
		return false
	}
	defer func() {
		if r := recover(); r != nil {
			tx.actPanicked(handle, state, r)
		}
	}()
	f()
	return true
}

// actPanicked blames the panic r of ActOn on the entity of handle. In a
// region holding the state regions share, the panic goes on to the guard of
// the region, which releases the state before it blames anyone.
func (tx *Tx) actPanicked(handle *EntityHandle, state *entityState, r any) {
	if rg := tx.region; rg != nil && rg.locked != 0 {
		panic(r)
	}
	f := newFault(FaultEntity, r)
	f.Type, f.Pos, f.Entity = handle.typeID, cube.PosFromVec3(handle.data.Pos), handle
	if handle.state != state {
		// A callback may have removed and reinserted the handle. Only
		// the original membership can be blamed for the callback.
		tx.w.reportFault(f, quarantineKey{})
		return
	}
	tx.w.blameEntity(tx, tx.CurrentTick(), handle, f)
}

// tickPanicked has the entity of handle, a TickFaulter, handle the fault f.
// A panic of it is reported as a fault of the transaction.
func (w *World) tickPanicked(tx *Tx, handle *EntityHandle, state *entityState, f Fault) {
	defer func() {
		if r := recover(); r != nil {
			g := newFault(FaultTransaction, r)
			g.Type = panicSite()
			w.reportFault(g, quarantineKey{})
		}
	}()
	// Bound to tx, as the transaction the entity panicked in, a region's
	// perhaps, may have ended.
	if tf, ok := state.entity(tx, handle).(TickFaulter); ok {
		tf.TickPanicked(tx, f)
	}
}

// forgetEntity takes the entity of handle, whose state in the world is
// state, out of quarantine, as it leaves the world.
func (w *World) forgetEntity(handle *EntityHandle, state *entityState) {
	if state != nil && state.quarantined {
		w.release(quarantineKey{entity: handle})
	}
}
