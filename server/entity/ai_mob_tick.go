package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// Mob returns the mob with the AI passed as the entity self of e.
func (ai *MobAI) Mob(e *Ent, self world.Entity) *Mob {
	if ai.mob.Ent == nil {
		ai.mob = Mob{Ent: e, AI: ai, Self: self}
	}
	if ai.mob.Ent == e && ai.mob.Self == self {
		// The mob each tick works on is kept: callers compare Self by
		// identity, so another self gets a Mob of its own.
		return &ai.mob
	}
	return &Mob{Ent: e, AI: ai, Self: self}
}

// start fills in the defaults of the AI the first time it runs.
func (ai *MobAI) start(m *Mob) {
	if ai.started {
		return
	}
	ai.started = true
	// Java staggers the goals of mobs and some of their effects by
	// entity.getId(), a counter of the level; the mob gets an id drawn from
	// the Level.random of its world instead of one from its random UUID.
	ai.entityID = int(m.tx.RegionRandom().NextInt32() & 0x7fffffff)
	if ai.FollowRange == 0 {
		ai.FollowRange = 16
	}
	if ai.StepHeight == 0 {
		ai.StepHeight = .6
	}
	if ai.JumpStrength == 0 {
		ai.JumpStrength = .42
	}
	if ai.Gravity == 0 {
		ai.Gravity = .08
	}
	if ai.FrictionModifier == 0 {
		ai.FrictionModifier = 1
	}
	if ai.AirDragModifier == 0 {
		ai.AirDragModifier = 1
	}
	if ai.MaxHeadYaw == 0 {
		ai.MaxHeadYaw = 75
	}
	if ai.HeadRotSpeed == 0 {
		ai.HeadRotSpeed = 10
	}
	if ai.MaxHeadPitch == 0 {
		ai.MaxHeadPitch = 40
	}
	if ai.home == (mobHome{}) {
		ai.home = noHome
	}
	ai.headYaw, ai.bodyYaw = m.data.Rot.Yaw(), m.data.Rot.Yaw()
	ai.prevPos = m.data.Pos
	ai.onGround = m.data.OnGround
	ai.initCaps(m)
	ai.nav.init(m)
}

const (
	mobCapInitialized uint32 = 1 << 31

	mobCapImmobile uint32 = 1 << iota
	mobCapSteeredByPlayer
	mobCapJumper
	mobCapTraveller
	mobCapJumpControl
	mobCapCustomStep
	mobCapWaterSlowDown
	mobCapAirMover
	mobCapFluidStander
	mobCapAfterAiStep
	mobCapBrain
	mobCapFluidPusher
	mobCapWallClimber
	mobCapFluidJumpThreshold
	mobCapPathfindingListener
	mobCapTargetListener
	mobCapAttackRestrictor
	mobCapNotInPeaceful
	mobCapPersister
	mobCapPersistenceRequired
)

type mobPersistenceRequired interface {
	PersistenceRequired() bool
}

type mobFluidJumpThreshold interface {
	fluidJumpThreshold(m *Mob) float64
}

func (ai *MobAI) initCaps(m *Mob) {
	b := m.Behaviour()
	caps := mobCapInitialized
	if _, ok := b.(mobImmobileChecker); ok {
		caps |= mobCapImmobile
	}
	if _, ok := b.(mobPlayerSteered); ok {
		caps |= mobCapSteeredByPlayer
	}
	if _, ok := b.(mobJumper); ok {
		caps |= mobCapJumper
	}
	if _, ok := b.(mobTraveller); ok {
		caps |= mobCapTraveller
	}
	if _, ok := b.(mobJumpControl); ok {
		caps |= mobCapJumpControl
	}
	if c, ok := b.(mobCustomStep); ok {
		caps |= mobCapCustomStep
		ai.capsCustom = c
	}
	if _, ok := b.(mobWaterSlowDown); ok {
		caps |= mobCapWaterSlowDown
	}
	if _, ok := b.(mobAirMover); ok {
		caps |= mobCapAirMover
	}
	if _, ok := b.(mobFluidStander); ok {
		caps |= mobCapFluidStander
	}
	if _, ok := b.(mobAfterAiStep); ok {
		caps |= mobCapAfterAiStep
	}
	if br, ok := b.(mobBrain); ok {
		caps |= mobCapBrain
		ai.capsBrain = br
	}
	if _, ok := b.(mobFluidPusher); ok {
		caps |= mobCapFluidPusher
	}
	if _, ok := b.(mobWallClimber); ok {
		caps |= mobCapWallClimber
	}
	if _, ok := b.(mobFluidJumpThreshold); ok {
		caps |= mobCapFluidJumpThreshold
	}
	if _, ok := b.(mobPathfindingListener); ok {
		caps |= mobCapPathfindingListener
	}
	if _, ok := b.(mobTargetListener); ok {
		caps |= mobCapTargetListener
	}
	if _, ok := b.(mobAttackRestrictor); ok {
		caps |= mobCapAttackRestrictor
	}
	if _, ok := b.(mobPersister); ok {
		caps |= mobCapPersister
	}
	if m.Self != nil {
		id := world.CanonicalEntityID(m.Self)
		ai.canonicalID = id
		ai.despawnDist = despawnDistance(id)
		if notInPeaceful[id] {
			caps |= mobCapNotInPeaceful
		}
		if _, ok := m.Self.(mobPersistenceRequired); ok {
			caps |= mobCapPersistenceRequired
		}
	}
	ai.caps = caps
	ai.capsSelf = m.Self
	ai.capsLiving, _ = m.Self.(Living)
	ai.capsEffect, _ = m.Self.(mobEffectHolder)
}

