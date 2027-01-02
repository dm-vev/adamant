package entity

import (
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

type hostileType struct {
	id                                   string
	width, height, health, speed, attack float64
}

// hostileBase contains only the living, equipment and AI state common to
// all three families. Each family owns its behaviour and persistence.
type hostileBase struct {
	health                             *HealthManager
	effects                            *EffectManager
	ai                                 MobAI
	kind                               string
	speed, attack                      float64
	main, off, feet, legs, chest, head item.Stack
	dropChances                        map[int]float32
	attrs                              mobAttributes
	spawnData                          map[string]any
	randomSeeded, dead, canPickupLoot  bool
}

type hostileLiving struct{ *Ent }

type hostileBehaviour interface {
	Behaviour
	equipmentHolder
	base() *hostileBase
	decodeFamily(native, extra map[string]any)
	encodeFamily(native, extra map[string]any)
}

func (b *hostileBase) base() *hostileBase   { return b }
func (m *hostileLiving) base() *hostileBase { return m.data.Data.(hostileBehaviour).base() }

func (b *hostileBase) mobAI() *MobAI { return &b.ai }

// hostileSelf returns the entity of a hostile mob for the species of kind.
func hostileSelf(e *Ent, kind string) world.Entity {
	if w := e.living(); w != e {
		return w
	}
	return hostileTypeFor(kind).wrap(e)
}

func (b *hostileBase) prepareAI(eyeHeight, followRange float64) {
	ai := &b.ai
	ai.MovementSpeed, ai.EyeHeight, ai.FollowRange = b.speed, eyeHeight, followRange
	if a, ok := b.attrs["minecraft:follow_range"]; ok {
		// The follow range of the kind, raised by the bonus it spawned with.
		a.Base = ai.FollowRange
		ai.FollowRange = a.value(0, 2048)
	}
}

// walkTargetValue ports Monster.getWalkTargetValue.
func (b *hostileBase) walkTargetValue(m *Mob, pos cube.Pos) float64 {
	return monsterWalkTarget(m, pos)
}

func (b *hostileBase) meleeHit(m *Mob, l Living, knockback float64) (float64, bool) {
	damage := b.attack
	if w, ok := b.main.Item().(item.Weapon); ok {
		// The attack damage of a weapon counts the point a bare hand deals,
		// which the attribute of a mob replaces.
		damage += w.AttackDamage() - 1
	}
	dealt, hurt := l.Hurt(damage, AttackDamageSource{Attacker: m.Self})

	if hurt {
		l.KnockBack(m.data.Pos, knockback, .4)
	}
	return dealt, hurt
}

func (b *hostileBase) attackDamageBase() float64 { return b.attack }

// The husk and parched riders of a camel husk broadcast their links
// after both riders and the vehicle have been added to the world.
type undeadState struct {
	hostileBase
	ridingLinkPending bool
}

func (b *undeadState) tickRidingLink(m *Ent, tx *world.Tx) {
	if !b.ridingLinkPending || m.Riding() == nil {
		return
	}
	vehicle, ok := m.Riding().Entity(tx)
	if !ok {
		return
	}
	if v, ok := vehicle.(interface {
		announceRider(*world.Tx, *world.EntityHandle)
	}); ok {
		v.announceRider(tx, m.H())
		b.ridingLinkPending = false
	}
}

// burnUndead ports Mob.burnUndead: in a sun burn tick a helmet takes the heat
// and wears down, otherwise the mob catches fire for eight seconds.
func (b *undeadState) burnUndead(e *Ent, tx *world.Tx) {
	if !sunBurnTick(e, tx) {
		return
	}
	if b.head.Empty() {
		if e.OnFireDuration() < 8*time.Second {
			e.SetOnFire(8 * time.Second)
		}
		return
	}
	if _, durable := b.head.Item().(item.Durable); durable {
		b.head = b.head.Damage(randInt(entRandom(tx, e), 2))
		if b.head.Empty() {
			viewEquipment(tx, e.living())
		}
	}
}

// Apply gives an ordinary spawn the same defaults as a loaded mob.
func (t hostileType) Apply(d *world.EntityData) {
	t.DecodeNBT(nil, d)
}

func (t hostileType) newBehaviour() hostileBehaviour {
	switch {
	case zombieKind(t.id):
		b := &zombieState{random: vanilla.NewLegacyRandom(0)}
		if t == zombieVillagerType {
			b.zombieVillagerData = &zombieVillagerData{}
		}
		return b
	case hostileSkeleton(t.id):
		return &skeletonState{}
	default:
		return &illagerState{random: vanilla.NewLegacyRandom(0)}
	}
}

func (t hostileType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	if d.Data == nil {
		t.Apply(d)
	}
	b := d.Data.(hostileBehaviour).base()
	if h != nil && !b.randomSeeded {
		// Keep the original first-open draw from the world random stream.
		// Curing and patrol target selection use this stream independently of MobAI.
		r := openRandom(tx, h)
		switch state := d.Data.(type) {
		case *zombieState:
			state.random = r
		case *illagerState:
			state.random = r
		}
		b.randomSeeded = true
	}
	return t.wrap(Open(tx, h, d))
}

// wrap keeps the concrete species visible to goals and viewers.
func (t hostileType) wrap(e *Ent) world.Entity {
	m := hostileLiving{e}
	switch t {
	case zombieType:
		return &zombie{&zombieMob{m}}
	case zombieVillagerType:
		return &ZombieVillager{&zombieMob{m}}
	case huskType:
		return &Husk{&zombieMob{m}}
	case skeletonType:
		return &skeleton{&skeletonMob{m}}
	case parchedType:
		return &Parched{&skeletonMob{m}}
	case witherSkeletonType:
		return &WitherSkeleton{&skeletonMob{m}}
	case strayType:
		return &Stray{&skeletonMob{m}}
	case boggedType:
		return &Bogged{&skeletonMob{m}}
	case evokerType:
		return &evoker{&illagerMob{m}}
	case vindicatorType:
		return &Vindicator{&illagerMob{m}}
	case pillagerType:
		return &Pillager{&illagerMob{m}}
	case vexType:
		return &vex{&illagerMob{m}}
	case ravagerType:
		return &ravager{&illagerMob{m}}
	}
	panic("unknown hostile species")
}

func (t hostileType) EncodeEntity() string { return t.id }
func (t hostileType) BBox(e world.Entity) cube.BBox {
	// Only the zombie family can change dimensions as it ages.
	if zombieKind(t.id) && mobIsBaby(e) {
		return cube.Box(-.245, 0, -.245, .245, .98, .245)
	}
	return cube.Box(-t.width/2, 0, -t.width/2, t.width/2, t.height, t.width/2)
}

func hostileTypeFor(id string) hostileType {
	switch id {
	case "minecraft:zombie":
		return zombieType
	case "minecraft:zombie_villager":
		return zombieVillagerType
	case "minecraft:husk":
		return huskType
	case "minecraft:skeleton":
		return skeletonType
	case "minecraft:parched":
		return parchedType
	case "minecraft:wither_skeleton":
		return witherSkeletonType
	case "minecraft:stray":
		return strayType
	case "minecraft:bogged":
		return boggedType
	case "minecraft:evoker":
		return evokerType
	case "minecraft:vindicator":
		return vindicatorType
	case "minecraft:pillager":
		return pillagerType
	case "minecraft:vex":
		return vexType
	case "minecraft:ravager":
		return ravagerType
	}
	return hostileType{}
}

func (m *hostileLiving) UsingItem() bool { return !m.base().ai.useItem.Empty() }

func (m *hostileLiving) SpeciesType() world.EntityType { return hostileTypeFor(m.base().kind) }

// Aggressive reports if the mob attacks, as Mob.isAggressive.
func (m *hostileLiving) Aggressive() bool { return m.base().ai.aggressive }

func (m *hostileLiving) CloseIn(tx *world.Tx) error {
	tx.Raids().RaiderDied(m)
	return m.Ent.CloseIn(tx)
}
func (m *hostileLiving) HeldItems() (item.Stack, item.Stack) {
	b := m.base()
	return b.main, b.off
}

// SetHeldItems changes what the mob holds and shows its viewers.
func (m *hostileLiving) SetHeldItems(main, off item.Stack) {
	b := m.base()
	b.main, b.off = main, off
	if e, ok := m.handle.Entity(m.tx); ok {
		viewEquipment(m.tx, e)
	}
}
func (m *hostileLiving) EquipmentArmour() (item.Stack, item.Stack, item.Stack, item.Stack) {
	b := m.base()
	return b.head, b.chest, b.legs, b.feet
}

// Keep the public methods promoted on every species. Families override
// the actions and visual flags that they support.
func (*hostileLiving) Casting() bool                                   { return false }
func (*hostileLiving) SpellColour() [3]float64                         { return [3]float64{} }
func (*hostileLiving) Charging() bool                                  { return false }
func (*hostileLiving) CrossbowCharged() bool                           { return false }
func (*hostileLiving) Celebrating() bool                               { return false }
func (*hostileLiving) Stunned() bool                                   { return false }
func (*hostileLiving) Roaring() bool                                   { return false }
func (*hostileLiving) Shaking() bool                                   { return false }
func (*hostileLiving) VillagerData() (profession, villagerType string) { return "", "" }
func (*hostileLiving) AcceptItem(from world.Entity, tx *world.Tx, ctx *item.UseContext) bool {
	return false
}
func (*hostileLiving) Interact(tx *world.Tx, u item.User, ctx *item.UseContext) bool { return false }

func (m *hostileLiving) Health() float64    { return m.base().health.Health() }
func (m *hostileLiving) MaxHealth() float64 { return m.base().health.MaxHealth() }
func (m *hostileLiving) SetMaxHealth(v float64) {
	b := m.base()
	b.health.SetMaxHealth(v)
	// Zombies reload their maximum from the Java attribute. Keep a
	// plain base in sync without replacing a leader's spawn modifiers.
	const key = "minecraft:max_health"
	if a := b.attrs[key]; a != nil && len(a.Modifiers) == 0 {
		a.Base = b.health.MaxHealth()
	} else if a == nil && zombieKind(b.kind) {
		b.attrs.get(key, b.health.MaxHealth())
	}
}

func (m *hostileLiving) Dead() bool {
	b := m.base()
	return b.dead || b.health.Health() <= 0
}
func (m *hostileLiving) Hurt(d float64, s world.DamageSource) (float64, bool) {
	if m.Dead() || d < 0 || (s.Fire() && (m.hasEffect(effect.FireResistance) || m.FireImmune())) {
		return 0, false
	}
	b := m.base()
	d, ok := b.ai.DamageCooldown(m.tx, d)
	if !ok {
		return 0, false
	}
	d = mobArmourAbsorb(b, hostileBaseArmour(b.kind), d, s)
	if r, ok := b.effects.Effect(effect.Resistance); ok {
		d *= effect.Resistance.Multiplier(s, r.Level())
	}
	d = mobProtectionAbsorb(b, d, s)
	b.health.AddHealth(-d)
	b.ai.Hurt(s)
	m.viewAction(HurtAction{})
	onMobHurt(m.tx, m)
	if caller, ok := m.Behaviour().(reinforcementCaller); ok && !m.Dead() {
		caller.callReinforcements(m, s)
	}
	if m.Dead() {
		b.dead = true
		m.viewAction(DeathAction{})
		m.tx.Raids().RaiderKilled(m, raidDamageAttacker(s))
		m.dropLoot(s)
		_ = m.CloseIn(m.tx)
	}
	return d, true
}

// hostileBaseArmour is the armour attribute the kind has without equipment:
// zombies have 2.
func hostileBaseArmour(kind string) float64 {
	switch kind {
	case "minecraft:zombie", "minecraft:husk", "minecraft:zombie_villager":
		return 2
	}
	return 0
}

func (m *hostileLiving) Heal(h float64, _ world.HealingSource) float64 {
	if h <= 0 || m.Dead() {
		return 0
	}
	old := m.Health()
	m.base().health.AddHealth(h)
	return m.Health() - old
}
func (m *hostileLiving) KnockBack(src mgl64.Vec3, f, h float64) {
	b := m.base()
	base := 0.
	if b.kind == "minecraft:ravager" {
		base = .75
	}
	knockBackResisted(m, src, f, h, b.attrs.get("minecraft:knockback_resistance", base).value(0, 1))
}
func (m *hostileLiving) AddEffect(e effect.Effect) {
	b := m.base()
	if (e.Type() == effect.Poison || e.Type() == effect.FatalPoison || e.Type() == effect.Regeneration) && hostileUndead(b.kind) {
		return
	}
	if b.kind == "minecraft:parched" && e.Type() == effect.Weakness {
		return
	}
	b.effects.Add(e, m)
}
func hostileUndead(kind string) bool {
	switch kind {
	case "minecraft:zombie", "minecraft:zombie_villager", "minecraft:husk", "minecraft:skeleton",
		"minecraft:wither_skeleton", "minecraft:stray", "minecraft:bogged", "minecraft:parched",
		"minecraft:drowned", "minecraft:frostbite", "minecraft:zombified_piglin",
		"minecraft:phantom", "minecraft:wither", "minecraft:zoglin",
		"minecraft:zombie_horse", "minecraft:skeleton_horse", "minecraft:zombie_nautilus", "minecraft:camel_husk":
		return true
	}
	return false
}
func (m *hostileLiving) RemoveEffect(t effect.Type)   { m.base().effects.Remove(t, m) }
func (m *hostileLiving) Effects() []effect.Effect     { return m.base().effects.Effects() }
func (m *hostileLiving) Speed() float64               { return m.base().speed }
func (m *hostileLiving) SetSpeed(v float64)           { m.base().speed = v }
func (m *hostileLiving) hasEffect(t effect.Type) bool { _, ok := m.base().effects.Effect(t); return ok }
func (m *hostileLiving) viewAction(a world.EntityAction) {
	world.BroadcastEntityAction(m.tx, m, a)
}
func (m *hostileLiving) dropLoot(src world.DamageSource) {
	dropAllDeathLoot(m.tx, m, src)
}

// dropCustomDeathLoot ports Mob.dropCustomDeathLoot for the equipment of
// the hostile mob.
func (m *hostileLiving) dropCustomDeathLoot(killedByPlayer bool, looting int) {
	dropEquipmentOnDeath(m.tx, m, m.Behaviour().(equipmentHolder), killedByPlayer, looting)
}

// experienceEquipment counts the worn items that may drop, which
// Mob.getBaseExperienceReward rewards.
func (m *hostileLiving) experienceEquipment() int {
	b, n := m.Behaviour().(equipmentHolder), 0
	for slot := range equipmentSlots {
		if !b.equipment(slot).Empty() && b.dropChance(slot) <= 1 {
			n++
		}
	}
	return n
}

func (m *hostileLiving) finalizeBaseSpawn(r *vanilla.Random) world.LocalDifficulty {
	b := m.base()
	var difficulty world.LocalDifficulty
	if m.tx != nil {
		difficulty = m.tx.LocalDifficulty(cube.PosFromVec3(m.Position()))
	}
	// Mob.finalizeSpawn: a random bonus to the follow range.
	b.attrs.get("minecraft:follow_range", 0).setModifier("minecraft:random_spawn_bonus", .11485*(r.NextDouble()-r.NextDouble()), "add_multiplied_base")
	// Whether it is left-handed, which a hostile mob does not keep.
	r.NextFloat()
	return difficulty
}

func (b *hostileBase) canPickUpLoot() bool { return b.canPickupLoot }

func (b *hostileBase) setCanPickUpLoot(v bool) { b.canPickupLoot = v }

func (b *hostileBase) effectManager() *EffectManager { return b.effects }

func (b *hostileBase) equipment(slot int) *item.Stack {
	return [...]*item.Stack{&b.main, &b.off, &b.feet, &b.legs, &b.chest, &b.head}[slot]
}

func (b *hostileBase) dropChance(slot int) float32 {
	if chance, ok := b.dropChances[slot]; ok {
		return chance
	}
	return defaultDropChance
}

func (b *hostileBase) setDropChance(slot int, chance float32) {
	if b.dropChances == nil {
		b.dropChances = make(map[int]float32)
	}
	b.dropChances[slot] = chance
}

var _ world.EntityType = hostileType{}
var _ Living = (*hostileLiving)(nil)

// hostileHealth resolves the two health fields independently. Explicit state
// overrides native attributes, whose missing fields fall back to root tags.
// A missing current value means full health, even with a custom maximum.
func hostileHealth(n map[string]any, def float64) (current, maximum float64) {
	current, maximum, set := animalHealth(n, false)
	extra := readNativeMobExtraState(n)
	if v, ok := extra["Health"].(float32); ok && isFiniteFloat(float64(v)) {
		current, set = float64(v), true
	}
	if v, ok := extra["MaxHealth"].(float32); ok && isFiniteFloat(float64(v)) && v > 0 {
		maximum = float64(v)
	}
	if maximum <= 0 {
		maximum = def
	}
	if !set {
		current = maximum
	}
	return current, maximum
}

func hostileHealthAttribute(h *HealthManager) nativeMobAttr {
	maxHP := h.MaxHealth()
	return nativeMobAttr{Name: "minecraft:health", Base: maxHP, Current: h.Health(), DefaultMax: maxHP, Max: maxHP}
}

// Only update scalar copies already present in the detached save. Otherwise
// the next load could restore a value from before the mob was hurt or healed.
func syncHostileHealth(n map[string]any, h *HealthManager) map[string]any {
	extra, _ := n["adamant:state"].(map[string]any)
	syncHealthTags(n, h)
	syncHealthTags(extra, h)
	return n
}

func syncHealthTags(tags map[string]any, h *HealthManager) {
	if _, ok := tags["Health"]; ok {
		tags["Health"] = float32(h.Health())
	}
	if _, ok := tags["MaxHealth"]; ok {
		tags["MaxHealth"] = float32(h.MaxHealth())
	}
}

// decodeHostile keeps the monster codec's compatibility flags for a fresh
// decode without replacing a native payload already owned by the world.
func (s *monsterState) decodeHostile(d *world.EntityData, n map[string]any) {
	if d.NativeNBT == nil {
		s.decode(d, n)
	} else {
		s.decoded = true
	}
	current, maximum := hostileHealth(n, s.health.MaxHealth())
	if current != s.health.Health() || maximum != s.health.MaxHealth() {
		s.health = NewHealthManager(current, maximum)
	}
}

func (s *monsterState) encodeHostile(d *world.EntityData, a monsterAttributes) map[string]any {
	a.health = s.health.MaxHealth()
	n := s.encode(d, a)
	if extra, _ := n["adamant:state"].(map[string]any); extra == nil {
		n["adamant:state"] = make(map[string]any)
	}
	return syncHostileHealth(n, s.health)
}

// familyState fills gaps in the private copy of adamant:state. The Java
// max_health attribute, including any spawn modifiers, takes priority over
// the species default written by older versions in the Bedrock attribute.
func (b *hostileBase) familyState(n, extra map[string]any) map[string]any {
	current, maximum := hostileHealth(n, b.health.MaxHealth())
	if b.attrs["minecraft:max_health"] != nil {
		maximum = b.health.MaxHealth()
		if _, present := extra["Health"]; !present {
			current = b.health.Health()
		}
	}
	if current != b.health.Health() || maximum != b.health.MaxHealth() {
		b.health = NewHealthManager(current, maximum)
	}
	if extra == nil {
		return n
	}
	for key, value := range n {
		if _, ok := extra[key]; !ok {
			extra[key] = value
		}
	}
	return extra
}

// The common encoder builds Attributes before calling the family encoder.
// Reflect live changes to the maximum in its detached health entry.
func (b *hostileBase) encodeFamilyHealth(native, extra map[string]any) {
	syncHealthTags(native, b.health)
	syncHealthTags(extra, b.health)
	attrs, _ := native["Attributes"].([]any)
	for _, raw := range attrs {
		a, _ := raw.(map[string]any)
		if a["Name"] == "minecraft:health" {
			maximum := float32(b.health.MaxHealth())
			a["Base"], a["DefaultMax"], a["Max"] = maximum, maximum, maximum
			break
		}
	}
}

// Baby reports whether the mob is a baby (Java AgeableMob.isBaby or the baby
// flag of zombies and piglins). Loot predicates and the death drops use it.
func (m *hostileLiving) Baby() bool {
	b, ok := m.Behaviour().(interface{ Baby() bool })
	return ok && b.Baby()
}
