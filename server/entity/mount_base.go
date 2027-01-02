package entity

import (
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

type mountData interface {
	Behaviour
	mountAI
	mountSeats
	finalizeMount(*Mount, string, *vanilla.Random, *mountSpawnGroup, bool) (float32, bool)
	handleEating(*Mount, item.User, item.Stack) bool
	canMate(*Mount) bool
	offspring(*Mount, *Mount, *vanilla.Random) mountConfig
	base() *mountBase
	chestSize() int
	wearable(item.Stack) bool
	breedingFood(item.Stack) bool
	readMountState(map[string]any)
	writeMountState(map[string]any)
}

// Each family registers its own goals and ticks its special behaviour
// around the effect tick, before movement.
type mountAI interface {
	registerGoals(*Mob)
	tickMount(*Mount, *world.Tx) bool
}

// A mount with a changing pose may stop and resume rider movement.
type mountRideControl interface {
	refuseToMove(*world.Tx) bool
	tickRidden(*Mob)
	riddenSpeed(world.Entity) float64
}

type mountSeats interface {
	passengerOffset(int) mgl64.Vec3
	riderPosition(world.Entity) mgl64.Vec3
}

// mountBase is embedded in the behaviour of every mount. The passenger
// slice points into that behaviour's seat array. The body slot points at
// its armour or carpet, when present.
type mountBase struct {
	species                     *mountType
	tamed, saddled, chested     bool
	bred, eating                bool
	eatingCounter, standCounter uint8 // Eating lasts 50 ticks and rearing lasts 20.
	variant, ageTicks           int
	jumpStrength, movementSpeed float64
	health                      *HealthManager
	effects                     *EffectManager
	passengers                  []*world.EntityHandle
	nextPassengerRestore        int64
	strafe, forward             float64
	direction                   mgl64.Vec3
	chestItems                  []item.Stack
	body                        *item.Stack
	chestInv, gearInv           *inventory.Inventory
	breeding                    breeding
	animalAI
	temper int
	owner  string
}

func (b *mountBase) base() *mountBase              { return b }
func (b *mountBase) effectManager() *EffectManager { return b.effects }

// MobAI.Mob caches the first Ent and Self pair. Keep that pair together
// across ticks, but never reuse a wrapper from another opening of the mount.
func (b *mountBase) tickSelf(e *Ent) *Mount {
	if m, _ := b.ai.mob.Self.(*Mount); m != nil && m.Ent == e {
		return m
	}
	return &Mount{Ent: e}
}

func (b *mountBase) Tick(e *Ent, tx *world.Tx) *Movement {
	m := b.tickSelf(e)
	if b.freeSeat() >= 0 {
		now := tx.CurrentTick()
		if now >= b.nextPassengerRestore || b.nextPassengerRestore-now > 20 {
			b.nextPassengerRestore = now + 20
			b.restorePassengers(e, tx)
		}
	}

	family := e.Behaviour().(mountAI)
	if !family.tickMount(m, tx) {
		return nil
	}
	ai := &b.ai
	ai.MovementSpeed, ai.JumpStrength, ai.StepHeight = b.movementSpeed, b.jumpStrength, b.species.stepHeight
	ai.EyeHeight = .95 * e.H().Type().BBox(m).Height()
	mv := animalTick(e, tx, m, &b.animalAI, family.registerGoals)
	b.tickHorse(m, tx)
	b.updatePassengers(e, tx)
	return mv
}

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

func (b *mountBase) isTamed() bool { return b.tamed }

// tryTaming gives the first rider a chance to tame the mount. A failed
// attempt raises its temper and throws off the riders.
func (b *mountBase) tryTaming(m *Mob) {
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

func (b *mountBase) freeSeat() int {
	for i, h := range b.passengers {
		if h == nil {
			return i
		}
	}
	return -1
}

func (b *mountBase) updatePassengers(e *Ent, tx *world.Tx) {
	changed := false
	for i, h := range b.passengers {
		if h == nil {
			continue
		}
		p, ok := h.Entity(tx)
		if !ok {
			b.passengers[i] = nil
			changed = true
			continue
		}
		r, ok := p.(Rider)
		if !ok || r.Riding() != e.H() {
			b.passengers[i] = nil
			changed = true
			continue
		}
		if l, ok := p.(Living); ok && l.Dead() {
			b.passengers[i] = nil
			r.SetRiding(nil)
			(&Mount{Ent: e}).broadcastLink(tx, h, false)
			changed = true
			continue
		}

		if p, ok := p.(interface{ Teleport(mgl64.Vec3) }); ok {
			offset := e.Behaviour().(mountSeats).passengerOffset(i)
			p.Teleport(e.Position().Add(offset))
		}
	}
	if changed {
		(&Mount{Ent: e}).updateState()
	}
}

func (b *mountBase) restorePassengers(e *Ent, tx *world.Tx) {
	// Entity.Riding is persisted on the passenger; rebuilding local seat links
	// from that authoritative relationship restores the mount after reload.
	box := cube.Box(-2, -1, -2, 2, 3, 2).Translate(e.Position())
	for rider := range tx.EntitiesWithin(box) {
		r, ok := rider.(Rider)
		if !ok || r.Riding() != e.H() {
			continue
		}

		if seat := b.freeSeat(); seat >= 0 && rider.H() != b.passengers[0] {
			b.passengers[seat] = rider.H()
		}
	}
}

func (b *mountBase) riddenByPlayer() bool {
	return b.passengers[0] != nil && b.passengers[0].Type().EncodeEntity() == "minecraft:player"
}

func (b *mountBase) DismountAll(e *Ent, tx *world.Tx) {
	m := &Mount{Ent: e}
	for i, h := range b.passengers {
		if h != nil {
			if p, ok := h.Entity(tx); ok {
				if r, ok := p.(Rider); ok {
					r.SetRiding(nil)
				}
			}
			m.broadcastLink(tx, h, false)
			b.passengers[i] = nil
		}
	}
	m.updateState()
}

type Mount struct{ *Ent }

func (m *Mount) mountData() mountData           { return m.Behaviour().(mountData) }
func (m *Mount) b() *mountBase                  { return m.mountData().base() }
func (m *Mount) firstSeat() *world.EntityHandle { return m.b().passengers[0] }

func (m *Mount) SetVehicleInput(strafe, forward float64) {
	b := m.b()
	b.strafe = strafe
	b.forward = forward
	b.direction = m.Rotation().Vec3()
}

func (m *Mount) SetVehicleInputFrom(passenger world.Entity, strafe, forward float64) {
	m.SetVehicleInput(strafe, forward)
	if passenger != nil {
		m.b().direction = passenger.Rotation().Vec3()
	}
}

func (m *Mount) ControlsVehicle(passenger world.Entity) bool {
	b := m.b()
	return passenger != nil && b.passengers[0] != nil && passenger.H() == b.passengers[0] && b.controlled()
}

func (m *Mount) SetJumpStrength(v float64) {
	b := m.b()
	if b.saddled {
		b.jumpStrength = v
	}
}

// JumpStrength returns the horse jump strength attribute.
func (m *Mount) JumpStrength() float64 { return m.b().jumpStrength }

// Jump ports AbstractHorse.executeRidersJump at full charge: a saddled horse
// on the ground jumps with its jump strength and leaps forward if its rider
// moves forward.
func (m *Mount) Jump() bool {
	b := m.b()
	if !b.saddled || !b.ai.onGround || m.jumpBlocked() {
		return false
	}
	mob := b.ai.Mob(m.Ent, m)
	v := m.Velocity()
	v[1] = mountJumpPower(mob, b.jumpStrength, 1)
	if b.forward > 0 {
		sin, cos := yawSinCos(m.Rotation().Yaw())
		v[0] += -.4 * sin
		v[2] += .4 * cos
	}
	m.SetVelocity(v)
	return true
}

func (m *Mount) RideJump() bool {
	if _, ok := m.Behaviour().(mountRideControl); ok {
		return true
	}
	return m.Jump()
}

// steed returns the mount itself. Horses, donkeys, camels and the other
// species embed *Mount in a field named Mount, which hides the Mount method;
// steed reaches it through them.
func (m *Mount) steed() *Mount { return m }

// MountVehicle mounts passenger on vehicle, reporting whether it could. It
// reaches the Mount method of every vehicle, including horse species.
func MountVehicle(tx *world.Tx, vehicle, passenger world.Entity) bool {
	if s, ok := vehicle.(interface{ steed() *Mount }); ok {
		return s.steed().Mount(tx, passenger)
	}
	m, ok := vehicle.(interface {
		Mount(*world.Tx, world.Entity) bool
	})
	return ok && m.Mount(tx, passenger)
}

// Mount ports AbstractHorse.doPlayerRide: the passenger mounts even an
// untamed horse, which stops eating and rearing. Camels carry two.
func (m *Mount) Mount(tx *world.Tx, passenger world.Entity) bool {
	b := m.b()
	if passenger == nil {
		return false
	}
	r, ok := passenger.(Rider)
	if !ok || r.Riding() != nil {
		return false
	}
	seat := b.freeSeat()
	if seat < 0 {
		return false
	}
	b.eating, b.eatingCounter, b.standCounter = false, 0, 0
	b.passengers[seat] = passenger.H()
	seatRider(r, m)
	m.broadcastLink(tx, passenger.H(), true)
	tx.PlaySound(m.Position(), sound.Event{Name: "mount", Entity: m.H().Type().EncodeEntity()})
	m.updateState()
	return true
}

// addMobPassenger seats a mob that starts riding the mount, as
// Entity.startRiding does without the player mounting a mount does.
func (m *Mount) addMobPassenger(tx *world.Tx, passenger world.Entity, announce bool) bool {
	b := m.b()
	r, ok := passenger.(Rider)
	if !ok {
		return false
	}
	seat := b.freeSeat()
	if seat < 0 {
		return false
	}
	b.passengers[seat] = passenger.H()
	seatRider(r, m)
	if announce {
		m.broadcastLink(tx, passenger.H(), true)
	}
	m.updateState()
	return true
}

// RiderSeat returns the position from the Bedrock rideable component.
func (m *Mount) RiderSeat(rider world.Entity) world.RiderSeat {
	pos := m.Behaviour().(mountSeats).riderPosition(rider)
	return seat{pos: pos}.riderSeat(rider)
}

func (m *Mount) Dismount(tx *world.Tx, passenger world.Entity) {
	b := m.b()
	for i, h := range b.passengers {
		if h != nil && passenger != nil && h == passenger.H() {
			b.passengers[i] = nil
			if r, ok := passenger.(Rider); ok {
				r.SetRiding(nil)
			}
			m.broadcastLink(tx, h, false)
		}
	}
	m.updateState()
}

func (m *Mount) broadcastLink(tx *world.Tx, h *world.EntityHandle, link bool) {
	linkType := LinkPassenger
	if m.b().passengers[0] == h {
		linkType = LinkRider
	}
	viewers := tx.Viewers(m.Position())
	for _, v := range viewers {
		if lv, ok := v.(interface {
			ViewEntityLinkType(*world.EntityHandle, *world.EntityHandle, LinkType, bool)
		}); ok {
			lv.ViewEntityLinkType(m.H(), h, linkType, link)
		} else if lv, ok := v.(interface {
			ViewEntityLink(*world.EntityHandle, *world.EntityHandle, bool)
		}); ok {
			lv.ViewEntityLink(m.H(), h, link)
		}
	}
	tx.ReleaseViewers(viewers)
}

func (m *Mount) Panicking() bool {
	if b, ok := m.Behaviour().(mobBrain); ok {
		return b.brain().has(memIsPanicking)
	}
	return m.b().panicking()
}

func (m *Mount) Health() float64        { return m.b().health.Health() }
func (m *Mount) MaxHealth() float64     { return m.b().health.MaxHealth() }
func (m *Mount) SetMaxHealth(v float64) { m.b().health.SetMaxHealth(v) }
func (m *Mount) Dead() bool             { return m.Health() <= 0 }

// Hurt damages the mount. A hurt camel stands up and a hurt horse rears up
// one time in three.
func (m *Mount) Hurt(v float64, src world.DamageSource) (float64, bool) {
	if v < 0 || m.Dead() {
		return 0, false
	}
	b := m.b()
	var ok bool
	if v, ok = b.ai.DamageCooldown(m.tx, v); !ok {
		return 0, false
	}
	v = damageAfterBodyArmour(v, src, b.bodyItem())
	if v, ok = mobEffectDamage(b.effects, v, src); !ok {
		return 0, false
	}
	if f, ok := m.Behaviour().(interface{ standUpInstantly(*Mount) }); ok {
		f.standUpInstantly(m)
	}
	old := b.health.Health()
	b.health.AddHealth(-v)
	b.ai.Hurt(src)
	resetLove(m)
	m.viewAction(HurtAction{})
	onMobHurt(m.tx, m)
	if m.Dead() {
		m.die(src)
	} else if randInt(randomOf(m.tx, m), 3) == 0 {
		b.standIfPossible(m)
	}
	return old - b.health.Health(), true
}

// die ejects the riders, drops the mount's loot and equipment and removes it.
func (m *Mount) die(src world.DamageSource) {
	tx := m.tx
	for _, h := range m.b().passengers {
		if h == nil {
			continue
		}
		if passenger, ok := h.Entity(tx); ok {
			m.Dismount(tx, passenger)
		}
	}
	m.viewAction(DeathAction{})
	dropAllDeathLoot(tx, m, src)
	_ = m.CloseIn(tx)
}

func (m *Mount) viewAction(a world.EntityAction) {
	world.BroadcastEntityAction(m.tx, m, a)
}

func (m *Mount) Heal(v float64, _ world.HealingSource) float64 {
	if v <= 0 || m.Dead() {
		return 0
	}
	old := m.Health()
	m.b().health.AddHealth(v)
	return m.Health() - old
}

func (m *Mount) KnockBack(src mgl64.Vec3, force, height float64) {
	// Knockback resistance, such as netherite horse armour's, weakens the
	// push.
	resistance := 0.
	if a, ok := m.b().bodyItem().Item().(bodyArmour); ok && !m.b().bodyItem().Empty() {
		resistance = a.KnockBackResistance()
	}
	knockBackResisted(m, src, force, height, resistance)
}

func (m *Mount) Speed() float64             { return m.b().movementSpeed }
func (m *Mount) SetSpeed(v float64)         { m.b().movementSpeed = v }
func (m *Mount) AddEffect(e effect.Effect)  { m.b().effects.Add(e, m) }
func (m *Mount) RemoveEffect(e effect.Type) { m.b().effects.Remove(e, m) }
func (m *Mount) Effects() []effect.Effect   { return m.b().effects.Effects() }

// seatSpawnRider reserves a fixed seat without broadcasting the link.
// Each rider announces its link on its first tick.
func (m *Mount) seatSpawnRider(index int, passenger world.Entity) bool {
	r, ok := passenger.(Rider)
	if !ok {
		return false
	}
	m.b().passengers[index] = passenger.H()
	seatRider(r, m)
	return true
}
