package entity

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

// MobAI is the AI of a Java Mob, ported from Mob and the movement of
// LivingEntity it drives: its goal and target selectors, its move, look,
// jump and body controls, its navigation and the physics it moves with. A
// species behaviour holds one and calls Tick from its Behaviour.Tick.
type MobAI struct {
	// persistent is Mob.persistenceRequired: the mob never leaves the world
	// of its own accord.
	persistent bool
	// air is the air supply of the mob, full once airSet.
	air    int
	airSet bool

	// Goals and Targets are the goal and target selectors of the mob.
	Goals, Targets GoalSelector

	// movement is reused for the Movement each tick returns: it is sent
	// and released within the tick that made it.
	movement Movement
	// mob is reused for the Mob of the entity and self it was first made
	// for.
	mob Mob
	// pre holds what the parallel phase before the tick read for the mob.
	pre mobPrefetch

	// MovementSpeed, FollowRange, StepHeight, JumpStrength and Gravity are
	// the attributes of the mob its movement reads. Tick fills in Java's
	// defaults for those left zero.
	MovementSpeed, FollowRange, StepHeight, JumpStrength, Gravity float64
	// FlyingSpeed is the flying speed attribute a FlyingMoveControl flies
	// the mob with.
	FlyingSpeed float64
	// EyeHeight is the height of the eyes of the mob, 0.85 of its height if
	// zero.
	EyeHeight float64
	// MaxHeadYaw and HeadRotSpeed are Mob.getMaxHeadYRot and getHeadRotSpeed,
	// 75 and 10 if zero. MaxHeadPitch is getMaxHeadXRot, 40 if zero.
	MaxHeadYaw, HeadRotSpeed, MaxHeadPitch float64
	// Bounciness is the bounciness attribute, how much of its speed the mob
	// keeps bouncing off blocks it runs into. FrictionModifier and
	// AirDragModifier scale how much the ground and the air slow it, 1 if
	// zero.
	Bounciness, FrictionModifier, AirDragModifier float64
	// DiscardFriction keeps the air and the ground from slowing the mob, as
	// Entity.setDiscardFriction does for a long jump.
	DiscardFriction bool
	// NoAI stops the AI of the mob while it still moves.
	NoAI bool
	// NoGravity keeps the mob from falling, and NoPhysics moves it through
	// blocks, as Entity.isNoGravity and noPhysics.
	NoGravity, NoPhysics bool

	move moveControl
	// moveOverride, lookOverride and bodyOverride replace move, look and
	// body if set.
	moveOverride, lookOverride, bodyOverride mobMoveControl
	look                                     lookControl
	jump                                     jumpControl
	body                                     bodyRotationControl
	nav                                      PathNavigation
	sense                                    sensing

	maluses map[PathType]float64
	random  *vanilla.Random
	// entityID stands in for entity.getId(), which staggers the ticks the goals
	// of the mob start on. It is drawn when the AI starts.
	entityID int
	started  bool

	// caps caches interface capability bits for m.Behaviour() on first use to
	// avoid repeated per-tick runtime interface assertions.
	caps        uint32
	capsBrain   mobBrain
	capsCustom  mobCustomStep
	capsSelf    world.Entity
	capsLiving  Living
	capsEffect  mobEffectHolder
	canonicalID string
	despawnDist float64

	tickCount    int
	noActionTime int
	home         mobHome
	aggressive   bool

	target               *world.EntityHandle
	lastHurtBy           *world.EntityHandle
	lastHurtByTime       int
	lastHurtByPlayerUUID uuid.UUID
	lastHurtByPlayerTick int
	hasLastHurtByPlayer  bool
	lastHurtMob          *world.EntityHandle
	lastHurtMobTime      int
	// lastDamage is LivingEntity.lastDamageSource and lastDamageTime when
	// it was dealt, forgotten 40 ticks later.
	lastDamage     world.DamageSource
	lastDamageTime int

	// The damage cooldown of the LivingEntity: the world tick of the last
	// full hit and its damage.
	hurtCooldown bool
	hurtTick     int64
	lastHurt     float64

	// The movement state of the LivingEntity, with ridden set while a
	// player steers the mob.
	xxa, yya, zza, speed float64
	jumping, ridden      bool
	noJumpDelay          int
	headYaw, bodyYaw     float64
	prevPos              mgl64.Vec3
	onGround             bool
	collidedHorizontally bool
	collidedVertically   bool
	// collidedBelow is Entity.verticalCollisionBelow.
	collidedBelow bool
	waterHeight   float64
	lavaHeight    float64
	// lastBlockPos is LivingEntity.lastPos, the block the mob was last in.
	lastBlockPos    cube.Pos
	lastBlockPosSet bool

	// useItem is the item the mob uses, as LivingEntity.useItem, and
	// useTicks how long it has used it.
	useItem  item.Stack
	useTicks int
	// knownSpeed is Entity.lastKnownSpeed, how far the mob moved in the
	// last tick.
	knownSpeed mgl64.Vec3
	// stabbed are the entities a kinetic weapon of the mob last hit, as
	// LivingEntity.recentKineticEnemies.
	stabbed map[*world.EntityHandle]int64
}

