package entity

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

// oceanBase contains the living attributes, AI and equipment common to ocean
// mobs. The six equipment slots are allocated on first use. Even a guardian
// can have equipment supplied by a structure or a dispenser.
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

func (b *oceanBase) walkTargetValue(m *Mob, pos cube.Pos) float64 { return monsterWalkTarget(m, pos) }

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

func (m *oceanMob) Health() float64 { return m.state.health.Health() }

func (m *oceanMob) MaxHealth() float64 { return m.state.health.MaxHealth() }

func (m *oceanMob) SetMaxHealth(h float64) { m.state.health.SetMaxHealth(h) }

func (m *oceanMob) Dead() bool { return m.state.dead || m.Health() <= 0 }

func (m *oceanMob) Hurt(d float64, src world.DamageSource) (float64, bool) {
	b := m.state
	if m.Dead() || d < 0 || (src.Fire() && m.hasEffect(effect.FireResistance)) {
		return 0, false
	}
	if g, ok := m.Behaviour().(interface {
		guardianThorns(world.Entity, world.DamageSource)
	}); ok {
		g.guardianThorns(m, src)
	}
	d, ok := b.ai.DamageCooldown(m.tx, d)
	if !ok {
		return 0, false
	}
	d = damageAfterBodyArmour(d, src, m.BodyArmor())
	if res, ok := b.effects.Effect(effect.Resistance); ok {
		d *= effect.Resistance.Multiplier(src, res.Level())
	}
	b.health.AddHealth(-d)
	b.ai.Hurt(src)
	m.viewAction(HurtAction{})
	onMobHurt(m.tx, m)
	if m.Dead() {
		m.die(src)
	}
	return d, true
}

func (m *oceanMob) Heal(h float64, _ world.HealingSource) float64 {
	if m.Dead() || h <= 0 {
		return 0
	}
	old := m.Health()
	m.state.health.AddHealth(h)
	return m.Health() - old
}

func (m *oceanMob) KnockBack(src mgl64.Vec3, force, height float64) {
	knockBackResisted(m, src, force, height, m.state.knockbackResistance)
}

func (m *oceanMob) AddEffect(e effect.Effect) {
	if e.Type() == effect.Poison && m.nautilusState() != nil {
		return
	}
	m.state.effects.Add(e, m)
}

func (m *oceanMob) RemoveEffect(t effect.Type) { m.state.effects.Remove(t, m) }

func (m *oceanMob) Effects() []effect.Effect { return m.state.effects.Effects() }

func (m *oceanMob) Speed() float64 { return m.state.speed }

func (m *oceanMob) SetSpeed(v float64) { m.state.speed = v }

func (m *oceanMob) FollowRange() float64 { return m.state.followRange }

func (m *oceanMob) KnockbackResistance() float64 { return m.state.knockbackResistance }

func (m *oceanMob) hasEffect(t effect.Type) bool { _, ok := m.state.effects.Effect(t); return ok }

func (m *oceanMob) viewAction(a world.EntityAction) {
	world.BroadcastEntityAction(m.tx, m, a)
}

func (m *oceanMob) die(src world.DamageSource) {
	b := m.state
	if b.dead {
		return
	}
	b.dead = true
	m.viewAction(DeathAction{})
	dropAllDeathLoot(m.tx, m, src)
	_ = m.CloseIn(m.tx)
}

func (m *oceanMob) dropCustomDeathLoot(killedByPlayer bool, looting int) {
	if m.state.gear != nil {
		dropEquipmentOnDeath(m.tx, m, m.state, killedByPlayer, looting)
	}
	if b := m.nautilusState(); b != nil {
		m.dropEquipment("body", m.BodyArmor(), killedByPlayer, looting)
		if b.saddle {
			m.dropEquipment("saddle", item.NewStack(item.Saddle{}, 1), killedByPlayer, looting)
		}
	}
}

