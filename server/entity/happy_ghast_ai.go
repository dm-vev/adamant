package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// The home radius of a happy ghast: small while harnessed or a baby, large
// otherwise, with a buffer it may leave its home by before it moves it.
const (
	happyGhastSmallRadius  = 32
	happyGhastLargeRadius  = 64
	happyGhastRadiusBuffer = 16
)

func (b *happyGhastBehaviour) mobAI() *MobAI   { return &b.ai }
func (b *happyGhastBehaviour) brain() *brain   { return b.br }
func (b *happyGhastBehaviour) panicking() bool { return b.br.has(memIsPanicking) }

// currentHome returns the home of the happy ghast.
func (b *happyGhastBehaviour) currentHome() mobHome {
	if b.ai.started {
		return b.ai.home
	}
	return b.home
}

// Tick runs the MobAI of the happy ghast, then HappyGhast.tick: a player
// standing on it keeps it in place.
func (b *happyGhastBehaviour) Tick(e *Ent, tx *world.Tx) *Movement {
	h := &HappyGhast{Ent: e}
	// HappyGhast.createAttributes.
	b.ai.MovementSpeed, b.ai.FlyingSpeed, b.ai.FollowRange = b.speed, .05, 16
	b.ai.EyeHeight = 2.6
	if b.age < 0 {
		b.ai.EyeHeight = .46875
	}
	if b.harness && !b.hasRiders() {
		now := tx.CurrentTick()
		if now >= b.nextPassengerRestore || b.nextPassengerRestore-now > 20 {
			b.nextPassengerRestore = now + 20
			b.restoreRiders(e, tx)
		}
	}
	tickAgeing(h, tx)
	if b.ai.started && b.babySetup != (b.age < 0) {
		// AgeableMob.ageBoundaryReached.
		b.setup(b.ai.Mob(e, h))
	}
	mov := b.ai.Tick(e, h, func(m *Mob) {
		m.AI.home = b.home
		if !b.home.set() {
			m.AI.home = noHome
		}
		m.AI.nav.SetFlying()
		m.AI.nav.SetCanOpenDoors(false)
		m.AI.nav.SetCanFloat(true)
		m.AI.nav.SetRequiredPathLength(m, 48)
		m.AI.nav.SetFlyThroughLiquids()
		b.setup(m)
	})
	if b.still > 0 {
		if b.ai.tickCount > 60 {
			b.still--
		}
		b.setStill(h, b.still)
	}
	if b.playerAbove(e, tx) {
		b.setStill(h, 10)
	}
	b.updateRiders(e, tx)
	return mov
}

// setup ports HappyGhast.babyGhastSetup and adultGhastSetup: a ghastling
// flies about with its brain, and a grown happy ghast floats with goals.
func (b *happyGhastBehaviour) setup(m *Mob) {
	baby := b.age < 0
	b.babySetup = baby
	ai := m.AI
	ai.Goals.Remove(m, func(Goal) bool { return true })
	if baby {
		ai.moveOverride = flyingMoveControl{maxTurn: 180, hoversInPlace: true}
		ai.lookOverride = nil
		b.setStill(m.Self.(*HappyGhast), 0)
		return
	}
	ai.moveOverride = &b.ghastMove
	ai.lookOverride = happyGhastLookControl{b}
	ai.nav.Stop()
	b.registerGoals(m)
	b.br.stopAll(m)
	b.br.clearMemories()
}

