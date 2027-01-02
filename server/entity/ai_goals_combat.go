package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

// mobMeleeAttacker is implemented by behaviours of mobs that hit their
// targets in melee, as Mob.doHurtTarget.
type mobMeleeAttacker interface {
	doHurtTarget(m *Mob, target world.Entity) bool
}

// doHurtTarget hits a target in melee and records it as the last mob hurt.
func (m *Mob) doHurtTarget(target world.Entity) bool {
	a, ok := m.Behaviour().(mobMeleeAttacker)
	if !ok {
		return false
	}
	if !a.doHurtTarget(m, target) {
		return false
	}
	m.AI.setLastHurtMob(target)
	return true
}

// defaultAttackReach is Mob.DEFAULT_ATTACK_REACH, the reach of a mob without
// a weapon that reaches further.
var defaultAttackReach = math.Sqrt(2.04) - .6

// WithinMeleeAttackRange reports if a mob reaches a target with a melee
// attack, as Mob.isWithinMeleeAttackRange: its box grown horizontally by
// its reach intersects that of the target.
func (m *Mob) WithinMeleeAttackRange(target world.Entity) bool {
	reach := defaultAttackReach
	box := m.BBox()
	if vehicle := m.data.Riding; vehicle != nil {
		if v, ok := vehicle.Entity(m.tx); ok {
			mount := v.H().Type().BBox(v).Translate(v.Position())
			box = cube.Box(math.Min(box.Min()[0], mount.Min()[0]), box.Min()[1], math.Min(box.Min()[2], mount.Min()[2]),
				math.Max(box.Max()[0], mount.Max()[0]), box.Max()[1], math.Max(box.Max()[2], mount.Max()[2]))
		}
	}
	box = box.GrowVec3(mgl64.Vec3{reach, 0, reach})
	hitbox := target.H().Type().BBox(target).Translate(target.Position())
	return box.IntersectsWith(hitbox)
}

// MeleeAttackGoal chases the target of a mob and hits it when in reach,
// ported from Java's MeleeAttackGoal.
type meleeAttackGoal struct {
	goalFlags
	SpeedModifier                float64
	FollowingTargetEvenIfNotSeen bool
	// OnTick runs after every tick of the goal, as ZombieAttackGoal raises
	// the arms of a zombie.
	OnTick func(m *Mob, g *meleeAttackGoal)
	// CheckAttack, if set, replaces checkAndPerformAttack, as goals that
	// override it do.
	CheckAttack func(m *Mob, g *meleeAttackGoal, target world.Entity)

	path                     *mobPath
	pathedTarget             mgl64.Vec3
	ticksUntilNextPathRecalc int
	ticksUntilNextAttack     int
	lastCanUseCheck          int64
	hasLastCanUseCheck       bool
}

// NewMeleeAttackGoal returns a MeleeAttackGoal.
func newMeleeAttackGoal(speedModifier float64, followEvenIfNotSeen bool) *meleeAttackGoal {
	return &meleeAttackGoal{goalFlags: goalFlags{GoalMove | GoalLook}, SpeedModifier: speedModifier, FollowingTargetEvenIfNotSeen: followEvenIfNotSeen}
}

func (g *meleeAttackGoal) CanUse(m *Mob) bool {
	time := m.GameTime()
	if g.hasLastCanUseCheck && time-g.lastCanUseCheck < 20 {
		return false
	}
	g.lastCanUseCheck, g.hasLastCanUseCheck = time, true
	target := m.Target()
	if target == nil || !entityAlive(target) {
		return false
	}
	g.path = m.AI.nav.CreatePathToEntity(m, target, 0)
	return g.path != nil || m.WithinMeleeAttackRange(target)
}

func (g *meleeAttackGoal) CanContinueToUse(m *Mob) bool {
	target := m.Target()
	if target == nil || !entityAlive(target) {
		return false
	}
	if !g.FollowingTargetEvenIfNotSeen {
		return !m.AI.nav.IsDone()
	}
	return m.WithinHome(cube.PosFromVec3(target.Position())) && !creativeOrSpectator(target)
}

func (g *meleeAttackGoal) Start(m *Mob) {
	m.AI.nav.MoveTo(m, g.path, g.SpeedModifier)
	m.SetAggressive(true)
	g.ticksUntilNextPathRecalc, g.ticksUntilNextAttack = 0, 0
}

