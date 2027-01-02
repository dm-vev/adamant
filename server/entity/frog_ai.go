package entity

import (
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

func (b *frogBehaviour) mobAI() *MobAI   { return &b.ai }
func (b *frogBehaviour) brain() *brain   { return b.br }
func (b *frogBehaviour) panicking() bool { return b.br.has(memIsPanicking) }

// Tick runs a tick of the frog: its love and its MobAI with its brain.
func (b *frogBehaviour) Tick(e *Ent, tx *world.Tx) *Movement {
	f := &frog{Ent: e}
	if !b.memoriesInit {
		// FrogAi.initMemories.
		b.memoriesInit = true
		if !b.br.has(memLongJumpCooldownTicks) {
			b.br.set(memLongJumpCooldownTicks, frogTimeBetweenLongJumps.min+randInt(b.ai.randomSource(tx, e), frogTimeBetweenLongJumps.max-frogTimeBetweenLongJumps.min+1))
		}
	}
	// Frog.createAttributes and getHeadRotSpeed and getMaxHeadYRot.
	b.ai.MovementSpeed, b.ai.StepHeight = b.speed, 1
	b.ai.HeadRotSpeed, b.ai.MaxHeadYaw = 35, 5
	tickAgeing(f, tx)
	return b.ai.Tick(e, f, func(m *Mob) {
		m.AI.nav.SetFrog()
		m.AI.SetPathfindingMalus(PathWater, 4)
		m.AI.SetPathfindingMalus(PathTrapdoor, -1)
		m.AI.moveOverride = smoothSwimmingMoveControl{maxTurnX: 85, maxTurnY: 10, inWater: float64(float32(.02)), outsideWater: float64(float32(.1)), gravity: true}
	})
}

// customServerAiStep ports Frog.customServerAiStep and FrogAi.updateActivity.
func (b *frogBehaviour) customServerAiStep(m *Mob) {
	b.br.tick(m)
	b.br.setActiveToFirstValid(activityTongue, activityLaySpawn, activityLongJump, activitySwim, activityIdle)
	// FrogLookControl keeps the pitch of a frog reaching for its prey.
	m.AI.look.keepPitch = b.tongueTarget != nil
}

// travel ports Frog.travelInWater: a frog swims without sinking and keeps
// nine tenths of its speed.
func (b *frogBehaviour) travel(m *Mob, input mgl64.Vec3) bool {
	if !m.InWater() {
		return false
	}
	m.AI.moveRelative(m, m.AI.speed, input)
	m.AI.moveSelf(m, m.data.Vel)
	m.data.Vel = m.data.Vel.Mul(.9)
	return true
}

// doHurtTarget ports Mob.doHurtTarget for frogs, which bite for their attack
// damage of 10.
func (b *frogBehaviour) doHurtTarget(m *Mob, target world.Entity) bool {
	l, ok := target.(Living)
	if !ok {
		return false
	}
	_, hurt := l.Hurt(10, AttackDamageSource{Attacker: m.Self})
	return hurt
}

func (b *frogBehaviour) setPose(m *Mob, p frogPose) {
	if b.pose != p {
		b.pose = p
		m.updateState()
	}
}

func (b *frogBehaviour) setLongJumping(m *Mob, v bool) {
	if v {
		b.setPose(m, frogLongJumping)
	} else {
		b.setPose(m, frogStanding)
	}
}

func (b *frogBehaviour) setTongueTarget(m *Mob, e world.Entity) {
	var h *world.EntityHandle
	if e != nil {
		h = e.H()
	}
	if b.tongueTarget != h {
		b.tongueTarget = h
		m.updateState()
	}
}

// frogTimeBetweenLongJumps is FrogAi.TIME_BETWEEN_LONG_JUMPS.
var frogTimeBetweenLongJumps = uniformInt{100, 140}

// newFrogBrain ports FrogAi and the brain provider of Frog.
func newFrogBrain(f *frogBehaviour) *brain {
	b := newBrain(nearestLivingEntitySensor{}, hurtBySensor{}, frogAttackablesSensor{},
		temptingSensor{items: func(_ *Mob, s item.Stack) bool { return inItemTag(s, "frog_food") }}, isInWaterSensor{})
	lookAtPlayers := func() behaviorControl { return newSetEntityLookTargetSometimes(isPlayerType, 6, uniformInt{30, 60}) }
	startAttacking := func() behaviorControl {
		return newStartAttacking(func(m *Mob) bool { return !m.brain().has(memBreedTarget) }, func(m *Mob) world.Entity {
			return m.brain().entity(m, memNearestAttackable)
		})
	}
	onGround := func() behaviorControl { return newOneShotIf(func(m *Mob) bool { return m.OnGround() }) }
	b.addActivity(activityCore, 0,
		newAnimalPanic(2, nil, nil, nil),
		newLookAtTargetSink(45, 90),
		newMoveToTargetSink(150, 250, nil),
		newCountDownCooldownTicks(memTemptationCooldownTicks),
		newCountDownCooldownTicks(memLongJumpCooldownTicks),
	)
	b.addActivityWith(activityIdle, []prioritizedBehavior{
		{0, lookAtPlayers()},
		{0, newAnimalMakeLove(entityFrogType, 1, 2)},
		{1, newFollowTemptation(constSpeed(1.25), nil, false)},
		{2, startAttacking()},
		{3, newTryFindLand(6, 1)},
		{4, newRunOne([]memoryCondition{{memWalkTarget, memAbsent}},
			weightedBehavior{newRandomStroll(1, true), 1},
			weightedBehavior{newSetWalkTargetFromLookTarget(nil, constSpeed(1), 3), 1},
			weightedBehavior{newFrogCroak(f), 3},
			weightedBehavior{onGround(), 2},
		)},
	}, []memoryCondition{{memLongJumpMidJump, memAbsent}, {memIsInWater, memAbsent}}, nil)
	b.addActivityWith(activitySwim, []prioritizedBehavior{
		{0, lookAtPlayers()},
		{1, newFollowTemptation(constSpeed(1.25), nil, false)},
		{2, startAttacking()},
		{3, newTryFindLand(8, 1.5)},
		{5, &gateBehavior{entry: []memoryCondition{{memWalkTarget, memAbsent}}, children: []weightedBehavior{
			{newRandomSwim(.75), 1},
			{newRandomStroll(1, true), 1},
			{newSetWalkTargetFromLookTarget(nil, constSpeed(1), 3), 1},
			{newOneShotIf(func(m *Mob) bool { return m.InWater() }), 5},
		}}},
	}, []memoryCondition{{memLongJumpMidJump, memAbsent}, {memIsInWater, memPresent}}, nil)
	b.addActivityWith(activityLaySpawn, []prioritizedBehavior{
		{0, lookAtPlayers()},
		{1, startAttacking()},
		{2, newTryFindLandNearLiquid(8, 1)},
		{3, newTryLaySpawnOnFluidNearLand(block.FrogSpawn{})},
		{4, newRunOne(nil,
			weightedBehavior{newRandomStroll(1, true), 2},
			weightedBehavior{newSetWalkTargetFromLookTarget(nil, constSpeed(1), 3), 1},
			weightedBehavior{newFrogCroak(f), 2},
			weightedBehavior{onGround(), 1},
		)},
	}, []memoryCondition{{memLongJumpMidJump, memAbsent}, {memIsPregnant, memPresent}}, nil)
	b.addActivityWith(activityTongue, []prioritizedBehavior{
		{0, newStopAttackingIfTargetInvalid(nil, nil, true)},
		{1, newFrogShootTongue(f)},
	}, []memoryCondition{{memAttackTarget, memPresent}}, []memoryType{memAttackTarget})
	b.addActivityWith(activityLongJump, []prioritizedBehavior{
		{0, newLongJumpMidJump(frogTimeBetweenLongJumps, "entity.frog.step")},
		{1, newLongJumpToPreferredBlock(frogTimeBetweenLongJumps, 2, 4, 3.5714288, func(*Mob) string { return "entity.frog.long_jump" },
			func(b world.Block) bool { return blockInTag(b, "frog_prefer_jump_to") }, .5, frogLandingSpot)},
	}, []memoryCondition{{memTemptingPlayer, memAbsent}, {memBreedTarget, memAbsent}, {memLongJumpCooldownTicks, memAbsent}, {memIsInWater, memAbsent}}, nil)
	return b
}

// frogLandingSpot ports FrogAi.isAcceptableLandingSpot: a frog lands out of
// water, gladly on lily pads and big dripleaves and beside trapdoors, and
// otherwise where any long jumper would.
func frogLandingSpot(m *Mob, pos cube.Pos) bool {
	below := pos.Side(cube.FaceDown)
	for _, p := range []cube.Pos{pos, below, pos.Side(cube.FaceUp)} {
		if _, liquid := m.tx.Liquid(p); liquid {
			return false
		}
	}
	b := m.tx.Block(pos)
	if blockInTag(b, "frog_prefer_jump_to") || blockInTag(m.tx.Block(below), "frog_prefer_jump_to") {
		return true
	}
	if pathTypeStatic(m.tx, pos) == PathTrapdoor || isAir(b) && pathTypeStatic(m.tx, below) == PathTrapdoor {
		return true
	}
	return defaultLongJumpLanding(m, pos)
}

// newFrogCroak ports Croak: a frog standing out of liquid croaks for three
// seconds.
func newFrogCroak(f *frogBehaviour) *behavior {
	counter := 0
	return &behavior{
		entry:       []memoryCondition{{memWalkTarget, memAbsent}},
		minDuration: 100, maxDuration: 100,
		checkExtra:  func(*Mob) bool { return f.pose == frogStanding },
		canStillUse: func(*Mob, int64) bool { return counter < 60 },
		start: func(m *Mob, _ int64) {
			if !m.InLiquid() {
				f.setPose(m, frogCroaking)
				counter = 0
			}
		},
		stop: func(m *Mob, _ int64) { f.setPose(m, frogStanding) },
		tick: func(*Mob, int64) { counter++ },
	}
}

// frogTongueState is ShootTongue.State.
type frogTongueState uint8

const (
	frogTongueMove frogTongueState = iota
	frogTongueCatch
	frogTongueEat
	frogTongueDone
)

// newFrogShootTongue ports ShootTongue: a frog hops up to the prey it
// targets, pulls it in with its tongue from within 1.75 blocks and eats it.
// Prey it finds no path to is left alone for five seconds.
func newFrogShootTongue(f *frogBehaviour) *behavior {
	var (
		state       = frogTongueDone
		timer       int
		pathCounter int
	)
	walkTo := func(m *Mob, target world.Entity) {
		m.brain().set(memWalkTarget, walkTarget{target: newBlockPosTracker(cube.PosFromVec3(target.Position())), speed: 2})
	}
	return &behavior{
		entry: []memoryCondition{{memWalkTarget, memAbsent}, {memLookTarget, memRegistered}, {memAttackTarget, memPresent},
			{memIsPanicking, memAbsent}},
		minDuration: 100, maxDuration: 100,
		checkExtra: func(m *Mob) bool {
			b := m.brain()
			target := b.entity(m, memAttackTarget)
			if target == nil {
				return false
			}
			path := m.AI.nav.CreatePathToEntity(m, target, 0)
			if path == nil || path.distToTarget >= 1.75 {
				b.erase(memAttackTarget)
				frogForgetTongueTarget(m, target)
				return false
			}
			return f.pose != frogCroaking && frogCanEat(target)
		},
		canStillUse: func(m *Mob, _ int64) bool {
			b := m.brain()
			return b.has(memAttackTarget) && state != frogTongueDone && !b.has(memIsPanicking)
		},
		start: func(m *Mob, _ int64) {
			target := m.brain().entity(m, memAttackTarget)
			m.brain().set(memLookTarget, newEntityTracker(target, true))
			f.setTongueTarget(m, target)
			walkTo(m, target)
			pathCounter, state = 10, frogTongueMove
		},
		stop: func(m *Mob, _ int64) {
			m.brain().erase(memAttackTarget)
			f.setTongueTarget(m, nil)
			f.setPose(m, frogStanding)
		},
		tick: func(m *Mob, _ int64) {
			target := m.brain().entity(m, memAttackTarget)
			if target == nil {
				return
			}
			f.setTongueTarget(m, target)
			switch state {
			case frogTongueMove:
				switch {
				case target.Position().Sub(m.data.Pos).Len() < 1.75:
					m.tx.PlaySound(m.data.Pos, sound.Custom{Name: "entity.frog.tongue", Volume: 2, Pitch: 1})
					f.setPose(m, frogUsingTongue)
					if v, ok := target.(interface{ SetVelocity(mgl64.Vec3) }); ok {
						if pull := m.data.Pos.Sub(target.Position()); pull.LenSqr() > 0 {
							v.SetVelocity(pull.Normalize().Mul(.75))
						}
					}
					timer, state = 0, frogTongueCatch
				case pathCounter <= 0:
					walkTo(m, target)
					pathCounter = 10
				default:
					pathCounter--
				}
			case frogTongueCatch:
				timer++
				if timer-1 >= 6 {
					state = frogTongueEat
					frogEat(m, f)
				}
			case frogTongueEat:
				if timer >= 10 {
					state = frogTongueDone
				} else {
					timer++
				}
			}
		},
	}
}

// frogEat ports ShootTongue.eatEntity: the frog bites what its tongue holds,
// and prey it kills disappears at once.
func frogEat(m *Mob, f *frogBehaviour) {
	m.tx.PlaySound(m.data.Pos, sound.Custom{Name: "entity.frog.eat", Volume: 2, Pitch: 1})
	if f.tongueTarget == nil {
		return
	}
	target, ok := f.tongueTarget.Entity(m.tx)
	if !ok || !entityAlive(target) {
		return
	}
	m.doHurtTarget(target)
	if _, ok := target.H().Entity(m.tx); ok && !entityAlive(target) {
		_ = target.(interface{ CloseIn(*world.Tx) error }).CloseIn(m.tx)
	}
}

// frogForgetTongueTarget ports ShootTongue.addUnreachableTargetToMemory: a
// frog remembers up to five prey it found no path to for five seconds.
func frogForgetTongueTarget(m *Mob, target world.Entity) {
	b := m.brain()
	var list []*world.EntityHandle
	if v, ok := b.get(memUnreachableTongueTargets); ok {
		list = v.([]*world.EntityHandle)
	}
	known := false
	for _, h := range list {
		known = known || h == target.H()
	}
	if !known {
		if len(list) == 5 {
			list = list[1:]
		}
		list = append(list, target.H())
	}
	b.setWithExpiry(memUnreachableTongueTargets, list, 100)
}

// frogCanEat ports Frog.canEat: a slime or magma cube of size 1.
func frogCanEat(e world.Entity) bool {
	if c, ok := e.(interface{ CubeSize() int }); ok && c.CubeSize() != 1 {
		return false
	}
	return entityTypeInTag(e, "frog_food")
}

// frogAttackablesSensor ports FrogAttackablesSensor: the nearest prey within
// 10 blocks a frog sees, may attack and has not found unreachable.
type frogAttackablesSensor struct{}

func (frogAttackablesSensor) scanRate() int { return 0 }
func (frogAttackablesSensor) requires() []memoryType {
	return []memoryType{memNearestAttackable, memNearestVisibleLivingEntities, memUnreachableTongueTargets}
}

func (frogAttackablesSensor) doTick(m *Mob, b *brain) {
	var unreachable []*world.EntityHandle
	if v, ok := b.get(memUnreachableTongueTargets); ok {
		unreachable = v.([]*world.EntityHandle)
	}
	var nearest world.Entity
	if v := visibleLiving(m); v != nil {
		nearest = v.findClosest(m, func(e world.Entity) bool {
			for _, h := range unreachable {
				if h == e.H() {
					return false
				}
			}
			return sensorAttackable(m, e) && frogCanEat(e) && m.DistanceToSqr(e) < 100
		})
	}
	b.setEntity(memNearestAttackable, nearest)
}

// newTryLaySpawnOnFluidNearLand ports TryLaySpawnOnFluidNearLand: a pregnant
// mob walking on land lays its spawn on water beside the block it stands on.
func newTryLaySpawnOnFluidNearLand(spawn world.Block) *oneShot {
	return newOneShot([]memoryCondition{{memAttackTarget, memAbsent}, {memWalkTarget, memPresent}, {memIsPregnant, memPresent}}, func(m *Mob, b *brain, _ int64) bool {
		if m.InWater() || !m.OnGround() {
			return false
		}
		below := m.BlockPos().Side(cube.FaceDown)
		for _, d := range horizontalDirections {
			rel := below.Add(d)
			if !faceUpEmpty(m.tx, rel) || !pathWater(m.tx, rel) {
				continue
			}
			site := rel.Side(cube.FaceUp)
			if !isAir(m.tx.Block(site)) {
				continue
			}
			m.tx.SetBlock(site, spawn, nil)
			m.tx.EmitGameEvent(world.GameEventBlockPlace, site.Vec3Centre(), world.GameEventContext{Source: m.Self, AffectedState: spawn})
			m.tx.PlaySound(m.data.Pos, sound.Event{Name: "lay_spawn", Entity: "minecraft:frog"})
			b.erase(memIsPregnant)
			return true
		}
		return true
	})
}

// faceUpEmpty reports if the collision shape of the block at pos leaves its
// top face open, as VoxelShape.getFaceShape(UP).isEmpty.
func faceUpEmpty(tx *world.Tx, pos cube.Pos) bool {
	for _, bb := range tx.Block(pos).Model().BBox(pos, tx) {
		if bb.Max()[1] >= 1-1e-7 {
			return false
		}
	}
	return true
}

// walkTargetValue ports Animal.getWalkTargetValue.
func (b *frogBehaviour) walkTargetValue(m *Mob, pos cube.Pos) float64 {
	return animalWalkTargetValue(m, pos)
}

// pushedByFluid ports Frog.isPushedByFluid.
func (*frogBehaviour) pushedByFluid(*Mob) bool { return false }