// registerGoals ports HappyGhast.registerGoals.
func (b *happyGhastBehaviour) registerGoals(m *Mob) {
	ai := m.AI
	ai.Goals.Add(3, &happyGhastFloatGoal{floatGoal: newFloatGoal(m), b: b})
	tempt := newTemptGoal(1, func(s item.Stack) bool {
		if !b.harness && b.age >= 0 {
			return inItemTag(s, "happy_ghast_tempt_items")
		}
		return inItemTag(s, "happy_ghast_food")
	}, false)
	tempt.StopDistance, tempt.Range = 7, 16
	// TemptGoal.ForNonPathfinders: the happy ghast floats straight towards
	// a random point between it and the eyes of the player.
	tempt.StopNavigation = func(m *Mob) { m.AI.move.SetWait() }
	tempt.NavigateTowards = func(m *Mob, p world.Entity) {
		eye := mgl64.Vec3{p.Position()[0], entityEyeY(p), p.Position()[2]}
		target := eye.Sub(m.data.Pos).Mul(m.Random().NextDouble()).Add(m.data.Pos)
		m.AI.move.SetWantedPosition(target[0], target[1], target[2], tempt.SpeedModifier)
	}
	ai.Goals.Add(4, tempt)
	ai.Goals.Add(5, &ghastRandomFloatAroundGoal{goalFlags: goalFlags{GoalMove}, distanceToBlocks: 16})
}

// newHappyGhastBrain ports HappyGhastAi and the brain provider of
// HappyGhast, which only ghastlings use.
func newHappyGhastBrain() *brain {
	br := newBrain(nearestLivingEntitySensor{}, hurtBySensor{}, temptingSensor{items: animalTemptation, rangeLimit: 16}, adultSensor{anyType: true}, playerSensor{})
	br.addActivity(activityCore, 0,
		newSwim(.8),
		newAnimalPanic(2, nil, func(m *Mob) (mgl64.Vec3, bool) {
			dir := m.data.Rot.Vec3()
			return airAndWaterRandomPos(m, 5, 4, 0, dir[0], dir[2], math.Pi/2)
		}, nil),
		newLookAtTargetSink(45, 90),
		newMoveToTargetSink(150, 250, nil),
		newCountDownCooldownTicks(memTemptationCooldownTicks),
	)
	followRange := uniformInt{3, 16}
	br.addActivityWith(activityIdle, []prioritizedBehavior{
		{1, newFollowTemptation(constSpeed(1.25), func(*Mob) float64 { return 3 }, true)},
		{2, newBabyFollowAdult(followRange, constSpeed(1.1), memNearestVisiblePlayer, true)},
		{3, newBabyFollowAdult(followRange, constSpeed(1.1), memNearestVisibleAdult, true)},
		{4, newRunOne(nil,
			weightedBehavior{newRandomFly(1), 1},
			weightedBehavior{newSetWalkTargetFromLookTarget(nil, constSpeed(1), 3), 1},
		)},
	}, nil, nil)
	br.addActivityWith(activityPanic, nil, []memoryCondition{{memIsPanicking, memPresent}}, nil)
	return br
}

// customServerAiStep ports HappyGhast.customServerAiStep: a ghastling
// thinks with its brain, and every happy ghast keeps its home near.
func (b *happyGhastBehaviour) customServerAiStep(m *Mob) {
	if b.age < 0 {
		b.br.tick(m)
		b.br.setActiveToFirstValid(activityPanic, activityIdle)
	}
	b.checkRestriction(m)
}

// checkRestriction ports HappyGhast.checkRestriction: a happy ghast nobody
// rides moves its home to where it is once it strays too far from it.
func (b *happyGhastBehaviour) checkRestriction(m *Mob) {
	if b.hasRiders() {
		return
	}
	radius := happyGhastSmallRadius
	if b.age >= 0 && !b.harness {
		radius = happyGhastLargeRadius
	}
	home, pos := m.AI.home, m.BlockPos()
	limit := radius + happyGhastRadiusBuffer
	if !home.set() || distSqrPos(home.pos, pos) >= float64(limit*limit) || radius != home.radius {
		m.SetHome(pos, radius)
	}
}

// afterAiStep ports HappyGhast.continuousHeal: a hurt happy ghast heals a
// point every second in rain or clouds, and every thirty seconds otherwise.
func (b *happyGhastBehaviour) afterAiStep(m *Mob) {
	h := m.Self.(*HappyGhast)
	if h.Dead() || h.Health() == h.MaxHealth() {
		return
	}
	interval := 600
	pos := m.BlockPos()
	if happyGhastInClouds(m) || m.tx.RainingAt(pos) || m.tx.SnowingAt(pos) {
		interval = 20
	}
	if m.AI.tickCount%interval == 0 {
		h.Heal(1, nil)
	}
}