func (g *meleeAttackGoal) Stop(m *Mob) {
	if target := m.Target(); target == nil || creativeOrSpectator(target) {
		m.SetTarget(nil)
	}
	m.SetAggressive(false)
	m.AI.nav.Stop()
}

func (g *meleeAttackGoal) RequiresUpdateEveryTick() bool { return true }

func (g *meleeAttackGoal) Tick(m *Mob) {
	defer func() {
		if g.OnTick != nil {
			g.OnTick(m, g)
		}
	}()
	target := m.Target()
	if target == nil {
		return
	}
	m.AI.look.SetLookAtEntityWith(target, 30, 30)
	g.ticksUntilNextPathRecalc = max(g.ticksUntilNextPathRecalc-1, 0)
	r := m.Random()
	if (g.FollowingTargetEvenIfNotSeen || m.HasLineOfSight(target)) && g.ticksUntilNextPathRecalc <= 0 &&
		(g.pathedTarget == (mgl64.Vec3{}) || target.Position().Sub(g.pathedTarget).LenSqr() >= 1 || r.NextFloat() < .05) {
		g.pathedTarget = target.Position()
		g.ticksUntilNextPathRecalc = 4 + int(r.NextInt(7))
		dist := m.DistanceToSqr(target)
		if dist > 1024 {
			g.ticksUntilNextPathRecalc += 10
		} else if dist > 256 {
			g.ticksUntilNextPathRecalc += 5
		}
		if !m.AI.nav.MoveToEntityReach(m, target, 0, g.SpeedModifier) {
			g.ticksUntilNextPathRecalc += 15
		}
		g.ticksUntilNextPathRecalc = adjustedTickDelay(g, g.ticksUntilNextPathRecalc)
	}
	g.ticksUntilNextAttack = max(g.ticksUntilNextAttack-1, 0)
	g.checkAndPerformAttack(m, target)
}

func (g *meleeAttackGoal) checkAndPerformAttack(m *Mob, target world.Entity) {
	if g.CheckAttack != nil {
		g.CheckAttack(m, g, target)
		return
	}
	if g.CanPerformAttack(m, target) {
		g.ResetAttackCooldown()
		m.swing()
		m.doHurtTarget(target)
	}
}

// CanPerformAttack ports MeleeAttackGoal.canPerformAttack: the attack is
// ready and the target in reach and sight.
func (g *meleeAttackGoal) CanPerformAttack(m *Mob, target world.Entity) bool {
	return g.ticksUntilNextAttack <= 0 && m.WithinMeleeAttackRange(target) && m.HasLineOfSight(target)
}

// ResetAttackCooldown waits 20 ticks for the next attack.
func (g *meleeAttackGoal) ResetAttackCooldown() {
	g.ticksUntilNextAttack = adjustedTickDelay(g, 20)
}

// TicksUntilNextAttack returns the ticks until the next attack.
func (g *meleeAttackGoal) TicksUntilNextAttack() int { return g.ticksUntilNextAttack }

// AttackInterval returns the ticks between attacks.
func (g *meleeAttackGoal) AttackInterval() int { return adjustedTickDelay(g, 20) }

// swing shows the arm of the mob swinging to its viewers.
func (m *Mob) swing() {
	world.BroadcastEntityAction(m.tx, m.Self, SwingArmAction{})
}

// targetGoal holds what Java's TargetGoal shares between target goals.
type targetGoal struct {
	goalFlags
	mustSee, mustReach bool
	// followScale scales the follow range the goal looks for and keeps
	// targets within, as goals overriding getFollowDistance do.
	followScale       float64
	reachCache        int
	reachCacheTime    int
	unseenTicks       int
	targetMob         *world.EntityHandle
	unseenMemoryTicks int
}

func newTargetGoal(mustSee, mustReach bool) targetGoal {
	return targetGoal{goalFlags: goalFlags{GoalTarget}, mustSee: mustSee, mustReach: mustReach, unseenMemoryTicks: 60}
}

// followDistance ports TargetGoal.getFollowDistance.
func (g *targetGoal) followDistance(m *Mob) float64 {
	if g.followScale > 0 {
		return m.AI.FollowRange * g.followScale
	}
	return m.AI.FollowRange
}