func (ai *MobAI) hasCap(m *Mob, bit uint32) bool {
	if ai.caps == 0 {
		ai.initCaps(m)
	}
	return ai.caps&bit != 0
}

// Random returns the random source of the mob, Java's Mob.getRandom. Like
// Java's entity.random it is a stream of the mob alone, but its seed is drawn
// from the Level.random of the world the mob is in the first time it is
// needed, so that the same world seed makes the same mobs draw the same
// numbers. The mob keeps the stream when it moves to another world.
func (m *Mob) Random() *vanilla.Random { return m.AI.randomSource(m.tx, m.Ent) }

// randomSource returns the random source of the AI, creating it on first use
// with a seed drawn from the Level.random of the world of tx.
func (ai *MobAI) randomSource(tx *world.Tx, e *Ent) *vanilla.Random {
	if ai.random == nil {
		var seed int64
		if tx != nil {
			seed = tx.RegionRandom().NextLong()
		} else {
			// The mob is not in a world yet and has no transaction to
			// draw from; the stream of its own handle, seeded from its
			// UUID, stands in.
			seed = e.H().RegionRandom().NextLong()
		}
		r := vanilla.NewXoroshiroRandom(seed)
		ai.random = &r
	}
	return ai.random
}

// Tx returns the transaction the mob ticks in.
func (m *Mob) Tx() *world.Tx { return m.tx }

// Navigation returns the path navigation of the mob.
func (m *Mob) Navigation() *PathNavigation { return &m.AI.nav }

// MoveControl returns the move control of the mob.
func (m *Mob) MoveControl() *moveControl { return &m.AI.move }

// LookControl returns the look control of the mob.
func (m *Mob) LookControl() *lookControl { return &m.AI.look }

// JumpControl returns the jump control of the mob.
func (m *Mob) JumpControl() *jumpControl { return &m.AI.jump }

// TickCount returns the number of ticks the AI of the mob ran.
func (m *Mob) TickCount() int { return m.AI.tickCount }

// GameTime returns the time of the world in ticks.
func (m *Mob) GameTime() int64 { return m.tx.CurrentTick() }

// BBox returns the bounding box of the mob in the world.
func (m *Mob) BBox() cube.BBox {
	return m.H().Type().BBox(m.Self).Translate(m.data.Pos)
}

// Width returns the width of the bounding box of the mob.
func (m *Mob) Width() float64 { return m.H().Type().BBox(m.Self).Width() }

// Height returns the height of the bounding box of the mob.
func (m *Mob) Height() float64 { return m.H().Type().BBox(m.Self).Height() }

// EyeY returns the height of the eyes of the mob in the world.
func (m *Mob) EyeY() float64 {
	if m.AI.EyeHeight > 0 {
		return m.data.Pos[1] + m.AI.EyeHeight
	}
	return m.data.Pos[1] + m.Height()*.85
}

// BlockPos returns the position of the block the feet of the mob are in.
func (m *Mob) BlockPos() cube.Pos { return cube.PosFromVec3(m.data.Pos) }

// OnGround reports if the mob stands on something.
func (m *Mob) OnGround() bool { return m.AI.onGround }

// InWater reports if the mob touches water.
func (m *Mob) InWater() bool { return m.AI.waterHeight > 0 }

// InLava reports if the mob touches lava.
func (m *Mob) InLava() bool { return m.AI.lavaHeight > 0 }

// InLiquid reports if the mob touches water or lava.
func (m *Mob) InLiquid() bool { return m.InWater() || m.InLava() }

// FluidJumpThreshold returns how deep a mob may stand in a fluid before it
// swims up instead of jumping, as Entity.getFluidJumpThreshold.
func (m *Mob) FluidJumpThreshold() float64 {
	if m.AI.hasCap(m, mobCapFluidJumpThreshold) {
		return m.Behaviour().(mobFluidJumpThreshold).fluidJumpThreshold(m)
	}
	if m.EyeY()-m.data.Pos[1] < .4 {
		return 0
	}
	return .4
}

