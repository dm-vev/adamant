package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/particle"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

// The durations of the activities of a warden, from WardenAi.
const (
	wardenDiggingTicks  = 100
	wardenEmergeTicks   = 134
	wardenRoarTicks     = 84
	wardenSniffingTicks = 84
)

// Tick runs the MobAI of the warden with its brain.
func (s *wardenState) Tick(e *Ent, tx *world.Tx) *Movement {
	// Warden.createAttributes.
	s.ai.MovementSpeed, s.ai.FollowRange, s.ai.EyeHeight = s.speed, 24, float64(float32(2.9)*.85)
	return s.ai.Tick(e, &warden{Ent: e}, func(m *Mob) {
		m.AI.nav.SetCanFloat(true)
		m.AI.SetPathfindingMalus(PathUnpassableRail, 0)
		m.AI.SetPathfindingMalus(PathDamaging, 8)
		m.AI.SetPathfindingMalus(PathPowderSnow, 8)
		m.AI.SetPathfindingMalus(PathLava, 8)
		m.AI.SetPathfindingMalus(PathFire, 0)
		m.AI.SetPathfindingMalus(PathFireInNeighbour, 0)
	})
}

// setAttackTarget ports Warden.setAttackTarget.
func (s *wardenState) setAttackTarget(target world.Entity) {
	s.br.erase(memRoarTarget)
	s.br.setEntity(memAttackTarget, target)
	s.br.erase(memCantReachWalkTargetSince)
	s.br.setWithExpiry(memSonicBoomCooldown, true, 200)
}

// walkTargetValue ports Warden.getWalkTargetValue.
func (s *wardenState) walkTargetValue(*Mob, cube.Pos) float64 { return 0 }

// doHurtTarget ports Warden.doHurtTarget: a warden hits for 30 damage and
// knocks its target back hard, and may not use its sonic boom for two
// seconds after.
func (s *wardenState) doHurtTarget(m *Mob, target world.Entity) bool {
	l, ok := target.(Living)
	if !ok {
		return false
	}
	w := m.Self.(*warden)
	w.viewAction(SwingArmAction{})
	m.tx.PlaySound(m.data.Pos, sound.Event{Name: "attack", Entity: "minecraft:warden"})
	s.br.setWithExpiry(memSonicBoomCooldown, true, 40)
	meleeDmg := 30.0
	switch m.tx.World().Difficulty() {
	case world.DifficultyEasy:
		meleeDmg = 16
	case world.DifficultyHard:
		meleeDmg = 45
	}
	if _, hurt := l.Hurt(meleeDmg, AttackDamageSource{Attacker: w}); !hurt {
		return false
	}
	// Mob.causeExtraKnockback with an attack knockback of 1.5.
	yaw := m.Yaw() * math.Pi / 180
	l.KnockBack(target.Position().Sub(mgl64.Vec3{math.Sin(yaw), 0, -math.Cos(yaw)}), 1.5*.5, .4)
	m.data.Vel[0], m.data.Vel[2] = m.data.Vel[0]*.6, m.data.Vel[2]*.6
	return true
}

