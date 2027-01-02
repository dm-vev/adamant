package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

// playerController ports AbstractHorse.getControllingPassenger: a saddled
// mount is steered by the player riding it first.
func (b *mountBase) playerController(tx *world.Tx) world.Entity {
	if !b.controlled() {
		return nil
	}
	e, ok := b.passengers[0].Entity(tx)
	if !ok {
		return nil
	}
	return e
}

// travel ports LivingEntity.travelRidden for mounts a player steers, with
// AbstractHorse.tickRidden, getRiddenInput and getRiddenSpeed, and
// Camel.travel, which keeps a sitting camel in place.
func (b *mountBase) travel(m *Mob, input mgl64.Vec3) bool {
	control, _ := m.Behaviour().(mountRideControl)
	refuse := control != nil && control.refuseToMove(m.tx) && m.OnGround()
	if c := b.playerController(m.tx); c != nil && m.Alive() {
		speed := b.movementSpeed
		blocked := false
		if control != nil {
			control.tickRidden(m)
			blocked = control.refuseToMove(m.tx)
			speed = control.riddenSpeed(c)
		}
		if !blocked {
			rot := c.Rotation()
			m.data.Rot = cube.Rotation{rot.Yaw(), rot.Pitch() * .5}
			m.AI.headYaw, m.AI.bodyYaw = rot.Yaw(), rot.Yaw()
		}
		strafe, forward := b.strafe*.5, b.forward
		if forward <= 0 {
			forward *= .25
		}
		if m.OnGround() && b.standCounter > 0 || blocked {
			strafe, forward = 0, 0
		}
		if refuse {
			m.data.Vel[0], m.data.Vel[2] = 0, 0
		}
		m.AI.travelRidden(m, mgl64.Vec3{strafe, 0, forward}, speed)
		return true
	}
	if !refuse {
		return false
	}
	m.data.Vel[0], m.data.Vel[2] = 0, 0
	input = mgl64.Vec3{0, input[1], 0}
	if m.InLiquid() {
		m.AI.travelInFluid(m, input)
	} else {
		m.AI.travelInAir(m, input)
	}
	return true
}

// immobile ports AbstractHorse.isImmobile and Llama.isImmobile: a horse
// stands still while it eats or rears.
func (b *mountBase) immobile() bool {
	return b.eating || b.standCounter > 0
}

// runAroundLikeCrazyGoal ports RunAroundLikeCrazyGoal: an untamed mount
// carrying a rider runs around and, every two and a half seconds on
// average, either accepts a player with a chance growing with its temper,
// or bucks its rider off and grows more tempered.
type runAroundLikeCrazyGoal struct {
	goalFlags
	mount *mountBase
	pos   mgl64.Vec3
}

func (g *runAroundLikeCrazyGoal) CanUse(m *Mob) bool {
	b := g.mount
	if b.mobControlled() || b.tamed || !b.vehicle() {
		return false
	}
	pos, ok := defaultRandomPos(m, 5, 4)
	g.pos = pos
	return ok
}

func (g *runAroundLikeCrazyGoal) Start(m *Mob) {
	m.AI.nav.MoveToPos(m, g.pos[0], g.pos[1], g.pos[2], 1.2)
}

func (g *runAroundLikeCrazyGoal) CanContinueToUse(m *Mob) bool {
	return !g.mount.tamed && !m.AI.nav.IsDone() && g.mount.vehicle()
}

func (g *runAroundLikeCrazyGoal) Tick(m *Mob) {
	b := g.mount
	if b.tamed || m.Random().NextInt(int32(adjustedTickDelay(g, 50))) != 0 {
		return
	}
	if b.passengers[0] == nil {
		return
	}
	mount := &Mount{Ent: m.Ent}
	if rider, ok := b.passengers[0].Entity(m.tx); ok && isPlayerEntity(rider) {
		if b.species.maxTemper > 0 && int(m.Random().NextInt(int32(b.species.maxTemper))) < b.temper {
			if p, ok := rider.(interface{ UUID() uuid.UUID }); ok {
				b.tameWithName(mount, p.UUID())
			}
			return
		}
		b.modifyTemper(5)
	}
	b.DismountAll(m.Ent, m.tx)
	b.makeMad(mount)
	mount.viewAction(TameAction{Succeeded: false})
}

