package entity

import (
	"iter"
	"math"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/block/cube/trace"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/event"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/potion"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

// ProjectileBehaviourConfig allows the configuration of projectiles. Calling
// ProjectileBehaviourConfig.New() creates a ProjectileBehaviour using these
// settings.
type ProjectileBehaviourConfig struct {
	Owner *world.EntityHandle
	// Gravity is the amount of Y velocity subtracted every tick.
	Gravity float64
	// Drag is used to reduce all axes of the velocity every tick. Velocity is
	// multiplied with (1-Drag) every tick.
	Drag float64
	// Acceleration, if positive, makes the projectile one that speeds itself
	// up, as Java's AbstractHurtingProjectile: fireballs and wither skulls
	// add Acceleration along their heading every tick and keep Inertia of
	// their speed, 0.95 if zero, or LiquidInertia in water, 0.8 if zero,
	// without gravity or drag.
	Acceleration, Inertia, LiquidInertia float64
	// Damage specifies the base damage dealt by the Projectile. If set to a
	// negative number, entities hit are not hurt at all and are not knocked
	// back. The base damage is multiplied with the velocity of the projectile
	// to calculate the final damage of the projectile.
	Damage float64
	// damageCalculator calculates the final damage of the projectile. If nil,
	// Damage is multiplied by the projectile's velocity.
	damageCalculator func(baseDamage, velocity float64, critical bool, powerLevel int) float64
	// targetDamage, if set, is the fixed damage the projectile deals to the
	// target hit, as thrown items such as snowballs deal.
	targetDamage func(target world.Entity) float64
	// bonusDamage, if set, adds situational bonus damage (such as Impaling)
	// into the single Hurt call so immunity frames do not swallow it.
	bonusDamage func(target world.Entity, tx *world.Tx) float64
	powerLevel  int
	// Potion is the potion effect that is applied to an entity when the
	// projectile hits it.
	Potion potion.Potion
	// KnockBackForceAddend is the additional horizontal velocity that is
	// applied to an entity when it is hit by the projectile.
	KnockBackForceAddend float64
	// KnockBackHeightAddend is the additional vertical velocity that is applied
	// to an entity when it is hit by the projectile.
	KnockBackHeightAddend float64
	// Particle is a particle that is spawned when the projectile hits a
	// target, either a block or an entity. No particle is spawned if left nil.
	Particle world.Particle
	// ParticleCount is the amount of particles that should be spawned if
	// Particle is not nil. ParticleCount will be set to 1 if Particle is not
	// nil and ParticleCount is 0.
	ParticleCount int
	// Sound is a sound that is played when the projectile hits a target, either
	// a block or an entity. No sound is played if left nil.
	Sound world.Sound
	// Critical specifies if the projectile is critical. This spawns critical
	// hit particles behind the projectile and causes it to deal up to 50% more
	// damage.
	Critical bool
	// Hit is a function that is called when the projectile Ent hits a target
	// (the trace.Result). The target is either of the type trace.EntityResult
	// or trace.BlockResult. Hit may be set to run additional behaviour when a
	// projectile hits a target.
	Hit func(e *Ent, tx *world.Tx, target trace.Result)
	// SurviveBlockCollision specifies if a projectile with this
	// ProjectileBehaviour should survive collision with a block. If set to
	// false, the projectile will break when hitting a block (like a snowball).
	// If set to true, the projectile will survive like an arrow does.
	SurviveBlockCollision bool
	// BlockCollisionVelocityMultiplier is the multiplier used to modify the
	// velocity of a projectile that has SurviveBlockCollision set to true. The
	// default, 0, will cause the projectile to lose its velocity completely. A
	// multiplier such as 0.5 will reduce the projectile's velocity, but retain
	// half of it after inverting the axis on which the projectile collided.
	BlockCollisionVelocityMultiplier float64
	// DisablePickup specifies if picking up the projectile should be disabled,
	// which is relevant in the case SurviveBlockCollision is set to true. Some
	// projectiles, such as arrows, cannot be picked up if they are shot by
	// monsters like skeletons.
	DisablePickup bool
	// PickupItem is the item that is given to a player when it picks up this
	// projectile. If left as an empty item.Stack, no item is given upon pickup.
	PickupItem item.Stack
	// CollisionPosition specifies the position that the projectile is stuck
	// in. If non-empty, the entity will not move.
	CollisionPosition cube.Pos
	// PiercingLevel is the crossbow Piercing enchantment level. The projectile
	// passes through PiercingLevel entities and damages PiercingLevel+1 in
	// total. A value of 0 means no piercing.
	PiercingLevel int
}

func (conf ProjectileBehaviourConfig) Apply(data *world.EntityData) {
	data.Data = conf.New()
}

// ownerHandle returns the handle of the owner of a projectile, or nil if it has
// none, as a projectile a dispenser or a command creates.
func ownerHandle(owner world.Entity) *world.EntityHandle {
	if owner == nil {
		return nil
	}
	return owner.H()
}

// New creates a new ProjectileBehaviour using conf. The owner passed may be nil
// if the projectile does not have one.
func (conf ProjectileBehaviourConfig) New() *ProjectileBehaviour {
	if conf.ParticleCount == 0 && conf.Particle != nil {
		conf.ParticleCount = 1
	}
	return &ProjectileBehaviour{
		baseBehaviour: newBaseBehaviour(),
		conf:          conf,
		collided:      conf.CollisionPosition != cube.Pos{},
		collisionPos:  conf.CollisionPosition,
		mc: &MovementComputer{
			Gravity:           conf.Gravity,
			Drag:              conf.Drag,
			DragBeforeGravity: true,
		},
	}
}

// ProjectileBehaviour implements the behaviour of projectiles. Its specifics
// may be configured using ProjectileBehaviourConfig.
type ProjectileBehaviour struct {
	baseBehaviour

	conf        ProjectileBehaviourConfig
	mc          *MovementComputer
	ageCollided int
	close       bool
	leftOwner   bool

	collisionPos cube.Pos
	collided     bool
	// oldPos is the position the projectile had when its last tick began,
	// Entity.oldPosition.
	oldPos mgl64.Vec3

	collidedEntities []*world.EntityHandle
	portalTravel     bool
	ownerID          int64
	ownerIDSet       bool
	ownerUUID        uuid.UUID
}

// Owner returns the owner of the projectile.
func (lt *ProjectileBehaviour) Owner() *world.EntityHandle {
	return lt.conf.Owner
}

func (lt *ProjectileBehaviour) projectileBehaviour() *ProjectileBehaviour {
	return lt
}

// Explode adds velocity to a projectile to blast it away from the explosion's
// source.
func (lt *ProjectileBehaviour) Explode(e *Ent, src world.ExplosionSource, impact float64) {
	e.data.Vel = e.Velocity().Add(ExplosionImpulse(e, src, impact))
}

// Potion returns the potion.Potion that is applied to an entity if hit by the
// projectile.
func (lt *ProjectileBehaviour) Potion() potion.Potion {
	return lt.conf.Potion
}

// Critical returns true if ProjectileBehaviourConfig.Critical was set to true
// and if the projectile has not collided.
func (lt *ProjectileBehaviour) Critical() bool {
	return lt.conf.Critical && !lt.collided
}

// HandlePortalTravel records that this projectile has travelled between dimensions through a portal.
func (lt *ProjectileBehaviour) HandlePortalTravel(world.Dimension, world.Dimension) {
	lt.portalTravel = true
}

// PortalTravel reports whether this projectile has travelled between dimensions through a portal.
func (lt *ProjectileBehaviour) PortalTravel() bool {
	return lt.portalTravel
}

// sweepProjectilePortals checks portal and End Gateway blocks along [start, end]
// so fast projectiles do not tunnel through 1-block-thick portals or gateways.
func (lt *ProjectileBehaviour) sweepProjectilePortals(tx *world.Tx, e *Ent, start, end mgl64.Vec3) bool {
	dist := end.Sub(start).Len()
	steps := max(1, int(math.Ceil(dist/0.25)))
	var lastPos cube.Pos
	hasLast := false
	for i := 0; i <= steps; i++ {
		t := float64(i) / float64(steps)
		sample := start.Add(end.Sub(start).Mul(t))
		bp := cube.PosFromVec3(sample)
		if hasLast && bp == lastPos {
			continue
		}
		lastPos, hasLast = bp, true
		b, loaded := tx.BlockLoaded(bp)
		if !loaded || !isPortalOrGatewayBlock(b) {
			continue
		}
		insider, ok := b.(block.EntityInsider)
		if !ok {
			continue
		}
		wasPortalTravel := lt.portalTravel
		e.data.Pos = sample
		insider.EntityInside(bp, tx, e)
		if lt.portalTravelTriggered(e, wasPortalTravel) {
			return true
		}
		if e.data.Pos != sample {
			return true
		}
		e.data.Pos = end
	}
	return false
}

func isPortalOrGatewayBlock(b world.Block) bool {
	if _, ok := b.(interface{ Portal() world.Dimension }); ok {
		return true
	}
	name, _ := b.EncodeBlock()
	return name == "minecraft:end_gateway"
}

func (lt *ProjectileBehaviour) portalTravelTriggered(e *Ent, wasPortalTravel bool) bool {
	if e.H().Closed() || (!wasPortalTravel && lt.portalTravel) {
		return true
	}
	if tc := e.portalTravelComputer(); tc != nil {
		tc.mu.Lock()
		triggered := tc.pending != nil || tc.travelling
		tc.mu.Unlock()
		return triggered
	}
	return false
}

// Tick runs the tick-based behaviour of a ProjectileBehaviour and returns the
// Movement within the tick. Tick handles the movement, collision and hitting
// of a projectile.
func (lt *ProjectileBehaviour) Tick(e *Ent, tx *world.Tx) *Movement {
	if lt.close {
		_ = e.CloseIn(tx)
		return nil
	}
	lt.checkLeftOwner(e, tx)

	if lt.collided && lt.tickAttached(e, tx) {
		if lt.ageCollided > 1200 {
			lt.close = true
		}
		return nil
	}
	vel := e.Velocity()
	startPos := e.Position()
	lt.oldPos = startPos
	m, result, hitPart := lt.tickMovement(e, tx)
	e.data.Pos, e.data.Vel, e.data.Rot = m.pos, m.vel, m.rot
	lt.collisionPos, lt.collided, lt.ageCollided = cube.Pos{}, false, 0

	if lt.sweepProjectilePortals(tx, e, startPos, m.pos) {
		return m
	}

	if result == nil {
		return m
	}
	if !lt.emitProjectileHitEvent(e, tx, result) {
		return m
	}

	if entityResult, ok := result.(trace.EntityResult); ok {
		if deflector, ok := entityResult.Entity().(interface {
			DeflectProjectile(*Ent, *Movement, mgl64.Vec3) bool
		}); ok && deflector.DeflectProjectile(e, m, vel) {
			return m
		}
	}

	for i := 0; i < lt.conf.ParticleCount; i++ {
		tx.AddParticle(result.Position(), lt.conf.Particle)
	}
	if lt.conf.Sound != nil {
		tx.PlaySound(result.Position(), lt.conf.Sound)
	}

	switch r := result.(type) {
	case trace.EntityResult:
		target := r.Entity()
		if l, ok := target.(Living); ok {
			part := hitPart
			if dragon, ok := target.(dragonPartHitter); ok && part == "" {
				delta := m.pos.Sub(startPos)
				var hit bool
				part, _, hit = dragon.PartHitFrom(startPos, delta, delta.Len())
				if !hit {
					e.data.Vel = vel
					m.vel = vel
					return m
				}
			}
			if lt.conf.Damage >= 0 {
				lt.hitEntity(l, e, vel, part, tx)
			}
			lt.collidedEntities = append(lt.collidedEntities, l.H())
		} else if d, ok := target.(Destructible); ok {
			owner := lt.owner(tx)
			src := ProjectileDamageSource{Projectile: e, Owner: owner}
			d.Destroy(tx, src, owner)
			lt.collidedEntities = append(lt.collidedEntities, target.H())
		}
	case trace.BlockResult:
		bpos := r.BlockPosition()
		if b, loaded := tx.BlockLoaded(bpos); loaded {
			if h, ok := b.(block.ProjectileHitter); ok {
				h.ProjectileHit(bpos, tx, e, r.Face())
			}
		}
		if lt.conf.SurviveBlockCollision {
			lt.hitBlockSurviving(e, r, m, tx)
			if lt.conf.Hit != nil {
				lt.conf.Hit(e, tx, result)
			}
			return m
		}
		lt.close = true
	}
	if lt.conf.Hit != nil {
		lt.conf.Hit(e, tx, result)
	}

	if len(lt.collidedEntities) > lt.conf.PiercingLevel {
		lt.close = true
	}
	return m
}

func (lt *ProjectileBehaviour) emitProjectileHitEvent(e *Ent, tx *world.Tx, res trace.Result) bool {
	bus := tx.Events()
	if !event.HasListeners[world.ProjectileHitEvent](bus) {
		return true
	}
	ev := world.ProjectileHitEvent{
		Tx:         tx,
		Projectile: e,
		Owner:      lt.owner(tx),
		Pos:        res.Position(),
	}
	switch r := res.(type) {
	case trace.BlockResult:
		ev.BlockPos, ev.HasBlock = r.BlockPosition(), true
	case trace.EntityResult:
		ev.HitEntity = r.Entity()
	}
	return event.Emit(bus, &ev)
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

// hitBlockSurviving is called if
// ProjectileBehaviourConfig.SurviveBlockCollision is set to true and the
// projectile collides with a block. If the resulting velocity is roughly 0,
// it sets the projectile as having collided with the block.
func (lt *ProjectileBehaviour) hitBlockSurviving(e *Ent, r trace.BlockResult, m *Movement, tx *world.Tx) {
	// Create an epsilon for deciding if the projectile has slowed down enough
	// for us to consider it as having collided for the final time. We take the
	// square root because FloatEqualThreshold squares it, which is not what we
	// want.
	eps := math.Sqrt(max(0, 0.1*(1-lt.conf.BlockCollisionVelocityMultiplier)))
	if mgl64.FloatEqualThreshold(e.Velocity().Len(), 0, eps) {
		e.SetVelocity(mgl64.Vec3{})
		lt.collisionPos, lt.collided = r.BlockPosition(), true

		viewers := tx.Viewers(m.pos)
		// Reuse the pooled buffer to broadcast the collision feedback, then hand it back so other projectiles
		// in flight can benefit from the same allocation.
		var actionB, stateB world.Broadcast
		action := ArrowShakeAction{Duration: time.Millisecond * 350}
		for _, v := range viewers {
			v.ViewEntityTeleport(e, m.pos)
			if bv, ok := v.(world.EntityBroadcastViewer); ok {
				bv.ViewEntityActionShared(e, action, &actionB)
			} else {
				v.ViewEntityAction(e, action)
			}
			if sv, ok := v.(world.EntityStateSharedViewer); ok {
				sv.ViewEntityStateShared(e, &stateB)
			} else {
				v.ViewEntityState(e)
			}
		}
		tx.ReleaseViewers(viewers)
		return
	}
}

// hitEntity is called when a projectile hits a Living. It deals damage to the
// entity and knocks it back. Additionally, it applies any potion effects and
// fire if applicable.
func (lt *ProjectileBehaviour) owner(tx *world.Tx) world.Entity {
	if lt.conf.Owner != nil {
		owner, _ := lt.conf.Owner.Entity(tx)
		return owner
	}
	if tx == nil {
		return nil
	}
	if lt.ownerUUID != uuid.Nil {
		if owner, ok := tx.EntityByUUID(lt.ownerUUID); ok {
			lt.conf.Owner = owner.H()
			return owner
		}
	}
	if lt.ownerIDSet && lt.ownerID != -1 {
		if owner, ok := tx.EntityByUniqueID(lt.ownerID); ok {
			lt.conf.Owner = owner.H()
			return owner
		}
	}
	return nil
}

func (lt *ProjectileBehaviour) hitEntity(l Living, e *Ent, vel mgl64.Vec3, part string, tx *world.Tx) {
	owner := lt.owner(tx)
	src := ProjectileDamageSource{Projectile: e, Owner: owner}
	var dmg float64
	if lt.conf.targetDamage != nil {
		dmg = lt.conf.targetDamage(l)
	} else if lt.conf.damageCalculator == nil {
		dmg = math.Ceil(lt.conf.Damage * vel.Len())
		if lt.conf.Critical {
			dmg += rand.Float64() * dmg / 2
		}
	} else {
		dmg = lt.conf.damageCalculator(lt.conf.Damage, vel.Len(), lt.conf.Critical, lt.conf.powerLevel)
	}
	if lt.conf.bonusDamage != nil {
		dmg += lt.conf.bonusDamage(l, tx)
	}
	var vulnerable bool
	if part != "" {
		_, vulnerable = l.(interface {
			HurtPart(string, float64, world.DamageSource) (float64, bool)
		}).HurtPart(part, dmg, src)
	} else {
		_, vulnerable = l.Hurt(dmg, src)
	}
	if vulnerable {
		// AbstractArrow.onHitEntity: the shooter last hurt what it hit.
		recordLastHurtMob(owner, l)
		l.KnockBack(l.Position().Sub(vel), 0.45+lt.conf.KnockBackForceAddend, 0.3608+lt.conf.KnockBackHeightAddend)

		for _, eff := range lt.conf.Potion.Effects() {
			if lasting, ok := eff.Type().(effect.LastingType); ok {
				l.AddEffect(effect.New(lasting, eff.Level(), time.Duration(float64(eff.Duration())/8)))
				continue
			}
			l.AddEffect(eff)
		}
		if flammable, ok := l.(Flammable); ok && e.OnFireDuration() > 0 {
			flammable.SetOnFire(time.Second * 5)
		}
	}
}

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

	var (
		end     = pos.Add(vel)
		hit     trace.Result
		hitPart string
		ok      bool
	)
	if nativeArrow {
		for axis := range end {
			end[axis] = float64(float32(pos[axis]) + float32(vel[axis]))
		}
	}
	if !mgl64.FloatEqual(end.Sub(pos).LenSqr(), 0) {
		var skipped []*world.EntityHandle
		for {
			if hit, ok = trace.PerformProjectile(pos, end, tx, e.H().Type().BBox(e).Grow(1.0), lt.ignores(e, skipped...), e); !ok {
				break
			}
			if er, isEntity := hit.(trace.EntityResult); isEntity {
				if dragon, isDragon := er.Entity().(dragonPartHitter); isDragon {
					delta := end.Sub(pos)
					part, _, partHit := dragon.PartHitFrom(pos, delta, delta.Len())
					if !partHit {
						skipped = append(skipped, er.Entity().H())
						hit = nil
						continue
					}
					hitPart = part
				}
			}
			break
		}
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
	return &Movement{v: viewers, releaseTx: tx, e: e, pos: end, vel: vel, dpos: end.Sub(pos), dvel: vel.Sub(velBefore), rot: rot}, hit, hitPart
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

// ignores returns a function to ignore entities in trace.Perform that are
// either a spectator, not damageable, the entity itself, its owner's vehicle
// group before it has left that group, or an entity it already collided with.
func (lt *ProjectileBehaviour) ignores(e *Ent, extra ...*world.EntityHandle) trace.EntityFilter {
	var ownerVehicle *world.EntityHandle
	if !lt.leftOwner {
		if owner := lt.owner(e.tx); owner != nil {
			ownerVehicle = rootVehicle(e.tx, owner)
		}
	}
	return func(seq iter.Seq[world.Entity]) iter.Seq[world.Entity] {
		return func(yield func(world.Entity) bool) {
			for other := range seq {
				g, ok := other.(interface{ GameMode() world.GameMode })
				spectator := ok && !g.GameMode().HasCollision()
				itself := e.H() == other.H()
				_, living := other.(Living)
				_, destructible := other.(Destructible)
				owner := ownerVehicle != nil && rootVehicle(e.tx, other) == ownerVehicle
				collidedEntity := slices.Contains(lt.collidedEntities, other.H()) || slices.Contains(extra, other.H())
				if spectator || itself || (!living && !destructible) || owner || collidedEntity {
					continue
				}
				if !yield(other) {
					return
				}
			}
		}
	}
}