// canContinue ports TargetGoal.canContinueToUse.
func (g *targetGoal) canContinue(m *Mob) bool {
	target := m.Target()
	if target == nil && g.targetMob != nil {
		target, _ = g.targetMob.Entity(m.tx)
	}
	if target == nil || !m.CanAttack(target) {
		return false
	}
	within := g.followDistance(m)
	if m.DistanceToSqr(target) > within*within {
		return false
	}
	if g.mustSee {
		if m.HasLineOfSight(target) {
			g.unseenTicks = 0
		} else if g.unseenTicks++; g.unseenTicks > reducedTickDelay(g.unseenMemoryTicks) {
			return false
		}
	}
	m.SetTarget(target)
	return true
}

func (g *targetGoal) start() {
	g.reachCache, g.reachCacheTime, g.unseenTicks = 0, 0, 0
}

func (g *targetGoal) stop(m *Mob) {
	m.SetTarget(nil)
	g.targetMob = nil
}

// canAttack ports TargetGoal.canAttack.
func (g *targetGoal) canAttack(m *Mob, target world.Entity, c targeting) bool {
	if target == nil || !c.test(m, target) || !m.WithinHome(cube.PosFromVec3(target.Position())) {
		return false
	}
	if g.mustReach {
		if g.reachCacheTime--; g.reachCacheTime <= 0 {
			g.reachCache = 0
		}
		if g.reachCache == 0 {
			g.reachCache = 2
			if g.canReach(m, target) {
				g.reachCache = 1
			}
		}
		if g.reachCache == 2 {
			return false
		}
	}
	return true
}

func (g *targetGoal) canReach(m *Mob, target world.Entity) bool {
	g.reachCacheTime = reducedTickDelay(10 + int(m.Random().NextInt(5)))
	path := m.AI.nav.CreatePathToEntity(m, target, 0)
	if path == nil || path.EndNode() == nil {
		return false
	}
	end := path.EndNode()
	pos := cube.PosFromVec3(target.Position())
	xx, zz := end.x-pos.X(), end.z-pos.Z()
	return float64(xx*xx+zz*zz) <= 2.25
}

// NearestAttackableTargetGoal targets the nearest entity of a type that may
// be attacked, ported from Java's NearestAttackableTargetGoal.
type nearestAttackableTargetGoal struct {
	targetGoal
	// IsType selects the entities targeted, players if nil.
	IsType func(world.Entity) bool
	// Types, if set, holds every type IsType may select.
	Types          entityTypes
	RandomInterval int
	Selector       func(m *Mob, target world.Entity) bool

	target *world.EntityHandle
}

// NewNearestAttackableTargetGoal returns a NearestAttackableTargetGoal for
// entities isType selects, or players if it is nil.
func newNearestAttackableTargetGoal(isType func(world.Entity) bool, mustSee bool) *nearestAttackableTargetGoal {
	return &nearestAttackableTargetGoal{targetGoal: newTargetGoal(mustSee, false), IsType: isType, RandomInterval: reducedTickDelay(10)}
}

// NewNearestAttackableTypesGoal returns a NearestAttackableTargetGoal for the
// entities of types.
func newNearestAttackableTypesGoal(types entityTypes, mustSee bool) *nearestAttackableTargetGoal {
	g := newNearestAttackableTargetGoal(types.is, mustSee)
	g.Types = types
	return g
}

func (g *nearestAttackableTargetGoal) conditions(m *Mob) targeting {
	c := forCombat()
	c.rangeLimit = g.followDistance(m)
	c.selector = g.Selector
	return c
}

func (g *nearestAttackableTargetGoal) CanUse(m *Mob) bool {
	if g.RandomInterval > 0 && m.Random().NextInt(int32(g.RandomInterval)) != 0 {
		return false
	}
	g.target = nil
	var found world.Entity
	if g.IsType == nil {
		found = nearestPlayer(m, g.conditions(m))
	} else {
		r := g.followDistance(m)
		box := m.BBox().GrowVec3(mgl64.Vec3{r, r, r})
		if len(g.Types) > 0 {
			found = nearestOfEntityTypes(m, g.conditions(m), box, g.Types, g.IsType)
		} else {
			found = nearestOfTypes(m, g.conditions(m), box, g.IsType)
		}
	}
	if found == nil {
		return false
	}
	g.target = found.H()
	return true
}

func (g *nearestAttackableTargetGoal) CanContinueToUse(m *Mob) bool { return g.canContinue(m) }