// Mob is a mob and its AI during a tick: what Java's goals and controls hold
// as their Mob.
type Mob struct {
	*Ent
	// AI is the AI of the mob.
	AI *MobAI
	// Self is the entity of the species, such as a *Zombie, which is passed
	// on where Java passes the mob itself.
	Self world.Entity
}

// AddGoal registers g in the entity's MobAI goal selector if its behaviour is
// driven by a MobAI.
func (e *Ent) AddGoal(priority int, g Goal) {
	if ai := e.MobAI(); ai != nil {
		ai.Goals.Add(priority, g)
	}
}

// AddTargetGoal registers g in the entity's MobAI target selector if its
// behaviour is driven by a MobAI.
func (e *Ent) AddTargetGoal(priority int, g Goal) {
	if ai := e.MobAI(); ai != nil {
		ai.Targets.Add(priority, g)
	}
}

// AddGoal registers g in the mob's goal selector with the priority given.
func (ai *MobAI) AddGoal(priority int, g Goal) {
	ai.Goals.Add(priority, g)
}

// AddTargetGoal registers g in the mob's target goal selector with the priority
// given.
func (ai *MobAI) AddTargetGoal(priority int, g Goal) {
	ai.Targets.Add(priority, g)
}

// AddGoal registers g in the mob's goal selector with the priority given.
func (m *Mob) AddGoal(priority int, g Goal) {
	m.AI.Goals.Add(priority, g)
}

// AddTargetGoal registers g in the mob's target goal selector with the priority
// given.
func (m *Mob) AddTargetGoal(priority int, g Goal) {
	m.AI.Targets.Add(priority, g)
}

// Aggressive reports if the mob is aggressive, Mob.isAggressive.
func (m *Mob) Aggressive() bool { return m.AI.aggressive }

// SetAggressive sets whether the mob is aggressive, Mob.setAggressive, and
// shows a change to viewers: a vindicator only raises its axe while it is.
func (m *Mob) SetAggressive(v bool) {
	if m.AI.aggressive != v {
		m.AI.aggressive = v
		m.updateState()
	}
}

// NoActionTime returns the ticks since the mob last had a player near or
// was hurt, LivingEntity.getNoActionTime.
func (m *Mob) NoActionTime() int { return m.AI.noActionTime }

// ResetNoActionTime resets the no action time of the mob.
func (m *Mob) ResetNoActionTime() { m.AI.noActionTime = 0 }

// Home returns the home restriction of the mob.
func (m *Mob) Home() mobHome { return m.AI.home }

// SetHome restricts the mob to radius blocks around pos, as Mob.setHomeTo.
func (m *Mob) SetHome(pos cube.Pos, radius int) { m.AI.home = mobHome{pos: pos, radius: radius} }

// ClearHome removes the home restriction of the mob.
func (m *Mob) ClearHome() { m.AI.home = noHome }

// WithinHome reports if a position is within the home of the mob, as
// Mob.isWithinHome.
func (m *Mob) WithinHome(pos cube.Pos) bool { return m.AI.home.contains(pos) }

// withinHomeVec ports Mob.isWithinHome(Vec3).
func (m *Mob) withinHomeVec(pos mgl64.Vec3) bool {
	h := m.AI.home
	if !h.set() {
		return true
	}
	return h.pos.Vec3Centre().Sub(pos).LenSqr() < float64(h.radius*h.radius)
}

// PathfindingMalus returns the cost the mob adds to a path through a block
// of a type, negative where it never walks, as Mob.getPathfindingMalus.
func (m *Mob) PathfindingMalus(t PathType) float64 {
	if malus, ok := m.AI.maluses[t]; ok {
		return malus
	}
	return t.Malus()
}

// SetPathfindingMalus overrides the malus of a path type for the mob.
func (ai *MobAI) SetPathfindingMalus(t PathType, malus float64) {
	if ai.maluses == nil {
		ai.maluses = make(map[PathType]float64, 4)
	}
	ai.maluses[t] = malus
}

// Target returns the entity the mob attacks, or nil, as Mob.getTarget.
func (m *Mob) Target() world.Entity {
	if m.AI.target == nil {
		return nil
	}
	t, ok := m.AI.target.Entity(m.tx)
	if !ok {
		return nil
	}
	return m.asValidTarget(t)
}