// happyGhastInClouds ports Entity.isInClouds: the overworld has clouds four
// blocks thick at a height of 192.33.
func happyGhastInClouds(m *Mob) bool {
	if m.tx.World().Dimension() != world.Overworld {
		return false
	}
	const cloudBottom = float32(192.33)
	y := m.data.Pos[1]
	return y+m.Height() >= float64(cloudBottom) && y <= float64(cloudBottom+4)
}

// travel ports HappyGhast.travel and LivingEntity.travelRidden: a happy
// ghast flies, steered by the player riding it first.
func (b *happyGhastBehaviour) travel(m *Mob, input mgl64.Vec3) bool {
	if c := b.controller(m.tx); c != nil && m.Alive() {
		input = b.riddenInput(m, c)
		b.tickRidden(m, c)
	}
	speed := float64(float32(m.AI.FlyingSpeed) * 5 / 3)
	m.AI.travelFlying(m, input, speed, speed, speed)
	return true
}

// steeredByPlayer reports if a player steers the happy ghast, which then
// leaves its AI to the player.
func (b *happyGhastBehaviour) steeredByPlayer(m *Mob) bool { return b.controller(m.tx) != nil }

// SetVehicleInputFrom sets the movement input of the player steering the
// happy ghast.
func (h *HappyGhast) SetVehicleInputFrom(passenger world.Entity, strafe, forward float64) {
	if passenger == nil || !h.ControlsVehicle(passenger) {
		strafe, forward = 0, 0
	}
	h.SetVehicleInput(strafe, forward)
}
func (h *HappyGhast) SetVehicleInput(strafe, forward float64) {
	b := h.state()
	b.strafe, b.forward = strafe, forward
}

// SetVehicleJumping sets whether the player steering the happy ghast jumps,
// which flies it up.
func (h *HappyGhast) SetVehicleJumping(jumping bool) { h.state().jumping = jumping }

// RideJump reports whether the happy ghast takes the jump of its rider,
// which flies it up instead of letting the player get off.
func (h *HappyGhast) RideJump() bool { return h.state().controller(h.tx) != nil }

func (h *HappyGhast) ControlsVehicle(passenger world.Entity) bool {
	b := h.state()
	return passenger != nil && b.harness && b.still == 0 && b.riders[0] != nil && b.riders[0] == passenger.H()
}

// controller ports HappyGhast.getControllingPassenger: the player riding a
// harnessed happy ghast first steers it unless it stays in place.
func (b *happyGhastBehaviour) controller(tx *world.Tx) world.Entity {
	if !b.harness || b.stillTimeout() || b.riders[0] == nil {
		return nil
	}
	e, ok := b.riders[0].Entity(tx)
	if !ok || !isPlayerEntity(e) {
		return nil
	}
	return e
}

// riddenInput ports HappyGhast.getRiddenInput: the happy ghast flies the way
// its rider looks while the rider moves forward, half as fast backwards,
// and up while the rider jumps.
func (b *happyGhastBehaviour) riddenInput(m *Mob, c world.Entity) mgl64.Vec3 {
	// LivingEntity.aiStep slows the input of the rider.
	strafe, zza := b.strafe*.98, b.forward*.98
	var up, forward float64
	if zza != 0 {
		pitch := c.Rotation().Pitch() * math.Pi / 180
		forward, up = math.Cos(pitch), -math.Sin(pitch)
		if zza < 0 {
			forward, up = forward*-.5, up*-.5
		}
	}
	if b.jumping {
		up += .5
	}
	return mgl64.Vec3{strafe, up, forward}.Mul(float64(float32(3.9)) * m.AI.FlyingSpeed)
}

// tickRidden ports HappyGhast.tickRidden: the happy ghast slowly turns the
// way its rider looks.
func (b *happyGhastBehaviour) tickRidden(m *Mob, c world.Entity) {
	rot := c.Rotation()
	yaw := m.Yaw()
	yaw += wrapDegrees(rot.Yaw()-yaw) * .08
	m.data.Rot = cube.Rotation{yaw, rot.Pitch() * .5}
	m.AI.headYaw, m.AI.bodyYaw = yaw, yaw
}