// Speed returns the speed the mob walks with, LivingEntity.getSpeed.
func (m *Mob) Speed() float64 { return m.AI.speed }

// SetSpeed sets the speed of the mob and walks it forward with it, as
// Mob.setSpeed.
func (m *Mob) SetSpeed(speed float64) {
	m.AI.speed = speed
	m.AI.zza = speed
}

// SetZza, SetXxa and SetYya set the forward, sideways and upward input of
// the mob.
func (m *Mob) SetZza(v float64) { m.AI.zza = v }
func (m *Mob) SetXxa(v float64) { m.AI.xxa = v }
func (m *Mob) SetYya(v float64) { m.AI.yya = v }

// Yaw returns the yaw of the mob, Java's yRot.
func (m *Mob) Yaw() float64 { return m.data.Rot.Yaw() }

// SetYaw sets the yaw of the mob.
func (m *Mob) SetYaw(yaw float64) { m.data.Rot[0] = yaw }

// Pitch returns the pitch of the mob, Java's xRot.
func (m *Mob) Pitch() float64 { return m.data.Rot.Pitch() }

// SetPitch sets the pitch of the mob.
func (m *Mob) SetPitch(pitch float64) { m.data.Rot[1] = pitch }

// HeadYaw returns the yaw of the head of the mob.
func (m *Mob) HeadYaw() float64 { return m.AI.headYaw }

// StopInPlace stops the mob, as Mob.stopInPlace.
func (m *Mob) StopInPlace() {
	m.AI.nav.Stop()
	m.AI.xxa, m.AI.yya = 0, 0
	m.SetSpeed(0)
	m.data.Vel = mgl64.Vec3{}
}

// Alive reports if the mob is alive.
func (m *Mob) Alive() bool {
	if m.Self == nil {
		return false
	}
	if m.AI.capsSelf == m.Self {
		if m.AI.capsLiving != nil {
			return !m.AI.capsLiving.Dead()
		}
		return !m.Self.H().Closed()
	}
	return entityAlive(m.Self)
}

// DistanceToSqr returns the squared distance between the mob and an entity.
func (m *Mob) DistanceToSqr(e world.Entity) float64 {
	return m.data.Pos.Sub(e.Position()).LenSqr()
}

// entityEyeY returns the height of the eyes of an entity in the world.
func entityEyeY(e world.Entity) float64 {
	if eyed, ok := e.(Eyed); ok {
		return e.Position()[1] + eyed.EyeHeight()
	}
	if m, ok := mobOf(e); ok {
		return m.EyeY()
	}
	return e.Position()[1] + e.H().Type().BBox(e).Height()*.85
}

// LookAt turns the mob towards an entity by at most maxYaw and maxPitch
// degrees, as Mob.lookAt.
func (m *Mob) LookAt(e world.Entity, maxYaw, maxPitch float64) {
	d := e.Position().Sub(m.data.Pos)
	var dy float64
	if _, ok := e.(Living); ok {
		dy = entityEyeY(e) - m.EyeY()
	} else {
		bb := e.H().Type().BBox(e).Translate(e.Position())
		dy = (bb.Min()[1]+bb.Max()[1])/2 - m.EyeY()
	}
	sd := math.Sqrt(d[0]*d[0] + d[2]*d[2])
	yaw := math.Atan2(d[2], d[0])*180/math.Pi - 90
	pitch := -(math.Atan2(dy, sd) * 180 / math.Pi)
	m.SetPitch(rotlerp(m.Pitch(), pitch, maxPitch))
	m.SetYaw(rotlerp(m.Yaw(), yaw, maxYaw))
}

// rotlerp turns angle a towards b by at most max degrees.
func rotlerp(a, b, max float64) float64 {
	diff := wrapDegrees(b - a)
	return a + math.Max(-max, math.Min(max, diff))
}

// wrapDegrees wraps an angle to [-180, 180), as Mth.wrapDegrees.
func wrapDegrees(a float64) float64 {
	a = math.Mod(a, 360)
	if a >= 180 {
		a -= 360
	}
	if a < -180 {
		a += 360
	}
	return a
}

// degreesDifference returns the shortest turn from a to b, as
// Mth.degreesDifference.
func degreesDifference(a, b float64) float64 { return wrapDegrees(b - a) }

// rotateTowards turns from towards to by at most max degrees, as
// Control.rotateTowards.
func rotateTowards(from, to, max float64) float64 {
	return from + math.Max(-max, math.Min(max, degreesDifference(from, to)))
}

// rotateIfNecessary keeps angle within max degrees of target, as
// Mth.rotateIfNecessary.
func rotateIfNecessary(angle, target, max float64) float64 {
	diff := degreesDifference(angle, target)
	clamped := math.Max(-max, math.Min(max, diff))
	return target - clamped
}

