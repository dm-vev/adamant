package entity

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

// isPlayerType is a filter for players.
func isPlayerType(e world.Entity) bool { return isPlayerEntity(e) }

// newAnimalMakeLove ports AnimalMakeLove: an animal in love walks to a
// partner of its kind it sees, the two look at each other and, after three
// to five seconds close together, breed.
func newAnimalMakeLove(partnerType world.EntityType, speed float64, closeEnough int) *behavior {
	var spawnChildAt int64
	find := func(m *Mob) breeder {
		self := m.Self.(breeder)
		e := visibleLiving(m).findClosest(m, func(e world.Entity) bool {
			p, ok := e.(breeder)
			return ok && e.H().Type() == partnerType && canMate(self, p) && !panicking(p)
		})
		if e == nil {
			return nil
		}
		return e.(breeder)
	}
	partnerOf := func(m *Mob) breeder {
		e := m.brain().entity(m, memBreedTarget)
		if e == nil || e.H().Type() != partnerType {
			return nil
		}
		p, _ := e.(breeder)
		return p
	}
	return &behavior{
		entry: []memoryCondition{{memNearestVisibleLivingEntities, memPresent}, {memBreedTarget, memAbsent}, {memWalkTarget, memRegistered},
			{memLookTarget, memRegistered}, {memIsPanicking, memAbsent}},
		minDuration: 110, maxDuration: 110,
		checkExtra: func(m *Mob) bool { return m.Self.(breeder).InLove() && find(m) != nil },
		start: func(m *Mob, time int64) {
			p := find(m)
			m.brain().setEntity(memBreedTarget, p)
			if pm, ok := brainMobOf(p); ok {
				pm.brain().setEntity(memBreedTarget, m.Self)
			}
			lockGazeAndWalkToEachOther(m, p, speed, closeEnough)
			spawnChildAt = time + 60 + int64(m.Random().NextInt(50))
		},
		canStillUse: func(m *Mob, time int64) bool {
			p := partnerOf(m)
			self := m.Self.(breeder)
			return p != nil && !p.Dead() && canMate(self, p) && brainCanSee(m, p) && time <= spawnChildAt && !panicking(self) && !panicking(p)
		},
		tick: func(m *Mob, time int64) {
			p := partnerOf(m)
			lockGazeAndWalkToEachOther(m, p, speed, closeEnough)
			if m.DistanceToSqr(p) < 9 && time >= spawnChildAt {
				breed(m.Self.(breeder), p, m.tx)
				m.brain().erase(memBreedTarget)
				if pm, ok := brainMobOf(p); ok {
					pm.brain().erase(memBreedTarget)
				}
			}
		},
		stop: func(m *Mob, _ int64) {
			b := m.brain()
			b.erase(memBreedTarget)
			b.erase(memWalkTarget)
			b.erase(memLookTarget)
			spawnChildAt = 0
		},
	}
}

// lockGazeAndWalkToEachOther ports BehaviorUtils.lockGazeAndWalkToEachOther.
func lockGazeAndWalkToEachOther(m *Mob, other world.Entity, speed float64, closeEnough int) {
	m.brain().set(memLookTarget, newEntityTracker(other, true))
	setWalkAndLookTarget(m, newEntityTracker(other, true), speed, closeEnough)
	if om, ok := brainMobOf(other); ok {
		om.brain().set(memLookTarget, newEntityTracker(m.Self, true))
		setWalkAndLookTarget(om, newEntityTracker(m.Self, true), speed, closeEnough)
	}
}

// newFollowTemptation ports FollowTemptation: a mob follows the player
// tempting it until it is closeEnough, and then waits five seconds before
// it may be tempted again.
func newFollowTemptation(speed func(m *Mob) float64, closeEnough func(m *Mob) float64, lookInTheEyes bool) *behavior {
	if closeEnough == nil {
		closeEnough = func(*Mob) float64 { return 2.5 }
	}
	return &behavior{
		entry: []memoryCondition{{memLookTarget, memRegistered}, {memWalkTarget, memRegistered}, {memTemptationCooldownTicks, memAbsent},
			{memTemptingPlayer, memPresent}, {memBreedTarget, memAbsent}, {memIsPanicking, memAbsent}},
		noTimeout: true,
		canStillUse: func(m *Mob, _ int64) bool {
			b := m.brain()
			return b.has(memTemptingPlayer) && !b.has(memBreedTarget) && !b.has(memIsPanicking)
		},
		stop: func(m *Mob, _ int64) {
			b := m.brain()
			b.set(memTemptationCooldownTicks, 100)
			b.erase(memWalkTarget)
			b.erase(memLookTarget)
		},
		tick: func(m *Mob, _ int64) {
			b := m.brain()
			p := b.entity(m, memTemptingPlayer)
			if p == nil {
				return
			}
			b.set(memLookTarget, newEntityTracker(p, true))
			if d := closeEnough(m); m.DistanceToSqr(p) < d*d {
				b.erase(memWalkTarget)
				return
			}
			t := newEntityTracker(p, lookInTheEyes)
			t.targetEye = lookInTheEyes
			b.set(memWalkTarget, walkTarget{target: t, speed: speed(m), closeEnough: 2})
		},
	}
}