// mobTargetListener is implemented by behaviours that react to the target
// of the mob changing, as overrides of Mob.setTarget do. targetSet runs
// before the target changes.
type mobTargetListener interface {
	targetSet(m *Mob, target world.Entity)
}

// SetTarget sets the entity the mob attacks, nil to attack none.
func (m *Mob) SetTarget(t world.Entity) {
	t = m.asValidTarget(t)
	// The listener runs before the target changes, so it still sees the
	// target the mob had.
	if m.AI.hasCap(m, mobCapTargetListener) {
		m.Behaviour().(mobTargetListener).targetSet(m, t)
	}
	if t == nil {
		m.AI.target = nil
	} else {
		m.AI.target = t.H()
	}
}

// asValidTarget ports Mob.asValidTarget.
func (m *Mob) asValidTarget(t world.Entity) world.Entity {
	if t == nil {
		return nil
	}
	if creativeOrSpectator(t) || !m.CanAttack(t) {
		return nil
	}
	return t
}

// mobAttackRestrictor is implemented by species whose mobs may not attack
// some entities, as overrides of Mob.canAttack.
type mobAttackRestrictor interface {
	canAttackEntity(m *Mob, target world.Entity) bool
}

// CanAttack reports if the mob may attack an entity, as Mob.canAttack: no
// ghast, no player in peaceful and nothing that can't be seen as an enemy.
func (m *Mob) CanAttack(t world.Entity) bool {
	if t == nil || t.H().Type().EncodeEntity() == "minecraft:ghast" || !canBeSeenAsEnemy(t) {
		return false
	}
	if _, player := t.(interface{ GameMode() world.GameMode }); player && m.tx.World().Difficulty() == world.DifficultyPeaceful {
		return false
	}
	if m.AI.hasCap(m, mobCapAttackRestrictor) {
		return m.Behaviour().(mobAttackRestrictor).canAttackEntity(m, t)
	}
	return true
}

// canBeSeenAsEnemy ports LivingEntity.canBeSeenAsEnemy: a living entity that
// is alive, no spectator and not invulnerable.
func canBeSeenAsEnemy(e world.Entity) bool {
	if _, ok := e.(Living); !ok || !entityAlive(e) || spectator(e) {
		return false
	}
	if p, ok := e.(interface{ PlayingDead() bool }); ok && p.PlayingDead() {
		// Axolotl.canBeSeenAsEnemy.
		return false
	}
	if p, ok := e.(interface{ GameMode() world.GameMode }); ok && !p.GameMode().AllowsTakingDamage() {
		return false
	}
	return true
}

func (ai *MobAI) recentPlayerAttacker() (uuid.UUID, bool) {
	return ai.lastHurtByPlayerUUID, ai.hasLastHurtByPlayer && ai.tickCount-ai.lastHurtByPlayerTick <= 100
}

// LastHurtBy returns the living entity that last hurt the mob within 100
// ticks and the tick count when it did, as getLastHurtByMob.
func (m *Mob) LastHurtBy() (world.Entity, int) {
	if m.AI.lastHurtBy == nil {
		return nil, m.AI.lastHurtByTime
	}
	e, ok := m.AI.lastHurtBy.Entity(m.tx)
	if !ok {
		return nil, m.AI.lastHurtByTime
	}
	return e, m.AI.lastHurtByTime
}

// SetLastHurtBy records the living entity that hurt the mob, as
// LivingEntity.setLastHurtByMob.
func (ai *MobAI) SetLastHurtBy(e world.Entity) {
	if e == nil {
		ai.lastHurtBy = nil
		return
	}
	ai.lastHurtBy, ai.lastHurtByTime = e.H(), ai.tickCount
}

// bypassesInvulnerability reports whether src is a void or generic-kill source
// that ignores invulnerability states and damage-reduction shields.
func bypassesInvulnerability(src world.DamageSource) bool {
	if _, ok := src.(VoidDamageSource); ok {
		return true
	}
	b, ok := src.(interface{ BypassesInvulnerability() bool })
	return ok && b.BypassesInvulnerability()
}

// DamageCooldown ports the damage cooldown of LivingEntity.hurtServer: for
// 10 ticks after a hit a mob takes only the damage by which a stronger hit
// exceeds it. It returns the damage the mob takes, and false if it takes
// none.
func (ai *MobAI) DamageCooldown(tx *world.Tx, d float64) (float64, bool) {
	now := tx.CurrentTick()
	if ai.hurtCooldown && now-ai.hurtTick < 10 {
		if d <= ai.lastHurt {
			return 0, false
		}
		d, ai.lastHurt = d-ai.lastHurt, d
		return d, true
	}
	ai.hurtCooldown, ai.hurtTick, ai.lastHurt = true, now, d
	return d, true
}