// mountJumpPower ports LivingEntity.getJumpPower for the jump of a mount at
// the charge passed.
func mountJumpPower(m *Mob, strength, amount float64) float64 {
	return float64(float32(strength)*float32(amount)*float32(blockJumpFactor(m))) + jumpBoostPower(m)
}

// yawSinCos returns Mth.sin and Mth.cos of a yaw in degrees.
func yawSinCos(yaw float64) (float64, float64) {
	r := float64(float32(yaw) * float32(math.Pi/180))
	return float64(vanilla.Sin(r)), float64(vanilla.Cos(r))
}

// mobControlled ports isMobControlled: zombie horses and camel husks ridden
// by a mob let it steer.
func (b *mountBase) mobControlled() bool {
	if !b.species.mobSteered || b.passengers[0] == nil {
		return false
	}
	return b.passengers[0].Type().EncodeEntity() != "minecraft:player"
}

// controlled reports whether a player steers the mount: a saddled mount
// carrying a player first.
func (b *mountBase) controlled() bool {
	return b.saddled && b.riddenByPlayer()
}

// tickHorse ports what AbstractHorse.tick and aiStep do besides the AI: the
// rearing of a horse ends after a second, and a mount heals now and then
// and, unless it is a llama, lowers its head now and then to eat the grass
// block it stands on for 50 ticks.
func (b *mountBase) tickHorse(m *Mount, tx *world.Tx) {
	if b.standCounter > 0 {
		if b.standCounter--; b.standCounter == 0 {
			m.updateState()
		}
	}
	if m.Dead() {
		return
	}
	r := b.ai.Mob(m.Ent, m).Random()
	if r.NextInt(900) == 0 {
		m.Heal(1, nil)
	}

	if !b.species.grazes {
		return
	}
	if !b.eating && !b.vehicle() && r.NextInt(300) == 0 {
		if _, grass := tx.Block(cube.PosFromVec3(m.Position()).Side(cube.FaceDown)).(block.Grass); grass {
			b.eating = true
			m.updateState()
		}
	}
	if b.eating {
		if b.eatingCounter++; b.eatingCounter > 50 {
			b.eatingCounter, b.eating = 0, false
			m.updateState()
		}
	}
}

// vehicle reports whether anything rides the mount.
func (b *mountBase) vehicle() bool {
	for _, h := range b.passengers {
		if h != nil {
			return true
		}
	}
	return false
}

// standIfPossible ports AbstractHorse.standIfPossible: the horse rears up for
// a second, stopping eating.
func (b *mountBase) standIfPossible(m *Mount) {
	if !b.species.rears {
		return
	}
	b.eating, b.eatingCounter, b.standCounter = false, 0, 20
	m.updateState()
}

// makeMad ports AbstractHorse.makeMad: the horse rears up and neighs angrily.
func (b *mountBase) makeMad(m *Mount) {
	if b.standCounter > 0 {
		return
	}
	b.standIfPossible(m)
	m.tx.PlaySound(m.Position(), sound.Event{Name: "mad", Entity: m.H().Type().EncodeEntity()})
}

// tameWithName ports AbstractHorse.tameWithName.
func (b *mountBase) tameWithName(m *Mount, owner uuid.UUID) {
	b.owner, b.tamed = owner.String(), true
	m.viewAction(TameAction{Succeeded: true})
	m.updateState()
}

// modifyTemper ports AbstractHorse.modifyTemper.
func (b *mountBase) modifyTemper(amount int) {
	b.temper = max(0, min(b.temper+amount, b.species.maxTemper))
}

// feed applies a horse or llama food's healing, growth, temper and love effects.
func (b *mountBase) feed(m *Mount, user item.User, heal float64, grow, temper int, love bool) bool {
	used := false
	if love && b.tamed && b.ageTicks == 0 && b.canFallInLove() {
		used = true
		b.setInLove(m, user)
	}
	if m.Health() < m.MaxHealth() && heal > 0 {
		m.Heal(heal, FoodHealingSource{})
		used = true
	}
	if b.canAgeUp() && grow > 0 {
		ageUp(m, grow, false)
		used = true
	}
	if temper > 0 && (used || !b.tamed) && b.temper < b.species.maxTemper {
		b.modifyTemper(temper)
		used = true
	}
	if used {
		m.tx.EmitGameEvent(world.GameEventEat, m.Position(), world.GameEventContext{Source: m})
	}
	return used
}

