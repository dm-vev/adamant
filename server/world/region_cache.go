package world

import (
	"maps"
	"sync"
	"sync/atomic"

	"github.com/dm-vev/adamant/server/internal/parallel"
)

// ridCache caches a value for each block runtime ID. Regions read it at
// once: it is replaced rather than changed when a value is added.
type ridCache[T any] struct {
	values atomic.Pointer[map[uint32]T]
	mu     sync.Mutex
}

// load returns the value cached for rid.
func (c *ridCache[T]) load(rid uint32) (T, bool) {
	if values := c.values.Load(); values != nil {
		v, ok := (*values)[rid]
		return v, ok
	}
	var zero T
	return zero, false
}

// store caches v for rid.
func (c *ridCache[T]) store(rid uint32, v T) {
	c.mu.Lock()
	defer c.mu.Unlock()
	next := make(map[uint32]T, 1)
	if values := c.values.Load(); values != nil {
		next = maps.Clone(*values)
	}
	next[rid] = v
	c.values.Store(&next)
}

// Local returns the value kept under key for the goroutine running tx,
// calling newValue to make it the first time. The world owner keeps one set
// of values, and each worker of the parallel phases of the world one of its
// own, kept from one phase to the next, so that a value is never used by two
// goroutines at once: caches the owner keeps for the world, such as Java's
// PathTypeCache, stay safe when regions tick at once.
func (tx *Tx) Local(key any, newValue func() any) any {
	if tx.lastLocal.value != nil && tx.lastLocal.key == key {
		return tx.lastLocal.value
	}
	locals := tx.w.workerLocals[0]
	if r := tx.region; r != nil {
		locals = r.locals
	}
	return tx.lastLocal.find(locals, key, newValue)
}

// Local returns the value kept under key for the worker reading through v,
// as Tx.Local does for a transaction.
func (v *ReadView) Local(key any, newValue func() any) any {
	if v.lastLocal.value != nil && v.lastLocal.key == key {
		return v.lastLocal.value
	}
	return v.lastLocal.find(v.locals, key, newValue)
}

// lastLocal remembers the value Local returned last, as callers often ask
// for the same one many times in a row.
type lastLocal struct {
	key, value any
}

// find returns the value under key in locals, making it with newValue if
// there is none, and remembers it.
func (l *lastLocal) find(locals map[any]any, key any, newValue func() any) any {
	v, ok := locals[key]
	if !ok {
		v = newValue()
		locals[key] = v
	}
	l.key, l.value = key, v
	return v
}

// growWorkerLocals makes sure workerLocals has the values of every worker
// of a parallel phase. The first are the owner's: the first worker of a
// phase runs on the owner.
func (w *World) growWorkerLocals() {
	for len(w.workerLocals) < max(1, parallel.Workers()) {
		w.workerLocals = append(w.workerLocals, make(map[any]any))
	}
}