// experienceEquipment counts worn items eligible for an experience reward.
func (m *oceanMob) experienceEquipment() int {
	n := 0
	if b := m.state; b.gear != nil {
		for slot := range equipmentSlots {
			if !b.gear[slot].Empty() && b.dropChance(slot) <= 1 {
				n++
			}
		}
	}
	return n
}

func (m *oceanMob) BreathesUnderwater() bool { return true }

func (m *oceanMob) Age() int { return m.state.age }

func (m *oceanMob) SetAge(age int) { m.state.age = age }

func (m *oceanMob) Baby() bool { b := m.state; return b.baby || b.age < 0 }

func (m *oceanMob) AirSupply() int { return m.state.air }

func (m *oceanMob) SetAirSupply(v int) { m.state.air = v }

func (m *oceanMob) HeldItems() (item.Stack, item.Stack) {
	return m.state.stack(slotMainhand), m.state.stack(slotOffhand)
}

func (m *oceanMob) SetHeldItems(main, off item.Stack) {
	m.state.setStack(slotMainhand, main)
	m.state.setStack(slotOffhand, off)
	viewEquipment(m.tx, m)
}

func (m *oceanMob) EquipmentArmour() (item.Stack, item.Stack, item.Stack, item.Stack) {
	b := m.state
	return b.stack(slotHead), b.stack(slotChest), b.stack(slotLegs), b.stack(slotFeet)
}

func (m *oceanMob) CanBeHitByPiercingWeapon(attacker world.Entity) bool {
	return !m.Dead() && attacker != nil && attacker.H() != m.H()
}

func oceanVariant(variant string) string {
	switch variant {
	case "warm", "minecraft:warm":
		return "warm"
	default:
		return "temperate"
	}
}

func (m *oceanMob) Variant() string {
	if m.state.warm {
		return "warm"
	}
	return "temperate"
}

func (m *oceanMob) SetVariant(variant string) { m.state.warm = oceanVariant(variant) == "warm" }

// Preserve the public methods previously promoted on all ocean mobs. Only
// guardians have an active beam and only nautili can be saddled or ridden.
func (*oceanMob) FinalizeSpawn(string, *vanilla.Random) {}

func (*oceanMob) Moving() bool { return false }

func (*oceanMob) BeamTargetHandle() *world.EntityHandle { return nil }

func (*oceanMob) BeamTarget() world.Entity { return nil }

func (*oceanMob) BeamTicks() int { return 0 }

func (m *oceanMob) ArmorShearingSound() world.Sound {
	return sound.Custom{Name: "item.armor.unequip_nautilus", Volume: 1, Pitch: 1}
}

func (m *oceanMob) Dismount(tx *world.Tx, passenger world.Entity) {
	if passenger == nil {
		return
	}
	if b := m.nautilusState(); b != nil && b.rider == passenger.H() {
		b.rider = nil
	}
	if r, ok := passenger.(Rider); ok && r.Riding() == m.H() {
		r.SetRiding(nil)
		m.viewLink(tx, passenger.H(), false)
	}
}

func (m *oceanMob) viewLink(tx *world.Tx, rider *world.EntityHandle, mounted bool) {
	viewers := tx.Viewers(m.Position())
	for _, v := range viewers {
		if lv, ok := v.(interface {
			ViewEntityLinkType(*world.EntityHandle, *world.EntityHandle, LinkType, bool)
		}); ok {
			lv.ViewEntityLinkType(m.H(), rider, LinkRider, mounted)
		}
	}
	tx.ReleaseViewers(viewers)
}

func (m *oceanMob) Tame(user world.Entity) {
	b := m.state
	if n := m.nautilusState(); n != nil {
		n.tamed = true
	}
	b.health.SetMaxHealth(30)
	tx := m.tx
	tx.PlaySound(m.Position(), sound.Custom{Name: "entity.nautilus.eat", Volume: 1, Pitch: 1})
}

var _ Living = (*oceanMob)(nil)
var _ PiercingWeaponTarget = (*oceanMob)(nil)
