package world

import (
	"sync"
	"time"
)

// txQueue is the queue of transactions of the world, and the count of scheduled
// work that close drains.
type txQueue struct {
	queue         chan transaction
	queueClosing  chan struct{}
	queueMu       sync.Mutex
	queueClosed   bool
	queueOverflow []transaction
	queueWake     chan struct{}
	queueing      sync.WaitGroup
	// scheduleMu serialises task scheduling against the close transitions
	// below. scheduling counts in-flight scheduled work that close must drain.
	scheduleMu sync.Mutex
	scheduling sync.WaitGroup
	// syncMu serialises transactions across goroutines on a Synchronous World
	// (such as background EntityHandle.scheduleAfter or DoAfter timers racing
	// with AdvanceTick), while remaining re-entrant for nested transactions on
	// the same goroutine.
	syncMu    sync.Mutex
	syncCond  *sync.Cond
	syncOwner uint64
	syncDepth int
}

// lockSync acquires re-entrant ownership of a Synchronous World for the
// calling goroutine.
func (w *World) lockSync() {
	id := goroutineID()
	w.syncMu.Lock()
	for w.syncDepth > 0 && w.syncOwner != id {
		if w.syncCond == nil {
			w.syncCond = sync.NewCond(&w.syncMu)
		}
		w.syncCond.Wait()
	}
	w.syncOwner = id
	w.syncDepth++
	w.syncMu.Unlock()
}

// unlockSync releases one re-entrant level of Synchronous World ownership.
func (w *World) unlockSync() {
	w.syncMu.Lock()
	w.syncDepth--
	if w.syncDepth == 0 {
		w.syncOwner = 0
		if w.syncCond != nil {
			w.syncCond.Broadcast()
		}
	}
	w.syncMu.Unlock()
}

// suspendSync temporarily releases Synchronous World ownership held by the
// calling goroutine while waiting for background scheduled tasks to drain.
func (w *World) suspendSync() int {
	id := goroutineID()
	if id == 0 {
		return 0
	}
	w.syncMu.Lock()
	if w.syncDepth == 0 || w.syncOwner != id {
		w.syncMu.Unlock()
		return 0
	}
	depth := w.syncDepth
	w.syncDepth = 0
	w.syncOwner = 0
	if w.syncCond != nil {
		w.syncCond.Broadcast()
	}
	w.syncMu.Unlock()
	return depth
}

// resumeSync restores Synchronous World ownership after suspendSync.
func (w *World) resumeSync(depth int) {
	if depth <= 0 {
		return
	}
	id := goroutineID()
	w.syncMu.Lock()
	for w.syncDepth > 0 && w.syncOwner != id {
		if w.syncCond == nil {
			w.syncCond = sync.NewCond(&w.syncMu)
		}
		w.syncCond.Wait()
	}
	w.syncOwner = id
	w.syncDepth += depth
	w.syncMu.Unlock()
}

// transaction is a type that may be added to the transaction queue of a World.
// Its Run method is called when the transaction is taken out of the queue.
type transaction interface {
	Run(w *World)
}

// execFunc is a function that performs a synchronised transaction on a World.
type execFunc func(tx *Tx)

// ExecFunc is kept for Adamant callers that still use the legacy blocking API.
type ExecFunc func(tx *Tx)

// Exec performs a legacy blocking transaction. New off-owner code should use
// Do or Call so scheduling cannot block the caller when the queue is full.
//
// A panic of f is logged as a fault of the transaction, with the caller of
// Exec, and ends the transaction: the channel still closes.
func (w *World) Exec(f ExecFunc) <-chan struct{} {
	return w.execNormal(normalTransaction{f: f, caller: callerPC(0)})
}

// exec runs f on the World, bypassing the closed check that Do/DoAfter/Call
// apply — reserved for the World's own machinery (ticking, saving, chunk
// unload, the close transaction), which must queue work after close begins.
// The returned channel closes when done; waiting on it from the owner deadlocks.
func (w *World) exec(f execFunc) <-chan struct{} {
	return w.execNormal(normalTransaction{f: f, caller: callerPC(0)})
}

// execTick runs the tick f on the World as exec does. A tick has panic
// boundaries of its own.
func (w *World) execTick(f execFunc) <-chan struct{} {
	return w.execNormal(normalTransaction{f: f, tick: true})
}

// execNormal queues ntx, giving it a channel that closes once it ran.
func (w *World) execNormal(ntx normalTransaction) <-chan struct{} {
	c := make(chan struct{})
	if w == nil {
		// Nil worlds are treated as no-ops; return a closed channel so callers don't block.
		close(c)
		return c
	}
	ntx.c = c
	if w.conf.Synchronous {
		w.lockSync()
		defer w.unlockSync()
		ntx.Run(w)
		return c
	}
	if !w.enqueueTransaction(ntx) {
		close(c)
	}
	return c
}

