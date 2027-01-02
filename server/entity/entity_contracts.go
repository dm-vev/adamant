package entity

import (
	"math"
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/potion"
	"github.com/dm-vev/adamant/server/world"
)

// mutableItemStack lets a hopper leave a partial stack on the same item
// entity, including the update that tells viewers its new count.
type mutableItemStack interface {
	Item() item.Stack
	setCount(e *Ent, count int, tx *world.Tx)
}

// fixedDamageProjectileConfig builds a projectile whose impact damage
// is independent of its speed.
type fixedDamageProjectileConfig interface {
	newWithFixedDamage() *ProjectileBehaviour
}

// cloudConfig supplies the entity type matching the cloud behaviour so
// callers can specify the effects without knowing the registered type.
type cloudConfig interface {
	world.EntityConfig
	cloudType() world.EntityType
}

func newCloud(opts world.EntitySpawnOpts, conf cloudConfig) *world.EntityHandle {
	return opts.New(conf.cloudType(), conf)
}

// newLingeringCloud returns the cloud ThrownLingeringPotion.onHitAsPotion
// leaves: radius 3 shrinking by 0.5 a use and 3/600 a tick for 600 ticks
// after a wait of 10, a quarter of the potion's durations, effects again
// after AreaEffectCloud's reapplication delay of 20 ticks.
func newLingeringCloud(opts world.EntitySpawnOpts, p potion.Potion, owner *world.EntityHandle) *world.EntityHandle {
	return newCloud(opts, AreaEffectCloudBehaviourConfig{
		Potion:             p,
		Radius:             3,
		RadiusUseGrowth:    -0.5,
		RadiusTickGrowth:   -3.0 / 600,
		Duration:           30 * time.Second,
		ReapplicationDelay: time.Second,
		WaitTime:           time.Second / 2,
		DurationScale:      0.25,
		Owner:              owner,
	})
}

// forEachPatternOrientation visits all 24 rotations of a block pattern in
// face order, stopping at the first match. The right axis is forward × up.
func forEachPatternOrientation(visit func(right, up, forward cube.Pos) bool) bool {
	for _, forwardFace := range cube.Faces() {
		forward := cube.Pos{}.Side(forwardFace)
		for _, upFace := range cube.Faces() {
			if upFace == forwardFace || upFace == forwardFace.Opposite() {
				continue
			}
			up := cube.Pos{}.Side(upFace)
			if visit(patternCross(forward, up), up, forward) {
				return true
			}
		}
	}
	return false
}

