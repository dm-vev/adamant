package world

import (
	"runtime/debug"
	"sync/atomic"

	"github.com/dm-vev/adamant/server/block/cube"
)

func cancelled(c <-chan struct{}) bool {
	if c == nil {
		return false
	}
	select {
	case <-c:
		return true
	default:
		return false
	}
}

// execWorld uses a sync.Cond to synchronise access to the handler's world. We
// are dealing with a rather complicated synchronisation pattern here. The goal
// for execWorld is to block until e.w becomes accessible. Meanwhile, World.exec
// may also affect e.w, which execWorld needs to deal with. If opening the
// entity for f panics, f is not called and execWorld returns the panic as a
// *PanicError.
func (e *EntityHandle) execWorld(f func(tx *Tx, e Entity), weak bool, cancel <-chan struct{}, allowedCloseWorld *World) (bool, error) {
	var openErr atomic.Pointer[PanicError]
	run := e.execWorldOpened(f, weak, cancel, allowedCloseWorld, &openErr)
	if err := openErr.Load(); err != nil {
		return run, err
	}
	return run, nil
}

// execWorldOpened is execWorld, storing a panic of opening the entity in
// openErr.
func (e *EntityHandle) execWorldOpened(f func(tx *Tx, e Entity), weak bool, cancel <-chan struct{}, allowedCloseWorld *World, openErr *atomic.Pointer[PanicError]) bool {
	e.cond.L.Lock()
	for e.w == nil || (e.w != closeWorld && (!e.worldReady || (!weak && e.weakTxActive))) {
		if cancelled(cancel) {
			if weak {
				e.clearWeakTxActiveLocked()
			}
			e.cond.L.Unlock()
			return false
		}
		// Wait suspends the current goroutine and unlocks e.cond.L, until
		// e.cond.Broadcast() is called. After this, one of the goroutines
		// waiting will acquire a lock of e.cond.L again. This means that only
		// one goroutine will run the code after this simultaneously.
		e.cond.Wait()
	}
	if cancelled(cancel) {
		if weak {
			e.clearWeakTxActiveLocked()
		}
		e.cond.L.Unlock()
		return false
	}
	// If a goroutine manages to exit the for loop, it will have acquired a lock
	// on e.cond.L. This also means that e.w can be assumed to not be nil here.
	// Because of the lock on e.cond.L, no other transaction will be able to
	// change e.w until we finish. e.worldless is set to true in
	// e.unsetAndLockWorld(), where the entity's world is removed.
	e.worldless.Store(false)
	if e.w == closeWorld {
		// EntityHandle was closed. No need to continue.
		if weak {
			e.clearWeakTxActiveLocked()
		}
		e.cond.L.Unlock()
		return false
	}
	if e.w.closed.Load() && !e.w.closeAcceptingEntityTasks.Load() && e.w != allowedCloseWorld {
		if weak {
			e.clearWeakTxActiveLocked()
		}
		e.cond.L.Unlock()
		return false
	}
	// We now arrive at the more complicated part. When we call e.w.exec(), our
	// transaction must await earlier transactions in the world. If one of those
	// earlier transactions tries to change e.w (through e.unsetAndLockWorld()
	// or e.setAndUnlockWorld()), it must lock e.cond.L. This would lead to a
	// deadlock, because we already have e.cond.L locked here.
	// We work around this with so-called "weak transactions". This is a
	// transaction that may be invalidated before it is executed. In this case,
	// this invalidation happens by setting e.worldless to true. If the
	// transaction turns out to be invalidated (ret == false), we simply try
	// again, this time with e.execWorld(f, true) to make this goroutine bypass
	// any goroutines still awaiting e.cond.
	var ran atomic.Bool
	ret := e.weakExec(func(tx *Tx) {
		ent, ok, err := e.openFor(tx)
		if err != nil {
			// The task fails with the panic: trying again would open it
			// again.
			openErr.Store(err)
			tx.w.reportFault(Fault{Kind: FaultTransaction, Type: e.t.EncodeEntity(), Pos: cube.PosFromVec3(e.data.Pos), Entity: e, Value: err.Value, Stack: err.Stack}, quarantineKey{})
			ran.Store(true)
			return
		}
		if !ok {
			return
		}
		ran.Store(true)
		f(tx, ent)
	}, allowedCloseWorld)
	if !ret && e.w != nil && e.w != closeWorld && e.w.closed.Load() && !e.w.closeAcceptingEntityTasks.Load() && e.w != allowedCloseWorld {
		e.clearWeakTxActiveLocked()
		e.cond.L.Unlock()
		return false
	}
	e.cond.L.Unlock()

	if ran.Load() {
		return true
	}
	if !ret {
		// Our weak transaction was suspended. We try again, this time with
		// e.execWorld(f, true) to make this goroutine bypass any goroutines
		// still awaiting e.cond.
		return e.execWorldOpened(f, true, cancel, allowedCloseWorld, openErr)
	}
	return true
}

// openFor opens the entity of the handle for a task in tx, under the lock of
// the handle, unless the handle left the world of tx. A panic of opening it
// is returned, the lock released.
func (e *EntityHandle) openFor(tx *Tx) (ent Entity, ok bool, err *PanicError) {
	e.cond.L.Lock()
	defer e.cond.L.Unlock()
	defer func() {
		if r := recover(); r != nil {
			ent, ok, err = nil, false, &PanicError{Value: r, Stack: debug.Stack()}
		}
	}()
	if e.w != tx.World() {
		return nil, false, nil
	}
	if e.state == nil {
		return e.t.Open(tx, e, &e.data), true, nil
	}
	return e.state.entity(tx, e), true, nil
}

// weakExec performs a "weak transaction". It adds a transaction to the world
// that is invalidated when e.worldless is set to true. In this case, weakExec
// returns false. If the weak transaction is successfully executed, it returns
// true, and any calls to execWorld waiting on e.cond are awakened. The goal of
// weakExec is to suspend the current goroutine and unlock e.cond.L while
// waiting for previous transactions to finish.
func (e *EntityHandle) weakExec(f execFunc, allowedCloseWorld *World) bool {
	e.weakTxActive = true
	w, version := e.w, e.worldVersion.Load()

	// We create a weak transaction and start a for loop to listen for the
	// length of the channel. This might look weird, but the crucial part here
	// is the call to e.cond.Wait(), which unlocks e.cond.L. This is required
	// to prevent a deadlock if an earlier transaction tries to change e.w.
	c := w.weakExec(func() bool {
		return e.worldVersion.Load() == version && !e.worldless.Load()
	}, e.cond, f, w == allowedCloseWorld)
	for len(c) == 0 && e.w != closeWorld {
		// Calling e.cond.Wait() here will free the lock on e.cond.L until our
		// transaction finishes. e.w.weakExec() ensures that e.cond.Broadcast()
		// is called once the transaction finished/is suspended, so we can
		// continue after that.
		e.cond.Wait()
	}
	if e.w != closeWorld && !<-c {
		// Weak transaction was suspended. Return false and try again.
		return false
	}
	// After setting e.weakTxActive back to false, we must Broadcast to make
	// sure any goroutines waiting in e.execWorld as a result of the
	// e.weakTxActive condition can continue.
	closed := e.w == closeWorld
	e.weakTxActive = false
	e.cond.Broadcast()
	return !closed
}

func (e *EntityHandle) clearWeakTxActiveLocked() {
	if e.weakTxActive {
		e.weakTxActive = false
		e.cond.Broadcast()
	}
}