// newBabyFollowAdult ports BabyFollowAdult: a baby walks to the nearest
// adult it remembers in the memory passed while it is within followRange
// but not closer than its minimum.
func newBabyFollowAdult(followRange uniformInt, speed func(m *Mob) float64, nearest memoryType, targetEye bool) *oneShot {
	return newOneShot([]memoryCondition{{nearest, memPresent}, {memLookTarget, memRegistered}, {memWalkTarget, memAbsent}}, func(m *Mob, b *brain, _ int64) bool {
		if !mobBaby(m.Self) {
			return false
		}
		adult := b.entity(m, nearest)
		if adult == nil {
			return false
		}
		maxD, minD := float64(followRange.max+1), float64(followRange.min)
		if d := m.DistanceToSqr(adult); d >= maxD*maxD || d < minD*minD {
			return false
		}
		walk := newEntityTracker(adult, targetEye)
		walk.targetEye = targetEye
		look := newEntityTracker(adult, true)
		look.targetEye = targetEye
		b.set(memLookTarget, look)
		b.set(memWalkTarget, walkTarget{target: walk, speed: speed(m), closeEnough: followRange.min - 1})
		return true
	})
}

// mobBaby reports if the entity is a baby.
func mobBaby(e world.Entity) bool {
	b, ok := e.(interface{ Baby() bool })
	return ok && b.Baby()
}

// isBreeding ports BehaviorUtils.isBreeding: the mob has a partner to breed
// with.
func isBreeding(m *Mob) bool { return m.brain().has(memBreedTarget) }

// newStartAttacking ports StartAttacking: a mob that may attack starts
// attacking the target the finder returns.
func newStartAttacking(can func(m *Mob) bool, finder func(m *Mob) world.Entity) *oneShot {
	return newOneShot([]memoryCondition{{memAttackTarget, memAbsent}, {memCantReachWalkTargetSince, memRegistered}}, func(m *Mob, b *brain, _ int64) bool {
		if can != nil && !can(m) {
			return false
		}
		target := finder(m)
		if target == nil || !m.CanAttack(target) {
			return false
		}
		b.setEntity(memAttackTarget, target)
		b.erase(memCantReachWalkTargetSince)
		return true
	})
}

// newStopAttackingIfTargetInvalid ports StopAttackingIfTargetInvalid: a mob
// forgets a target it may no longer attack, that died or left, that stop
// picks out or, if it may grow tired, that it could not reach for ten
// seconds. onErased runs when it does.
func newStopAttackingIfTargetInvalid(stop func(m *Mob, target world.Entity) bool, onErased func(m *Mob, target world.Entity), canGrowTired bool) *oneShot {
	return newOneShot([]memoryCondition{{memAttackTarget, memPresent}, {memCantReachWalkTargetSince, memRegistered}}, func(m *Mob, b *brain, time int64) bool {
		target := b.entity(m, memAttackTarget)
		tired := false
		if canGrowTired {
			if v, ok := b.get(memCantReachWalkTargetSince); ok {
				tired = time-v.(int64) > 200
			}
		}
		if target != nil && m.CanAttack(target) && !tired && entityAlive(target) && (stop == nil || !stop(m, target)) {
			return true
		}
		if onErased != nil && target != nil {
			onErased(m, target)
		}
		b.erase(memAttackTarget)
		return true
	})
}

// newSetWalkTargetFromAttackTargetIfTargetOutOfReach ports the behaviour of
// that name: a mob walks to its attack target until it is within reach and
// in sight.
func newSetWalkTargetFromAttackTargetIfTargetOutOfReach(speed func(m *Mob) float64) *oneShot {
	return newOneShot([]memoryCondition{{memWalkTarget, memRegistered}, {memLookTarget, memRegistered}, {memAttackTarget, memPresent},
		{memNearestVisibleLivingEntities, memRegistered}}, func(m *Mob, b *brain, _ int64) bool {
		target := b.entity(m, memAttackTarget)
		if target == nil {
			return false
		}
		if v := visibleLiving(m); v != nil && v.contains(m, target) && m.WithinMeleeAttackRange(target) {
			b.erase(memWalkTarget)
			return true
		}
		b.set(memLookTarget, newEntityTracker(target, true))
		b.set(memWalkTarget, walkTarget{target: newEntityTracker(target, false), speed: speed(m)})
		return true
	})
}

