package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

// Leashable describes an entity that can be attached to a leash holder.
type Leashable interface {
	AttachLeash(world.Entity, *world.Tx) bool
	DetachLeash(*world.Tx, bool)
}

const leashHolderKey = "LeasherID"

// AttachLeash attaches an Ent to a leash holder and persists the holder's BDS unique ID.
func (e *Ent) AttachLeash(holder world.Entity, tx *world.Tx) bool {
	if holder == nil || e.H() == nil || e.HolderLeashID() != 0 {
		return false
	}
	h := holder.H()
	if h.Closed() || h == e.H() || h.UniqueID() == 0 || (tx != nil && (tx.Closed() || h.World() != tx.World())) {
		return false
	}
	e.setLeashHolder(h.UniqueID())
	e.refreshLeashMetadata(tx)
	return true
}

// HolderLeashID returns the persisted leash holder ID, or zero if not leashed.
func (e *Ent) HolderLeashID() int64 {
	if e.data.NativeNBT == nil {
		return 0
	}
	id, _ := e.data.NativeNBT[leashHolderKey].(int64)
	return id
}

func (e *Ent) setLeashHolder(id int64) {
	if e.data.NativeNBT == nil {
		e.data.NativeNBT = map[string]any{}
	}
	if id == 0 {
		delete(e.data.NativeNBT, leashHolderKey)
		return
	}
	e.data.NativeNBT[leashHolderKey] = id
}

func (e *Ent) refreshLeashMetadata(tx *world.Tx) {
	if tx.Closed() {
		return
	}
	// Like world.BroadcastEntityState, but allocate a broadcast only
	// when a viewer needs it. Unobserved leash changes need none.
	viewers := tx.Viewers(e.Position())
	var shared *world.Broadcast
	for _, viewer := range viewers {
		if sv, ok := viewer.(world.EntityStateSharedViewer); ok {
			if shared == nil {
				shared = new(world.Broadcast)
			}
			sv.ViewEntityStateShared(e, shared)
		} else {
			viewer.ViewEntityState(e)
		}
	}
	tx.ReleaseViewers(viewers)
}

// DetachLeash removes the leash, optionally dropping its lead.
func (e *Ent) DetachLeash(tx *world.Tx, drop bool) {
	if e.HolderLeashID() == 0 {
		return
	}
	e.setLeashHolder(0)
	e.refreshLeashMetadata(tx)
	if drop && tx != nil && isFiniteVec3(e.Position()) {
		tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: e.Position()}, item.NewStack(item.Lead{}, 1)))
	}
}

func tickLeash(e *Ent, tx *world.Tx, movement *Movement) {
	// Keep empty metadata on the inlinable path. Detaching the last
	// tag leaves the map allocated.
	if len(e.data.NativeNBT) != 0 {
		tickLeashWithMetadata(e, tx, movement)
	}
}

func tickLeashWithMetadata(e *Ent, tx *world.Tx, movement *Movement) {
	id := e.HolderLeashID()
	if id == 0 {
		return
	}
	holder, _ := tx.EntityByUniqueID(id)
	if holder == nil || holder.H() == nil || id == e.H().UniqueID() || spectator(holder) {
		e.DetachLeash(tx, true)
		return
	}
	if l, ok := holder.(Living); ok && l.Dead() {
		e.DetachLeash(tx, true)
		return
	}
	delta := holder.Position().Sub(e.Position())
	squared := delta.LenSqr()
	if squared <= 6*6 {
		return
	}
	// Keep the original rounded distance at both boundaries. NaN, like
	// an infinite separation, cannot form a valid leash.
	distance := math.Sqrt(squared)
	if !(distance <= 10) {
		e.DetachLeash(tx, true)
		return
	}
	if distance > 6 {
		oldVelocity := e.Velocity()
		newVelocity := oldVelocity.Add(delta.Mul(.4 / distance))
		e.SetVelocity(newVelocity)
		if movement != nil {
			movement.dvel = movement.dvel.Add(newVelocity.Sub(movement.vel))
			movement.vel = newVelocity
		}
	}
}

// fenceKnot is a leash knot, on the fence at fencePos.
type fenceKnot interface {
	fencePos() cube.Pos
}

// TieLeashedEntities creates a fence knot when the user has nearby leashable mobs.
func tieLeashedEntities(pos cube.Pos, tx *world.Tx, user world.Entity) bool {
	switch tx.Block(pos).(type) {
	case block.WoodFence, block.NetherBrickFence:
	default:
		return false
	}
	if user == nil || user.H() == nil || user.H().UniqueID() == 0 {
		return false
	}
	// LeadItem.bindPlayerMobs: the mobs the player leads within a 32 block
	// cube around the fence, Leashable.leashableInArea.
	centre := pos.Vec3Centre()
	knotCentre := pos.Vec3().Add(mgl64.Vec3{.5, .375 + .25, .5})
	holderID := user.H().UniqueID()
	var local [4]*Ent
	mobs := local[:0]
	for candidate := range tx.EntitiesWithin(cube.Box(-16, -16, -16, 16, 16, 16).Translate(centre)) {
		e, ok := entOf(candidate)
		if !ok || e == nil || e.HolderLeashID() != holderID {
			continue
		}
		// Only create a knot if a mob is within the 12 block snap
		// distance between box centres.
		box := candidate.H().Type().BBox(candidate).Translate(e.Position())
		if box.Min().Add(box.Max()).Mul(.5).Sub(knotCentre).Len() <= 12 {
			mobs = append(mobs, e)
		}
	}
	if len(mobs) == 0 {
		return false
	}
	var knot *world.EntityHandle
	for candidate := range tx.EntitiesWithin(cube.Box(-1, -1, -1, 1, 1, 1).Translate(pos.Vec3())) {
		if k, ok := candidate.(fenceKnot); ok && k.fencePos() == pos {
			knot = candidate.H()
			break
		}
	}
	if knot == nil {
		knot = NewLeashKnot(world.EntitySpawnOpts{}, pos)
		tx.AddEntity(knot)
	}
	for _, e := range mobs {
		e.setLeashHolder(knot.UniqueID())
		e.refreshLeashMetadata(tx)
	}
	tx.PlaySound(knotCentre, sound.Custom{Name: "item.lead.tied", Volume: 1, Pitch: 1})
	tx.EmitGameEvent(world.GameEventBlockAttach, centre, world.GameEventContext{Source: user})
	return true
}

// LeashEnt exposes the shared entity base to leash interaction code.
func (e *Ent) LeashEnt() *Ent { return e }
