package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// mobAIBehaviour is implemented by the behaviours of mobs driven by a MobAI.
type mobAIBehaviour interface {
	mobAI() *MobAI
}

// mobAI returns the MobAI of the entity and the entity itself, if its
// behaviour has one.
func (e *Ent) mobAI() (*MobAI, *Ent) {
	if b, ok := e.data.Data.(mobAIBehaviour); ok {
		return b.mobAI(), e
	}
	return nil, e
}

// MobAI returns the MobAI driving the entity, or nil if its behaviour has none.
func (e *Ent) MobAI() *MobAI {
	if e == nil || e.data == nil || e.data.Data == nil {
		return nil
	}
	ai, _ := e.mobAI()
	return ai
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

// HeadYaw returns the yaw of the head of the entity, which is that of its
// body unless a MobAI turns it.
func (e *Ent) HeadYaw() float64 {
	if ai, _ := e.mobAI(); ai != nil && ai.started {
		return ai.headYaw
	}
	return e.data.Rot.Yaw()
}

type mobImmobileChecker interface {
	immobile() bool
}

type mobPlayerSteered interface {
	steeredByPlayer(m *Mob) bool
}

type mobEffectHolder interface {
	Effect(effect.Type) (effect.Effect, bool)
}

// mobImmobile reports if a mob may not act, as LivingEntity.isImmobile: a
// stunned or roaring ravager for one.
func mobImmobile(m *Mob) bool {
	return m.AI.hasCap(m, mobCapImmobile) && m.Behaviour().(mobImmobileChecker).immobile()
}

// mobSteeredByPlayer reports if a player steers the mob, whose AI then
// rests as Java leaves the AI of a mob to the client controlling it.
func mobSteeredByPlayer(m *Mob) bool {
	return m.AI.hasCap(m, mobCapSteeredByPlayer) && m.Behaviour().(mobPlayerSteered).steeredByPlayer(m)
}

// mobMoveControl is a move control that replaces the MoveControl of a mob,
// such as the CubeMobMoveControl of slimes.
type mobMoveControl interface {
	tick(m *Mob)
}

// mobJumper is implemented by behaviours of mobs that override
// LivingEntity.jumpFromGround or Mob.jumpInLiquid. Each reports false to
// jump as other mobs do.
type mobJumper interface {
	jumpFromGround(m *Mob) bool
	jumpInLiquid(m *Mob, lava bool) bool
}

// mobTraveller is implemented by behaviours of mobs that override
// LivingEntity.travel. It reports false to travel as other mobs do.
type mobTraveller interface {
	travel(m *Mob, input mgl64.Vec3) bool
}

// mobJumpControl is implemented by behaviours of mobs with a JumpControl of
// their own, which runs in place of the default one.
type mobJumpControl interface {
	tickJumpControl(m *Mob)
}

// mobCustomStep is implemented by behaviours with an AI step of their own
// after their goals, as Mob.customServerAiStep.
type mobCustomStep interface {
	customServerAiStep(m *Mob)
}

// mobAirMover is implemented by behaviours of mobs that slow down in the air
// as much up and down as sideways, as Entity.omnidirectionalAirMover.
type mobAirMover interface {
	omnidirectionalAirMover() bool
}

// mobAfterAiStep is implemented by behaviours of mobs whose aiStep does more
// after that of LivingEntity, such as Parrot.calculateFlapping.
type mobAfterAiStep interface {
	afterAiStep(m *Mob)
}

// Tick runs a tick of the mob: its AI and the movement of a LivingEntity,
// ported from LivingEntity.aiStep and Mob.serverAiStep. register adds the
// goals of the mob the first time it ticks. The movement of the tick is
// returned.
func (ai *MobAI) Tick(e *Ent, self world.Entity, register func(m *Mob)) *Movement {
	m := ai.Mob(e, self)
	first := !ai.started
	ai.start(m)
	if first && register != nil {
		register(m)
	}
	// ServerLevel.tick checks whether an entity despawns before it ticks.
	if ai.checkDespawn(m) {
		return nil
	}
	ai.tickBreath(m)
	if !m.Alive() {
		return nil
	}
	ai.tickChangedBlock(m)
	prevPos, prevVel, prevRot, prevHead := e.data.Pos, e.data.Vel, e.data.Rot, ai.headYaw
	if !first {
		// Entity.lastKnownSpeed: how far the mob moved in the last tick.
		ai.knownSpeed = prevPos.Sub(ai.prevPos)
	}
	ai.prevPos = prevPos
	ai.tickCount++
	ai.updateFluids(m)
	if ai.lastHurtBy != nil && (ai.tickCount-ai.lastHurtByTime > 100 || !m.Alive()) {
		ai.lastHurtBy = nil
	}
	ai.resetNoActionTimeNearPlayers(m)
	ai.tickUsingItem(m)
	if ai.tickCount%5 == 0 {
		ai.updateControlFlags(m)
	}
	if e.data.Riding != nil {
		if !ai.NoAI && m.Alive() {
			ai.serverAiStep(m)
		}
		return ai.riderMovement(m, prevPos, prevRot, prevHead)
	}
	ai.aiStep(m)
	if ai.hasCap(m, mobCapAfterAiStep) {
		m.Behaviour().(mobAfterAiStep).afterAiStep(m)
	}
	if ai.bodyOverride != nil {
		ai.bodyOverride.tick(m)
	} else {
		ai.body.tick(m)
	}
	return newMobMovement(m, prevPos, prevVel, prevRot, prevHead)
}

// resetNoActionTimeNearPlayers resets the no action time of the mob while a
// player is within 32 blocks, as Mob.checkDespawn does.
func (ai *MobAI) resetNoActionTimeNearPlayers(m *Mob) {
	if ai.noActionTime == 0 {
		return
	}
	for p := range m.tx.PlayersNear(m.data.Pos, 32) {
		if spectator(p) {
			continue
		}
		if p.Position().Sub(m.data.Pos).LenSqr() < 32*32 {
			ai.noActionTime = 0
			return
		}
	}
}

// aiStep ports LivingEntity.aiStep for a mob.
func (ai *MobAI) aiStep(m *Mob) {
	if ai.noJumpDelay > 0 {
		ai.noJumpDelay--
	}
	v := m.data.Vel
	for _, i := range [3]int{0, 1, 2} {
		if math.Abs(v[i]) < .003 {
			v[i] = 0
		}
	}
	m.data.Vel = v
	ai.xxa *= .98
	ai.zza *= .98
	switch {
	case !m.Alive() || mobImmobile(m):
		ai.jumping, ai.xxa, ai.zza = false, 0, 0
	case !ai.NoAI && !mobSteeredByPlayer(m):
		ai.serverAiStep(m)
	}
	if ai.jumping {
		fluidHeight := ai.waterHeight
		if m.InLava() {
			fluidHeight = ai.lavaHeight
		}
		inWater := m.InWater() && fluidHeight > 0
		threshold := m.FluidJumpThreshold()
		switch {
		case inWater && !(ai.onGround && fluidHeight <= threshold):
			ai.jumpInLiquid(m, false)
		case m.InLava() && !(ai.onGround && ai.lavaHeight <= threshold):
			ai.jumpInLiquid(m, true)
		case (ai.onGround || inWater && fluidHeight <= threshold) && ai.noJumpDelay == 0:
			ai.jumpFromGround(m)
			ai.noJumpDelay = 10
		}
	} else {
		ai.noJumpDelay = 0
	}
	ai.travel(m, mgl64.Vec3{ai.xxa, ai.yya, ai.zza})
}

// serverAiStep ports Mob.serverAiStep.
func (ai *MobAI) serverAiStep(m *Mob) {
	ai.noActionTime++
	ai.sense.tick()
	// The goals and brain of a mob steering its vehicle walk it instead.
	vehicle, _ := m.controlledVehicle()
	ai.steer(vehicle)
	if (ai.tickCount+ai.entityID)%2 != 0 && ai.tickCount > 1 {
		ai.Targets.TickRunning(m, false)
		ai.Goals.TickRunning(m, false)
	} else {
		ai.Targets.Tick(m)
		ai.Goals.Tick(m)
	}
	ai.steer(nil)
	ai.nav.tickNavigation(m)
	if ai.hasCap(m, mobCapCustomStep) {
		ai.steer(vehicle)
		ai.capsCustom.customServerAiStep(m)
		ai.steer(nil)
	}
	if ai.moveOverride != nil {
		ai.moveOverride.tick(m)
	} else {
		ai.move.tick(m)
	}
	if ai.lookOverride != nil {
		ai.lookOverride.tick(m)
	} else {
		ai.look.tick(m)
	}
	if ai.hasCap(m, mobCapJumpControl) {
		m.Behaviour().(mobJumpControl).tickJumpControl(m)
	} else {
		ai.jump.tick(m)
	}
}

// jumpFromGround ports LivingEntity.jumpFromGround.
func (ai *MobAI) jumpFromGround(m *Mob) {
	if ai.hasCap(m, mobCapJumper) && m.Behaviour().(mobJumper).jumpFromGround(m) {
		return
	}
	power := ai.jumpPower(m)
	if power <= 1e-5 {
		return
	}
	m.data.Vel[1] = math.Max(power, m.data.Vel[1])
}

// jumpPower ports LivingEntity.getJumpPower.
func (ai *MobAI) jumpPower(m *Mob) float64 {
	return ai.JumpStrength*blockJumpFactor(m) + jumpBoostPower(m)
}

// jumpBoostPower ports LivingEntity.getJumpBoostPower.
func jumpBoostPower(m *Mob) float64 {
	if jump, ok := mobEffect(m, effect.JumpBoost); ok {
		return .1 * float64(jump.Level())
	}
	return 0
}

// blockJumpFactor ports Entity.getBlockJumpFactor: honey halves jumps.
func blockJumpFactor(m *Mob) float64 {
	tx := m.tx
	reg := tx.World().BlockRegistry()
	pos := m.BlockPos()
	if rid, ok := tx.BlockRID(pos); ok {
		if reg.BlockFlags(rid).IsHoneyBlock() {
			return .5
		}
	} else if !pos.OutOfBounds(tx.Range()) {
		if _, honey := tx.Block(pos).(block.HoneyBlock); honey {
			return .5
		}
	}
	below := blockPosBelowMovement(m)
	if rid, ok := tx.BlockRID(below); ok {
		if reg.BlockFlags(rid).IsHoneyBlock() {
			return .5
		}
	} else if !below.OutOfBounds(tx.Range()) {
		if _, honey := tx.Block(below).(block.HoneyBlock); honey {
			return .5
		}
	}
	return 1
}

// blockPosBelowMovement ports Entity.getBlockPosBelowThatAffectsMyMovement.
func blockPosBelowMovement(m *Mob) cube.Pos {
	return cube.PosFromVec3(mgl64.Vec3{m.data.Pos[0], m.data.Pos[1] - .5000001, m.data.Pos[2]})
}

// blockFriction returns the friction of the block below the mob.
func blockFriction(m *Mob) float64 {
	if f, ok := m.tx.Block(blockPosBelowMovement(m)).(interface{ Friction() float64 }); ok {
		return f.Friction()
	}
	return .6
}

// blockSpeedFactor ports Entity.getBlockSpeedFactor: soul sand and honey
// slow walking.
func blockSpeedFactor(m *Mob) float64 {
	tx := m.tx
	reg := tx.World().BlockRegistry()
	pos := m.BlockPos()
	if lrid, ok := tx.LiquidRID(pos); ok {
		if kind, _, _ := reg.LiquidInfo(lrid); kind == liquidKindWater {
			return 1
		}
	}
	if rid, ok := tx.BlockRID(pos); ok {
		if reg.BlockFlags(rid).IsSlowBlock() {
			return .4
		}
	} else if !pos.OutOfBounds(tx.Range()) {
		switch tx.Block(pos).(type) {
		case block.SoulSand, block.HoneyBlock:
			return .4
		}
	}
	below := blockPosBelowMovement(m)
	if rid, ok := tx.BlockRID(below); ok {
		if reg.BlockFlags(rid).IsSlowBlock() {
			return .4
		}
	} else if !below.OutOfBounds(tx.Range()) {
		switch tx.Block(below).(type) {
		case block.SoulSand, block.HoneyBlock:
			return .4
		}
	}
	return 1
}

// travel ports LivingEntity.travel.
func (ai *MobAI) travel(m *Mob, input mgl64.Vec3) {
	if ai.hasCap(m, mobCapTraveller) && m.Behaviour().(mobTraveller).travel(m, input) {
		return
	}
	if ai.travelsInFluid(m) {
		ai.travelInFluid(m, input)
		return
	}
	ai.travelInAir(m, input)
}

// travelRidden ports the travel of LivingEntity.travelRidden: a mob a
// player steers moves by the input at the speed passed, and at a tenth of
// it in the air.
func (ai *MobAI) travelRidden(m *Mob, input mgl64.Vec3, speed float64) {
	ai.speed, ai.ridden = speed, true
	if ai.travelsInFluid(m) {
		ai.travelInFluid(m, input)
	} else {
		ai.travelInAir(m, input)
	}
	ai.ridden = false
}

// travelFlying ports LivingEntity.travelFlying: the mob moves by input
// without gravity, slowed down by the medium it flies in.
func (ai *MobAI) travelFlying(m *Mob, input mgl64.Vec3, waterSpeed, lavaSpeed, airSpeed float64) {
	speed, slowDown := airSpeed, .91
	switch {
	case m.InWater():
		speed, slowDown = waterSpeed, .8
	case m.InLava():
		speed, slowDown = lavaSpeed, .5
	}
	ai.moveRelative(m, speed, input)
	ai.moveSelf(m, m.data.Vel)
	m.data.Vel = m.data.Vel.Mul(slowDown)
}

// travelInAir ports LivingEntity.travelInAir.
func (ai *MobAI) travelInAir(m *Mob, input mgl64.Vec3) {
	friction := 1.0
	if ai.onGround {
		friction = modifiedFriction(blockFriction(m), ai.FrictionModifier)
	}
	speed := ai.flyingSpeed()
	if ai.onGround {
		speed = ai.speed
		if friction > .6 {
			speed = ai.speed * (.21600002 / (friction * friction * friction))
		}
	}
	ai.moveRelative(m, speed, input)
	m.data.Vel = ai.handleOnClimbable(m, m.data.Vel)
	ai.moveSelf(m, m.data.Vel)
	v := m.data.Vel
	if (ai.collidedHorizontally || ai.jumping) && onClimbable(m) {
		v[1] = .2
	}
	if levitation, ok := mobEffect(m, effect.Levitation); ok {
		v[1] += (.05*float64(levitation.Level()) - v[1]) * .2
	} else {
		v[1] -= ai.effectiveGravity(m)
	}
	if ai.DiscardFriction {
		m.data.Vel = v
		return
	}
	airDrag := modifiedFriction(.91, ai.AirDragModifier)
	verticalFriction := ai.airDrag(m)
	m.data.Vel = mgl64.Vec3{v[0] * friction * airDrag, v[1] * verticalFriction, v[2] * friction * airDrag}
}

// modifiedFriction ports LivingEntity.computeModifiedFriction: a modifier
// scales how much of its speed friction takes.
func modifiedFriction(friction, modifier float64) float64 {
	return math.Max(0, math.Min(1, 1-(1-friction)*modifier))
}

// airDrag ports LivingEntity.getAirDrag: how much of its vertical speed the
// air leaves the mob, as much as sideways for mobs that move alike in all
// directions.
func (ai *MobAI) airDrag(m *Mob) float64 {
	if ai.hasCap(m, mobCapAirMover) && m.Behaviour().(mobAirMover).omnidirectionalAirMover() {
		return modifiedFriction(.91, ai.AirDragModifier)
	}
	return modifiedFriction(.98, ai.AirDragModifier)
}

// flyingSpeed ports LivingEntity.getFlyingSpeed: a mob a player steers
// keeps a tenth of its speed in the air.
func (ai *MobAI) flyingSpeed() float64 {
	if ai.ridden {
		return ai.speed * .1
	}
	return .02
}

// effectiveGravity ports LivingEntity.getEffectiveGravity: slow falling
// eases falls.
func (ai *MobAI) effectiveGravity(m *Mob) float64 {
	if ai.NoGravity {
		return 0
	}
	if m.data.Vel[1] <= 0 {
		if _, ok := mobEffect(m, effect.SlowFalling); ok {
			return math.Min(ai.Gravity, .01)
		}
	}
	return ai.Gravity
}

func mobEffect(m *Mob, t effect.Type) (effect.Effect, bool) {
	if m.AI.capsSelf == m.Self {
		if m.AI.capsEffect != nil {
			return m.AI.capsEffect.Effect(t)
		}
		return effect.Effect{}, false
	}
	if l, ok := m.Self.(mobEffectHolder); ok {
		return l.Effect(t)
	}
	return effect.Effect{}, false
}

// moveRelative ports Entity.moveRelative: input relative to where the mob
// faces is added to its velocity.
func (ai *MobAI) moveRelative(m *Mob, speed float64, input mgl64.Vec3) {
	length := input.LenSqr()
	if length < 1e-7 {
		return
	}
	if length > 1 {
		input = input.Normalize()
	}
	input = input.Mul(speed)
	yaw := m.Yaw() * math.Pi / 180
	sin, cos := math.Sin(yaw), math.Cos(yaw)
	m.data.Vel = m.data.Vel.Add(mgl64.Vec3{input[0]*cos - input[2]*sin, input[1], input[2]*cos + input[0]*sin})
}

// newMobMovement returns the movement of a mob over a tick for its viewers.
func newMobMovement(m *Mob, prevPos, prevVel mgl64.Vec3, prevRot cube.Rotation, prevHead float64) *Movement {
	tx := m.tx
	viewers := tx.Viewers(prevPos)
	mv := &m.AI.movement
	*mv = Movement{v: viewers, releaseTx: tx, e: m.Self,
		pos: m.data.Pos, vel: m.data.Vel, dpos: m.data.Pos.Sub(prevPos), dvel: m.data.Vel.Sub(prevVel),
		rot: m.data.Rot, onGround: m.AI.onGround,
		rotChanged: rotationChanged(m.data.Rot, prevRot) || math.Abs(m.AI.headYaw-prevHead) > .01,
	}
	return mv
}

// riderMovement places a riding mob on its vehicle.
func (ai *MobAI) riderMovement(m *Mob, prevPos mgl64.Vec3, prevRot cube.Rotation, prevHead float64) *Movement {
	tx := m.tx
	vehicle, ok := m.data.Riding.Entity(tx)
	if !ok {
		m.data.Riding = nil
		return newMobMovement(m, prevPos, m.data.Vel, prevRot, prevHead)
	}
	if l, ok := vehicle.(Living); ok && l.Dead() {
		m.data.Riding = nil
	} else if positioner, ok := vehicle.(passengerPositioner); ok {
		m.data.Pos = positioner.PassengerPosition(m.Self)
	} else if _, seats := vehicle.(interface {
		Mount(*world.Tx, world.Entity) bool
	}); !seats {
		// Entity.positionRider, for vehicles that do not seat their riders
		// themselves.
		m.data.Pos = vehicle.Position().Add(passengerAttachment(vehicle)).Sub(vehicleAttachmentPoint(m.Self))
	}
	m.data.Vel = mgl64.Vec3{}
	ai.onGround = false
	return newMobMovement(m, prevPos, mgl64.Vec3{}, prevRot, prevHead)
}
