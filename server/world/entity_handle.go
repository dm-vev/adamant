package world

import (
	"encoding/binary"
	"errors"
	"sync"
	"sync/atomic"

	"github.com/dm-vev/adamant/server/ecs"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

// EntityHandle is a persistent identifier of an entity. It holds data of the
// entity that can be transformed into an Entity implementation in the context
// of a transaction.
type EntityHandle struct {
	id      uuid.UUID
	t       EntityType
	typeID  string
	typeBit uint64

	cond         *sync.Cond
	worldless    *atomic.Bool
	weakTxActive bool
	w            *World
	// state caches the world-owned entity state for fast tick-path access.
	// It is set/cleared by the world goroutine when entities enter/leave worlds.
	state *entityState
	// worldReady becomes true only after AddEntity finishes registering and
	// opening the entity in w. Scheduled callbacks wait for this handoff.
	worldReady bool
	// worldVersion increments on every change to w, letting weak transactions
	// detect that the entity moved while they were queued.
	worldVersion atomic.Uint64
	// closed closes once the handle is closed. worldChanged, created lazily
	// for delayed schedulers, is closed and dropped on every change to w.
	closed       chan struct{}
	worldChanged chan struct{}
	closeOnce    sync.Once
	// runtimeID is the number the handle is known by on the network, handed
	// out the first time it is asked for.
	runtimeID atomic.Uint64
	// controller controls the entity of a player from outside the world.
	controller atomic.Pointer[Controller]
	// transfer is the transfer of the entity under way, if it was removed
	// from a world by one, until it is added to a world or closed.
	transfer atomic.Pointer[Transfer]

	data           EntityData
	spawnReason    string
	spawnSeed      int64
	spawnRandom    *vanilla.Random
	spawnGroup     *EntitySpawnGroup
	vanillaRandom  *vanilla.Random
	pendingVehicle uuid.UUID

	// TODO Handler? Handle world change here?
}

// SetController makes c control the entity of e, a player, from the next
// tick of its world on. Nil stops it.
func (e *EntityHandle) SetController(c Controller) {
	if c == nil {
		e.controller.Store(nil)
		return
	}
	e.controller.Store(&c)
}

// Type returns the EntityType of the EntityHandle.
func (e *EntityHandle) Type() EntityType {
	return e.t
}

// Components returns the ECS component bag attached to the entity handle's
// data, or nil if e is nil.
func (e *EntityHandle) Components() *ecs.Bag {
	if e == nil {
		return nil
	}
	return &e.data.Components
}

// Entity attempts to convert an EntityHandle to an Entity using the Tx passed.
// A non-nil Entity is returned only if the entity's world matches the world of
// the Tx. If they do not match, false is returned.
func (e *EntityHandle) Entity(tx *Tx) (Entity, bool) {
	if !e.inWorldOf(tx) {
		return nil, false
	}
	if s := e.state; s != nil {
		// The world keeps one opened entity for the handle: reuse it rather
		// than opening another view on every call, provided it rebinds to
		// tx.
		if ent := s.entity(tx, e); s.binds {
			return ent, true
		}
	}
	return e.open(tx), true
}

// inWorldOf reports whether the handle's entity is in the world of tx, and
// in a region phase in a column of the region of tx: the entities of other
// regions are not found.
func (e *EntityHandle) inWorldOf(tx *Tx) bool {
	if e == nil {
		return false
	}
	if tx.region != nil {
		return tx.entityInWorld(e)
	}
	return e.w == tx.World()
}

// open opens a new view of the handle's entity bound to tx.
func (e *EntityHandle) open(tx *Tx) Entity {
	return e.t.Open(tx, e, &e.data)
}

// WorldEntity returns the entity the world keeps for the handle while it is
// in the world of tx, the same value its ticks run on. Unlike Entity, it does
// not open a new view of the handle once the world has one.
func (e *EntityHandle) WorldEntity(tx *Tx) (Entity, bool) {
	if !e.inWorldOf(tx) {
		return nil, false
	}
	if e.state == nil {
		return e.Entity(tx)
	}
	return e.state.entity(tx, e), true
}

// World returns the world currently owning the entity, or nil if the entity is worldless or closed.
func (e *EntityHandle) World() *World {
	if e == nil {
		return nil
	}
	e.cond.L.Lock()
	defer e.cond.L.Unlock()
	if e.w == closeWorld {
		return nil
	}
	return e.w
}

// SetPosition sets the position used the next time the worldless handle is added to a World.
// It panics if the handle is currently in a World.
func (e *EntityHandle) SetPosition(pos mgl64.Vec3) {
	e.cond.L.Lock()
	defer e.cond.L.Unlock()
	if e.w != nil {
		panic("cannot set entity handle position while it is in a world")
	}
	e.data.Pos = pos
}

// WorldlessEntity opens a view for preparing a newly created handle before it
// is added to a world. The caller must own the handle exclusively and must not
// retain the view after AddEntity. World membership is not changed.
func (e *EntityHandle) WorldlessEntity(tx *Tx) Entity {
	e.cond.L.Lock()
	defer e.cond.L.Unlock()
	if e.w != nil {
		panic("cannot prepare an entity handle already in a world")
	}
	return e.t.Open(tx, e, &e.data)
}

// mustEntity calls Entity but panics if the worlds do not match.
func (e *EntityHandle) mustEntity(tx *Tx) Entity {
	if e == nil || e.w != tx.World() {
		panic("can't load entity with Tx of different world")
	}
	return e.open(tx)
}

// UUID returns the identifier of the EntityHandle.
func (e *EntityHandle) UUID() uuid.UUID {
	return e.id
}

// UniqueID returns the identity of the entity in the world format: the signed
// actor ID that Bedrock's world format saves it by. It is distinct from
// RuntimeID.
func (e *EntityHandle) UniqueID() int64 {
	return int64(binary.LittleEndian.Uint64(e.id[8:]))
}

// runtimeIDs counts the runtime IDs handed out.
var runtimeIDs atomic.Uint64

// RuntimeID returns a number any adapter may know the EntityHandle by, the
// same for every viewer and never handed out again, as BDS numbers the actors
// of a level. An adapter may also number entities itself.
func (e *EntityHandle) RuntimeID() uint64 {
	if id := e.runtimeID.Load(); id != 0 {
		return id
	}
	// Runtime IDs start at 2: a session knows its own player by 1.
	e.runtimeID.CompareAndSwap(0, runtimeIDs.Add(1)+1)
	return e.runtimeID.Load()
}

// Closed reports whether the EntityHandle has been closed.
func (e *EntityHandle) Closed() bool {
	if e == nil {
		return true
	}
	select {
	case <-e.closed:
		return true
	default:
		return false
	}
}

// Close closes the EntityHandle. Any subsequently scheduled work will fail
// with ErrEntityClosed without the transaction function being called. Close
// returns an error if the handle is still in a world.
func (e *EntityHandle) Close() error {
	e.cond.L.Lock()
	if e.w != nil && e.w != closeWorld {
		e.cond.L.Unlock()
		return errors.New("cannot close entity handle still in a world")
	}
	if e.w == nil {
		e.w = closeWorld
		e.worldReady = false
		e.worldVersion.Add(1)
		e.notifyWorldChangedLocked()
	}
	e.cond.L.Unlock()
	e.closeOnce.Do(func() {
		close(e.closed)
		e.endTransfer()
	})
	return nil
}

// ResendMove makes the next move of the entity its viewers are shown carry
// all its parts, for a viewer shown the entity anew other than by the world,
// such as a session showing an entity it hid.
func (e *EntityHandle) ResendMove() {
	e.data.Moves.showAll()
}

var closeWorld = &World{}

// unsetAndLockWorld sets e.w to nil, causing any subsequent calls to execWorld
// to block until e.w is set to a non-nil value.
func (e *EntityHandle) unsetAndLockWorld() {
	e.cond.L.Lock()
	defer e.cond.L.Unlock()

	e.worldless.Store(true)
	e.w = nil
	e.worldReady = false
	e.worldVersion.Add(1)
	e.notifyWorldChangedLocked()
}

// setAndUnlockWorld starts binding e to w. Scheduled callbacks remain blocked
// until markWorldReady is called after AddEntity finishes.
func (e *EntityHandle) setAndUnlockWorld(w *World) {
	e.cond.L.Lock()
	defer e.cond.L.Unlock()

	if e.w != nil {
		panic("cannot add entity to new world before removing from old world")
	}
	e.w = w
	e.worldReady = false
	e.worldVersion.Add(1)
	e.notifyWorldChangedLocked()
}

// markWorldReady wakes scheduled callbacks after AddEntity has fully opened
// and registered the entity in w.
func (e *EntityHandle) markWorldReady(w *World) {
	e.cond.L.Lock()
	defer e.cond.L.Unlock()
	if e.w == w {
		e.worldReady = true
		e.cond.Broadcast()
	}
}

func (e *EntityHandle) notifyWorldChangedLocked() {
	if e.worldChanged != nil {
		close(e.worldChanged)
		e.worldChanged = nil
	}
	e.cond.Broadcast()
}