func (w *World) weakExec(valid func() bool, cond *sync.Cond, f execFunc, allowClosed bool) <-chan bool {
	c := make(chan bool, 1)
	if w.conf.Synchronous {
		if w.closed.Load() && !w.closeAcceptingEntityTasks.Load() && !allowClosed {
			c <- false
			return c
		}
		// As in weakTransaction.Run, f must not run under cond.L: it may relock
		// it (e.g. through RemoveEntity), and another transaction currently
		// holding lockSync may also need cond.L.
		cond.L.Unlock()
		w.lockSync()
		run := false
		func() {
			defer func() {
				w.unlockSync()
				cond.L.Lock()
				c <- run
				cond.Broadcast()
			}()
			run = (!w.closed.Load() || w.closeAcceptingEntityTasks.Load() || allowClosed) && (valid == nil || valid())
			if !run {
				return
			}
			tx := newTx(w)
			defer func() {
				tx.close()
				if r := recover(); r != nil {
					flt := newFault(FaultTransaction, r)
					flt.Type = panicSite()
					w.reportFault(flt, quarantineKey{})
				}
			}()
			f(tx)
			tx.close()
			tx.runDeferred()
		}()
		return c
	}
	w.scheduleMu.Lock()
	if w.closed.Load() && !w.closeAcceptingEntityTasks.Load() && !allowClosed {
		w.scheduleMu.Unlock()
		c <- false
		return c
	}
	wtx := weakTransaction{c: c, f: f, valid: valid, cond: cond}
	if !w.enqueueTransaction(wtx) {
		c <- false
	}
	w.scheduleMu.Unlock()
	return c
}

// enqueueTransaction queues tx without blocking the owner. Once the bounded
// channel fills, the owner drains the overflow itself instead of creating one
// blocked goroutine per request. It returns false if the queue is closed.
func (w *World) enqueueTransaction(tx transaction) bool {
	w.queueMu.Lock()
	defer w.queueMu.Unlock()
	if w.queueClosed {
		return false
	}

	if len(w.queueOverflow) == 0 {
		select {
		case w.queue <- tx:
			return true
		default:
		}
	}
	w.queueOverflow = append(w.queueOverflow, tx)
	select {
	case w.queueWake <- struct{}{}:
	default:
	}
	return true
}

func (w *World) nextOverflowTransaction() (transaction, bool) {
	w.queueMu.Lock()
	defer w.queueMu.Unlock()
	if len(w.queueOverflow) == 0 {
		return nil, false
	}
	tx := w.queueOverflow[0]
	w.queueOverflow[0] = nil
	w.queueOverflow = w.queueOverflow[1:]
	return tx, true
}

// runOverflowTransaction runs the oldest transaction of the overflow, if
// any, and reports whether it ran one.
func (w *World) runOverflowTransaction() bool {
	tx, ok := w.nextOverflowTransaction()
	if !ok {
		return false
	}
	w.runTransaction(tx)
	return true
}

// handleTransactions continuously reads transactions from the queue and runs
// them.
func (w *World) handleTransactions() {
	if id, entered := enterOwner(w); entered {
		defer leaveOwner(id)
	}
	for {
		select {
		case tx := <-w.queue:
			w.runTransaction(tx)
			// A queue that never empties, as the ticks and requests of an
			// owner that cannot keep up keep it, must not starve the
			// overflow: one of it runs after each transaction of the queue.
			w.runOverflowTransaction()
			continue
		default:
		}
		if w.runOverflowTransaction() {
			continue
		}
		select {
		case tx := <-w.queue:
			w.runTransaction(tx)
			w.runOverflowTransaction()
		case <-w.queueWake:
		case <-w.queueClosing:
			w.drainQueue()
			w.queueing.Done()
			return
		}
	}
}

func (w *World) drainQueue() {
	for {
		select {
		case tx := <-w.queue:
			w.runTransaction(tx)
			continue
		default:
		}
		if !w.runOverflowTransaction() {
			return
		}
	}
}

// runTransaction runs tx and then spreads the light of the chunks that
// became complete during it, as chunks finishing generation do. Light
// readers bring it up to date anyway, but spreading it here, between ticks,
// keeps a tick from first spreading the light of every chunk generated
// since the last one, as Java lights chunks off its main thread.
func (w *World) runTransaction(tx transaction) {
	start := time.Now()
	tx.Run(w)
	if len(w.pendingSpreads) > 0 {
		w.flushSpreads()
	}
	w.stats.OwnerBusy.Add(uint64(time.Since(start)))
}
