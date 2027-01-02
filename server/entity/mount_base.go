package entity

import (
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

// These indices are used only by mountConfig. The entity type selects the
// concrete behaviour and supplies the defaults shared by a species.
const (
	mountHorse uint8 = iota
	mountDonkey
	mountMule
	mountSkeletonHorse
	mountZombieHorse
	mountLlama
	mountTraderLlama
	mountCamel
	mountCamelHusk
)

// MountConfig configures a horse, donkey, mule, skeleton or zombie horse,
// llama, trader llama, camel or camel husk. Zero attributes take the
// species' defaults.
type mountConfig struct {
	Kind                        uint8
	Tamed, Saddled, Chested     bool
	SkeletonTrap                bool
	Strength, Variant, AgeTicks int
	Health, MaxHealth           float64
	JumpStrength, Speed         float64
}

var mountTypes = [...]*mountType{
	mountHorse:         horseType,
	mountDonkey:        donkeyType,
	mountMule:          muleType,
	mountSkeletonHorse: skeletonHorseType,
	mountZombieHorse:   zombieHorseType,
	mountLlama:         llamaType,
	mountTraderLlama:   traderLlamaType,
	mountCamel:         camelType,
	mountCamelHusk:     camelHuskType,
}

func defaultMountConfig(kind uint8) mountConfig {
	return mountConfig{Kind: kind, Strength: 1}
}

func (c mountConfig) spawn(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(mountTypes[c.Kind], c)
}

func (c mountConfig) Apply(d *world.EntityData) { d.Data = c.New() }

func (c mountConfig) New() mountData {
	t := mountTypes[c.Kind]
	return t.newBehaviour(t, c)
}

// mountType holds immutable species defaults. Its address is the identity
// registered with the world and used by the breeding and spawn rules.
type mountType struct {
	native                    string
	width, height, babyScale  float64
	health, speed, jump       float64
	stepHeight                float64
	containerSize             int32
	maxTemper                 int
	rears, grazes, mobSteered bool
	canChest, canSaddle       bool
	newBehaviour              func(*mountType, mountConfig) mountData
	wrap                      func(*Mount) world.Entity
}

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

func (b *mountBase) init(t *mountType, c mountConfig, seats []*world.EntityHandle, body *item.Stack) {
	if c.MaxHealth <= 0 {
		c.MaxHealth = t.health
	}
	if c.Health <= 0 {
		c.Health = c.MaxHealth
	}
	if c.Speed <= 0 {
		c.Speed = t.speed
	}
	if c.JumpStrength <= 0 {
		c.JumpStrength = t.jump
	}
	b.species, b.passengers, b.body = t, seats, body
	b.tamed, b.saddled, b.chested = c.Tamed, c.Saddled, c.Chested
	b.variant, b.ageTicks = c.Variant, c.AgeTicks
	b.jumpStrength, b.movementSpeed = c.JumpStrength, c.Speed
	b.health = NewHealthManager(c.Health, c.MaxHealth)
	b.effects = NewEffectManager()
}

func (b *mountBase) base() *mountBase              { return b }
func (b *mountBase) effectManager() *EffectManager { return b.effects }

func (b *mountBase) Tick(e *Ent, tx *world.Tx) *Movement {
	m := &Mount{Ent: e}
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

func (m *Mount) mountData() mountData { return m.Behaviour().(mountData) }
func (m *Mount) b() *mountBase        { return m.mountData().base() }

// updateState shows viewers the mount's flags and inventory.
func (m *Mount) updateState() {
	world.BroadcastEntityState(m.tx, m)
}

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

// Interact ports mobInteract of the horse species.
func (m *Mount) Interact(tx *world.Tx, user item.User, ctx *item.UseContext) bool {
	if user == nil {
		return false
	}
	held, _ := user.HeldItems()
	sneaking := false
	if s, ok := user.(interface{ Sneaking() bool }); ok {
		sneaking = s.Sneaking()
	}

	if special, ok := m.Behaviour().(interface {
		interactMount(*Mount, *world.Tx, item.User, *item.UseContext, item.Stack, bool) bool
	}); ok {
		return special.interactMount(m, tx, user, ctx, held, sneaking)
	}
	return m.interactHorse(tx, user, ctx, held, sneaking)
}

func (m *Mount) interactHorse(tx *world.Tx, user item.User, ctx *item.UseContext, held item.Stack, sneaking bool) bool {
	b := m.b()
	baby := b.ageTicks < 0
	// Horse, AbstractChestedHorse and ZombieHorse.mobInteract.
	if !b.vehicle() && !(!baby && b.tamed && sneaking) && (!baby || !itemNamed(held, "minecraft:golden_dandelion")) && !held.Empty() {
		if m.breedingFood(held) {
			return m.fedFood(user, held, ctx)
		}
		if !b.tamed {
			b.makeMad(m)
			return true
		}
		if _, chest := held.Item().(block.Chest); chest && m.attachChest(tx) {
			ctx.SubtractFromCount(1)
			return true
		}
	}
	return m.interactAbstractHorse(tx, user, ctx, held, sneaking)
}

// attachChest puts a chest on a donkey, mule or llama that has none, as
// AbstractChestedHorse.mobInteract does, and reports whether it did.
func (m *Mount) attachChest(tx *world.Tx) bool {
	b := m.b()
	if b.chested || !b.species.canChest {
		return false
	}
	b.chested = true
	b.chestItems = make([]item.Stack, m.mountData().chestSize())
	b.chestInv = nil
	tx.PlaySound(m.Position(), sound.Custom{Name: "entity.horse.armor", Volume: 1, Pitch: 1})
	m.updateState()
	return true
}

// dispenserEquip equips one item of the stack that a dispenser gives the
// mount, as the dispenser behaviours of Java do. A tamed horse takes a saddle,
// horse armour or a carpet by LivingEntity.canEquipWithDispenser and
// AbstractHorse.canDispenserEquipIntoSlot, and a tamed donkey, mule or llama
// without a chest takes the chest behaviour of Items.CHEST. It reports whether
// the mount took the item.
func (m *Mount) dispenserEquip(tx *world.Tx, stack item.Stack) bool {
	if m.Dead() || !m.b().tamed {
		return false
	}
	if _, chest := stack.Item().(block.Chest); chest {
		return m.attachChest(tx)
	}
	return m.equip(tx, stack, &item.UseContext{})
}

// interactAbstractHorse ports AbstractHorse.mobInteract: a tamed adult opens
// its inventory to a sneaking player and takes a saddle or body armour, and
// otherwise the player gets on.
func (m *Mount) interactAbstractHorse(tx *world.Tx, user item.User, ctx *item.UseContext, held item.Stack, sneaking bool) bool {
	b := m.b()
	if b.vehicle() || b.ageTicks < 0 {
		return feedBreeder(m, user, ctx)
	}
	if b.tamed && sneaking {
		if opener, ok := user.(ContainerOpener); ok {
			if b.chested {
				opener.OpenEntityContainer(m, m.Inventory(), ContainerMount, tx)
			} else {
				opener.OpenEntityContainer(m, m.gearInventory(), ContainerMount, tx)
			}
			return true
		}
	}
	if !held.Empty() && m.equip(tx, held, ctx) {
		return true
	}
	return m.doPlayerRide(tx, user)
}

// fedFood ports AbstractHorse.fedFood: food the mount eats is used up.
func (m *Mount) fedFood(user item.User, held item.Stack, ctx *item.UseContext) bool {
	if !m.mountData().handleEating(m, user, held) {
		return false
	}
	if ctx != nil {
		ctx.SubtractFromCount(1)
	}
	return true
}

// doPlayerRide gets the user on the mount, unless it is a trader llama its
// trader leads.
func (m *Mount) doPlayerRide(tx *world.Tx, user item.User) bool {
	if f, ok := m.Behaviour().(interface{ ledByTrader(*Ent, *world.Tx) bool }); ok && f.ledByTrader(m.Ent, tx) {
		return false
	}
	return m.Mount(tx, user)
}

// equip ports the saddle and body armour Equippable components: a tamed
// adult takes a saddle, a horse or zombie horse horse armour and a llama a
// carpet.
func (m *Mount) equip(tx *world.Tx, held item.Stack, ctx *item.UseContext) bool {
	b := m.b()
	if !b.tamed || b.ageTicks < 0 {
		return false
	}
	if _, saddle := held.Item().(item.Saddle); saddle {
		if b.saddled || !b.species.canSaddle {
			return false
		}
		b.saddled = true
		if b.gearInv != nil {
			_ = b.gearInv.SetItem(0, item.NewStack(item.Saddle{}, 1))
		}
		ctx.SubtractFromCount(1)
		tx.PlaySound(m.Position(), sound.Event{Name: "saddle", Entity: m.H().Type().EncodeEntity()})
		m.updateState()
		return true
	}
	if !b.bodyItem().Empty() || !m.mountData().wearable(held) {
		return false
	}
	b.setBodyItem(held.Grow(1 - held.Count()))
	if b.gearInv != nil {
		_ = b.gearInv.SetItem(1, b.bodyItem())
	}
	ctx.SubtractFromCount(1)
	tx.PlaySound(m.Position(), sound.Event{Name: "armor", Entity: m.H().Type().EncodeEntity()})
	m.viewArmour(tx)
	return true
}

func (m *Mount) breedingFood(stack item.Stack) bool {
	return m.mountData().breedingFood(stack)
}

// InLove reports whether the mount is in love, looking for a partner.
func (m *Mount) InLove() bool             { return m.b().breeding.InLove() }
func (m *Mount) currentTx() *world.Tx     { return m.tx }
func (m *Mount) breedingState() *breeding { return &m.b().breeding }
func (m *Mount) ageTicks() *int           { return &m.b().ageTicks }

func (m *Mount) Panicking() bool {
	if b, ok := m.Behaviour().(mobBrain); ok {
		return b.brain().has(memIsPanicking)
	}
	return m.b().panicking()
}

func mountFromEntity(e world.Entity) *Mount {
	if m, ok := e.(interface{ mount() *Mount }); ok {
		return m.mount()
	}
	return nil
}

func (b *mountBase) bodyItem() item.Stack {
	if b.body == nil {
		return item.Stack{}
	}
	return *b.body
}

func (b *mountBase) setBodyItem(s item.Stack) {
	if b.body == nil {
		// Preserve body equipment read from native data even on mounts
		// that do not normally accept any.
		if s.Empty() {
			return
		}
		b.body = new(item.Stack)
	}
	*b.body = s
}

func (m *Mount) Armor() item.Stack { return m.b().bodyItem() }
func (m *Mount) EquipmentArmour() (item.Stack, item.Stack, item.Stack, item.Stack) {
	return item.Stack{}, item.Stack{}, item.Stack{}, item.Stack{}
}

// BodyItem returns the horse armour or llama carpet the mount wears.
func (m *Mount) BodyItem() item.Stack { return m.b().bodyItem() }
func (m *Mount) viewArmour(tx *world.Tx) {
	world.BroadcastEntityArmour(tx, m)
}

func (m *Mount) Inventory() *inventory.Inventory {
	family := m.mountData()
	return family.base().chestInventory(family.chestSize())
}
func (m *Mount) InventorySize() int { return len(m.b().chestItems) }
func (m *Mount) InventoryItem(slot int) (item.Stack, bool) {
	b := m.b()
	if slot < 0 || slot >= len(b.chestItems) {
		return item.Stack{}, false
	}
	return b.chestItems[slot], true
}

func (m *Mount) SetInventoryItem(slot int, s item.Stack) bool {
	b := m.b()
	if slot < 0 || slot >= len(b.chestItems) {
		return false
	}
	return m.Inventory().SetItem(slot, s) == nil
}

func (m *Mount) gearInventory() *inventory.Inventory {
	b := m.b()
	if b.gearInv == nil {
		family := m.mountData()
		b.gearInv = inventory.New(2, func(slot int, _, after item.Stack) {
			switch slot {
			case 0:
				b.saddled = !after.Empty()
			case 1:
				b.setBodyItem(after)
			}
		})
		b.gearInv.SlotValidatorFunc(func(s item.Stack, slot int) bool {
			if s.Empty() {
				return true
			}
			if slot == 0 {
				_, ok := s.Item().(item.Saddle)
				return ok && b.species.canSaddle
			}
			return family.wearable(s)
		})
		if b.saddled {
			_ = b.gearInv.SetItem(0, item.NewStack(item.Saddle{}, 1))
		}
		if body := b.bodyItem(); !body.Empty() {
			_ = b.gearInv.SetItem(1, body)
		}
	}
	return b.gearInv
}

func (m *Mount) CanEquipHarness(world.Entity) bool                                 { return false }
func (m *Mount) EquipHarness(_ *world.Tx, _ world.Entity, harness world.Item) bool { return false }
func (m *Mount) Tamed() bool                                                       { return m.b().tamed }
func (m *Mount) Saddled() bool                                                     { return m.b().saddled }
func (m *Mount) Chested() bool                                                     { return m.b().chested }

// Temper returns how used to riders an untamed horse is.
func (m *Mount) Temper() int { return m.b().temper }

// Variant returns the colour of a horse or llama by Bedrock's number, which
// the world format saves in the low byte of the variant and Bedrock clients
// are sent.
func (m *Mount) Variant() int32 { return int32(m.b().variant & 0xff) }

func (m *Mount) AgeTicks() int { return m.b().ageTicks }

// MountState is the state clients show of a mount.
type MountState struct {
	Saddled, Tamed, Chested, Sitting bool
	// Controlled is set on a saddled mount a player can steer, which can
	// then power jump, or dash for camels.
	Controlled, PowerJump, Dash bool
	// Rearing is set for the species that rear and eat grass. Eating and
	// Standing tell if such a mount eats or stands on its hind legs, the
	// flags Java keeps in AbstractHorse.
	Rearing, Eating, Standing bool
	// ContainerSize is the size of the horse inventory of a tamed mount.
	ContainerSize int32
	// Strength and MaxStrength are the strength of a llama. MaxStrength is
	// 0 for the other species.
	Strength, MaxStrength int32
}

// MountState returns the flags and inventory dimensions shown to clients.
func (m *Mount) MountState() MountState {
	b := m.b()
	s := MountState{
		Saddled: b.saddled, Tamed: b.tamed, Chested: b.chested, Controlled: b.saddled,
		PowerJump: b.saddled, Rearing: b.species.rears, Eating: b.eating, Standing: b.standCounter > 0,
	}
	if b.tamed {
		s.ContainerSize = b.species.containerSize
	}
	if f, ok := m.Behaviour().(interface{ fillMountState(*MountState) }); ok {
		f.fillMountState(&s)
	}
	return s
}

func (b *mountBase) chestInventory(slots int) *inventory.Inventory {
	if b.chestInv == nil && b.chested {
		size := max(slots, len(b.chestItems), 1)
		if len(b.chestItems) < size {
			b.chestItems = append(b.chestItems, make([]item.Stack, size-len(b.chestItems))...)
		}
		b.chestInv = inventory.New(size, func(slot int, _, after item.Stack) {
			if slot >= 0 && slot < len(b.chestItems) {
				b.chestItems[slot] = after
			}
		})
		for slot, s := range b.chestItems {
			_ = b.chestInv.SetItem(slot, s)
		}
	}
	return b.chestInv
}

// Donkeys and mules carry five columns of three. Llamas override this.
func (*mountBase) chestSize() int { return 15 }

func (t *mountType) EncodeEntity() string { return "minecraft:" + t.native }
func (t *mountType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	if d.Data == nil {
		d.Data = t.newBehaviour(t, mountConfig{})
	}
	return t.wrap(&Mount{Ent: &Ent{tx: tx, handle: h, data: d}})
}

func (t *mountType) BBox(e world.Entity) cube.BBox {
	w, h := t.width, t.height
	if m := mountFromEntity(e); m != nil {
		if f, ok := m.Behaviour().(interface{ dimensions() (float64, float64) }); ok {
			w, h = f.dimensions()
		} else if m.Baby() {
			w, h = w*t.babyScale, h*t.babyScale
		}
	}
	return cube.Box(-w/2, 0, -w/2, w/2, h, w/2)
}

func (t *mountType) DecodeNBT(n map[string]any, d *world.EntityData) {
	var c mountConfig
	state := readNativeMobExtraState(n)
	if state == nil {
		state = n
	}
	if _, ok := state["Tame"]; ok {
		c.Tamed = nbtconv.Bool(state, "Tame")
	} else if _, ok := state["Tamed"]; ok {
		c.Tamed = nbtconv.Bool(state, "Tamed")
	}
	if _, ok := state["Saddled"]; ok {
		c.Saddled = nbtconv.Bool(state, "Saddled")
	}
	if _, ok := state["ChestedHorse"]; ok {
		c.Chested = nbtconv.Bool(state, "ChestedHorse")
	} else if _, ok := state["Chested"]; ok {
		c.Chested = nbtconv.Bool(state, "Chested")
	}
	if _, ok := state["Strength"]; ok {
		c.Strength = int(nbtconv.Int32(state, "Strength"))
	}
	c.Variant = int(nbtconv.Int32(state, "Variant"))
	c.AgeTicks = int(nbtconv.Int32(state, "Age"))
	if _, ok := state["Health"]; ok {
		c.Health = float64(nbtconv.Float32(state, "Health"))
	}
	if b, ok := nativeMobAttribute(n, "minecraft:health"); ok {
		c.MaxHealth = b.Base
		if c.Health == 0 {
			c.Health = b.Current
		}
	}
	if speed, ok := nativeMobAttribute(n, "minecraft:movement"); ok {
		c.Speed = speed.Base
	}
	if jump, ok := nativeMobAttribute(n, "minecraft:horse.jump_strength"); ok {
		c.JumpStrength = jump.Base
	}

	family := t.newBehaviour(t, c)
	d.Data = family
	b := family.base()
	// AbstractHorse.finalizeSpawn replaces the max-health base after loading
	// Health; Source does not clamp that already-loaded health a second time.
	if _, loadedHealth := state["Health"]; loadedHealth {
		b.health.health = c.Health
	}

	family.readMountState(state)
	b.temper = int(nbtconv.Int32(state, "Temper"))
	b.bred = nbtconv.Bool(state, "Bred")
	b.eating = nbtconv.Bool(state, "EatingHaystack")
	b.owner = uuidString(state["Owner"])

	equipment := readNativeMobEquipment(n)
	b.setBodyItem(mountStackFromNative(equipment.Armor))
	if b.chested {
		b.chestItems = mountStacksFromNative(equipment.ChestItems, family.chestSize())
	}
	b.breeding.decodeNBT(state)
}

func (t *mountType) EncodeNBT(d *world.EntityData) map[string]any {
	family := d.Data.(mountData)
	b := family.base()
	native := map[string]any{}
	maxHealth := b.health.MaxHealth()
	native["Attributes"] = encodeNativeMobAttributes(readNativeMobAttributes(d.NativeNBT), []nativeMobAttr{
		{Name: "minecraft:health", Base: maxHealth, Current: b.health.Health(), DefaultMax: maxHealth, Max: maxHealth},
		{Name: "minecraft:movement", Base: b.movementSpeed, Current: b.movementSpeed, DefaultMax: b.movementSpeed, Max: b.movementSpeed},
		{Name: "minecraft:horse.jump_strength", Base: b.jumpStrength, Current: b.jumpStrength, DefaultMax: 2, Max: 2},
	})
	equipment := readNativeMobEquipment(d.NativeNBT)
	if body := b.bodyItem(); !body.Empty() {
		equipment.Armor = []nativeMobItem{nativeMobItemFromStack(body)}
	} else if equipment.Armor != nil {
		equipment.Armor = []nativeMobItem{}
	}
	if b.chested {
		equipment.ChestItems = make([]nativeMobItem, len(b.chestItems))
		for i, s := range b.chestItems {
			slot := int32(i)
			entry := nativeMobItemFromStack(s)
			entry.Slot = &slot
			equipment.ChestItems[i] = entry
		}
	}
	for k, v := range encodeNativeMobEquipment(equipment) {
		native[k] = v
	}

	// Older saves write the full set of keys for every species. Start with
	// those defaults, then let the family supply the values it owns.
	state := b.breeding.encodeNBT(map[string]any{
		"Tame": b.tamed, "Saddled": b.saddled, "ChestedHorse": b.chested,
		"Variant": int32(b.variant), "Age": int32(b.ageTicks), "Health": float32(b.health.Health()),
		"JumpStrength": b.jumpStrength, "Temper": int32(b.temper), "Bred": b.bred, "EatingHaystack": b.eating,
		"Strength": int32(1), "Sitting": false, "LastPoseTick": int64(0), "DashCooldown": int32(0),
		"SkeletonTrap": false, "SkeletonTrapTime": int32(0),
	})
	family.writeMountState(state)
	if b.owner != "" {
		state["Owner"] = uuidIntArray(b.owner)
	}
	return mergeNativeMobExtraState(mergeNativeMobNBT(d.NativeNBT, native), state)
}

func mountStackFromNative(items []nativeMobItem) item.Stack {
	for _, v := range items {
		if v.Name != "" && v.Count > 0 {
			if s := item.ReadNBT(v.Raw); !s.Empty() {
				return s
			}
		}
	}
	return item.Stack{}
}

func mountStacksFromNative(items []nativeMobItem, maxLen int) []item.Stack {
	if maxLen < 0 {
		maxLen = 0
	}
	if len(items) > maxLen {
		items = items[:maxLen]
	}
	out := make([]item.Stack, len(items))
	for i, v := range items {
		if v.Name != "" && v.Count > 0 {
			out[i] = item.ReadNBT(v.Raw)
		}
	}
	return out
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

// dropCustomDeathLoot drops the saddle and body armour or carpet, which the
// player equipped and Java therefore always drops.
func (m *Mount) dropCustomDeathLoot(bool, int) {
	b := m.b()
	saddled, armor := b.saddled, b.bodyItem()
	b.saddled = false
	b.setBodyItem(item.Stack{})
	if b.gearInv != nil {
		b.gearInv.Clear()
	}
	if saddled {
		dropMobEquipment(m.tx, m, item.NewStack(item.Saddle{}, 1), 2, false, 0)
	}
	dropMobEquipment(m.tx, m, armor, 2, false, 0)
}

// dropEquipment ports AbstractChestedHorse.dropEquipment: the chest and its
// contents drop.
func (m *Mount) dropEquipment() {
	b := m.b()
	if !b.chested {
		return
	}
	b.chested = false
	var items []item.Stack
	if b.chestInv != nil {
		items = b.chestInv.Clear()
	} else {
		items = append([]item.Stack(nil), b.chestItems...)
		clear(b.chestItems)
	}
	for _, stack := range items {
		if !stack.Empty() {
			m.tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: m.Position()}, stack))
		}
	}
	m.tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: m.Position()}, item.NewStack(block.Chest{}, 1)))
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

// mountSpawnGroup is the SpawnGroupData of horses and llamas: the colour the
// group shares and AgeableMobGroupData's group size.
type mountSpawnGroup struct {
	species       *mountType
	variant, size int
}

// FinalizeSpawn ports finalizeSpawn of the horse species.
func (m *Mount) FinalizeSpawn(reason string, random *vanilla.Random) {
	if random == nil {
		return
	}
	b := m.b()
	group := m.H().SpawnGroup()
	data, grouped := mountSpawnGroup{}, false
	if group != nil {
		data, grouped = group.Data.(mountSpawnGroup)
		grouped = grouped && data.species == b.species
	}
	babyChance, babies := m.mountData().finalizeMount(m, reason, random, &data, grouped)
	b.health.AddHealth(b.health.MaxHealth())
	// AgeableMob.finalizeSpawn: in a spawn group every mount but the first
	// may be a foal.
	if group != nil {
		if babies && data.size > 0 && random.NextFloat() <= babyChance {
			b.ageTicks = babyStartAge
		}
		data.species = b.species
		data.size++
		group.Data = data
	}
}
