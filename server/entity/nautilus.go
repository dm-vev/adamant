package entity

import (
	"math"
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

var (
	entityNautilusType       nautilusType
	entityZombieNautilusType zombieNautilusType
)

type nautilusType struct{}
type zombieNautilusType struct{}

type nautilusConfig struct{ zombie, tamed bool }

func (c nautilusConfig) Apply(d *world.EntityData) {
	b := newNautilusBehaviour(nil, c.zombie)
	b.tamed = c.tamed
	d.Data = b
}

func NewNautilus(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(entityNautilusType, nautilusConfig{})
}

func NewZombieNautilus(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(entityZombieNautilusType, nautilusConfig{zombie: true})
}

func (nautilusType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	if d.Data == nil {
		nautilusConfig{}.Apply(d)
	}
	return &nautilus{d.Data.(*nautilusBehaviour).mob(&Ent{tx: tx, handle: h, data: d})}
}

func (zombieNautilusType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	if d.Data == nil {
		nautilusConfig{zombie: true}.Apply(d)
	}
	return &ZombieNautilus{d.Data.(*nautilusBehaviour).mob(&Ent{tx: tx, handle: h, data: d})}
}

func (nautilusType) EncodeEntity() string { return "minecraft:nautilus" }

func (zombieNautilusType) EncodeEntity() string { return "minecraft:zombie_nautilus" }

func (nautilusType) BBox(e world.Entity) cube.BBox {
	if m, ok := e.(*nautilus); ok && m.Age() < 0 {
		return mobBBox(.7, .5)
	}
	return mobBBox(1.4, 1.0)
}

func (zombieNautilusType) BBox(e world.Entity) cube.BBox {
	return mobBBox(1.4, 1.0)
}

func (nautilusType) DecodeNBT(m map[string]any, d *world.EntityData) {
	d.Data = newNautilusBehaviour(m, false)
}

func (zombieNautilusType) DecodeNBT(m map[string]any, d *world.EntityData) {
	d.Data = newNautilusBehaviour(m, true)
}

func (nautilusType) EncodeNBT(d *world.EntityData) map[string]any {
	b := d.Data.(*nautilusBehaviour)
	m := map[string]any{"Age": int32(b.age), "Tame": boolByte(b.tamed)}
	if b.zombie {
		variant := "minecraft:temperate"
		if b.warm {
			variant = "minecraft:warm"
		}
		m["variant"] = variant
	}
	encoded := b.encodeNBT(d, m)
	saddle, armor := item.Stack{}, item.Stack{}
	if b.saddle {
		saddle = item.NewStack(item.Saddle{}, 1)
	}
	if b.bodyArmorMaterial >= 0 {
		armor = item.NewStack(item.NautilusArmor{Material: item.NautilusArmorMaterial(b.bodyArmorMaterial)}, 1)
	}
	encoded["Saddle"], encoded["BodyArmor"] = item.WriteNBT(saddle), item.WriteNBT(armor)
	return encoded
}

func (zombieNautilusType) EncodeNBT(d *world.EntityData) map[string]any {
	return entityNautilusType.EncodeNBT(d)
}

type nautilus struct{ *oceanMob }
type ZombieNautilus struct{ *oceanMob }

func (m *nautilus) b() *nautilusBehaviour { return m.nautilusState() }

func (m *nautilus) writeEggOffspringNBT(data map[string]any) {
	if m.b().tamed {
		data["Tame"] = byte(1)
	}
}

// The public wrappers share their original method set. Only nautili have
// mount state, so the other mobs cannot be mounted, steered or equipped.
func (m *oceanMob) nautilusState() *nautilusBehaviour {
	b, _ := m.Behaviour().(*nautilusBehaviour)
	return b
}

type nautilusBehaviour struct {
	oceanBase
	mc                                       *MovementComputer
	rider                                    *world.EntityHandle
	nextRiderRestore                         int64
	vehicleStrafe, vehicleForward            float64
	swim                                     mgl64.Vec3
	nextWander, attackCooldown, dashCooldown int
	bodyArmorMaterial                        int
	zombie, tamed, saddle                    bool
}

func (b *nautilusBehaviour) mob(e *Ent) *oceanMob {
	return &oceanMob{e, &b.oceanBase}
}

func newNautilusBehaviour(m map[string]any, zombie bool) *nautilusBehaviour {
	b := &nautilusBehaviour{
		mc:     &MovementComputer{Gravity: .02, Drag: .04, DragBeforeGravity: true},
		zombie: zombie, tamed: oceanBool(m, "Tame"), nextWander: 1, bodyArmorMaterial: -1,
	}
	if zombie {
		b.init(m, 15, 1.1, 16)
	} else {
		b.init(m, 30, 1, 16)
	}
	if equipment, ok := m["equipment"].(map[string]any); ok {
		b.saddle = !decodeOceanStack(equipment, "saddle").Empty()
		b.readBodyArmor(decodeOceanStack(equipment, "body"))
	}
	if saddle, ok := m["Saddle"].(map[string]any); ok && !b.saddle {
		b.saddle = !item.ReadNBT(saddle).Empty()
	}
	if armor, ok := m["BodyArmor"].(map[string]any); ok && b.bodyArmorMaterial < 0 {
		b.readBodyArmor(item.ReadNBT(armor))
	}
	return b
}

func (b *nautilusBehaviour) readBodyArmor(stack item.Stack) {
	if armor, ok := stack.Item().(item.NautilusArmor); ok && !stack.Empty() {
		b.bodyArmorMaterial = int(armor.Material)
	}
}

func (m ZombieNautilus) FinalizeSpawn(reason string, random *vanilla.Random) {
	b := m.nautilusState()
	biome := m.tx.Biome(cube.PosFromVec3(m.Position()))
	b.warm = false
	for _, tag := range biome.Tags() {
		if tag == "spawns_coral_variant_zombie_nautilus" {
			b.warm = true
			break
		}
	}
	if biome.String() == "warm_ocean" {
		b.warm = true
	}
}

func (*nautilusBehaviour) pushedByFluid(*Mob) bool { return false }

func (b *nautilusBehaviour) Tick(e *Ent, tx *world.Tx) *Movement {
	b.age++
	if b.zombie && b.bodyArmorMaterial < 0 && sunBurnTick(e, tx) {
		// Mob.burnUndead: ZombieNautilus.sunProtectionSlot is its body,
		// shaded by nautilus armour.
		if e.OnFireDuration() < 8*time.Second {
			e.SetOnFire(8 * time.Second)
		}
	}

	_, inWater := tx.Liquid(cube.PosFromVec3(e.Position()))
	if inWater {
		b.mc.Gravity = .005
		b.mc.Drag = .04
	} else {
		b.mc.Gravity = .08
		b.mc.Drag = .02
	}
	if b.attackCooldown > 0 {
		b.attackCooldown--
	}
	if b.dashCooldown > 0 {
		b.dashCooldown--
	}
	self := e.living()
	if b.ai.checkDespawn(b.ai.Mob(e, self)) {
		return nil
	}
	if !b.zombie {
		if inWater {
			b.speed = .25
		} else {
			b.speed = .08
		}
	}
	mob := b.mob(e)
	b.air = oceanAir(b.air, inWater, mob)
	if b.tamed && b.saddle {
		if passenger := b.currentRider(e, tx); passenger != nil {
			yaw := passenger.Rotation()[0] * math.Pi / 180
			velocity := e.data.Vel
			velocity[0] += (-math.Sin(yaw)*b.vehicleForward + math.Cos(yaw)*b.vehicleStrafe) * .008
			velocity[2] += (math.Cos(yaw)*b.vehicleForward + math.Sin(yaw)*b.vehicleStrafe) * .008
			e.data.Vel = velocity
			return b.move(e, tx)
		}
	}
	target := world.Entity(nil)
	if b.zombie && !b.tamed && tx.World().Difficulty() != world.DifficultyPeaceful {
		target = oceanNearestTarget(tx, e.Position(), b.followRange)
	}
	if target != nil {
		if target.Position().Sub(e.Position()).Len() < 1.5 && b.attackCooldown == 0 {
			if l, ok := target.(Living); ok {
				l.Hurt(4, AttackDamageSource{Attacker: self})
			}
			b.attackCooldown = 20
		} else {
			b.swimToward(e, target.Position(), .04)
		}
	} else {
		b.wander(e, tx, .02)
	}
	return b.move(e, tx)
}

func (b *nautilusBehaviour) swimToward(e *Ent, p mgl64.Vec3, accel float64) {
	d := p.Sub(e.Position())
	_, inWater := e.tx.Liquid(cube.PosFromVec3(e.Position()))
	if !inWater {
		d[1] = 0
	}
	if d.Len() == 0 {
		return
	}
	d = d.Normalize()
	v := e.data.Vel
	v[0] += d[0] * accel
	v[1] += d[1] * accel
	v[2] += d[2] * accel
	limit := b.speed
	if v.Len() > limit {
		v = v.Normalize().Mul(limit)
	}
	e.data.Vel = v
	e.data.Rot[0] = math.Atan2(-d[0], d[2]) * 180 / math.Pi
	e.data.Rot[1] = -math.Atan2(d[1], math.Hypot(d[0], d[2])) * 180 / math.Pi
}

func oceanAir(air int, inWater bool, mob *oceanMob) int {
	if inWater {
		return 300
	}
	air--
	if air <= -20 {
		air = 0
		mob.Hurt(2, DrowningDamageSource{})
	}
	return air
}

func (b *nautilusBehaviour) wander(e *Ent, tx *world.Tx, accel float64) {
	if b.nextWander > 0 {
		b.nextWander--
	}
	if b.nextWander == 0 {
		seed := int64(e.Position()[0]*341873128712+e.Position()[1]*132897987541+e.Position()[2]*42317861) + int64(b.age)
		r := vanilla.NewXoroshiroRandom(seed)
		b.nextWander = 40 + int(r.NextInt(81))
		b.swim = mgl64.Vec3{float64(r.NextDouble())*2 - 1, float64(r.NextDouble()) - .5, float64(r.NextDouble())*2 - 1}
		if _, inWater := tx.Liquid(cube.PosFromVec3(e.Position())); !inWater {
			b.swim[1] = 0
		}
		if b.swim.Len() != 0 {
			b.swim = b.swim.Normalize()
		}
	}
	v := e.data.Vel
	v[0] += b.swim[0] * accel
	v[1] += b.swim[1] * accel
	v[2] += b.swim[2] * accel
	e.data.Vel = v
}

func (b *nautilusBehaviour) move(e *Ent, tx *world.Tx) *Movement {
	m := b.mc.TickMovement(e, e.data.Pos, e.data.Vel, e.data.Rot, e.data.Rot, tx)
	e.data.Pos, e.data.Vel, e.data.Rot = m.Position(), m.Velocity(), m.Rotation()
	return m
}

func oceanNearestTarget(tx *world.Tx, p mgl64.Vec3, r float64) world.Entity {
	var best world.Entity
	dist := r * r
	choose := func(e world.Entity) {
		if e == nil {
			return
		}
		l, ok := e.(Living)
		if !ok || l.Dead() {
			return
		}
		if gm, ok := e.(interface{ GameMode() world.GameMode }); ok && !gm.GameMode().AllowsTakingDamage() {
			return
		}
		d := e.Position().Sub(p).LenSqr()
		if d < dist {
			dist = d
			best = e
		}
	}
	for player := range tx.PlayersNear(p, r) {
		choose(player)
	}
	box := cube.Box(p[0]-r, p[1]-r, p[2]-r, p[0]+r, p[1]+r, p[2]+r)
	for candidate := range tx.EntitiesOfTypesWithin(box, axolotlTypes) {
		if _, ok := candidate.(*Axolotl); ok {
			choose(candidate)
		}
	}
	return best
}

// axolotlTypes holds the type of axolotls, which zombie nautili target.
var axolotlTypes = []string{axolotlType.EncodeEntity()}

func (m *oceanMob) dropChance(slot string) float32 {
	if chance, ok := m.state.dropChances[slot]; ok {
		return float32(chance)
	}
	return .085
}

func (m *oceanMob) dropEquipment(slot string, stack item.Stack, killedByPlayer bool, looting int) {
	dropMobEquipment(m.tx, m, stack, m.dropChance(slot), killedByPlayer, looting)
}

func (m *oceanMob) CanEquipBodyArmor(user world.Entity) bool {
	b := m.nautilusState()
	return b != nil && b.tamed && b.age >= 0 && b.bodyArmorMaterial < 0 && user != nil
}

func (m *oceanMob) BodyArmor() item.Stack {
	b := m.nautilusState()
	if b == nil || b.bodyArmorMaterial < 0 {
		return item.Stack{}
	}
	return item.NewStack(item.NautilusArmor{Material: item.NautilusArmorMaterial(b.bodyArmorMaterial)}, 1)
}

func (m *oceanMob) EquipBodyArmor(tx *world.Tx, user world.Entity, armor world.Item) bool {
	if !m.CanEquipBodyArmor(user) {
		return false
	}
	a, ok := armor.(item.NautilusArmor)
	if !ok {
		return false
	}
	m.nautilusState().bodyArmorMaterial = int(a.Material)
	tx.PlaySound(m.Position(), sound.Custom{Name: "item.armor.equip_nautilus", Volume: 1, Pitch: 1})
	return true
}

func (m *oceanMob) RemoveBodyArmor(tx *world.Tx) item.Stack {
	b := m.nautilusState()
	if b == nil || b.bodyArmorMaterial < 0 {
		return item.Stack{}
	}
	armor := m.BodyArmor()
	b.bodyArmorMaterial = -1
	return armor
}

func (m *oceanMob) CanShearBodyArmor(world.Entity) bool {
	return !m.hasPassenger(m.tx) && !m.BodyArmor().Empty()
}

// Mount seats passenger on a tamed, saddled nautilus.
func (m *oceanMob) Mount(tx *world.Tx, passenger world.Entity) bool {
	b := m.nautilusState()
	if b == nil || passenger == nil || !b.tamed || !b.saddle || m.hasPassenger(tx) {
		return false
	}
	r, ok := passenger.(Rider)
	if !ok || r.Riding() != nil {
		return false
	}
	b.rider, b.nextRiderRestore = passenger.H(), tx.CurrentTick()+20
	seatRider(r, m)
	m.viewLink(tx, passenger.H(), true)
	return true
}

// RiderSeat returns the seat of Bedrock's nautilus and zombie nautilus: a
// wild zombie nautilus seats its drowned further back.
func (m *oceanMob) RiderSeat(rider world.Entity) world.RiderSeat {
	pos := mgl64.Vec3{0, 0.925, 0}
	if b := m.nautilusState(); b != nil && b.zombie && !b.tamed {
		pos[2] = -0.2
	}
	return seat{pos: pos}.riderSeat(rider)
}

func (b *nautilusBehaviour) currentRider(e *Ent, tx *world.Tx) world.Entity {
	if b.rider != nil {
		if p, ok := b.rider.Entity(tx); ok {
			if r, ok := p.(Rider); ok && r.Riding() == e.H() {
				return p
			}
		}
		b.rider = nil
	}
	now := tx.CurrentTick()
	if now < b.nextRiderRestore && b.nextRiderRestore-now <= 20 {
		return nil
	}
	b.nextRiderRestore = now + 20
	for passenger := range tx.EntitiesWithin(cube.Box(-4, -4, -4, 4, 4, 4).Translate(e.Position())) {
		r, ok := passenger.(Rider)
		if !ok || r.Riding() != e.H() {
			continue
		}
		b.rider = passenger.H()
		return passenger
	}
	return nil
}

func (m *oceanMob) hasPassenger(tx *world.Tx) bool {
	b := m.nautilusState()
	return b != nil && b.currentRider(m.Ent, tx) != nil
}

func (m *oceanMob) Interact(tx *world.Tx, user item.User, ctx *item.UseContext) bool {
	b := m.nautilusState()
	if b == nil || b.age < 0 {
		return false
	}
	main, _ := user.HeldItems()
	if !main.Empty() {
		switch it := main.Item().(type) {
		case item.Saddle:
			if b.tamed && !b.saddle {
				b.saddle = true
				ctx.SubtractFromCount(1)
				tx.PlaySound(m.Position(), sound.Custom{Name: "item.nautilus_saddle_equip", Volume: 1, Pitch: 1})
				return true
			}
		case item.Shears:
			if m.shearSaddle(tx, user) {
				ctx.DamageItem(1)
				return true
			}
		case item.Cod:
			if !b.tamed && !it.Cooked {
				ctx.SubtractFromCount(1)
				r := vanilla.NewXoroshiroRandom(int64(m.Position()[0]*341873128712+m.Position()[2]*132897987541) + int64(b.age))
				if r.NextInt(3) == 0 {
					b.tamed = true
					b.health.SetMaxHealth(30)
				}
				tx.PlaySound(m.Position(), sound.Custom{Name: "entity.nautilus.eat", Volume: 1, Pitch: 1})
				return true
			}
		case item.Salmon:
			if !b.tamed && !it.Cooked {
				ctx.SubtractFromCount(1)
				r := vanilla.NewXoroshiroRandom(int64(m.Position()[0]*341873128712+m.Position()[2]*132897987541) + int64(b.age))
				if r.NextInt(3) == 0 {
					b.tamed = true
					b.health.SetMaxHealth(30)
				}
				tx.PlaySound(m.Position(), sound.Custom{Name: "entity.nautilus.eat", Volume: 1, Pitch: 1})
				return true
			}
		case item.Pufferfish:
			if !b.tamed {
				ctx.SubtractFromCount(1)
				r := vanilla.NewXoroshiroRandom(int64(m.Position()[0]*341873128712+m.Position()[2]*132897987541) + int64(b.age))
				if r.NextInt(3) == 0 {
					b.tamed = true
					b.health.SetMaxHealth(30)
				}
				tx.PlaySound(m.Position(), sound.Custom{Name: "entity.nautilus.eat", Volume: 1, Pitch: 1})
				return true
			}
		}
	}
	if s, ok := user.(interface{ Sneaking() bool }); ok && s.Sneaking() {
		return false
	}
	if b.tamed && b.saddle {
		if passenger, ok := user.(world.Entity); ok && m.Mount(tx, passenger) {
			return true
		}
	}
	return false
}

// shearSaddle shears the saddle off an unmounted nautilus when the player is not sneaking.
func (m *oceanMob) shearSaddle(tx *world.Tx, user item.User) bool {
	b := m.nautilusState()
	if !b.saddle || m.hasPassenger(tx) {
		return false
	}
	if s, ok := user.(interface{ Sneaking() bool }); ok && s.Sneaking() {
		return false
	}
	b.saddle = false
	var by world.Entity
	if e, ok := user.(world.Entity); ok {
		by = e
	}
	seat := m.Position().Add(mgl64.Vec3{0, .925, 0})
	tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: seat}, item.NewStack(item.Saddle{}, 1)))
	tx.PlaySound(m.Position(), sound.Event{Name: "unsaddle", Entity: m.H().Type().EncodeEntity()})
	tx.EmitGameEvent(world.GameEventShear, m.Position(), world.GameEventContext{Source: by})
	return true
}