// tickBreath ports the breathing half of LivingEntity.baseTick for a mob.
func (ai *MobAI) tickBreath(m *Mob) {
	if !m.Alive() {
		return
	}
	if !ai.NoPhysics && mobInWall(m) {
		if l, ok := m.Self.(Living); ok {
			l.Hurt(1, SuffocationDamageSource{})
		}
		if !m.Alive() {
			return
		}
	}
	if _, own := m.Behaviour().(ownAirSupply); own {
		return
	}
	if !ai.airSet {
		ai.air, ai.airSet = maxMobAirSupply, true
	}
	eye := cube.PosFromVec3(m.data.Pos.Add([3]float64{0, m.EyeY() - m.data.Pos[1], 0}))
	_, bubbles := m.tx.Block(eye).(block.BubbleColumn)
	if eyeInWater(m) && !bubbles {
		if !mobBreathesWater(m) {
			ai.air = ai.decreaseAirSupply(m)
			if ai.air <= -20 {
				ai.air = 0
				if l, ok := m.Self.(Living); ok {
					l.Hurt(2, DrowningDamageSource{})
				}
			}
		} else if ai.air < maxMobAirSupply {
			ai.air = min(ai.air+4, maxMobAirSupply)
		}
		return
	}
	if ai.air < maxMobAirSupply {
		ai.air = min(ai.air+4, maxMobAirSupply)
	}
}

// decreaseAirSupply ports LivingEntity.decreaseAirSupply: Respiration on the
// helmet of a mob now and then saves it a breath.
func (ai *MobAI) decreaseAirSupply(m *Mob) int {
	if m.H().Type().EncodeEntity() == "minecraft:iron_golem" {
		// IronGolem.decreaseAirSupply: iron golems never run out of air.
		return ai.air
	}
	if h, ok := equipmentHolderOf(m.Self); ok {
		if e, ok := h.equipment(slotHead).Enchantment(enchantment.Respiration); ok && e.Level() > 0 {
			if m.Random().NextDouble() >= 1/float64(e.Level()+1) {
				return ai.air
			}
		}
	}
	return ai.air - 1
}

// equipItemIfPossible ports Mob.equipItemIfPossible: a mob equips a stack it
// picks up if it is better than what it has there, or holds armour it cannot
// wear better in an empty hand, maybe dropping what it replaces. The item it
// equips is then sure to drop when it dies.
func equipItemIfPossible(m *Mob, h equipmentHolder, stack item.Stack, preferred func(item.Stack) bool) item.Stack {
	slot := equipmentSlotFor(stack)
	current := *h.equipment(slot)
	replace := mobCanReplaceItem(stack, current, preferred)
	if slot != slotMainhand && slot != slotOffhand && !replace {
		slot = slotMainhand
		current = *h.equipment(slot)
		replace = current.Empty()
	}
	if !replace {
		return item.Stack{}
	}
	if !current.Empty() && float32(math.Max(float64(m.Random().NextFloat())-.1, 0)) < h.dropChance(slot) {
		m.tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: m.data.Pos}, current))
	}
	toEquip := stack.Grow(1 - stack.Count())
	*h.equipment(slot) = toEquip
	h.setDropChance(slot, 2)
	m.AI.persistent = true
	viewEquipment(m.tx, m.Self)
	return toEquip
}

// takeItemEntity takes count items off an item entity, removing it once
// empty, as Mob.take.
func takeItemEntity(m *Mob, e world.Entity, count int) {
	ent := e.(*Ent)
	if ent.Behaviour().(lootItem).takeLoot(count) {
		_ = ent.CloseIn(m.tx)
	}
}

// pickUpLoot ports the looting half of Mob.aiStep: a mob that may pick up
// loot equips the items lying within a block of it that it wants, while mob
// griefing is on.
func pickUpLoot(m *Mob, h equipmentHolder, wants func(item.Stack) bool, preferred func(item.Stack) bool) {
	if !m.Alive() || mobGriefingDisabled(m.tx) {
		return
	}
	box := m.BBox().GrowVec3(mgl64.Vec3{1, 0, 1})
	for e := range m.tx.EntitiesOfTypesWithin(box.Grow(1), itemEntityTypes) {
		stack, ok := pickableItem(e)
		if !ok || !e.H().Type().BBox(e).Translate(e.Position()).IntersectsWith(box) || wants != nil && !wants(stack) {
			continue
		}
		equipped := equipItemIfPossible(m, h, stack, preferred)
		if equipped.Empty() {
			continue
		}
		if c, ok := m.Self.(Collector); ok {
			world.BroadcastEntityAction(m.tx, e, PickedUpAction{Collector: c})
		}
		takeItemEntity(m, e, equipped.Count())
	}
}