func patternCross(a, b cube.Pos) cube.Pos {
	return cube.Pos{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}

func scalePos(pos cube.Pos, n int) cube.Pos { return cube.Pos{pos[0] * n, pos[1] * n, pos[2] * n} }

// baseBehaviour provides shared runtime state for Ent behaviours.
type baseBehaviour struct {
	portalTravel *PortalTravelComputer
}

// newBaseBehaviour gives each behaviour its own portal travel state.
func newBaseBehaviour() baseBehaviour {
	return baseBehaviour{portalTravel: NewPortalTravelComputer()}
}

// PortalTravelComputer returns the portal travel state for a behaviour.
func (b *baseBehaviour) PortalTravelComputer() *PortalTravelComputer {
	if b.portalTravel == nil {
		b.portalTravel = NewPortalTravelComputer()
	}
	return b.portalTravel
}

// passiveBehaviourConfig controls movement and timed expiry for non-living entities.
type passiveBehaviourConfig struct {
	// Gravity is the amount of Y velocity subtracted every tick.
	Gravity float64
	// Drag is used to reduce all axes of the velocity every tick. Velocity is
	// multiplied with (1-Drag) every tick.
	Drag float64
	// ExistenceDuration is the duration that an entity with this behaviour
	// should last. Once this time expires, the entity is closed. If
	// ExistenceDuration is 0, the entity will never expire automatically.
	ExistenceDuration time.Duration
	// Expire is called when the entity expires due to its age reaching the
	// ExistenceDuration.
	Expire func(e *Ent, tx *world.Tx)
	// Tick is called for every tick that the entity is alive. Tick is called
	// after the entity moves on a tick.
	Tick func(e *Ent, tx *world.Tx)
	// Move, if set, moves the entity over a tick in place of the Gravity and
	// Drag. It may use mc to collide with blocks.
	Move func(e *Ent, tx *world.Tx, mc *MovementComputer) *Movement
}

func (conf passiveBehaviourConfig) Apply(data *world.EntityData) {
	data.Data = conf.New()
}

// New creates a passiveBehaviour using the parameters in conf.
func (conf passiveBehaviourConfig) New() *passiveBehaviour {
	if conf.ExistenceDuration == 0 {
		conf.ExistenceDuration = math.MaxInt64
	}
	return &passiveBehaviour{
		baseBehaviour: newBaseBehaviour(),
		conf:          conf,
		fuse:          conf.ExistenceDuration,
		mc: &MovementComputer{
			Gravity:           conf.Gravity,
			Drag:              conf.Drag,
			DragBeforeGravity: true,
		},
	}
}

// passiveBehaviour implements Behaviour for entities that act passively. This
// means that they can move, but only under influence of the environment, which
// includes, for example, falling, and flowing water.
type passiveBehaviour struct {
	baseBehaviour

	conf passiveBehaviourConfig
	mc   *MovementComputer

	close        bool
	fallDistance float64
	fuse         time.Duration
}

// Explode adds velocity to a passive entity to blast it away from the
// explosion's source.
func (p *passiveBehaviour) Explode(e *Ent, src world.ExplosionSource, impact float64) {
	e.data.Vel = e.data.Vel.Add(ExplosionImpulse(e, src, impact))
}

// Fuse returns the leftover time until passiveBehaviourConfig.Expire is called,
// or -1 if this function is not set.
func (p *passiveBehaviour) Fuse() time.Duration {
	if p.conf.Expire != nil {
		return p.fuse
	}
	return -1
}

// Tick implements the behaviour for a passive entity. It performs movement and
// updates its state.
func (p *passiveBehaviour) Tick(e *Ent, tx *world.Tx) *Movement {
	if p.close {
		_ = e.CloseIn(tx)
		return nil
	}

	var m *Movement
	if p.conf.Move != nil {
		m = p.conf.Move(e, tx, p.mc)
	} else {
		m = p.mc.TickMovement(e, e.data.Pos, e.data.Vel, e.data.Rot, e.data.Rot, tx)
	}
	e.data.Pos, e.data.Vel = m.pos, m.vel
	p.fallDistance = math.Max(p.fallDistance-m.dpos[1], 0)

	p.fuse = p.conf.ExistenceDuration - e.Age()

	if p.conf.Tick != nil {
		p.conf.Tick(e, tx)
	}

	if p.Fuse()%(time.Second/4) == 0 {
		world.BroadcastEntityState(tx, e)
	}

	if e.Age() > p.conf.ExistenceDuration {
		p.close = true
		if p.conf.Expire != nil {
			p.conf.Expire(e, tx)
		}
	}
	return m
}

// A saddleWearer exposes the eligibility checks used by its behaviour
// when a dispenser offers a saddle or body armour.
type saddleWearer interface {
	world.Entity
	Behaviour() Behaviour
	Age() int
	Dead() bool
	Saddled() bool
}

type groundItem interface {
	Item() item.Stack
	pickupReady() bool
}

// readyGroundItem checks the exact zero delay used by foxes, pandas and dolphins.
// pickableItem also permits negative delays and rejects empty stacks.
func readyGroundItem(e world.Entity) (groundItem, bool) {
	i, ok := e.(*Ent)
	if !ok || i.H().Type() != ItemType {
		return nil, false
	}
	b, ok := i.Behaviour().(groundItem)
	return b, ok && b.pickupReady()
}

// oceanBase shares living state and its save format between nautili,
// guardians and drowned. Structure and dispenser equipment is allocated
// on first use, even for mobs that spawn without gear.
type oceanBase struct {
	ai                                                      MobAI
	health                                                  *HealthManager
	effects                                                 *EffectManager
	gear                                                    *[equipmentSlots]item.Stack
	dropChances                                             map[string]float64
	speed, followRange, knockbackResistance                 float64
	age, air                                                int
	dead, fromBucket, leftHanded, canPickupLoot, baby, warm bool
}

type oceanMob struct {
	*Ent
	state *oceanBase
}

func mobBBox(width, height float64) cube.BBox {
	return cube.Box(-width/2, 0, -width/2, width/2, height, width/2)
}

type oceanAttributes struct {
	Health, MaxHealth, Speed, FollowRange, KnockbackResistance float64
	healthSet                                                  bool
}

func (c *oceanAttributes) setAttribute(name string, base, current float64) {
	switch name {
	case "minecraft:health":
		c.MaxHealth = base
		if !c.healthSet {
			c.Health, c.healthSet = current, true
		}
	case "minecraft:max_health", "minecraft:generic.max_health":
		c.MaxHealth = current
	case "minecraft:movement", "minecraft:movement_speed", "minecraft:generic.movement_speed":
		c.Speed = current
	case "minecraft:follow_range", "minecraft:generic.follow_range":
		c.FollowRange = current
	case "minecraft:knockback_resistance", "minecraft:generic.knockback_resistance":
		c.KnockbackResistance = current
	}
}

func (b *oceanBase) init(m map[string]any, maxHealth, speed, followRange float64) {
	var c oceanAttributes
	if _, ok := m["Health"]; ok {
		c.Health = float64(nbtconv.Float32(m, "Health"))
		c.healthSet = true
	}
	if _, ok := m["MaxHealth"]; ok {
		c.MaxHealth = float64(nbtconv.Float32(m, "MaxHealth"))
	}
	for _, attr := range readNativeMobAttributes(m) {
		c.setAttribute(attr.Name, attr.Base, attr.Current)
	}
	attributes, _ := m["attributes"].([]any)
	for _, value := range attributes {
		raw, ok := value.(map[string]any)
		if !ok {
			continue
		}
		name, _ := raw["id"].(string)
		base := oceanNumber(raw["base"])
		current := oceanAttributeValue(base, raw["modifiers"])
		c.setAttribute(name, base, current)
	}

	if c.MaxHealth <= 0 {
		c.MaxHealth = maxHealth
	}
	// LivingEntity.getMaxHealth exposes the double attribute as a float.
	maxHealth = float64(float32(c.MaxHealth))
	if !c.healthSet {
		c.Health = maxHealth
	}
	if c.Speed <= 0 {
		c.Speed = speed
	}
	if c.FollowRange <= 0 {
		c.FollowRange = followRange
	}
	b.health, b.effects = NewHealthManager(c.Health, maxHealth), NewEffectManager()
	b.speed, b.followRange, b.knockbackResistance = c.Speed, c.FollowRange, c.KnockbackResistance
	if m == nil {
		b.air = 300
		return
	}
	b.fromBucket = oceanBool(m, "FromBucket")
	b.canPickupLoot = oceanBool(m, "CanPickUpLoot")
	b.baby = oceanBool(m, "IsBaby")
	b.leftHanded = oceanBool(m, "LeftHanded")
	b.age = int(nbtconv.Int32(m, "Age"))
	b.air = int(nbtconv.Int16(m, "Air"))

	if b.air == 0 {
		b.air = 300
	}
	variant, _ := m["variant"].(string)
	b.warm = oceanVariant(variant) == "warm"
	b.decodeEquipment(m)
}

func (b *oceanBase) decodeEquipment(m map[string]any) {
	if equipment, ok := m["equipment"].(map[string]any); ok {
		for slot, name := range equipmentSlotNames {
			b.setStack(slot, decodeOceanStack(equipment, name))
		}
	}
	native := readNativeMobEquipment(m)
	// A native list takes precedence over a Java slot even when it is empty.
	load := func(slot int, list []nativeMobItem, i int) {
		var stack item.Stack
		if i < len(list) {
			stack = item.ReadNBT(list[i].Raw)
		}
		b.setStack(slot, stack)
	}
	if _, ok := m["Mainhand"]; ok {
		load(slotMainhand, native.Mainhand, 0)
	}
	if _, ok := m["Offhand"]; ok {
		load(slotOffhand, native.Offhand, 0)
	}
	if _, ok := m["Armor"]; ok {
		for i := range 4 {
			load(slotHead-i, native.Armor, i)
		}
	}
	if chances, ok := m["drop_chances"].(map[string]any); ok {
		b.dropChances = make(map[string]float64, len(chances))
		for slot, raw := range chances {
			if value, ok := oceanFloat(raw); ok {
				b.dropChances[slot] = value
			}
		}
	}
}

func (b *oceanBase) encodeNBT(d *world.EntityData, m map[string]any) map[string]any {
	m["Health"], m["MaxHealth"], m["Air"] = float32(b.health.Health()), float32(b.health.MaxHealth()), int16(b.air)
	if b.fromBucket {
		m["FromBucket"] = byte(1)
	}
	m["LeftHanded"] = boolByte(b.leftHanded)
	if len(b.dropChances) != 0 {
		chances := make(map[string]any, len(b.dropChances))
		for k, v := range b.dropChances {
			chances[k] = float32(v)
		}
		m["drop_chances"] = chances
	}
	// Saving an actor is a native Bedrock operation, not a Java item export.
	// Native map UUIDs need no fabricated Java map ID to survive this path.
	equipment := readNativeMobEquipment(d.NativeNBT)
	equipment.Mainhand = []nativeMobItem{nativeMobItemFromStack(b.stack(slotMainhand))}
	equipment.Offhand = []nativeMobItem{nativeMobItemFromStack(b.stack(slotOffhand))}
	if len(equipment.Armor) < 4 {
		armor := make([]nativeMobItem, 4)
		copy(armor, equipment.Armor)
		equipment.Armor = armor
	}

	for i := range 4 {
		equipment.Armor[i] = nativeMobItemFromStack(b.stack(slotHead - i))
	}
	encoded := mergeNativeMobNBT(d.NativeNBT, m)
	for key, value := range encodeNativeMobEquipment(equipment) {
		encoded[key] = value
	}
	delete(encoded, "HandItems")
	if oldEquipment, ok := encoded["equipment"].(map[string]any); ok {
		for _, slot := range [...]string{"mainhand", "offhand", "head", "body", "saddle", "minecraft:mainhand", "minecraft:offhand", "minecraft:head", "minecraft:body", "minecraft:saddle"} {
			delete(oldEquipment, slot)
		}
		if len(oldEquipment) == 0 {
			delete(encoded, "equipment")
		}
	}
	return encoded
}

func decodeOceanStack(equipment map[string]any, slot string) item.Stack {
	raw, ok := equipment[slot].(map[string]any)
	if !ok {
		raw, ok = equipment["minecraft:"+slot].(map[string]any)
	}
	if !ok {
		return item.Stack{}
	}
	stack, _ := item.StackFromStructureNBT(raw)
	return stack
}

func oceanBool(data map[string]any, key string) bool {
	switch value := data[key].(type) {
	case bool:
		return value
	case byte:
		return value == 1
	default:
		return nbtconv.Bool(data, key)
	}
}

func oceanAttributeValue(base float64, raw any) float64 {
	modifiers, ok := raw.([]any)
	if !ok {
		return base
	}
	add, multipliedBase, multipliedTotal := 0.0, 0.0, 1.0
	for _, value := range modifiers {
		modifier, ok := value.(map[string]any)
		if !ok {
			continue
		}
		amount := oceanNumber(modifier["amount"])
		switch modifier["operation"] {
		case "add_value":
			add += amount
		case "add_multiplied_base":
			multipliedBase += amount
		case "add_multiplied_total":
			multipliedTotal *= 1 + amount
		}
	}
	base += add
	return (base + base*multipliedBase) * multipliedTotal
}

func (b *oceanBase) stack(slot int) item.Stack {
	if b.gear == nil {
		return item.Stack{}
	}
	return b.gear[slot]
}

func (b *oceanBase) setStack(slot int, s item.Stack) {
	if b.gear != nil || !s.Empty() {
		*b.equipment(slot) = s
	}
}

func (b *oceanBase) equipment(slot int) *item.Stack {
	if b.gear == nil {
		b.gear = new([equipmentSlots]item.Stack)
	}
	return &b.gear[slot]
}

func (b *oceanBase) dropChance(slot int) float32 {
	if chance, ok := b.dropChances[equipmentSlotNames[slot]]; ok {
		return float32(chance)
	}
	return defaultDropChance
}

func (b *oceanBase) setDropChance(slot int, chance float32) {
	if b.dropChances == nil {
		b.dropChances = make(map[string]float64)
	}
	b.dropChances[equipmentSlotNames[slot]] = float64(chance)
}

func (b *oceanBase) canPickUpLoot() bool { return b.canPickupLoot }

func (b *oceanBase) setCanPickUpLoot(v bool) { b.canPickupLoot = v }

func (b *oceanBase) effectManager() *EffectManager { return b.effects }

func (b *oceanBase) mobAI() *MobAI { return &b.ai }

func (*oceanBase) keepsOwnAirSupply() {}

// meleeAttack applies the mob's weapon bonus and knockback on a successful hit.
func (b *oceanBase) meleeAttack(m *Mob, target world.Entity, damage float64) bool {
	l, ok := target.(Living)
	if !ok {
		return false
	}
	if w, ok := b.stack(slotMainhand).Item().(item.Weapon); ok {
		damage += w.AttackDamage() - 1
	}
	if _, hurt := l.Hurt(damage, AttackDamageSource{Attacker: m.Self}); !hurt {
		return false
	}
	l.KnockBack(m.data.Pos, .4, .4)

	return true
}

func oceanVariant(variant string) string {
	switch variant {
	case "warm", "minecraft:warm":
		return "warm"
	default:
		return "temperate"
	}
}

type deflectableProjectile interface {
	resetProjectileOwner(*world.EntityHandle)
}

// boxCollides reports if box overlaps a collision box of a block, as
// Level.noCollision reports the opposite.
func boxCollides(tx *world.Tx, box cube.BBox) bool {
	var stackBoxes [16]cube.BBox
	for _, b := range blockBBoxsAround(tx, box, stackBoxes[:0]) {
		if b.IntersectsWith(box) {
			return true
		}
	}
	return false
}

// mobAIOf looks up the behaviour without binding a Mob to the entity.
func mobAIOf(e world.Entity) (*MobAI, *Ent) {
	if holder, ok := e.(interface{ mobAI() (*MobAI, *Ent) }); ok {
		return holder.mobAI()
	}
	return nil, nil
}

// mobOf returns the mob of an entity with a MobAI.
func mobOf(e world.Entity) (*Mob, bool) {
	ai, ent := mobAIOf(e)
	if ai == nil {
		return nil, false
	}
	return ai.Mob(ent, e), true
}
