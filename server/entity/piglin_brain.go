package entity

import (
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func (s *piglinState) mobAI() *MobAI { return &s.ai }
func (s *piglinState) brain() *brain { return s.br }

// Tick runs the MobAI of the piglin with its brain.
func (s *piglinState) Tick(e *Ent, tx *world.Tx) *Movement {
	ai := &s.ai
	ai.MovementSpeed, ai.EyeHeight = s.movementSpeed(), piglinEyeHeight
	if s.baby {
		ai.EyeHeight = .78
	}
	if s.brute {
		// PiglinBrute.createAttributes.
		ai.FollowRange = 12
	}
	return ai.Tick(e, s.self(e), func(m *Mob) {
		// AbstractPiglin: piglins open doors and keep out of fire.
		m.AI.nav.SetCanOpenDoors(true)
		m.AI.SetPathfindingMalus(PathFireInNeighbour, 16)
		m.AI.SetPathfindingMalus(PathFire, -1)
	})
}

// customServerAiStep ports Piglin.customServerAiStep, PiglinBrute's and
// AbstractPiglin's: the brain ticks, and a piglin out of the nether turns
// into a zombified piglin after fifteen seconds.
func (s *piglinState) customServerAiStep(m *Mob) {
	s.br.tick(m)
	if s.brute {
		piglinBruteUpdateActivity(m, s)
		if m.Random().NextFloat() < .0125 {
			piglinBrutePlayActivitySound(m, s)
		}
	} else {
		piglinUpdateActivity(m, s)
	}
	if !s.immune && !m.AI.NoAI && m.tx.World().Dimension() != world.Nether {
		s.conversion++
	} else {
		s.conversion = 0
	}
	if s.conversion > 300 {
		if m.tx.World().Difficulty() != world.DifficultyPeaceful {
			if s.brute {
				s.makeSound(m, "entity.piglin_brute.converted_to_zombified")
			} else {
				s.makeSound(m, "entity.piglin.converted_to_zombified")
			}
		}
		s.finishConversion(m)
	}
}

// walkTargetValue ports Monster.getWalkTargetValue.
func (s *piglinState) walkTargetValue(m *Mob, pos cube.Pos) float64 { return monsterWalkTarget(m, pos) }

// newPiglinBrain ports PiglinAi and the brain provider of Piglin.
func newPiglinBrain(s *piglinState) *brain {
	br := newBrain(nearestLivingEntitySensor{}, playerSensor{}, nearestItemSensor{wants: func(m *Mob, st item.Stack) bool {
		return !mobGriefingDisabled(m.tx) && piglinWantsToPickup(m, s, st)
	}}, hurtBySensor{}, piglinSpecificSensor{})
	br.register(memUniversalAnger)
	br.register(memAteRecently)
	br.register(memSpearFleeingTime)
	br.register(memSpearFleeingPosition)
	br.register(memSpearChargePosition)
	br.register(memSpearEngageTime)
	adult := func(*Mob) bool { return !s.baby }
	startAttacking := func() behaviorControl {
		return newStartAttacking(adult, func(m *Mob) world.Entity { return piglinNearestValidAttackTarget(m) })
	}
	lookAtLovedItem := func(d float64) behaviorControl { return newSetEntityLookTarget(piglinPlayerHoldingLovedItem, d) }
	avoidRepellent := func() behaviorControl {
		return newSetWalkTargetAwayFrom(memNearestRepellent, 1, 8, false, func(m *Mob, v any) mgl64.Vec3 { return v.(cube.Pos).Vec3Middle() })
	}
	lookBehaviors := func() []weightedBehavior {
		return []weightedBehavior{
			{newSetEntityLookTarget(isPlayerType, 8), 1},
			{newSetEntityLookTarget(isPiglinType, 8), 1},
			{newSetEntityLookTarget(nil, 8), 1},
		}
	}
	idleLook := func() behaviorControl {
		return newRunOne(nil, append(lookBehaviors(), weightedBehavior{newDoNothing(30, 60), 1})...)
	}
	idleMovement := func() behaviorControl {
		return newRunOne(nil,
			weightedBehavior{newRandomStroll(.6, true), 2},
			weightedBehavior{newInteractWith(isPiglinType, 8, .6, 2), 2},
			weightedBehavior{newTriggerIf(func(m *Mob) bool { return !m.brain().has(memNearestPlayerHoldingWantedItem) }, newSetWalkTargetFromLookTarget(nil, constSpeed(.6), 3)), 2},
			weightedBehavior{newDoNothing(30, 60), 1},
		)
	}
	br.addActivity(activityCore, 0,
		newLookAtTargetSink(45, 90),
		newMoveToTargetSink(150, 250, nil),
		newInteractWithDoor(),
		newCopyMemoryWithExpiry(adultNot(s), memNearestVisibleNemesis, memAvoidTarget, uniformInt{100, 140}),
		newCopyMemoryWithExpiry(piglinNearZombified, memNearestVisibleZombified, memAvoidTarget, uniformInt{100, 140}),
		newStopHoldingItemIfNoLongerAdmiring(s),
		newStartAdmiringItemIfSeen(119),
		newStartCelebratingIfTargetDead(300, piglinWantsToDance),
		newStopBeingAngryIfTargetDead(),
	)
	br.addActivity(activityIdle, 10,
		lookAtLovedItem(14),
		startAttacking(),
		newTriggerIf(func(*Mob) bool { return !s.cannotHunt }, newStartHuntingHoglin(s)),
		avoidRepellent(),
		piglinBabySometimesRideBabyHoglin(s),
		idleLook(),
		idleMovement(),
		newSetLookAndInteract(isPlayerType, 4),
	)
	br.addActivityWith(activityAdmireItem, prioritiesFrom(10,
		newGoToWantedItem(func(*Mob) bool { return !piglinLovedItem(s.off) }, 1, true, 9, func() bool { return true }),
		newStopAdmiringIfItemTooFarAway(s, 9),
		newStopAdmiringIfTiredOfTryingToReachItem(s, 200, 200),
	), []memoryCondition{{memAdmiringItem, memPresent}}, []memoryType{memAdmiringItem})
	br.addActivityWith(activityFight, prioritiesFrom(10,
		newStopAttackingIfTargetInvalid(func(m *Mob, target world.Entity) bool {
			valid := piglinNearestValidAttackTarget(m)
			return valid == nil || valid.H() != target.H()
		}, nil, true),
		newTriggerIf(func(*Mob) bool { _, ok := s.main.Item().(item.Crossbow); return ok }, newBackUpIfTooClose(5, .75)),
		newSetWalkTargetFromAttackTargetIfTargetOutOfReach(constSpeed(1)),
		newSpearApproach(1, 10),
		newSpearAttack(1, 1, 2),
		newSpearRetreat(1),
		newMeleeAttack(20),
		newCrossbowAttack(s),
		newRememberIfHoglinWasKilled(),
		newEraseMemoryIf(piglinNearZombified, memAttackTarget),
	), []memoryCondition{{memAttackTarget, memPresent}}, []memoryType{memAttackTarget})
	br.addActivityWith(activityCelebrate, prioritiesFrom(10,
		avoidRepellent(),
		lookAtLovedItem(14),
		startAttacking(),
		newTriggerIf(func(*Mob) bool { return !s.dancing }, newGoToTargetLocation(memCelebrateLocation, 2, 1)),
		newTriggerIf(func(*Mob) bool { return s.dancing }, newGoToTargetLocation(memCelebrateLocation, 4, .6)),
		newRunOne(nil,
			weightedBehavior{newSetEntityLookTarget(isPiglinType, 8), 1},
			weightedBehavior{newRandomStrollWithinRange(.6, 2, 1), 1},
			weightedBehavior{newDoNothing(10, 20), 1},
		),
	), []memoryCondition{{memCelebrateLocation, memPresent}}, []memoryType{memCelebrateLocation})
	br.addActivityWith(activityRide, prioritiesFrom(10,
		newMount(.8),
		lookAtLovedItem(8),
		newTriggerIf(func(m *Mob) bool { return m.data.Riding != nil },
			newTriggerOneShuffled(append(lookBehaviors(), weightedBehavior{newOneShot(nil, func(*Mob, *brain, int64) bool { return true }), 1})...)),
		newDismountOrSkipMounting(8, piglinWantsToStopRiding),
	), []memoryCondition{{memRideTarget, memPresent}}, nil)
	br.addActivityWith(activityAvoid, prioritiesFrom(10,
		newSetWalkTargetAwayFrom(memAvoidTarget, 1, 12, true, entityMemoryPos),
		idleLook(),
		idleMovement(),
		newEraseMemoryIf(piglinWantsToStopFleeing, memAvoidTarget),
	), []memoryCondition{{memAvoidTarget, memPresent}}, []memoryType{memAvoidTarget})
	return br
}

// adultNot returns a predicate that holds for baby piglins, as Piglin.isBaby.
func adultNot(s *piglinState) func(*Mob) bool { return func(*Mob) bool { return s.baby } }

// isPiglinType reports if an entity is a piglin, not a brute.
func isPiglinType(e world.Entity) bool { return e.H().Type() == piglinType{} }

// piglinUpdateActivity ports PiglinAi.updateActivity.
func piglinUpdateActivity(m *Mob, s *piglinState) {
	br := s.br
	old, _ := br.activeNonCore()
	br.setActiveToFirstValid(activityAdmireItem, activityFight, activityAvoid, activityCelebrate, activityRide, activityIdle)
	if now, _ := br.activeNonCore(); now != old {
		s.makeSound(m, piglinActivitySound(m, s))
	}
	m.SetAggressive(br.has(memAttackTarget))
	if !br.has(memRideTarget) && piglinBabyRidingBaby(m, s) {
		mobStopRiding(m.tx, m.Self)
	}
	if !br.has(memCelebrateLocation) {
		br.erase(memDancing)
	}
	if dancing := br.has(memDancing); dancing != s.dancing {
		s.dancing = dancing
		m.updateState()
	}
}

// piglinBabySometimesRideBabyHoglin ports
// PiglinAi.babySometimesRideBabyHoglin: every 10 to 40 seconds a baby
// piglin sets out to ride the nearest baby hoglin it sees, for 10 to 30
// seconds.
func piglinBabySometimesRideBabyHoglin(s *piglinState) *oneShot {
	ticker := &lookTicker{interval: uniformInt{200, 800}}
	return newCopyMemoryWithExpiry(func(m *Mob) bool { return s.baby && ticker.tickDownAndCheck(m) },
		memNearestVisibleBabyHoglin, memRideTarget, uniformInt{200, 600})
}

// piglinBabyRidingBaby ports PiglinAi.isBabyRidingBaby.
func piglinBabyRidingBaby(m *Mob, s *piglinState) bool {
	if !s.baby || m.data.Riding == nil {
		return false
	}
	vehicle, ok := m.data.Riding.Entity(m.tx)
	if !ok || !mobBaby(vehicle) {
		return false
	}
	t := vehicle.H().Type()
	return t == piglinType{} || t == hoglinType
}

// piglinWantsToStopRiding ports PiglinAi.wantsToStopRiding: a piglin gets
// off a mob that grew up or died, when either of them was hurt, or off a
// piglin that rides nothing itself.
func piglinWantsToStopRiding(m *Mob, vehicle world.Entity) bool {
	if _, ok := mobOf(vehicle); !ok {
		return false
	}
	hurt := func(e world.Entity) bool {
		bm, ok := brainMobOf(e)
		return ok && bm.brain().has(memHurtBy)
	}
	if !mobBaby(vehicle) || !entityAlive(vehicle) || m.brain().has(memHurtBy) || hurt(vehicle) {
		return true
	}
	r, ok := vehicle.(Rider)
	return vehicle.H().Type() == (piglinType{}) && (!ok || r.Riding() == nil)
}

// piglinActivitySound ports PiglinAi.getSoundForActivity.
func piglinActivitySound(m *Mob, s *piglinState) string {
	act, _ := s.br.activeNonCore()
	br := s.br
	switch {
	case act == activityFight:
		return "entity.piglin.angry"
	case !s.immune && m.tx.World().Dimension() != world.Nether:
		return "entity.piglin.retreat"
	case act == activityAvoid && piglinNearAvoidTarget(m):
		return "entity.piglin.retreat"
	case act == activityAdmireItem:
		return "entity.piglin.admiring_item"
	case act == activityCelebrate:
		return "entity.piglin.celebrate"
	case br.has(memNearestPlayerHoldingWantedItem):
		return "entity.piglin.jealous"
	case br.has(memNearestRepellent):
		return "entity.piglin.retreat"
	}
	return "entity.piglin.ambient"
}

// piglinWantsToDance ports PiglinAi.wantsToDance: a piglin that killed a
// hoglin dances one time in ten.
func piglinWantsToDance(m *Mob, killed world.EntityType) bool {
	if killed != hoglinType {
		return false
	}
	// RandomSource.createThreadLocalInstance seeded with the game time.
	r := vanilla.NewLegacyRandom(m.tx.CurrentTick())
	return r.NextFloat() < .1
}

// newStartAdmiringItemIfSeen ports StartAdmiringItemIfSeen.
func newStartAdmiringItemIfSeen(duration int) *oneShot {
	return newOneShot([]memoryCondition{{memNearestVisibleWantedItem, memPresent}, {memAdmiringItem, memAbsent}, {memAdmiringDisabled, memAbsent}, {memDisableWalkToAdmireItem, memAbsent}}, func(m *Mob, b *brain, _ int64) bool {
		it := b.entity(m, memNearestVisibleWantedItem)
		stack, ok := pickableItem(it)
		if it == nil || !ok && !itemEntityStackOf(it, &stack) || !piglinLovedItem(stack) {
			return false
		}
		b.setWithExpiry(memAdmiringItem, true, int64(duration))
		return true
	})
}

// newStopAdmiringIfItemTooFarAway ports StopAdmiringIfItemTooFarAway.
func newStopAdmiringIfItemTooFarAway(s *piglinState, maxDist float64) *oneShot {
	return newOneShot([]memoryCondition{{memAdmiringItem, memPresent}, {memNearestVisibleWantedItem, memRegistered}}, func(m *Mob, b *brain, _ int64) bool {
		if !s.off.Empty() {
			return false
		}
		if it := b.entity(m, memNearestVisibleWantedItem); it != nil && it.Position().Sub(m.data.Pos).LenSqr() < maxDist*maxDist {
			return false
		}
		b.erase(memAdmiringItem)
		return true
	})
}

// newStopAdmiringIfTiredOfTryingToReachItem ports
// StopAdmiringIfTiredOfTryingToReachItem.
func newStopAdmiringIfTiredOfTryingToReachItem(s *piglinState, maxTime, disableTime int) *oneShot {
	return newOneShot([]memoryCondition{{memAdmiringItem, memPresent}, {memNearestVisibleWantedItem, memPresent}, {memTimeTryingToReachAdmireItem, memRegistered}, {memDisableWalkToAdmireItem, memRegistered}}, func(m *Mob, b *brain, _ int64) bool {
		if !s.off.Empty() {
			return false
		}
		t, ok := b.int(memTimeTryingToReachAdmireItem)
		switch {
		case !ok:
			b.set(memTimeTryingToReachAdmireItem, 0)
		case t > maxTime:
			b.erase(memAdmiringItem)
			b.erase(memTimeTryingToReachAdmireItem)
			b.setWithExpiry(memDisableWalkToAdmireItem, true, int64(disableTime))
		default:
			b.set(memTimeTryingToReachAdmireItem, t+1)
		}
		return true
	})
}

// piglinSpecificSensor ports PiglinSpecificSensor.
type piglinSpecificSensor struct{}

func (piglinSpecificSensor) scanRate() int { return 0 }
func (piglinSpecificSensor) requires() []memoryType {
	return []memoryType{memNearestVisibleLivingEntities, memNearestLivingEntities, memNearestVisibleNemesis, memNearestTargetablePlayerNotWearingGold,
		memNearestPlayerHoldingWantedItem, memNearestVisibleHuntableHoglin, memNearestVisibleBabyHoglin, memNearestVisibleAdultPiglins,
		memNearbyAdultPiglins, memVisibleAdultPiglinCount, memVisibleAdultHoglinCount, memNearestRepellent, memNearestVisibleZombified}
}

func (piglinSpecificSensor) doTick(m *Mob, b *brain) {
	if p, ok := findManhattanBox(m.BlockPos(), 8, 4, func(p cube.Pos) bool {
		bl, loaded := m.tx.BlockLoaded(p)
		return loaded && piglinRepellent(bl)
	}); ok {
		b.set(memNearestRepellent, p)
	} else {
		b.erase(memNearestRepellent)
	}
	var nemesis, huntable, babyHoglin, zombified, notWearingGold, holdingWanted world.Entity
	hoglins := 0
	var adultPiglins []*world.EntityHandle
	if v := visibleLiving(m); v != nil {
		for _, e := range v.findAll(m, func(world.Entity) bool { return true }) {
			switch t := e.(type) {
			case *hoglin:
				if t.beast().age < 0 {
					if babyHoglin == nil {
						babyHoglin = e
					}
				} else {
					hoglins++
					if huntable == nil && t.CanBeHunted() {
						huntable = e
					}
				}
			case *PiglinBrute:
				adultPiglins = append(adultPiglins, e.H())
			case *Piglin:
				if !t.p().baby {
					adultPiglins = append(adultPiglins, e.H())
				}
			default:
				switch {
				case isPlayerEntity(e):
					if notWearingGold == nil && !piglinWearingSafeArmour(e) && m.CanAttack(e) {
						notWearingGold = e
					}
					if holdingWanted == nil && !spectator(e) && piglinPlayerHoldingLovedItem(e) {
						holdingWanted = e
					}
				case nemesis == nil && piglinNemesis(e):
					nemesis = e
				case zombified == nil && piglinZombified(e):
					zombified = e
				}
			}
		}
	}
	b.setEntity(memNearestVisibleNemesis, nemesis)
	b.setEntity(memNearestVisibleHuntableHoglin, huntable)
	b.setEntity(memNearestVisibleBabyHoglin, babyHoglin)
	b.setEntity(memNearestVisibleZombified, zombified)
	b.setEntity(memNearestTargetablePlayerNotWearingGold, notWearingGold)
	b.setEntity(memNearestPlayerHoldingWantedItem, holdingWanted)
	b.set(memNearbyAdultPiglins, nearbyAdultPiglins(m))
	b.set(memNearestVisibleAdultPiglins, adultPiglins)
	b.set(memVisibleAdultPiglinCount, len(adultPiglins))
	b.set(memVisibleAdultHoglinCount, hoglins)
}

// nearbyAdultPiglins ports PiglinAi.findNearbyAdultPiglins: the adult
// piglins and brutes among the living entities near the mob.
func nearbyAdultPiglins(m *Mob) []*world.EntityHandle {
	var out []*world.EntityHandle
	for _, e := range nearestLiving(m) {
		switch p := e.(type) {
		case *PiglinBrute:
			out = append(out, e.H())
		case *Piglin:
			if !p.p().baby {
				out = append(out, e.H())
			}
		}
	}
	return out
}

// piglinRepellent ports PiglinSpecificSensor.isValidRepellent: a block in
// #piglin_repellents, a soul campfire only while lit.
func piglinRepellent(b world.Block) bool {
	if !blockInTag(b, "piglin_repellents") {
		return false
	}
	if c, ok := b.(block.Campfire); ok && c.Type == block.SoulFire() {
		return !c.Extinguished
	}
	return true
}

// newPiglinBruteBrain ports PiglinBruteAi and the brain provider of
// PiglinBrute.
func newPiglinBruteBrain(s *piglinState) *brain {
	br := newBrain(nearestLivingEntitySensor{}, playerSensor{}, nearestItemSensor{wants: func(m *Mob, st item.Stack) bool {
		return !mobGriefingDisabled(m.tx) && s.wantsToPickUp(m, st)
	}}, hurtBySensor{}, piglinBruteSpecificSensor{})
	br.register(memNearestVisibleAdultPiglins)
	isBruteType := func(e world.Entity) bool { return e.H().Type() == (piglinBruteType{}) }
	br.addActivity(activityCore, 0,
		newLookAtTargetSink(45, 90),
		newMoveToTargetSink(150, 250, nil),
		newInteractWithDoor(),
		newStopBeingAngryIfTargetDead(),
	)
	br.addActivity(activityIdle, 10,
		newStartAttacking(nil, func(m *Mob) world.Entity { return piglinBruteNearestValidAttackTarget(m) }),
		newRunOne(nil,
			weightedBehavior{newSetEntityLookTarget(isPlayerType, 8), 1},
			weightedBehavior{newSetEntityLookTarget(isPiglinType, 8), 1},
			weightedBehavior{newSetEntityLookTarget(isBruteType, 8), 1},
			weightedBehavior{newSetEntityLookTarget(nil, 8), 1},
			weightedBehavior{newDoNothing(30, 60), 1},
		),
		newRunOne(nil,
			weightedBehavior{newRandomStroll(.6, true), 2},
			weightedBehavior{newInteractWith(isPiglinType, 8, .6, 2), 2},
			weightedBehavior{newInteractWith(isBruteType, 8, .6, 2), 2},
			weightedBehavior{newStrollToPoi(memHome, .6, 2, 100), 2},
			weightedBehavior{newStrollAroundPoi(memHome, .6, 5), 2},
			weightedBehavior{newDoNothing(30, 60), 1},
		),
		newSetLookAndInteract(isPlayerType, 4),
	)
	br.addActivityWith(activityFight, prioritiesFrom(10,
		newStopAttackingIfTargetInvalid(func(m *Mob, target world.Entity) bool {
			valid := piglinBruteNearestValidAttackTarget(m)
			return valid == nil || valid.H() != target.H()
		}, nil, true),
		newSetWalkTargetFromAttackTargetIfTargetOutOfReach(constSpeed(1)),
		newMeleeAttack(20),
	), []memoryCondition{{memAttackTarget, memPresent}}, []memoryType{memAttackTarget})
	return br
}

// piglinBruteUpdateActivity ports PiglinBruteAi.updateActivity.
func piglinBruteUpdateActivity(m *Mob, s *piglinState) {
	old, _ := s.br.activeNonCore()
	s.br.setActiveToFirstValid(activityFight, activityIdle)
	if now, _ := s.br.activeNonCore(); now != old {
		piglinBrutePlayActivitySound(m, s)
	}
	m.SetAggressive(s.br.has(memAttackTarget))
}

// piglinBrutePlayActivitySound ports PiglinBruteAi.playActivitySound.
func piglinBrutePlayActivitySound(m *Mob, s *piglinState) {
	if act, _ := s.br.activeNonCore(); act == activityFight {
		s.makeSound(m, "entity.piglin_brute.angry")
	}
}

// piglinNemesis matches wither skeletons by ID and the boss by registered
// type, so a custom entity using the wither ID does not become a target.
func piglinNemesis(e world.Entity) bool {
	t := e.H().Type()
	if t.EncodeEntity() == "minecraft:wither_skeleton" {
		return true
	}
	wither, ok := DefaultRegistry.Lookup("minecraft:wither")
	return ok && t == wither
}

// piglinBruteSpecificSensor ports PiglinBruteSpecificSensor.
type piglinBruteSpecificSensor struct{}

func (piglinBruteSpecificSensor) scanRate() int { return 0 }
func (piglinBruteSpecificSensor) requires() []memoryType {
	return []memoryType{memNearestVisibleLivingEntities, memNearestVisibleNemesis, memNearbyAdultPiglins}
}

func (piglinBruteSpecificSensor) doTick(m *Mob, b *brain) {
	var nemesis world.Entity
	if v := visibleLiving(m); v != nil {
		nemesis = v.findClosest(m, piglinNemesis)
	}
	b.setEntity(memNearestVisibleNemesis, nemesis)
	b.set(memNearbyAdultPiglins, nearbyAdultPiglins(m))
}