// newWardenBrain ports WardenAi and the brain provider of Warden.
func newWardenBrain(s *wardenState) *brain {
	br := newBrain(playerSensor{}, wardenEntitySensor{})
	for _, mem := range []memoryType{memNearestVisibleNemesis, memRecentProjectile, memTouchCooldown, memVibrationCooldown, memDigCooldown} {
		br.register(mem)
	}
	angryAt := func(m *Mob) world.Entity { return s.entityAngryAt(m) }
	br.addActivity(activityCore, 0, newSwim(.8), newSetWardenLookTarget(), newLookAtTargetSink(45, 90), newMoveToTargetSink(150, 250, nil))
	br.addActivityWith(activityEmerge, []prioritizedBehavior{{5, newWardenEmerging(s)}}, []memoryCondition{{memIsEmerging, memPresent}}, nil)
	br.addActivityWith(activityDig, []prioritizedBehavior{{0, newForceUnmount()}, {1, newWardenDigging(s)}},
		[]memoryCondition{{memRoarTarget, memAbsent}, {memDigCooldown, memAbsent}}, nil)
	br.addActivity(activityIdle, 10,
		newSetRoarTarget(angryAt),
		newTryToSniff(s),
		newRunOne([]memoryCondition{{memIsSniffing, memAbsent}},
			weightedBehavior{newRandomStroll(.5, true), 2},
			weightedBehavior{newDoNothing(30, 60), 1},
		),
	)
	br.addActivityWith(activityRoar, []prioritizedBehavior{{10, newWardenRoar(s)}}, []memoryCondition{{memRoarTarget, memPresent}}, nil)
	br.addActivityWith(activityFight, []prioritizedBehavior{
		{10, newOneShot([]memoryCondition{{memDigCooldown, memRegistered}}, func(_ *Mob, b *brain, _ int64) bool {
			wardenSetDigCooldown(b)
			return true
		})},
		{10, newStopAttackingIfTargetInvalid(func(m *Mob, t world.Entity) bool {
			return !wardenAngry(s.activeAnger(m)) || !wardenCanTarget(m, t)
		}, func(m *Mob, t world.Entity) {
			// WardenAi.onTargetInvalid.
			if !wardenCanTarget(m, t) {
				s.anger.clearAnger(t)
			}
			wardenSetDigCooldown(s.br)
		}, false)},
		{10, newSetEntityLookTarget(nil, 24)},
		{10, newSetWalkTargetFromAttackTargetIfTargetOutOfReach(constSpeed(float64(float32(1.2))))},
		{10, newWardenSonicBoom(s)},
		{10, newMeleeAttack(18)},
	}, []memoryCondition{{memAttackTarget, memPresent}}, nil)
	br.addActivityWith(activityInvestigate, []prioritizedBehavior{
		{5, newSetRoarTarget(angryAt)},
		{5, newGoToTargetLocation(memDisturbanceLocation, 2, float64(float32(.7)))},
	}, []memoryCondition{{memDisturbanceLocation, memPresent}}, nil)
	br.addActivityWith(activitySniff, []prioritizedBehavior{
		{5, newSetRoarTarget(angryAt)},
		{5, newWardenSniffing(s)},
	}, []memoryCondition{{memIsSniffing, memPresent}}, nil)
	return br
}

// wardenSetDigCooldown ports WardenAi.setDigCooldown: a warden on its dig
// cooldown may not dig away for another minute.
func wardenSetDigCooldown(b *brain) {
	if b.has(memDigCooldown) {
		b.setWithExpiry(memDigCooldown, true, 1200)
	}
}

// newSetWardenLookTarget ports SetWardenLookTarget: a warden without a
// target looks at what it roars at or what disturbed it.
func newSetWardenLookTarget() *oneShot {
	return newOneShot([]memoryCondition{{memLookTarget, memRegistered}, {memDisturbanceLocation, memRegistered}, {memRoarTarget, memRegistered}, {memAttackTarget, memAbsent}}, func(m *Mob, b *brain, _ int64) bool {
		var pos cube.Pos
		if roar := b.entity(m, memRoarTarget); roar != nil {
			pos = cube.PosFromVec3(roar.Position())
		} else if v, ok := b.get(memDisturbanceLocation); ok {
			pos = v.(cube.Pos)
		} else {
			return false
		}
		b.set(memLookTarget, newBlockPosTracker(pos))
		return true
	})
}

// newForceUnmount ports ForceUnmount: a warden about to dig gets off what it
// rides.
func newForceUnmount() *behavior {
	return &behavior{
		checkExtra: func(m *Mob) bool { return m.data.Riding != nil },
		start: func(m *Mob, _ int64) {
			if v, ok := m.data.Riding.Entity(m.tx); ok {
				if d, ok := v.(PassengerDismounter); ok {
					d.Dismount(m.tx, m.Self)
				}
			}
		},
		canStillUse: func(*Mob, int64) bool { return false },
	}
}