func (g *nearestAttackableTargetGoal) Start(m *Mob) {
	if g.target != nil {
		if t, ok := g.target.Entity(m.tx); ok {
			m.SetTarget(t)
		}
	}
	g.start()
}

func (g *nearestAttackableTargetGoal) Stop(m *Mob) { g.stop(m) }

// HurtByTargetGoal targets the entity that last hurt the mob, ported from
// Java's HurtByTargetGoal.
type hurtByTargetGoal struct {
	targetGoal
	// IgnoreDamageFrom selects attackers the mob doesn't fight back.
	IgnoreDamageFrom func(world.Entity) bool
	// AlertOthers alerts the mobs of the same type nearby, except those
	// AlertIgnore selects.
	AlertOthers bool
	AlertIgnore func(world.Entity) bool
	// AlertOther, if set, alerts a mob of the attacker in place of setting
	// its target, as HurtByTargetGoal.alertOther is overridden.
	AlertOther func(m, other *Mob, attacker world.Entity)

	timestamp int
}

// NewHurtByTargetGoal returns a HurtByTargetGoal.
func newHurtByTargetGoal() *hurtByTargetGoal {
	// Java starts the timestamp at 0, which misses damage taken before the
	// first tick of the mob.
	return &hurtByTargetGoal{targetGoal: newTargetGoal(true, false), timestamp: -1}
}

func (g *hurtByTargetGoal) CanUse(m *Mob) bool {
	attacker, timestamp := m.LastHurtBy()
	if timestamp == g.timestamp || attacker == nil {
		return false
	}
	if _, player := attacker.(interface{ GameMode() world.GameMode }); player && m.tx.World().GameRuleBool("universal_anger") {
		return false
	}
	if g.IgnoreDamageFrom != nil && g.IgnoreDamageFrom(attacker) {
		return false
	}
	c := forCombat()
	c.ignoreSight, c.ignoreInvis = true, true
	return g.canAttack(m, attacker, c)
}

func (g *hurtByTargetGoal) CanContinueToUse(m *Mob) bool { return g.canContinue(m) }

func (g *hurtByTargetGoal) Start(m *Mob) {
	attacker, timestamp := m.LastHurtBy()
	m.SetTarget(attacker)
	if t := m.Target(); t != nil {
		g.targetMob = t.H()
	}
	g.timestamp = timestamp
	g.unseenMemoryTicks = 300
	if g.AlertOthers {
		g.alertOthers(m, attacker)
	}
	g.start()
}

func (g *hurtByTargetGoal) Stop(m *Mob) { g.stop(m) }

// alertOthers ports HurtByTargetGoal.alertOthers.
func (g *hurtByTargetGoal) alertOthers(m *Mob, attacker world.Entity) {
	if attacker == nil {
		return
	}
	within := m.AI.FollowRange
	pos := m.data.Pos
	box := cube.Box(pos[0], pos[1], pos[2], pos[0]+1, pos[1]+1, pos[2]+1).GrowVec3(mgl64.Vec3{within, 10, within})
	kind := m.H().Type().EncodeEntity()
	for e := range m.tx.EntitiesWithin(box) {
		if e.H() == m.H() || e.H().Type().EncodeEntity() != kind || g.AlertIgnore != nil && g.AlertIgnore(e) {
			continue
		}
		other, ok := mobOf(e)
		if !ok || other.Target() != nil || alliedTo(other, attacker) {
			continue
		}
		if g.AlertOther != nil {
			g.AlertOther(m, other, attacker)
			continue
		}
		other.SetTarget(attacker)
	}
}

// updatePersistentAnger ports NeutralMob.updatePersistentAnger: the target
// of the mob becomes the one it is angry at, which it may stay while it has
// the target.
func (n *neutralAnger) updatePersistentAnger(m *Mob, stayAngryIfTargetPresent bool) {
	if n.angerTicks > 0 {
		n.angerTicks--
	}
	angerTarget := n.angerTarget
	var previous world.Entity
	if m.AI.target != nil {
		previous, _ = m.AI.target.Entity(m.tx)
	}
	if previous != nil && !entityAlive(previous) && angerTarget != uuid.Nil && angerTarget == previous.H().UUID() && !isPlayerEntity(previous) {
		n.stopBeingAngry(m)
		return
	}
	target := m.Target()
	if target != nil {
		newTarget := angerTarget != target.H().UUID()
		if newTarget {
			n.angerTarget = target.H().UUID()
		}
		if newTarget || stayAngryIfTargetPresent {
			n.startAngerTimer(m)
		}
	}
	if angerTarget != uuid.Nil && !n.angry() && (target == nil || !validPlayerTarget(m.tx, target) || !stayAngryIfTargetPresent) {
		n.stopBeingAngry(m)
	}
	if angerTarget == uuid.Nil {
		return
	}
	if p, ok := m.tx.EntityByUUID(angerTarget); ok && isPlayerEntity(p) && (creativeOrSpectator(p) || m.tx.World().Difficulty() == world.DifficultyPeaceful) {
		n.stopBeingAngry(m)
	}
}