// walkTargetValue ports HappyGhast.getWalkTargetValue: a ghastling prefers
// to fly a block above the ground.
func (b *happyGhastBehaviour) walkTargetValue(m *Mob, pos cube.Pos) float64 {
	empty := func(pos cube.Pos) bool {
		_, air := pathBlockAt(m.tx, pos).(block.Air)
		return air
	}
	switch {
	case !empty(pos):
		return 0
	case empty(pos.Side(cube.FaceDown)) && !empty(pos.Sub(cube.Pos{0, 2, 0})):
		return 10
	}
	return 5
}

// stillTimeout ports HappyGhast.isOnStillTimeout.
func (b *happyGhastBehaviour) stillTimeout() bool { return b.still > 0 }

// setStill ports HappyGhast.setServerStillTimeout: viewers learn whether
// the happy ghast may move.
func (b *happyGhastBehaviour) setStill(h *HappyGhast, still int) {
	was := b.stillTimeout()
	b.still = still
	if was != b.stillTimeout() && h.tx != nil {
		h.updateState()
	}
}

// playerAbove ports HappyGhast.scanPlayerAboveGhast: a player, or the
// vehicle of one that is not a happy ghast, on top of the happy ghast.
func (b *happyGhastBehaviour) playerAbove(e *Ent, tx *world.Tx) bool {
	bb := e.H().Type().BBox(e).Translate(e.data.Pos)
	lo, hi := bb.Min(), bb.Max()
	minY := hi[1] - float64(float32(1e-5))
	maxY := hi[1] + bb.Height()/2
	for p := range tx.PlayersNear(e.data.Pos, 8) {
		if spectator(p) {
			continue
		}
		root := world.Entity(p)
		if r, ok := p.(Rider); ok && r.Riding() != nil {
			v, ok := r.Riding().Entity(tx)
			if !ok {
				continue
			}
			if _, ghast := v.(*HappyGhast); ghast {
				continue
			}
			root = v
		}
		pos := root.Position()
		if pos[0] >= lo[0]-1 && pos[0] < hi[0]+1 && pos[1] >= minY && pos[1] < maxY && pos[2] >= lo[2]-1 && pos[2] < hi[2]+1 {
			return true
		}
	}
	return false
}

// StaysStill reports if the happy ghast stays in place, as HappyGhast.staysStill.
func (h *HappyGhast) StaysStill() bool { return h.state().stillTimeout() }

// happyGhastLookControl ports HappyGhast.HappyGhastLookControl: a happy
// ghast that stays in place squares up to the nearest quarter turn, and
// otherwise faces what it looks at or the way it moves.
type happyGhastLookControl struct{ b *happyGhastBehaviour }

func (c happyGhastLookControl) tick(m *Mob) {
	look := &m.AI.look
	switch {
	case c.b.stillTimeout():
		yaw := m.Yaw()
		// Halfway between two axes, choose the higher yaw.
		offset := math.Mod(yaw, 90)
		if offset >= 45 {
			offset -= 90
		} else if offset < -45 {
			offset += 90
		}
		yaw -= offset
		m.SetYaw(yaw)
		m.AI.headYaw = yaw
	case look.cooldown > 0:
		look.cooldown--
		yaw := -math.Atan2(look.wanted[0]-m.data.Pos[0], look.wanted[2]-m.data.Pos[2]) * 180 / math.Pi
		m.SetYaw(yaw)
		m.AI.bodyYaw, m.AI.headYaw = yaw, yaw
	default:
		ghastFaceMovement(m)
	}
}

// happyGhastFloatGoal ports HappyGhast.HappyGhastFloatGoal: a happy ghast
// swims up unless it stays in place.
type happyGhastFloatGoal struct {
	*floatGoal
	b *happyGhastBehaviour
}

func (g *happyGhastFloatGoal) CanUse(m *Mob) bool {
	return !g.b.stillTimeout() && g.floatGoal.CanUse(m)
}