// newWardenEmerging ports Emerging: a warden rises from the ground.
func newWardenEmerging(s *wardenState) *behavior {
	return &behavior{
		entry:       []memoryCondition{{memIsEmerging, memPresent}, {memWalkTarget, memAbsent}, {memLookTarget, memRegistered}},
		minDuration: wardenEmergeTicks, maxDuration: wardenEmergeTicks,
		canStillUse: func(*Mob, int64) bool { return true },
		start: func(m *Mob, _ int64) {
			s.setPose(m, wardenEmerging)
			m.tx.PlaySound(m.data.Pos, sound.Custom{Name: "entity.warden.emerge", Volume: 5, Pitch: 1})
		},
		stop: func(m *Mob, _ int64) {
			if s.pose == wardenEmerging {
				s.setPose(m, wardenStanding)
			}
		},
	}
}

// newWardenDigging ports Digging: a warden with nothing to do for a minute
// digs back into the ground and is gone.
func newWardenDigging(s *wardenState) *behavior {
	bh := &behavior{
		entry:       []memoryCondition{{memAttackTarget, memAbsent}, {memWalkTarget, memAbsent}},
		minDuration: wardenDiggingTicks, maxDuration: wardenDiggingTicks,
		checkExtra:  func(m *Mob) bool { return m.OnGround() || m.InLiquid() },
		canStillUse: func(m *Mob, _ int64) bool { return !s.dead },
	}
	bh.stop = func(m *Mob, _ int64) {
		if !s.dead {
			s.dead = true
			_ = m.CloseIn(m.tx)
		}
	}
	bh.start = func(m *Mob, time int64) {
		if m.OnGround() {
			s.setPose(m, wardenDigging)
			m.tx.PlaySound(m.data.Pos, sound.Custom{Name: "entity.warden.dig", Volume: 5, Pitch: 1})
			return
		}
		m.tx.PlaySound(m.data.Pos, sound.Event{Name: "agitated", Entity: "minecraft:warden"})
		bh.stop(m, time)
	}
	return bh
}

// newWardenRoar ports Roar: a warden roars at what angers it for four
// seconds, then attacks it.
func newWardenRoar(s *wardenState) *behavior {
	return &behavior{
		entry:       []memoryCondition{{memRoarTarget, memPresent}, {memAttackTarget, memAbsent}, {memRoarSoundCooldown, memRegistered}, {memRoarSoundDelay, memRegistered}},
		minDuration: wardenRoarTicks, maxDuration: wardenRoarTicks,
		canStillUse: func(*Mob, int64) bool { return true },
		start: func(m *Mob, _ int64) {
			b := m.brain()
			b.setWithExpiry(memRoarSoundDelay, true, 25)
			b.erase(memWalkTarget)
			target := b.entity(m, memRoarTarget)
			if target != nil {
				// BehaviorUtils.lookAtEntity.
				b.set(memLookTarget, newEntityTracker(target, true))
			}
			s.setPose(m, wardenRoaring)
			s.increaseAngerAt(m, target, 20, false)
		},
		tick: func(m *Mob, _ int64) {
			b := m.brain()
			if !b.has(memRoarSoundDelay) && !b.has(memRoarSoundCooldown) {
				b.setWithExpiry(memRoarSoundCooldown, true, wardenRoarTicks-25)
				m.tx.PlaySound(m.data.Pos, sound.Custom{Name: "entity.warden.roar", Volume: 3, Pitch: 1})
			}
		},
		stop: func(m *Mob, _ int64) {
			if s.pose == wardenRoaring {
				s.setPose(m, wardenStanding)
			}
			b := m.brain()
			if target := b.entity(m, memRoarTarget); target != nil {
				s.setAttackTarget(target)
			}
			b.erase(memRoarTarget)
		},
	}
}