// forgiveAnger ports NeutralMob.playerDied: the mob stops being angry at a
// player that died.
func (n *neutralAnger) forgiveAnger(ai *MobAI, id string) {
	if n.angerTarget == uuid.Nil || n.angerTarget.String() != id {
		return
	}
	n.angerTarget, n.angerTicks = uuid.Nil, 0
	ai.lastHurtBy = nil
	if ai.target != nil && ai.target.UUID().String() == id {
		ai.target = nil
	}
}

// neutralMob is implemented by the behaviours of mobs angered as Java's
// NeutralMob.
type neutralMob interface {
	forgetCurrentTargetAndRefreshUniversalAnger(m *Mob)
}

// resetUniversalAngerTargetGoal makes a mob hit by a player angry at all
// players under the universal_anger game rule, ported from Java's
// ResetUniversalAngerTargetGoal.
type resetUniversalAngerTargetGoal struct {
	goalFlags
	lastHurtByPlayer int
	// alertSameType makes the mobs of the same type around angry at all
	// players too.
	alertSameType bool
}

func (g *resetUniversalAngerTargetGoal) CanUse(m *Mob) bool {
	if !m.tx.World().GameRuleBool("universal_anger") {
		return false
	}
	attacker, timestamp := m.LastHurtBy()
	return attacker != nil && isPlayerEntity(attacker) && timestamp > g.lastHurtByPlayer
}

func (g *resetUniversalAngerTargetGoal) Start(m *Mob) {
	_, g.lastHurtByPlayer = m.LastHurtBy()
	if n, ok := m.Behaviour().(neutralMob); ok {
		n.forgetCurrentTargetAndRefreshUniversalAnger(m)
	}
	if !g.alertSameType {
		return
	}
	r := m.AI.FollowRange
	for e := range m.tx.EntitiesWithin(m.BBox().GrowVec3(mgl64.Vec3{r, 10, r})) {
		if e.H() == m.H() || e.H().Type() != m.H().Type() || spectator(e) {
			continue
		}
		if other, ok := mobOf(e); ok {
			if n, ok := other.Behaviour().(neutralMob); ok {
				n.forgetCurrentTargetAndRefreshUniversalAnger(other)
			}
		}
	}
}

// newUniversalAngerGoal gives each neutral mob its own hit timestamp.
// Wolves, bees and zombified piglins alert nearby members of their species.
func newUniversalAngerGoal(alertSameType bool) Goal {
	return &resetUniversalAngerTargetGoal{lastHurtByPlayer: -1, alertSameType: alertSameType}
}

// zombieAttackGoal is Java's ZombieAttackGoal: a melee attack that lowers
// the arms of the zombie when it stops.
type zombieAttackGoal struct {
	*meleeAttackGoal
	raiseArmTicks int
}

func newZombieAttackGoal() *zombieAttackGoal {
	goal := &zombieAttackGoal{}
	goal.initAttack()
	return goal
}

func (goal *zombieAttackGoal) initAttack() {
	goal.meleeAttackGoal = newMeleeAttackGoal(1, false)
	goal.OnTick = func(m *Mob, g *meleeAttackGoal) {
		goal.raiseArmTicks++
		m.SetAggressive(goal.raiseArmTicks >= 5 && g.TicksUntilNextAttack() < g.AttackInterval()/2)
	}
}

func (g *zombieAttackGoal) Start(m *Mob) {
	g.meleeAttackGoal.Start(m)
	g.raiseArmTicks = 0
}

func (g *zombieAttackGoal) Stop(m *Mob) {
	g.meleeAttackGoal.Stop(m)
	m.SetAggressive(false)
}