// setInvulnerableTime ports Entity.setInvulnerableTime for a mob not yet
// hurt: for ticks-10 ticks only damage beyond what it last took hurts it.
func (ai *MobAI) setInvulnerableTime(tx *world.Tx, ticks int64) {
	if tx == nil {
		return
	}
	ai.hurtCooldown, ai.hurtTick, ai.lastHurt = true, tx.CurrentTick()+ticks-20, 0
}

// Hurt records the attacker of damage the mob took, as LivingEntity.hurt
// does for the goals that react to it.
func (ai *MobAI) Hurt(src world.DamageSource) {
	ai.noActionTime = 0
	ai.lastDamage, ai.lastDamageTime = src, ai.tickCount
	if attacker := damageAttacker(src); attacker != nil {
		if _, ok := attacker.(Living); ok {
			ai.SetLastHurtBy(attacker)
		}
		if isPlayerEntity(attacker) {
			ai.lastHurtByPlayerUUID = attacker.H().UUID()
			ai.lastHurtByPlayerTick = ai.tickCount
			ai.hasLastHurtByPlayer = true
		} else if c, ok := attacker.(killCreditor); ok {
			if id, ok := c.killCreditOwner(); ok {
				if owner, err := uuid.Parse(id); err == nil {
					ai.lastHurtByPlayerUUID = owner
					ai.lastHurtByPlayerTick = ai.tickCount
					ai.hasLastHurtByPlayer = true
				}
			}
		}
	}
}

// HurtRecently reports if the mob was hurt in the last half second, as
// LivingEntity.wasHurtRecently.
func (m *Mob) HurtRecently() bool {
	return m.AI.lastDamage != nil && m.AI.tickCount-m.AI.lastDamageTime < 10
}

// DamageAttacker returns the entity responsible for damage, if any: the
// attacker or the owner of a projectile, as DamageSource.getEntity.
func DamageAttacker(src world.DamageSource) world.Entity { return damageAttacker(src) }

// recordLastHurtMob records that attacker hurt target, as
// LivingEntity.setLastHurtMob.
func recordLastHurtMob(attacker, target world.Entity) {
	if attacker == nil {
		return
	}
	if r, ok := attacker.(interface{ SetLastHurtMob(world.Entity) }); ok {
		r.SetLastHurtMob(target)
		return
	}
	if m, ok := mobOf(attacker); ok {
		m.AI.setLastHurtMob(target)
	}
}

// raidDamageAttacker resolves only the built-in sources that credit a raid kill.
// General damage tracking also accepts custom sources with an Attacker method.
func raidDamageAttacker(src world.DamageSource) world.Entity {
	switch source := src.(type) {
	case AttackDamageSource:
		return source.Attacker
	case SpearDamageSource:
		return source.Attacker
	case MaceSmashDamageSource:
		return source.Attacker
	case ProjectileDamageSource:
		return source.Owner
	case WindChargeDamageSource:
		return source.Owner
	case *AttackDamageSource:
		if source != nil {
			return source.Attacker
		}
	case *SpearDamageSource:
		if source != nil {
			return source.Attacker
		}
	case *MaceSmashDamageSource:
		if source != nil {
			return source.Attacker
		}
	case *ProjectileDamageSource:
		if source != nil {
			return source.Owner
		}
	}
	return nil
}

// damageAttacker returns the entity responsible for damage, if any.
func damageAttacker(src world.DamageSource) world.Entity {
	if attacker := raidDamageAttacker(src); attacker != nil {
		return attacker
	}
	if a, ok := src.(interface{ Attacker() world.Entity }); ok {
		return a.Attacker()
	}
	return nil
}

// LastDamage returns the damage the mob last took within the last 40 ticks,
// as LivingEntity.getLastDamageSource.
func (m *Mob) LastDamage() world.DamageSource {
	if m.AI.lastDamage == nil || m.AI.tickCount-m.AI.lastDamageTime > 40 {
		return nil
	}
	return m.AI.lastDamage
}

// LastHurtMob returns the entity the mob last hurt.
func (m *Mob) LastHurtMob() (world.Entity, int) {
	if m.AI.lastHurtMob == nil {
		return nil, m.AI.lastHurtMobTime
	}
	e, ok := m.AI.lastHurtMob.Entity(m.tx)
	if !ok {
		return nil, m.AI.lastHurtMobTime
	}
	return e, m.AI.lastHurtMobTime
}

// setLastHurtMob records the entity the mob hurt.
func (ai *MobAI) setLastHurtMob(e world.Entity) {
	ai.lastHurtMob, ai.lastHurtMobTime = e.H(), ai.tickCount
}

func (m *Mob) copyMobFlagsTo(to world.Entity) {
	if dst, ok := mobOf(to); ok {
		dst.AI.NoAI = m.AI.NoAI
		dst.AI.persistent = dst.AI.persistent || m.AI.persistent
	}
}