// wardenCloserThan ports Entity.closerThan with separate horizontal and
// vertical distances.
func wardenCloserThan(m *Mob, e world.Entity, horizontal, vertical float64) bool {
	d := e.Position().Sub(m.data.Pos)
	return d[0]*d[0]+d[2]*d[2] < horizontal*horizontal && math.Abs(d[1]) < vertical
}

// newWardenSonicBoom ports SonicBoom: a warden charges for 1.7 seconds and
// blasts its target within fifteen blocks through any block or armour.
func newWardenSonicBoom(s *wardenState) *behavior {
	const duration, soundTicks = 60, 34
	return &behavior{
		entry: []memoryCondition{{memAttackTarget, memPresent}, {memSonicBoomCooldown, memAbsent}, {memSonicBoomSoundCooldown, memRegistered},
			{memSonicBoomSoundDelay, memRegistered}},
		minDuration: duration, maxDuration: duration,
		checkExtra: func(m *Mob) bool {
			target := m.brain().entity(m, memAttackTarget)
			return target != nil && wardenCloserThan(m, target, 15, 20)
		},
		canStillUse: func(*Mob, int64) bool { return true },
		start: func(m *Mob, _ int64) {
			b := m.brain()
			b.setWithExpiry(memAttackCoolingDown, true, duration)
			b.setWithExpiry(memSonicBoomSoundDelay, true, soundTicks)
			s.sonicBoom = true
			m.updateState()
			m.tx.PlaySound(m.data.Pos, sound.Event{Name: "sonic_charge", Entity: "minecraft:warden"})
		},
		tick: func(m *Mob, _ int64) {
			b := m.brain()
			target := b.entity(m, memAttackTarget)
			if target != nil {
				tp := target.Position()
				m.AI.look.SetLookAt(m, tp[0], tp[1], tp[2])
			}
			if b.has(memSonicBoomSoundDelay) || b.has(memSonicBoomSoundCooldown) {
				return
			}
			b.setWithExpiry(memSonicBoomSoundCooldown, true, duration-soundTicks)
			if !wardenCanTarget(m, target) || !wardenCloserThan(m, target, 15, 20) {
				return
			}
			source := m.data.Pos.Add(mgl64.Vec3{0, 1.6})
			delta := mgl64.Vec3{target.Position()[0], entityEyeY(target), target.Position()[2]}.Sub(source)
			dir := normalizeVec3(delta)
			for i := 1; i < int(math.Floor(delta.Len()))+7; i++ {
				m.tx.AddParticle(source.Add(dir.Mul(float64(i))), particle.SonicExplosion{})
			}
			m.tx.PlaySound(m.data.Pos, sound.Event{Name: "sonic_boom", Entity: "minecraft:warden"})
			l, ok := target.(Living)
			if !ok {
				return
			}
			sonicDmg := 10.0
			switch m.tx.World().Difficulty() {
			case world.DifficultyEasy:
				sonicDmg = 6
			case world.DifficultyHard:
				sonicDmg = 15
			}
			if _, hurt := l.Hurt(sonicDmg, SonicBoomDamageSource{Attacker: m.Self}); hurt {
				resistance := entityKnockbackResistance(target)
				if v, ok := target.(interface {
					Velocity() mgl64.Vec3
					SetVelocity(mgl64.Vec3)
				}); ok {
					v.SetVelocity(v.Velocity().Add(mgl64.Vec3{dir[0] * 2.5 * (1 - resistance), dir[1] * .5 * (1 - resistance), dir[2] * 2.5 * (1 - resistance)}))
				}
			}
		},
		stop: func(m *Mob, _ int64) {
			m.brain().setWithExpiry(memSonicBoomCooldown, true, 40)
			s.sonicBoom = false
			m.updateState()
		},
	}
}
