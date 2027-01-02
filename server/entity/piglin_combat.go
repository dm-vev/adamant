package entity

import (
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

// doHurtTarget ports Mob.doHurtTarget for piglins: their attack damage, 5
// for piglins and 7 for brutes, and that of their weapon.
func (s *piglinState) doHurtTarget(m *Mob, target world.Entity) bool {
	l, ok := target.(Living)
	if !ok {
		return false
	}
	damage := 5.0
	if s.brute {
		damage = 7
	}
	if w, ok := s.main.Item().(item.Weapon); ok {
		damage += w.AttackDamage() - 1
	}
	_, hurt := l.Hurt(damage, AttackDamageSource{Attacker: m.Self})
	return hurt
}

// nonMeleeWeapon ports Piglin.canUseNonMeleeWeapon: a piglin with a crossbow
// or a spear does not strike with it.
func (s *piglinState) nonMeleeWeapon() bool {
	switch s.main.Item().(type) {
	case item.Crossbow, item.Spear:
		return !s.brute
	}
	return false
}

// attackDamageBase returns the attack damage attribute of the piglin.
func (s *piglinState) attackDamageBase() float64 {
	if s.brute {
		return 7
	}
	return 5
}

// piglinNearAvoidTarget ports PiglinAi.isNearAvoidTarget.
func piglinNearAvoidTarget(m *Mob) bool {
	e := m.brain().entity(m, memAvoidTarget)
	return e != nil && m.DistanceToSqr(e) < 144
}

// piglinNearZombified ports PiglinAi.isNearZombified: a zombified piglin or
// zoglin it sees within six blocks.
func piglinNearZombified(m *Mob) bool {
	e := m.brain().entity(m, memNearestVisibleZombified)
	return e != nil && m.DistanceToSqr(e) < 36
}

// piglinNearestValidAttackTarget ports PiglinAi.findNearestValidAttackTarget:
// what the piglin is angry at, any player in universal anger, its nemesis,
// or a player not wearing gold.
func piglinNearestValidAttackTarget(m *Mob) world.Entity {
	br := m.brain()
	if piglinNearZombified(m) {
		return nil
	}
	if v, ok := br.get(memAngryAt); ok {
		if e, ok := m.tx.EntityByUUID(v.(uuid.UUID)); ok && sensorAttackableIgnoringSight(m, e) {
			return e
		}
	}
	if br.has(memUniversalAnger) {
		if p := br.entity(m, memNearestVisibleAttackablePlayer); p != nil {
			return p
		}
	}
	if n := br.entity(m, memNearestVisibleNemesis); n != nil {
		return n
	}
	if p := br.entity(m, memNearestTargetablePlayerNotWearingGold); p != nil && sensorAttackable(m, p) {
		return p
	}
	return nil
}

// sensorAttackableIgnoringSight ports Sensor.isEntityAttackableIgnoringLineOfSight.
func sensorAttackableIgnoringSight(m *Mob, e world.Entity) bool {
	c := forCombat()
	c.rangeLimit, c.ignoreSight = m.AI.FollowRange, true
	if v, ok := m.brain().get(memAttackTarget); ok && v == e.H() {
		c.ignoreInvis = true
	}
	return c.test(m, e)
}

// piglinWantsToStopFleeing ports PiglinAi.wantsToStopFleeing.
func piglinWantsToStopFleeing(m *Mob) bool {
	br := m.brain()
	avoided := br.entity(m, memAvoidTarget)
	if avoided == nil {
		return true
	}
	if avoided.H().Type() == hoglinType {
		return !piglinHoglinsOutnumber(m)
	}
	if piglinZombified(avoided) {
		v, _ := br.get(memNearestVisibleZombified)
		return v != avoided.H()
	}
	return false
}

// piglinZombified ports PiglinAi.isZombified.
func piglinZombified(e world.Entity) bool {
	return e.H().Type() == (zombifiedPiglinType{}) || e.H().Type() == zoglinType
}

// piglinHoglinsOutnumber ports PiglinAi.hoglinsOutnumberPiglins.
func piglinHoglinsOutnumber(m *Mob) bool {
	piglins, _ := m.brain().int(memVisibleAdultPiglinCount)
	hoglins, _ := m.brain().int(memVisibleAdultHoglinCount)
	return hoglins > piglins+1
}

// piglinDontHuntForAWhile ports PiglinAi.dontKillAnyMoreHoglinsForAWhile.
func piglinDontHuntForAWhile(m *Mob) {
	m.brain().setWithExpiry(memHuntedRecently, true, int64(600+m.Random().NextInt(1801)))
}

// piglinSetAvoidTarget ports PiglinAi.setAvoidTargetAndDontHuntForAWhile.
func piglinSetAvoidTarget(m *Mob, target world.Entity) {
	br := m.brain()
	br.erase(memAngryAt)
	br.erase(memAttackTarget)
	br.erase(memWalkTarget)
	br.setWithExpiry(memAvoidTarget, target.H(), int64(100+m.Random().NextInt(301)))
	piglinDontHuntForAWhile(m)
}

// piglinsOf returns the piglins a memory holds.
func piglinsOf(m *Mob, mem memoryType) []*Mob {
	v, _ := m.brain().get(mem)
	handles, _ := v.([]*world.EntityHandle)
	var out []*Mob
	for _, h := range handles {
		if e, ok := h.Entity(m.tx); ok {
			if pm, ok := brainMobOf(e); ok {
				out = append(out, pm)
			}
		}
	}
	return out
}

// piglinWasHurtBy ports PiglinAi.wasHurtBy.
func piglinWasHurtBy(m *Mob, s *piglinState, attacker world.Entity) {
	if attacker.H().Type() == (piglinType{}) {
		return
	}
	if !s.off.Empty() {
		piglinStopHoldingOffHandItem(m, s, false)
	}
	br := m.brain()
	br.erase(memCelebrateLocation)
	br.erase(memDancing)
	br.erase(memAdmiringItem)
	if isPlayerEntity(attacker) {
		br.setWithExpiry(memAdmiringDisabled, true, 400)
	}
	if avoid := br.entity(m, memAvoidTarget); avoid != nil && avoid.H().Type() != attacker.H().Type() {
		br.erase(memAvoidTarget)
	}
	switch {
	case s.baby:
		br.setWithExpiry(memAvoidTarget, attacker.H(), 100)
		if sensorAttackableIgnoringSight(m, attacker) {
			piglinBroadcastAngerTarget(m, attacker)
		}
	case attacker.H().Type() == hoglinType && piglinHoglinsOutnumber(m):
		piglinSetAvoidTarget(m, attacker)
		for _, p := range piglinsOf(m, memNearestVisibleAdultPiglins) {
			if p.H().Type() == (piglinType{}) {
				nearest := nearestOf(p, p.brain().entity(p, memAvoidTarget), attacker)
				nearest = nearestOf(p, p.brain().entity(p, memAttackTarget), nearest)
				piglinSetAvoidTarget(p, nearest)
			}
		}
	default:
		piglinMaybeRetaliate(m, attacker)
	}
}

// piglinMaybeRetaliate ports PiglinAi.maybeRetaliate.
func piglinMaybeRetaliate(m *Mob, attacker world.Entity) {
	if m.brain().isActive(activityAvoid) || !sensorAttackableIgnoringSight(m, attacker) || otherTargetMuchFurther(m, attacker, 4) {
		return
	}
	if isPlayerEntity(attacker) && m.tx.World().GameRuleBool("universal_anger") {
		piglinSetAngerTargetToNearestPlayer(m, attacker)
		for _, p := range piglinsOf(m, memNearbyAdultPiglins) {
			if pl := p.brain().entity(p, memNearestVisibleAttackablePlayer); pl != nil {
				piglinSetAngerTarget(p, pl)
			}
		}
		return
	}
	piglinSetAngerTarget(m, attacker)
	piglinBroadcastAngerTarget(m, attacker)
}

// piglinSetAngerTarget ports PiglinAi.setAngerTarget.
func piglinSetAngerTarget(m *Mob, target world.Entity) {
	if !sensorAttackableIgnoringSight(m, target) {
		return
	}
	br := m.brain()
	br.erase(memCantReachWalkTargetSince)
	br.setWithExpiry(memAngryAt, target.H().UUID(), 600)
	if target.H().Type() == hoglinType && piglinCanHunt(m) {
		piglinDontHuntForAWhile(m)
	}
	if isPlayerEntity(target) && m.tx.World().GameRuleBool("universal_anger") {
		br.setWithExpiry(memUniversalAnger, true, 600)
	}
}

// piglinCanHunt reports if the mob is a piglin that hunts hoglins.
func piglinCanHunt(m *Mob) bool {
	p, ok := m.Self.(interface{ CanHunt() bool })
	return ok && p.CanHunt()
}

// piglinSetAngerTargetToNearestPlayer ports
// PiglinAi.setAngerTargetToNearestTargetablePlayerIfFound.
func piglinSetAngerTargetToNearestPlayer(m *Mob, fallback world.Entity) {
	if p := m.brain().entity(m, memNearestVisibleAttackablePlayer); p != nil {
		piglinSetAngerTarget(m, p)
		return
	}
	piglinSetAngerTarget(m, fallback)
}

// piglinBroadcastAngerTarget ports PiglinAi.broadcastAngerTarget: the adult
// piglins around it get angry at the target too, those that hunt even at a
// hoglin they may hunt.
func piglinBroadcastAngerTarget(m *Mob, target world.Entity) {
	for _, p := range piglinsOf(m, memNearbyAdultPiglins) {
		if h, ok := target.(*hoglin); ok && (!piglinCanHunt(p) || !h.CanBeHunted()) {
			continue
		}
		var current world.Entity
		if v, ok := p.brain().get(memAngryAt); ok {
			current, _ = p.tx.EntityByUUID(v.(uuid.UUID))
		}
		nearest := nearestOf(p, current, target)
		if current == nil || current.H() != nearest.H() {
			piglinSetAngerTarget(p, nearest)
		}
	}
}

// AngerNearbyPiglins ports PiglinAi.angerNearbyPiglins: the idle piglins
// within 16 blocks of a player who opens a container or breaks a block they
// guard turn on them, if they see them when onlyIfSeen.
func AngerNearbyPiglins(tx *world.Tx, player world.Entity, onlyIfSeen bool) {
	box := player.H().Type().BBox(player).Translate(player.Position()).Grow(16)
	for e := range tx.EntitiesWithin(box.Grow(2)) {
		p, ok := e.(*Piglin)
		if !ok || !e.H().Type().BBox(e).Translate(e.Position()).IntersectsWith(box) {
			continue
		}
		s := p.p()
		m := s.ai.Mob(p.Ent, p)
		if !s.br.isActive(activityIdle) || onlyIfSeen && !brainCanSee(m, player) {
			continue
		}
		if tx.World().GameRuleBool("universal_anger") {
			piglinSetAngerTargetToNearestPlayer(m, player)
		} else {
			piglinSetAngerTarget(m, player)
		}
	}
}

// newStartHuntingHoglin ports StartHuntingHoglin: an adult piglin that sees a
// hoglin it may hunt sets on it with the piglins around, unless one of them
// hunted lately.
func newStartHuntingHoglin(s *piglinState) *oneShot {
	return newOneShot([]memoryCondition{{memNearestVisibleHuntableHoglin, memPresent}, {memAngryAt, memAbsent}, {memHuntedRecently, memAbsent}, {memNearestVisibleAdultPiglins, memRegistered}}, func(m *Mob, b *brain, _ int64) bool {
		if s.baby {
			return false
		}
		piglins := piglinsOf(m, memNearestVisibleAdultPiglins)
		for _, p := range piglins {
			if p.brain().has(memHuntedRecently) {
				return false
			}
		}
		target := b.entity(m, memNearestVisibleHuntableHoglin)
		if target == nil {
			return false
		}
		piglinSetAngerTarget(m, target)
		piglinDontHuntForAWhile(m)
		piglinBroadcastAngerTarget(m, target)
		for _, p := range piglins {
			piglinDontHuntForAWhile(p)
		}
		return true
	})
}

// newRememberIfHoglinWasKilled ports RememberIfHoglinWasKilled.
func newRememberIfHoglinWasKilled() *oneShot {
	return newOneShot([]memoryCondition{{memAttackTarget, memPresent}, {memHuntedRecently, memRegistered}}, func(m *Mob, b *brain, _ int64) bool {
		if d, ok := attackTargetDeath(m); ok && d.typ == hoglinType {
			b.setWithExpiry(memHuntedRecently, true, int64(600+m.Random().NextInt(1801)))
		}
		return true
	})
}

// piglinChargeTicks is the 25 tick crossbow draw, shortened by five
// ticks per level of Quick Charge.
func piglinChargeTicks(stack item.Stack) int {
	if e, ok := stack.Enchantment(enchantment.QuickCharge); ok {
		return max(25-5*e.Level(), 0)
	}
	return 25
}

// newCrossbowAttack ports CrossbowAttack for piglins: a piglin with a
// crossbow loads it, waits a second or two and shoots its target.
func newCrossbowAttack(s *piglinState) *behavior {
	const (
		uncharged = iota
		charging
		charged
		ready
	)
	state, delay, used := uncharged, 0, 0
	holding := func() bool { _, ok := s.main.Item().(item.Crossbow); return ok }
	canShoot := func(m *Mob) bool {
		target := m.brain().entity(m, memAttackTarget)
		return holding() && target != nil && brainCanSee(m, target) && m.DistanceToSqr(target) <= 64
	}
	setCharged := func(m *Mob, charged bool) {
		if c, ok := s.main.Item().(item.Crossbow); ok {
			if charged {
				c.Item = item.NewStack(item.Arrow{}, 1)
			} else {
				c.Item = item.Stack{}
			}
			s.main = item.NewStack(c, 1).WithEnchantments(s.main.Enchantments()...)
			m.updateState()
		}
	}
	return &behavior{
		entry:       []memoryCondition{{memLookTarget, memRegistered}, {memAttackTarget, memPresent}},
		minDuration: 1200, maxDuration: 1200,
		checkExtra:  canShoot,
		canStillUse: func(m *Mob, _ int64) bool { return m.brain().has(memAttackTarget) && canShoot(m) },
		tick: func(m *Mob, _ int64) {
			target := m.brain().entity(m, memAttackTarget)
			if target == nil {
				return
			}
			m.brain().set(memLookTarget, newEntityTracker(target, true))
			switch state {
			case uncharged:
				state, used = charging, 0
				s.chargingCrossbow = true
				m.updateState()
			case charging:
				if used++; used >= piglinChargeTicks(s.main) {
					state, delay = charged, 20+int(m.Random().NextInt(20))
					s.chargingCrossbow = false
					setCharged(m, true)
				}
			case charged:
				if delay--; delay == 0 {
					state = ready
				}
			case ready:
				mobShootCrossbow(m, target, 1.6)
				setCharged(m, false)
				state = uncharged
			}
		},
		stop: func(m *Mob, _ int64) {
			if holding() {
				s.chargingCrossbow = false
				setCharged(m, false)
			}
		},
	}
}

// mobShootCrossbow ports CrossbowAttackMob.performCrossbowAttack: an arrow
// aimed a little above the target.
func mobShootCrossbow(m *Mob, target world.Entity, power float64) {
	pos := mgl64.Vec3{m.data.Pos[0], m.EyeY() - .1, m.data.Pos[2]}
	tp := target.Position()
	xd, zd := tp[0]-m.data.Pos[0], tp[2]-m.data.Pos[2]
	yd := tp[1] + target.H().Type().BBox(target).Height()/3 - pos[1] + mgl64.Vec2{xd, zd}.Len()*.2
	vel := shootDirection(m, mgl64.Vec3{xd, yd, zd}, power, rangedAttackUncertainty(m))
	m.tx.AddEntity(NewArrowWithDamage(world.EntitySpawnOpts{Position: pos, Velocity: vel}, 2, m.Self))
	m.tx.PlaySound(m.data.Pos, sound.Custom{Name: "item.crossbow.shoot", Volume: 1, Pitch: 1})
	m.AI.noActionTime = 0
}

// piglinBruteNearestValidAttackTarget ports
// PiglinBruteAi.findNearestValidAttackTarget.
func piglinBruteNearestValidAttackTarget(m *Mob) world.Entity {
	br := m.brain()
	if v, ok := br.get(memAngryAt); ok {
		if e, ok := m.tx.EntityByUUID(v.(uuid.UUID)); ok && sensorAttackableIgnoringSight(m, e) {
			return e
		}
	}
	if p := br.entity(m, memNearestVisibleAttackablePlayer); p != nil {
		return p
	}
	return br.entity(m, memNearestVisibleNemesis)
}

// piglinBruteWasHurtBy ports PiglinBruteAi.wasHurtBy.
func piglinBruteWasHurtBy(m *Mob, _ *piglinState, attacker world.Entity) {
	switch attacker.(type) {
	case *Piglin, *PiglinBrute:
		return
	}
	piglinMaybeRetaliate(m, attacker)
}