// newMeleeAttack ports MeleeAttack: a mob hits its attack target in reach
// and in sight, and then waits cooldown ticks.
func newMeleeAttack(cooldown int) *oneShot {
	return newOneShot([]memoryCondition{{memLookTarget, memRegistered}, {memAttackTarget, memPresent}, {memAttackCoolingDown, memAbsent},
		{memNearestVisibleLivingEntities, memPresent}}, func(m *Mob, b *brain, _ int64) bool {
		target := b.entity(m, memAttackTarget)
		if n, ok := m.Behaviour().(interface{ nonMeleeWeapon() bool }); ok && n.nonMeleeWeapon() {
			// MeleeAttack.isHoldingUsableNonMeleeWeapon.
			return false
		}
		if target == nil || !m.WithinMeleeAttackRange(target) || !visibleLiving(m).contains(m, target) {
			return false
		}
		b.set(memLookTarget, newEntityTracker(target, true))
		m.swing()
		m.doHurtTarget(target)
		b.setWithExpiry(memAttackCoolingDown, true, int64(cooldown))
		return true
	})
}

// newBecomePassiveIfMemoryPresent ports BecomePassiveIfMemoryPresent: a mob
// that remembers what pacifies it stops attacking and stays pacified for a
// while.
func newBecomePassiveIfMemoryPresent(pacifying memoryType, duration int) *oneShot {
	return newOneShot([]memoryCondition{{memAttackTarget, memRegistered}, {memPacified, memAbsent}, {pacifying, memPresent}}, func(m *Mob, b *brain, _ int64) bool {
		b.setWithExpiry(memPacified, true, int64(duration))
		b.erase(memAttackTarget)
		return true
	})
}

// newStopBeingAngryIfTargetDead ports StopBeingAngryIfTargetDead: a mob
// forgets its anger at what died, at a player only if the game forgives
// dead players.
func newStopBeingAngryIfTargetDead() *oneShot {
	return newOneShot([]memoryCondition{{memAngryAt, memPresent}}, func(m *Mob, b *brain, _ int64) bool {
		v, _ := b.get(memAngryAt)
		id := v.(uuid.UUID)
		dead, player := false, false
		if e, ok := m.tx.EntityByUUID(id); ok {
			dead, player = !entityAlive(e), isPlayerEntity(e)
		} else if d, ok := recentDeath(m.tx, id); ok {
			dead, player = true, d.player
		}
		if dead && (!player || m.tx.World().GameRuleBool("forgive_dead_players")) {
			b.erase(memAngryAt)
		}
		return true
	})
}

// newStartCelebratingIfTargetDead ports StartCelebratingIfTargetDead: a mob
// whose attack target died celebrates where it fell, dancing if dance says
// so, and stops being angry at it.
func newStartCelebratingIfTargetDead(duration int, dance func(m *Mob, killed world.EntityType) bool) *oneShot {
	return newOneShot([]memoryCondition{{memAttackTarget, memPresent}, {memAngryAt, memRegistered}, {memCelebrateLocation, memAbsent}, {memDancing, memRegistered}}, func(m *Mob, b *brain, _ int64) bool {
		d, ok := attackTargetDeath(m)
		if !ok {
			return false
		}
		if dance(m, d.typ) {
			b.setWithExpiry(memDancing, true, int64(duration))
		}
		b.setWithExpiry(memCelebrateLocation, cube.PosFromVec3(d.pos), int64(duration))
		if !d.player || m.tx.World().GameRuleBool("forgive_dead_players") {
			b.erase(memAttackTarget)
			b.erase(memAngryAt)
		}
		return true
	})
}

// attackTargetDeath returns how the attack target of a mob died, if it is
// dead or dying, as LivingEntity.isDeadOrDying: a player stays in the world
// dead, and a mob that left it dead is remembered for a second.
func attackTargetDeath(m *Mob) (entityDeath, bool) {
	v, ok := m.brain().get(memAttackTarget)
	if !ok {
		return entityDeath{}, false
	}
	h := v.(*world.EntityHandle)
	if e, ok := h.Entity(m.tx); ok {
		if entityAlive(e) {
			return entityDeath{}, false
		}
		return entityDeath{typ: e.H().Type(), pos: e.Position(), player: isPlayerEntity(e)}, true
	}
	return recentDeath(m.tx, h.UUID())
}