func (m *oceanMob) ControlsVehicle(passenger world.Entity) bool {
	r, ok := passenger.(Rider)
	return m.Saddled() && ok && r.Riding() == m.H()
}

func (m *oceanMob) Saddled() bool { b := m.nautilusState(); return b != nil && b.saddle }

func (m *oceanMob) SetVehicleInput(strafe, forward float64) {
	b := m.nautilusState()
	if b == nil || !b.saddle || b.dashCooldown > 0 || math.IsNaN(strafe) || math.IsInf(strafe, 0) || math.IsNaN(forward) || math.IsInf(forward, 0) {
		return
	}
	b.vehicleStrafe = max(-1, min(1, strafe))
	b.vehicleForward = max(-1, min(1, forward))
}

func (m *oceanMob) Dash(tx *world.Tx, rider world.Entity) bool {
	b := m.nautilusState()
	r, ok := rider.(Rider)
	if b == nil || !ok || r.Riding() != m.H() || !b.saddle || b.dashCooldown > 0 || b.zombie {
		return false
	}
	look := rider.Rotation().Vec3()
	power := .3
	if _, inWater := tx.Liquid(cube.PosFromVec3(m.Position())); !inWater {
		power = .125
	}
	m.SetVelocity(m.Velocity().Add(look.Mul(power)))
	b.dashCooldown = 40
	return true
}