// canAgeUp ports AgeableMob.canAgeUp: a baby that is not age locked, unless
// it is a skeleton or zombie horse.
func (b *mountBase) canAgeUp() bool {
	return b.ageTicks < 0 && !b.breeding.ageLocked && b.species != skeletonHorseType && b.species != zombieHorseType
}

// canFallInLove ports Animal.canFallInLove, which zombie horses and camel
// husks deny.
func (b *mountBase) canFallInLove() bool {
	return b.breeding.inLove <= 0 && b.species != zombieHorseType && b.species != camelHuskType && b.species != skeletonHorseType
}

// setInLove ports Animal.setInLove.
func (b *mountBase) setInLove(m *Mount, user item.User) {
	b.breeding.inLove = loveDuration
	if p, ok := user.(interface{ UUID() uuid.UUID }); ok {
		b.breeding.loveCause = p.UUID()
	}
	viewBreederAction(m, LoveHeartsAction{})
	viewBreederState(m)
}

// canParent ports AbstractHorse.canParent: a tamed adult at full health
// that nothing rides and that is in love.
func (b *mountBase) canParent(m *Mount) bool {
	return !b.vehicle() && b.tamed && b.ageTicks >= 0 && m.Health() >= m.MaxHealth() && b.breeding.InLove()
}

func (m *Mount) matesWith(partner breeder) bool {
	other, ok := partner.(interface{ mount() *Mount })
	if !ok {
		return false
	}
	o := other.mount()
	return m.mountData().canMate(o) && m.b().canParent(m) && o.b().canParent(o)
}

// mount returns the mount of a species wrapper.
func (m *Mount) mount() *Mount { return m }

// Attribute ranges of AbstractHorse.setOffspringAttributes.
var (
	horseHealthRange = [2]float64{15, 15 + 7 + 8}
	horseJumpRange   = [2]float64{.4, .4 + .2*3}
	horseSpeedRange  = [2]float64{.45 * .25, (.45 + .3*3) * .25}
)

func (m *Mount) breedOffspring(_ *world.Tx, partner breeder) *world.EntityHandle {
	o := partner.(interface{ mount() *Mount }).mount()
	c := m.mountData().offspring(m, o, randomOf(m.tx, m))
	c.AgeTicks = babyStartAge
	return c.spawn(babyAt(m))
}

// inheritedMountConfig mixes the parents' attributes before the family
// chooses the offspring's markings or strength.
func inheritedMountConfig(kind uint8, m, o *Mount, r *vanilla.Random) mountConfig {
	b, ob := m.b(), o.b()
	c := defaultMountConfig(kind)
	c.MaxHealth = offspringAttribute(r, m.MaxHealth(), o.MaxHealth(), horseHealthRange)
	c.Health = c.MaxHealth
	c.JumpStrength = offspringAttribute(r, b.jumpStrength, ob.jumpStrength, horseJumpRange)
	c.Speed = offspringAttribute(r, b.movementSpeed, ob.movementSpeed, horseSpeedRange)

	return c
}

// offspringAttribute ports AbstractHorse.createOffspringAttribute: the
// average of the parents, spread by their difference plus 15% of the range
// either way and reflected back into the range.
func offspringAttribute(rng *vanilla.Random, a, b float64, r [2]float64) float64 {
	a, b = max(r[0], min(a, r[1])), max(r[0], min(b, r[1]))
	margin := .15 * (r[1] - r[0])
	spread := math.Abs(a-b) + margin*2
	quality := (rng.NextDouble()+rng.NextDouble()+rng.NextDouble())/3 - .5
	v := (a+b)/2 + spread*quality
	switch {
	case v > r[1]:
		return r[1] - (v - r[1])
	case v < r[0]:
		return r[0] + (r[0] - v)
	}
	return v
}

// horseMaxHealth ports AbstractHorse.generateMaxHealth.
func horseMaxHealth(random *vanilla.Random) float64 {
	return float64(15 + random.NextInt(8) + random.NextInt(9))
}