// newGoToWantedItem ports GoToWantedItem: a mob that may pick up loot goes
// for the nearest item it wants within maxDist, breaking off what it walks
// to if interrupt.
func newGoToWantedItem(pred func(m *Mob) bool, speed float64, interrupt bool, maxDist float64, canPickUpLoot func() bool) *oneShot {
	walk := memoryCondition{memWalkTarget, memAbsent}
	if interrupt {
		walk.status = memRegistered
	}
	return newOneShot([]memoryCondition{{memLookTarget, memRegistered}, walk, {memNearestVisibleWantedItem, memPresent}, {memItemPickupCooldownTicks, memRegistered}}, func(m *Mob, b *brain, _ int64) bool {
		it := b.entity(m, memNearestVisibleWantedItem)
		if it == nil || b.has(memItemPickupCooldownTicks) || pred != nil && !pred(m) {
			return false
		}
		if it.Position().Sub(m.data.Pos).LenSqr() >= maxDist*maxDist || !m.tx.World().WithinBorder(cube.PosFromVec3(it.Position())) || !canPickUpLoot() {
			return false
		}
		b.set(memLookTarget, newEntityTracker(it, true))
		b.set(memWalkTarget, walkTarget{target: newEntityTracker(it, false), speed: speed})
		return true
	})
}

// newGoAndGiveItemsToTarget ports GoAndGiveItemsToTarget: a mob with items
// to give walks to where it gives them and throws them once within three
// blocks of its eyes, waiting a while before it picks up more.
func newGoAndGiveItemsToTarget(target func(m *Mob) (positionTracker, bool), speed float64, timeout int, throw func(m *Mob, at mgl64.Vec3), cooldown memoryType, cooldownTicks int, hasItem func(m *Mob) bool) *behavior {
	canThrow := func(m *Mob) bool {
		if !hasItem(m) {
			return false
		}
		_, ok := target(m)
		return ok
	}
	return &behavior{
		entry:       []memoryCondition{{memLookTarget, memRegistered}, {memWalkTarget, memRegistered}, {cooldown, memRegistered}},
		minDuration: timeout, maxDuration: timeout,
		checkExtra:  canThrow,
		canStillUse: func(m *Mob, _ int64) bool { return canThrow(m) },
		start: func(m *Mob, _ int64) {
			if t, ok := target(m); ok {
				setWalkAndLookTarget(m, t, speed, 3)
			}
		},
		tick: func(m *Mob, _ int64) {
			t, ok := target(m)
			if !ok {
				return
			}
			at := t.currentPosition(m.tx)
			if at.Sub(mgl64.Vec3{m.data.Pos[0], m.EyeY(), m.data.Pos[2]}).Len() < 3 {
				throw(m, at)
				m.brain().set(cooldown, cooldownTicks)
			}
		},
	}
}

// newSetLookAndInteract ports SetLookAndInteract: a mob looks at and means to
// interact with the nearest entity of the kind passed within range.
func newSetLookAndInteract(isType func(world.Entity) bool, r int) *oneShot {
	return newOneShot([]memoryCondition{{memLookTarget, memRegistered}, {memInteractionTarget, memAbsent}, {memNearestVisibleLivingEntities, memPresent}}, func(m *Mob, b *brain, _ int64) bool {
		e := visibleLiving(m).findClosest(m, func(e world.Entity) bool { return m.DistanceToSqr(e) <= float64(r*r) && isType(e) })
		if e == nil {
			return false
		}
		b.setEntity(memInteractionTarget, e)
		b.set(memLookTarget, newEntityTracker(e, true))
		return true
	})
}

// newInteractWith ports InteractWith: a mob walks up to the nearest entity of
// the kind passed within range it sees.
func newInteractWith(isType func(world.Entity) bool, r int, speed float64, stop int) *oneShot {
	return newOneShot([]memoryCondition{{memInteractionTarget, memRegistered}, {memLookTarget, memRegistered}, {memWalkTarget, memAbsent}, {memNearestVisibleLivingEntities, memPresent}}, func(m *Mob, b *brain, _ int64) bool {
		v := visibleLiving(m)
		if v.findClosest(m, isType) == nil {
			return false
		}
		if e := v.findClosest(m, func(e world.Entity) bool { return m.DistanceToSqr(e) <= float64(r*r) && isType(e) }); e != nil {
			b.setEntity(memInteractionTarget, e)
			b.set(memLookTarget, newEntityTracker(e, true))
			b.set(memWalkTarget, walkTarget{target: newEntityTracker(e, false), speed: speed, closeEnough: stop})
		}
		return true
	})
}
