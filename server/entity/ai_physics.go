package entity

import (
	"fmt"
	"math"
	"slices"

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

type mobWallClimber interface {
	climbingWall() bool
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

// mobWaterSlowDown is implemented by behaviours of mobs that swim at another
// speed, as LivingEntity.getWaterSlowDown.
type mobWaterSlowDown interface {
	waterSlowDown() float64
}

// mobAirMover is implemented by behaviours of mobs that slow down in the air
// as much up and down as sideways, as Entity.omnidirectionalAirMover.
type mobAirMover interface {
	omnidirectionalAirMover() bool
}

// mobFluidStander is implemented by behaviours of mobs that walk on a fluid,
// as Entity.canStandOnFluid: striders on lava.
type mobFluidStander interface {
	canStandOnFluid(l world.Liquid) bool
}

// standsOnFluid reports if the mob may stand on the liquid l.
func standsOnFluid(m *Mob, l world.Liquid) bool {
	return m.AI.hasCap(m, mobCapFluidStander) && m.Behaviour().(mobFluidStander).canStandOnFluid(l)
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

// jumpInLiquid ports Mob.jumpInLiquid: mobs that float swim up slowly, the
// others push off.
func (ai *MobAI) jumpInLiquid(m *Mob, lava bool) {
	if ai.hasCap(m, mobCapJumper) && m.Behaviour().(mobJumper).jumpInLiquid(m, lava) {
		return
	}
	if ai.nav.CanFloat() {
		m.data.Vel[1] += .04
	} else {
		m.data.Vel[1] += .3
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

// travelsInFluid reports if the mob swims rather than walks, as
// LivingEntity.travel decides: it touches water or lava, unless it stands
// on the fluid it is in.
func (ai *MobAI) travelsInFluid(m *Mob) bool {
	if !m.InLiquid() {
		return false
	}
	if !ai.hasCap(m, mobCapFluidStander) {
		return true
	}
	l, ok := m.tx.Liquid(m.BlockPos())
	return !ok || !standsOnFluid(m, l)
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

// travelInFluid ports LivingEntity.travelInFluid.
func (ai *MobAI) travelInFluid(m *Mob, input mgl64.Vec3) {
	falling := m.data.Vel[1] <= 0
	oldY := m.data.Pos[1]
	gravity := ai.effectiveGravity(m)
	if m.InWater() {
		slowDown := .8
		if ai.hasCap(m, mobCapWaterSlowDown) {
			slowDown = m.Behaviour().(mobWaterSlowDown).waterSlowDown()
		}
		ai.moveRelative(m, .02, input)
		ai.moveSelf(m, m.data.Vel)
		v := m.data.Vel
		if ai.collidedHorizontally && onClimbable(m) {
			v[1] = .2
		}
		v = mgl64.Vec3{v[0] * slowDown, v[1] * .8, v[2] * slowDown}
		m.data.Vel = fluidFallingAdjusted(gravity, falling, v)
	} else {
		ai.moveRelative(m, .02, input)
		ai.moveSelf(m, m.data.Vel)
		if ai.lavaHeight <= m.FluidJumpThreshold() {
			v := m.data.Vel
			m.data.Vel = fluidFallingAdjusted(gravity, falling, mgl64.Vec3{v[0] * .5, v[1] * .8, v[2] * .5})
		} else {
			m.data.Vel = m.data.Vel.Mul(.5)
		}
		if gravity != 0 {
			m.data.Vel[1] -= gravity / 4
		}
	}
	v := m.data.Vel
	if ai.collidedHorizontally && boxFreeOfLiquid(m, m.BBox().Translate(mgl64.Vec3{v[0], v[1] + .6 - m.data.Pos[1] + oldY, v[2]})) {
		m.data.Vel[1] = .3
	}
}

// fluidFallingAdjusted ports LivingEntity.getFluidFallingAdjustedMovement.
func fluidFallingAdjusted(gravity float64, falling bool, v mgl64.Vec3) mgl64.Vec3 {
	if gravity == 0 {
		return v
	}
	if falling && math.Abs(v[1]-.005) >= .003 && math.Abs(v[1]-gravity/16) < .003 {
		v[1] = -.003
	} else {
		v[1] -= gravity / 16
	}
	return v
}

// boxFreeOfLiquid reports if no block collides with a box and it holds no
// liquid, as Entity.isFree.
func boxFreeOfLiquid(m *Mob, box cube.BBox) bool {
	if !boxFree(m.tx, box) {
		return false
	}
	minX, minY, minZ := int(math.Floor(box.Min()[0])), int(math.Floor(box.Min()[1])), int(math.Floor(box.Min()[2]))
	maxX, maxY, maxZ := int(math.Ceil(box.Max()[0])), int(math.Ceil(box.Max()[1])), int(math.Ceil(box.Max()[2]))
	for x := minX; x < maxX; x++ {
		for y := minY; y < maxY; y++ {
			for z := minZ; z < maxZ; z++ {
				if _, ok := m.tx.LiquidRID(cube.Pos{x, y, z}); ok {
					return false
				}
			}
		}
	}
	return true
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

// handleOnClimbable ports LivingEntity.handleOnClimbable.
func (ai *MobAI) handleOnClimbable(m *Mob, v mgl64.Vec3) mgl64.Vec3 {
	if !onClimbable(m) {
		return v
	}
	m.data.FallDistance = 0
	return mgl64.Vec3{math.Max(-.15, math.Min(.15, v[0])), math.Max(v[1], -.15), math.Max(-.15, math.Min(.15, v[2]))}
}

// onClimbable ports LivingEntity.onClimbable for mobs: they climb blocks in
// the climbable tag and open trapdoors above ladders, and spiders the walls
// they walk into.
func onClimbable(m *Mob) bool {
	if m.AI.hasCap(m, mobCapWallClimber) && m.Behaviour().(mobWallClimber).climbingWall() {
		return true
	}
	tx := m.tx
	pos := m.BlockPos()
	if rid, ok := tx.BlockRID(pos); ok {
		flags := tx.World().BlockRegistry().BlockFlags(rid)
		if flags.IsClimbable() {
			return true
		}
		if flags.EmptyCollision() || flags.FullCubeCollision() {
			return false
		}
	} else if pos.OutOfBounds(tx.Range()) {
		return false
	}
	b := tx.Block(pos)
	if blockInTag(b, "minecraft:climbable") {
		return true
	}
	if t, ok := b.(block.WoodTrapdoor); ok && t.Open {
		if l, ok := tx.Block(pos.Side(cube.FaceDown)).(block.Ladder); ok && l.Facing == t.Facing {
			return true
		}
	}
	return false
}

// moveSelf ports Entity.move for a mob moving itself: it collides with blocks,
// steps up onto blocks as high as its step height and is slowed by the
// block it walks on.
func (ai *MobAI) moveSelf(m *Mob, delta mgl64.Vec3) {
	if ai.NoPhysics {
		m.data.Pos = m.data.Pos.Add(delta)
		ai.collidedHorizontally, ai.collidedVertically, ai.onGround = false, false, false
		return
	}
	movement := ai.collide(m, delta)
	if movement.LenSqr() > 1e-7 || delta.LenSqr()-movement.LenSqr() < 1e-7 {
		m.data.Pos = m.data.Pos.Add(movement)
	}
	xCollision := !floatEqual(delta[0], movement[0])
	zCollision := !floatEqual(delta[2], movement[2])
	ai.collidedHorizontally = xCollision || zCollision
	movedVertically := math.Abs(delta[1]) > 0
	if movedVertically {
		ai.collidedVertically = delta[1] != movement[1]
		ai.collidedBelow = ai.collidedVertically && delta[1] < 0
		ai.onGround = ai.collidedBelow
	} else {
		ai.collidedVertically = false
		ai.collidedBelow = false
		if ai.onGround && (delta[0] != 0 || delta[2] != 0) {
			ai.onGround = ai.hasGroundSupport(m)
		}
	}
	if movedVertically && ai.collidedVertically || ai.collidedHorizontally {
		ai.restituteMovement(m, xCollision, zCollision, movement)
	}
	v := m.data.Vel
	factor := blockSpeedFactor(m)
	v[0], v[2] = v[0]*factor, v[2]*factor
	m.data.Vel = v
}

// filterPortalBoxes excludes collision boxes belonging to block.Portal so
// prefetched collision slices match blockBBoxsAround.
func filterPortalBoxes(tx *world.Tx, boxes []cube.BBox) []cube.BBox {
	reg := tx.World().BlockRegistry()
	var out []cube.BBox
	for i, bb := range boxes {
		pos := cube.PosFromVec3(bb.Min())
		if rid, ok := tx.BlockRID(pos); ok {
			flags := reg.BlockFlags(rid)
			if !flags.FullCubeCollision() && !flags.EmptyCollision() {
				if _, isPortal := tx.Block(pos).(block.Portal); isPortal {
					if out == nil {
						out = make([]cube.BBox, i, len(boxes)-1)
						copy(out, boxes[:i])
					}
					continue
				}
			}
		}
		if out != nil {
			out = append(out, bb)
		}
	}
	if out != nil {
		return out
	}
	return boxes
}

// hasGroundSupport reports whether a collision box (or walkable fluid surface)
// sits directly beneath the mob when it moves horizontally with zero Y delta.
func (ai *MobAI) hasGroundSupport(m *Mob) bool {
	box := m.BBox()
	support := box.Extend(mgl64.Vec3{0, -0.01})
	var stackBoxes [8]cube.BBox
	colliders, ok := ai.pre.collisions.boxesAround(m.tx, support, stackBoxes[:0])
	if !ok {
		colliders = blockBBoxsAround(m.tx, support, stackBoxes[:0])
	} else {
		colliders = filterPortalBoxes(m.tx, colliders)
	}
	if ai.hasCap(m, mobCapFluidStander) {
		colliders = fluidSurfaces(m, support, colliders)
	}
	for _, bb := range colliders {
		if box.YOffset(bb, -0.01) > -0.01 {
			return true
		}
	}
	return false
}

// restituteMovement ports Entity.restituteMovementAfterCollisions: a mob
// keeps as much of its speed against what it ran into as its bounciness,
// and falling onto a bouncy block, such as slime or a bed, as much as the
// bouncier of the two, less the gravity and drag of the part of the tick it
// moved for.
func (ai *MobAI) restituteMovement(m *Mob, xCollision, zCollision bool, movement mgl64.Vec3) {
	restitution := ai.Bounciness
	cur := m.data.Vel
	after := cur
	if xCollision {
		after[0] = -cur[0] * restitution
	}
	if zCollision {
		after[2] = -cur[2] * restitution
	}
	if ai.collidedVertically {
		gravity := ai.effectiveGravity(m)
		if ai.collidedBelow {
			if -cur[1] <= gravity {
				restitution = 0
			} else {
				effectPos := cube.PosFromVec3(m.data.Pos.Sub(mgl64.Vec3{0, .2}))
				if rid, ok := m.tx.BlockRID(effectPos); ok && m.tx.World().BlockRegistry().BlockFlags(rid).IsHoneyBlock() {
					restitution = 0
				} else {
					effect := m.tx.Block(effectPos)
					if _, honey := effect.(block.HoneyBlock); honey {
						restitution = 0
					} else {
						restitution = math.Max(restitution, blockBounceRestitution(effect))
					}
				}
			}
		}
		gravityCompensation, drag := 0.0, 1.0
		if restitution > 0 {
			portion := movement[1] / cur[1]
			gravityCompensation = portion * gravity
			drag = 1 + (ai.airDrag(m)-1)*portion
		}
		after[1] = (gravityCompensation - cur[1]) * drag * restitution
	}
	m.data.Vel = after
}

// blockBounceRestitution ports Block.getBounceRestitution: slime bounces a
// mob back as fast as it fell, beds and shelf mushrooms three quarters.
func blockBounceRestitution(b world.Block) float64 {
	switch b.(type) {
	case block.Slime:
		return 1
	case block.Bed, block.ShelfMushroom:
		return .75
	}
	return 0
}

// floatEqual ports Mth.equal.
func floatEqual(a, b float64) bool { return math.Abs(b-a) < 1e-5 }

// collide ports Entity.collide: the movement of the mob through the blocks
// around it, stepping up onto those as high as its step height.
func (ai *MobAI) collide(m *Mob, movement mgl64.Vec3) mgl64.Vec3 {
	if movement == (mgl64.Vec3{}) && ai.onGround {
		return movement
	}
	box := m.BBox()
	if movement[0] == 0 && movement[2] == 0 && movement[1] < 0 && !ai.hasCap(m, mobCapFluidStander) {
		minY := box.Min()[1]
		if minY == math.Floor(minY) {
			floorPos := cube.Pos{int(math.Floor(box.Min()[0])), int(minY) - 1, int(math.Floor(box.Min()[2]))}
			if rid, ok := m.tx.BlockRID(floorPos); ok && m.tx.World().BlockRegistry().BlockFlags(rid).FullCubeCollision() {
				return mgl64.Vec3{}
			}
		}
	}
	step := ai.StepHeight
	if ai.ridden {
		// LivingEntity.getMaxUpStep: a mob a player steers steps up a block.
		step = math.Max(step, 1)
	}
	area := box.Extend(movement)
	if movement[0] != 0 || movement[2] != 0 {
		area = area.Extend(mgl64.Vec3{0, step})
	}
	var stackBoxes [32]cube.BBox
	colliders, ok := ai.pre.collisions.boxesAround(m.tx, area, stackBoxes[:0])
	if !ok {
		colliders = blockBBoxsAround(m.tx, area, stackBoxes[:0])
	} else {
		colliders = filterPortalBoxes(m.tx, colliders)
		if verifyPrefetch {
			var liveStack [32]cube.BBox
			if live := blockBBoxsAround(m.tx, area, liveStack[:0]); !slices.Equal(live, colliders) {
				panic(fmt.Sprintf("prefetched collisions %v differ from %v for %v", slices.Clone(colliders), slices.Clone(live), area))
			}
			verifiedCollisions++
		}
	}
	if ai.hasCap(m, mobCapFluidStander) {
		colliders = fluidSurfaces(m, area, colliders)
	}
	result := movement
	if movement.LenSqr() != 0 {
		result = collideWithBoxes(movement, box, colliders)
	}
	xCollision, yCollision, zCollision := movement[0] != result[0], movement[1] != result[1], movement[2] != result[2]
	groundAfter := yCollision && movement[1] < 0
	if step <= 0 || !(groundAfter || ai.onGround) || !(xCollision || zCollision) {
		return result
	}
	grounded := box
	if groundAfter {
		grounded = box.Translate(mgl64.Vec3{0, result[1]})
	}
	skip := result[1]
	var candBuf [16]float64
	candidates := candBuf[:0]
	for _, bb := range colliders {
		for _, coord := range [2]float64{bb.Min()[1], bb.Max()[1]} {
			rel := coord - grounded.Min()[1]
			if rel < 0 || rel == skip || rel > step || slices.Contains(candidates, rel) {
				continue
			}
			candidates = append(candidates, rel)
		}
	}
	slices.Sort(candidates)
	for _, height := range candidates {
		stepped := collideWithBoxes(mgl64.Vec3{movement[0], height, movement[2]}, grounded, colliders)
		if stepped[0]*stepped[0]+stepped[2]*stepped[2] > result[0]*result[0]+result[2]*result[2] {
			return stepped.Sub(mgl64.Vec3{0, box.Min()[1] - grounded.Min()[1]})
		}
	}
	return result
}

// fluidSurfaces adds to colliders the surfaces of the fluid sources within
// box the mob stands on, as LiquidBlock.getCollisionShape gives a mob that
// can stand on a fluid: the bottom half of a source with none of the fluid
// above it, while the mob is above that half.
func fluidSurfaces(m *Mob, box cube.BBox, colliders []cube.BBox) []cube.BBox {
	grown := box.Grow(.25)
	bottom := m.data.Pos[1]
	reg := m.tx.World().BlockRegistry()
	for y := int(math.Floor(grown.Min()[1])); y < int(math.Ceil(grown.Max()[1])); y++ {
		if bottom <= float64(y)+.5-1e-5 {
			continue
		}
		for x := int(math.Floor(grown.Min()[0])); x < int(math.Ceil(grown.Max()[0])); x++ {
			for z := int(math.Floor(grown.Min()[2])); z < int(math.Ceil(grown.Max()[2])); z++ {
				pos := cube.Pos{x, y, z}
				lrid, ok := m.tx.LiquidRID(pos)
				if !ok {
					continue
				}
				kind, depth, falling := reg.LiquidInfo(lrid)
				if kind == liquidKindNone || depth != 8 || falling {
					continue
				}
				if arid, ok := m.tx.LiquidRID(pos.Side(cube.FaceUp)); ok {
					if akind, _, _ := reg.LiquidInfo(arid); akind == kind {
						continue
					}
				}
				l, ok := m.tx.Liquid(pos)
				if !ok || !standsOnFluid(m, l) {
					continue
				}
				colliders = append(colliders, cube.Box(float64(x), float64(y), float64(z), float64(x+1), float64(y)+.5, float64(z+1)))
			}
		}
	}
	return colliders
}

// collideWithBoxes ports Entity.collideWithShapes: the movement on the Y
// axis first, then on the axis the box moves furthest on.
func collideWithBoxes(movement mgl64.Vec3, box cube.BBox, boxes []cube.BBox) mgl64.Vec3 {
	if len(boxes) == 0 {
		return movement
	}
	var resolved mgl64.Vec3
	axes := [3]int{1, 0, 2}
	if math.Abs(movement[0]) < math.Abs(movement[2]) {
		axes = [3]int{1, 2, 0}
	}
	for _, axis := range axes {
		d := movement[axis]
		if d == 0 {
			continue
		}
		moved := box.Translate(resolved)
		for _, bb := range boxes {
			switch axis {
			case 0:
				d = moved.XOffset(bb, d)
			case 1:
				d = moved.YOffset(bb, d)
			case 2:
				d = moved.ZOffset(bb, d)
			}
		}
		resolved[axis] = d
	}
	return resolved
}

// tickChangedBlock ports the end of LivingEntity.baseTick: a mob that moved
// into another block runs the LOCATION_CHANGED effects of its enchantments,
// of which Frost Walker freezes water while it stands on the ground.
func (ai *MobAI) tickChangedBlock(m *Mob) {
	pos := cube.PosFromVec3(m.data.Pos)
	if ai.lastBlockPosSet && pos == ai.lastBlockPos {
		return
	}
	ai.lastBlockPos, ai.lastBlockPosSet = pos, true
	if ai.onGround && m.data.Riding == nil {
		FrostWalk(m.tx, m.Self, m.data.Pos)
	}
}

// mobFluidPusher is implemented by behaviours of mobs that override
// Entity.isPushedByFluid.
type mobFluidPusher interface {
	pushedByFluid(m *Mob) bool
}

// updateFluids measures how deep the mob stands in water and lava and pushes
// it along their currents, as Entity.updateFluidInteraction does.
func (ai *MobAI) updateFluids(m *Mob) {
	pushed := true
	if ai.hasCap(m, mobCapFluidPusher) {
		pushed = m.Behaviour().(mobFluidPusher).pushedByFluid(m)
	}
	box := m.BBox()
	c, ok := ai.pre.prefetchedFluids(m.tx, box)
	if !ok {
		c = measureFluids(m.tx, box, pushed)
	} else if verifyPrefetch {
		if live := measureFluids(m.tx, box, true); live != c {
			panic(fmt.Sprintf("prefetched fluids %+v differ from %+v for %v", c, live, box))
		}
		verifiedFluids++
	}
	ai.waterHeight, ai.lavaHeight = c.waterHeight, c.lavaHeight
	if pushed {
		m.data.Vel = c.push(m.tx, m.data.Vel)
	}
}

// liquidHeight ports FlowingFluid.getHeight: a liquid under the same liquid
// fills its block, others amount/9 of it.
func liquidHeight(tx blockReader, pos cube.Pos, l world.Liquid) float64 {
	kind := liquidKindOf(l.LiquidType())
	if kind != liquidKindNone {
		return liquidHeightInfo(tx, tx.World().BlockRegistry(), pos, kind, uint8(max(0, min(8, l.LiquidDepth()))), l.LiquidFalling())
	}
	if above, ok := tx.Liquid(pos.Side(cube.FaceUp)); ok && above.LiquidType() == l.LiquidType() {
		return 1
	}
	if l.LiquidFalling() {
		return 8.0 / 9
	}
	return float64(l.LiquidDepth()) / 9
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
