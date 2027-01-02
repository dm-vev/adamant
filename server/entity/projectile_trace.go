package entity

import (
	"iter"
	"math"
	"slices"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/block/cube/trace"
	"github.com/dm-vev/adamant/server/block/model"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

type dragonPartHitter interface {
	PartHitFrom(mgl64.Vec3, mgl64.Vec3, float64) (string, mgl64.Vec3, bool)
	HurtPart(string, float64, world.DamageSource) (float64, bool)
}

// tickMovement ticks the movement of a projectile. It updates the position and
// rotation of the projectile based on its velocity and updates the velocity
// based on gravity and drag.
func (lt *ProjectileBehaviour) tickMovement(e *Ent, tx *world.Tx) (*Movement, trace.Result, string) {
	pos, vel := e.Position(), e.Velocity()
	viewers := tx.Viewers(pos)

	velBefore := vel
	drag := lt.mc.Drag
	_, nativeArrow := e.H().Type().(arrowType)
	// ProjectileSystem traces the existing arrow velocity. Gravity and drag
	// affect the following step, not the segment about to collide.
	if !nativeArrow {
		vel, drag = lt.stepNonArrowVelocity(tx, pos, vel)
	}
	rot := cube.Rotation{
		mgl64.RadToDeg(math.Atan2(vel[0], vel[2])),
		mgl64.RadToDeg(math.Atan2(vel[1], math.Hypot(vel[0], vel[2]))),
	}

	end := pos.Add(vel)
	if nativeArrow {
		for axis := range end {
			end[axis] = float64(float32(pos[axis]) + float32(vel[axis]))
		}
	}
	hit, hitPart := lt.traceFlight(e, tx, pos, end)
	if hit != nil {
		if _, ok := hit.(trace.BlockResult); ok {
			// Undo the gravity because the velocity as a result of gravity
			// at the point of collision should be 0.
			if !nativeArrow && drag != 1 {
				vel[1] = (vel[1] + lt.mc.Gravity) / (1 - drag)
			}
			x, y, z := vel.Mul(lt.conf.BlockCollisionVelocityMultiplier).Elem()
			// Calculate multipliers for all coordinates: 1 for the ones that
			// weren't on the same axis as the one collided with, -1 for the one
			// that was on that axis to deflect the projectile.
			mx, my, mz := hit.Face().Axis().Vec3().Mul(-2).Add(mgl64.Vec3{1, 1, 1}).Elem()

			vel = mgl64.Vec3{x * mx, y * my, z * mz}
		} else if lt.conf.PiercingLevel == 0 {
			vel = zeroVec3
		}
		end = hit.Position()
	}
	if nativeArrow && hit == nil {
		friction := 1 - float32(lt.mc.Drag)
		for axis := range vel {
			vel[axis] = float64(float32(vel[axis]) * friction)
		}
		vel[1] = float64(float32(vel[1]) - float32(lt.mc.Gravity))
	} else if nativeArrow {
		for axis := range end {
			end[axis] = float64(float32(end[axis]))
			vel[axis] = float64(float32(vel[axis]))
		}
	}
	// Ent.Tick sends or releases the movement before the next tick. Keep a
	// separate result if a caller still has an outstanding movement.
	m := &lt.mc.lastMovement
	if m.releaseTx != nil {
		m = new(Movement)
	}
	*m = Movement{v: viewers, releaseTx: tx, e: e, pos: end, vel: vel, dpos: end.Sub(pos), dvel: vel.Sub(velBefore), rot: rot}
	return m, hit, hitPart
}

func (lt *ProjectileBehaviour) stepNonArrowVelocity(tx *world.Tx, pos, vel mgl64.Vec3) (mgl64.Vec3, float64) {
	if lt.conf.Acceleration > 0 {
		return lt.applyInertia(tx, pos, vel), lt.mc.Drag
	}
	if bpos := cube.PosFromVec3(pos); tx.ChunkLoaded(world.ChunkPosition(bpos)) {
		if l, ok := tx.Liquid(bpos); ok && (l.LiquidType() == "water" || l.LiquidType() == "lava") {
			inertia := lt.conf.LiquidInertia
			if inertia == 0 {
				if l.LiquidType() == "lava" {
					inertia = 0.5
				} else {
					inertia = 0.8
				}
			}
			vel = vel.Mul(inertia)
			vel[1] -= lt.mc.Gravity
			return vel, 1 - inertia
		}
	}
	return lt.mc.applyHorizontalForces(tx, pos, lt.mc.applyVerticalForces(vel)), lt.mc.Drag
}

// applyInertia ports AbstractHurtingProjectile.applyInertia: the projectile
// speeds up along its heading and keeps part of its speed, less in water.
func (lt *ProjectileBehaviour) applyInertia(tx *world.Tx, pos, vel mgl64.Vec3) mgl64.Vec3 {
	inertia := lt.conf.Inertia
	if inertia == 0 {
		inertia = .95
	}
	if bpos := cube.PosFromVec3(pos); tx.ChunkLoaded(world.ChunkPosition(bpos)) {
		if l, ok := tx.Liquid(bpos); ok && l.LiquidType() == "water" {
			inertia = lt.conf.LiquidInertia
			if inertia == 0 {
				inertia = .8
			}
		}
	}
	if vel.LenSqr() > 0 {
		vel = vel.Add(vel.Normalize().Mul(lt.conf.Acceleration))
	}
	return vel.Mul(inertia)
}

// checkLeftOwner keeps the launcher's vehicle/passengers out of the trace until
// the projectile's swept box clears them, as Projectile.checkLeftOwner does.
func (lt *ProjectileBehaviour) checkLeftOwner(e *Ent, tx *world.Tx) {
	if lt.leftOwner {
		return
	}
	owner := lt.owner(tx)
	if owner == nil {
		lt.leftOwner = true
		return
	}
	if vehicle, ok := rootVehicle(tx, owner).Entity(tx); ok {
		owner = vehicle
	}
	box := e.H().Type().BBox(e).Translate(e.Position()).Extend(e.Velocity()).Grow(1)
	lt.leftOwner = !projectileOwnerOverlaps(tx, owner, box, 0, nil)
}

const maxProjectileOwnerDepth = 16

func projectileOwnerOverlaps(tx *world.Tx, owner world.Entity, box cube.BBox, depth int, seen map[*world.EntityHandle]struct{}) bool {
	if owner == nil || owner.H() == nil || depth >= maxProjectileOwnerDepth {
		return false
	}
	if seen == nil {
		seen = make(map[*world.EntityHandle]struct{})
	}
	if _, dup := seen[owner.H()]; dup {
		return false
	}
	seen[owner.H()] = struct{}{}
	mode, hasMode := owner.(interface{ GameMode() world.GameMode })
	_, living := owner.(Living)
	_, destructible := owner.(Destructible)
	if (!hasMode || mode.GameMode().HasCollision()) && (living || destructible) &&
		box.IntersectsWith(owner.H().Type().BBox(owner).Translate(owner.Position())) {
		return true
	}
	if linker, ok := owner.(Linker); ok {
		for _, link := range linker.Links() {
			if link.Ridden != owner.H() || link.Rider == nil {
				continue
			}
			if passenger, ok := link.Rider.Entity(tx); ok && projectileOwnerOverlaps(tx, passenger, box, depth+1, seen) {
				return true
			}
		}
	}
	return false
}

// traceFlight retries the original segment when it crosses a dragon's
// bounding box but passes between its parts.
func (lt *ProjectileBehaviour) traceFlight(e *Ent, tx *world.Tx, start, end mgl64.Vec3) (trace.Result, string) {
	delta := end.Sub(start)
	if mgl64.FloatEqual(delta.LenSqr(), 0) {
		return nil, ""
	}
	var skipped []*world.EntityHandle
	for {
		hit := lt.traceSegment(e, tx, start, end, skipped)
		er, ok := hit.(trace.EntityResult)
		if !ok {
			return hit, ""
		}
		dragon, ok := er.Entity().(dragonPartHitter)
		if !ok {
			return hit, ""
		}
		if part, _, ok := dragon.PartHitFrom(start, delta, delta.Len()); ok {
			return hit, part
		}
		skipped = append(skipped, er.Entity().H())
	}
}

// traceSegment ranges over EntitiesWithin directly in open space, avoiding
// the nested iterator allocations of trace.PerformProjectile on flight ticks.
func (lt *ProjectileBehaviour) traceSegment(e *Ent, tx *world.Tx, start, end mgl64.Vec3, skipped []*world.EntityHandle) trace.Result {
	box := e.H().Type().BBox(e).Grow(1)
	var ownerVehicle *world.EntityHandle
	if !lt.leftOwner {
		if owner := lt.owner(e.tx); owner != nil {
			ownerVehicle = rootVehicle(e.tx, owner)
		}
	}

	// Leave block clipping, custom shapes and block/entity ties to the
	// shared tracer whenever the ray could intersect a block.
	if !emptyProjectilePath(tx, start, end) {
		filter := func(seq iter.Seq[world.Entity]) iter.Seq[world.Entity] {
			return func(yield func(world.Entity) bool) {
				for other := range seq {
					if !lt.ignores(e, other, ownerVehicle, skipped) && !yield(other) {
						return
					}
				}
			}
		}
		hit, _ := trace.PerformProjectile(start, end, tx, box, filter, e)
		return hit
	}

	// EntitiesWithin selects origins. Check the actual boxes against the
	// sweep and keep the first entity at the nearest intersection.
	var hit trace.Result
	dist := math.MaxFloat64
	swept := box.Translate(start).Extend(end.Sub(start))
	for other := range tx.EntitiesWithin(swept.Grow(8)) {
		if lt.ignores(e, other, ownerVehicle, skipped) {
			continue
		}
		if !other.H().Type().BBox(other).Translate(other.Position()).IntersectsWith(swept) {
			continue
		}
		result, ok := trace.EntityIntercept(other, start, end)
		if !ok {
			continue
		}
		if d := start.Sub(result.Position()).LenSqr(); d < dist {
			dist, hit = d, result
		}
	}
	return hit
}

// emptyProjectilePath only accepts models known to have no ray geometry.
// A button, for instance, has an empty model but can still stop an arrow.
func emptyProjectilePath(tx *world.Tx, start, end mgl64.Vec3) bool {
	empty := true
	trace.TraverseBlocks(start, end, func(pos cube.Pos) bool {
		b := tx.Block(pos)
		if _, custom := b.(world.ProjectileCollider); custom {
			empty = false
			return false
		}
		_, empty = b.Model().(model.Empty)
		return empty
	})
	return empty
}

func (lt *ProjectileBehaviour) ignores(e *Ent, other world.Entity, ownerVehicle *world.EntityHandle, skipped []*world.EntityHandle) bool {
	g, ok := other.(interface{ GameMode() world.GameMode })
	spectator := ok && !g.GameMode().HasCollision()
	itself := e.H() == other.H()
	_, living := other.(Living)
	_, destructible := other.(Destructible)
	owner := ownerVehicle != nil && rootVehicle(e.tx, other) == ownerVehicle
	collided := slices.Contains(lt.collidedEntities, other.H()) || slices.Contains(skipped, other.H())
	return spectator || itself || (!living && !destructible) || owner || collided
}

// tickAttached performs the attached logic for a projectile. It checks if the
// projectile is still attached to a block and if it can be picked up.
func (lt *ProjectileBehaviour) tickAttached(e *Ent, tx *world.Tx) bool {
	b, loaded := tx.BlockLoaded(lt.collisionPos)
	if !loaded {
		return true
	}
	boxes := b.Model().BBox(lt.collisionPos, tx)
	if collider, ok := b.(world.ProjectileCollider); ok {
		boxes = collider.ProjectileBBox(lt.collisionPos, tx, e)
	}
	box := e.H().Type().BBox(e).Translate(e.Position())

	for _, bb := range boxes {
		if box.IntersectsWith(bb.Translate(lt.collisionPos.Vec3()).Grow(0.05)) {
			if lt.ageCollided > 5 && !lt.conf.DisablePickup {
				lt.tryPickup(e, tx)
			}
			lt.ageCollided++
			return true
		}
	}
	return false
}

// tryPickup checks for nearby projectile collectors and closes the entity if
// one was found.
func (lt *ProjectileBehaviour) tryPickup(e *Ent, tx *world.Tx) {
	translated := e.H().Type().BBox(e).Translate(e.Position())
	grown := translated.GrowVec3(mgl64.Vec3{1, 0.5, 1})
	for other := range tx.EntitiesWithin(translated.Grow(2)) {
		if !other.H().Type().BBox(other).Translate(other.Position()).IntersectsWith(grown) {
			continue
		}
		collector, ok := other.(Collector)
		if !ok {
			continue
		}
		if n, ok := collector.Collect(lt.conf.PickupItem); !ok || n == 0 {
			// The collector could not hold the item, so the projectile must stay where it is rather than being
			// destroyed with nobody having received it.
			continue
		}

		// A collector was within range and able to pick up the entity.
		lt.close = true
		world.BroadcastEntityAction(tx, e, PickedUpAction{Collector: collector})
		// Only one collector may pick the projectile up: every further one would receive a copy of it.
		return
	}
}