func (m *oceanMob) Dashing() bool { b := m.nautilusState(); return b != nil && b.dashCooldown > 35 }

func (m *nautilus) PassengerPosition(passenger world.Entity) mgl64.Vec3 {
	return m.Position().Add(mgl64.Vec3{0, float64(float32(1.1375)), 0}).Sub(vehicleAttachmentPoint(passenger))
}
func (m *ZombieNautilus) PassengerPosition(passenger world.Entity) mgl64.Vec3 {
	return m.Position().Add(mgl64.Vec3{0, float64(float32(1.1375)), 0}).Sub(vehicleAttachmentPoint(passenger))
}

var _ world.EntityType = nautilusType{}
var _ world.EntityType = zombieNautilusType{}
var _ BodyArmorable = (*nautilus)(nil)
var _ PassengerDismounter = (*nautilus)(nil)
var _ PiercingWeaponTarget = (*nautilus)(nil)
var _ VehicleInput = (*nautilus)(nil)
var _ VehicleController = (*nautilus)(nil)
var _ Interactable = (*nautilus)(nil)

func (b *nautilusBehaviour) equipFromDispenser(tx *world.Tx, e saddleWearer, stack item.Stack) bool {
	if !b.tamed || e.Age() < 0 || e.Dead() {
		return false
	}
	switch it := stack.Item().(type) {
	case item.Saddle:
		if e.Saddled() {
			return false
		}
		b.saddle = true
		playSaddleEquip(tx, e, "item.nautilus_saddle_equip")
		return true
	case item.NautilusArmor:
		// Both nautilus variants only require a non-nil user.
		// The dispenser handles stack consumption.
		wearer, ok := e.(BodyArmorable)
		return ok && wearer.EquipBodyArmor(tx, e, it)
	}
	return false
}
