package entity

import (
	"maps"
	"math"
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/event"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/scoreboard"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

const (
	frostbiteID               = "minecraft:frostbite"
	frostbiteWidth            = 0.6
	frostbiteHeight           = 1.95
	frostbiteEyeHeight        = 1.74
	frostbiteBabyEyeHeight    = 0.93
	frostbiteHealth           = 24.0
	frostbiteAttack           = 3.0
	frostbiteBaseArmour       = 2.0
	frostbiteFollowRange      = 35.0
	frostbiteRangedMaxDist    = 16.0
	frostbiteMeleeFreezeTicks = 60
	frostbiteXPReward         = 5
)

var frostbiteSpeed = float64(float32(0.21))

// FrostbiteType is the world.EntityType implementation for minecraft:frostbite.
// Ported from Java 26.4 Frostbite (net.minecraft.world.entity.monster.zombie.Frostbite).
var FrostbiteType frostbiteType

type frostbiteType struct{}

func (frostbiteType) Open(tx *world.Tx, handle *world.EntityHandle, data *world.EntityData) world.Entity {
	if data.Data == nil {
		frostbiteConfig{}.Apply(data)
	}
	f := &Frostbite{Ent: &Ent{tx: tx, handle: handle, data: data}}
	if s := data.Data.(*frostbiteState); handle != nil && !s.randomSeeded {
		s.random, s.randomSeeded = openRandom(tx, handle), true
	}
	return f
}

func (frostbiteType) EncodeEntity() string { return frostbiteID }

func (frostbiteType) BBox(e world.Entity) cube.BBox {
	if f, ok := e.(*Frostbite); ok && f.state().baby {
		return cube.Box(-0.245, 0, -0.245, 0.245, 0.98, 0.245)
	}
	return cube.Box(-frostbiteWidth/2, 0, -frostbiteWidth/2, frostbiteWidth/2, frostbiteHeight, frostbiteWidth/2)
}

func (frostbiteType) DecodeNBT(n map[string]any, d *world.EntityData) {
	c := frostbiteConfig{}
	for _, attribute := range readNativeMobAttributes(n) {
		switch attribute.Name {
		case "minecraft:health":
			c.health, c.healthSet = attribute.Current, true
		case "minecraft:movement":
			if attribute.Current > 0 {
				c.speed, c.speedSet = attribute.Current, true
			}
		}
	}
	if !c.healthSet {
		if _, ok := n["Health"]; ok {
			c.health, c.healthSet = float64(nbtconv.Float32(n, "Health")), true
		}
	}
	c.baby = nbtconv.Bool(n, "IsBaby")
	c.canBreakDoors = nbtconv.Bool(n, "CanBreakDoors")
	c.canPickupLoot = nbtconv.Bool(n, "CanPickUpLoot")
	if extra := readNativeMobExtraState(n); extra != nil {
		c.inWaterTime = int(nbtconv.Int32(extra, "InWaterTime"))
		if _, ok := extra["DrownedConversionTime"]; ok {
			if t := nbtconv.Int32(extra, "DrownedConversionTime"); t != -1 {
				c.drownedConversionTime, c.drownedConverting = int(t), true
			}
		}
		if data, ok := extra["SpawnData"].(map[string]any); ok {
			c.spawnData = cloneNativeMobNBT(data)
		}
		c.attrs = decodeMobAttributes(extra["attributes"])
		c.dropChances = readDropChances(extra)
	}
	if source, ok := n["equipment"].(map[string]any); ok {
		for slot, name := range equipmentSlotNames {
			if raw, ok := source[name].(map[string]any); ok {
				*c.equipment(slot), _ = item.StackFromStructureNBT(raw)
			}
		}
	}
	equipment := readNativeMobEquipment(n)
	if _, native := n["Mainhand"]; native {
		c.main = item.Stack{}
		if len(equipment.Mainhand) > 0 {
			c.main = item.ReadNBT(equipment.Mainhand[0].Raw)
		}
	}
	if _, native := n["Offhand"]; native {
		c.off = item.Stack{}
		if len(equipment.Offhand) > 0 {
			c.off = item.ReadNBT(equipment.Offhand[0].Raw)
		}
	}
	for i, native := range equipment.Armor {
		if i < 4 {
			*c.equipment(slotHead - i) = hostileStackFromNative(native)
		}
	}
	if c.dropChances == nil {
		c.dropChances = readDropChances(n)
	}
	if c.attrs == nil {
		c.attrs = decodeMobAttributes(n["attributes"])
	}
	c.Apply(d)
}

func (frostbiteType) EncodeNBT(d *world.EntityData) map[string]any {
	b := d.Data.(*frostbiteState)
	maxHealth := b.health.MaxHealth()
	maxSpeed := max(frostbiteSpeed, b.speed)
	attrs := []nativeMobAttr{
		{Name: "minecraft:health", Base: maxHealth, Current: b.health.Health(), DefaultMin: 0, DefaultMax: frostbiteHealth, Min: 0, Max: maxHealth},
		{Name: "minecraft:movement", Base: frostbiteSpeed, Current: b.speed, DefaultMin: 0, DefaultMax: frostbiteSpeed, Min: 0, Max: maxSpeed},
		{Name: "minecraft:attack_damage", Base: frostbiteAttack, Current: frostbiteAttack, DefaultMin: 0, DefaultMax: frostbiteAttack, Min: 0, Max: frostbiteAttack},
	}
	equipment := readNativeMobEquipment(d.NativeNBT)
	equipment.Mainhand = []nativeMobItem{nativeMobItemFromStack(b.main)}
	equipment.Offhand = []nativeMobItem{nativeMobItemFromStack(b.off)}
	armor := make([]nativeMobItem, 4)
	copy(armor, equipment.Armor)
	for i := range armor {
		if stack := *b.equipment(slotHead - i); stack.Empty() {
			armor[i] = nativeMobItemFromStack(stack)
		} else {
			armor[i] = hostileNativeStack(stack, armor[i])
		}
	}
	equipment.Armor = armor

	native := cloneNativeMobNBT(d.NativeNBT)
	if native == nil {
		native = make(map[string]any)
	}
	native["Attributes"] = encodeNativeMobAttributes(readNativeMobAttributes(d.NativeNBT), attrs)
	native["IsBaby"] = byte(boolByte(b.baby))
	native["CanBreakDoors"] = byte(boolByte(b.canBreakDoors))
	native["CanPickUpLoot"] = byte(boolByte(b.canPickupLoot))
	for key, value := range encodeNativeMobEquipment(equipment) {
		native[key] = value
	}
	extraState := map[string]any{
		"InWaterTime":           int32(b.inWaterTime),
		"DrownedConversionTime": int32(-1),
	}
	if b.drownedConverting {
		extraState["DrownedConversionTime"] = int32(b.drownedConversionTime)
	}
	if len(b.dropChances) != 0 {
		extraState["drop_chances"] = encodeDropChances(b.dropChances)
	}
	if len(b.attrs) != 0 {
		extraState["attributes"] = b.attrs.encode()
	}
	if b.spawnData != nil {
		extraState["SpawnData"] = cloneNativeMobNBT(b.spawnData)
	}
	return mergeNativeMobExtraState(native, extraState)
}

type frostbiteConfig struct {
	health, speed                                           float64
	healthSet, speedSet, baby, canBreakDoors, canPickupLoot bool
	inWaterTime, drownedConversionTime                      int
	drownedConverting                                       bool
	main, off, feet, legs, chest, head                      item.Stack
	dropChances                                             map[int]float32
	attrs                                                   mobAttributes
	spawnData                                               map[string]any
}

func (c *frostbiteConfig) equipment(slot int) *item.Stack {
	return [...]*item.Stack{&c.main, &c.off, &c.feet, &c.legs, &c.chest, &c.head}[slot]
}

func (c frostbiteConfig) Apply(d *world.EntityData) {
	maxHealth := frostbiteHealth
	if a, ok := c.attrs["minecraft:max_health"]; ok {
		maxHealth = a.value(1, 1024)
	}
	health := c.health
	if !c.healthSet && health <= 0 {
		health = maxHealth
	}
	speed := c.speed
	if speed <= 0 {
		speed = frostbiteSpeed
	}
	if c.baby && !c.speedSet {
		speed *= 1.5
	}
	d.Data = &frostbiteState{
		health:                NewHealthManager(health, maxHealth),
		effects:               NewEffectManager(),
		mc:                    &MovementComputer{Gravity: 0.08, Drag: 0.02, DragBeforeGravity: true},
		random:                vanilla.NewLegacyRandom(0),
		speed:                 speed,
		attack:                frostbiteAttack,
		baby:                  c.baby,
		canBreakDoors:         c.canBreakDoors,
		canPickupLoot:         c.canPickupLoot,
		inWaterTime:           c.inWaterTime,
		drownedConversionTime: c.drownedConversionTime,
		drownedConverting:     c.drownedConverting,
		main:                  c.main,
		off:                   c.off,
		feet:                  c.feet,
		legs:                  c.legs,
		chest:                 c.chest,
		head:                  c.head,
		dropChances:           maps.Clone(c.dropChances),
		attrs:                 c.attrs,
		spawnData:             cloneNativeMobNBT(c.spawnData),
	}
}

type frostbiteState struct {
	health  *HealthManager
	effects *EffectManager
	mc      *MovementComputer
	random  vanilla.Random

	randomSeeded                       bool
	speed, attack                      float64
	dead                               bool
	baby, canBreakDoors, canPickupLoot bool
	inWaterTime, drownedConversionTime int
	drownedConverting                  bool
	isRanged                           bool
	main, off, feet, legs, chest, head item.Stack
	dropChances                        map[int]float32
	attrs                              mobAttributes
	spawnData                          map[string]any
	ai                                 MobAI
}

// Frostbite is the Deep Freeze ranged zombie mob (minecraft:frostbite).
type Frostbite struct{ *Ent }

// NewFrostbite creates a Frostbite entity handle with default Java 26.4 attributes.
func NewFrostbite(opts world.EntitySpawnOpts) *world.EntityHandle {
	return opts.New(FrostbiteType, frostbiteConfig{})
}

func (f *Frostbite) SpeciesType() world.EntityType { return FrostbiteType }
func (f *Frostbite) state() *frostbiteState        { return f.Behaviour().(*frostbiteState) }

func (f *Frostbite) Baby() bool         { return f.state().baby }
func (f *Frostbite) Shaking() bool      { return f.state().drownedConverting }
func (f *Frostbite) Aggressive() bool   { return f.state().ai.aggressive }
func (f *Frostbite) IsRanged() bool     { return f.state().isRanged }
func (f *Frostbite) canFreeze() bool    { return false }
func (f *Frostbite) Speed() float64     { return f.state().speed }
func (f *Frostbite) SetSpeed(v float64) { f.state().speed = v }

func (f *Frostbite) HeldItems() (item.Stack, item.Stack) {
	b := f.state()
	return b.main, b.off
}

func (f *Frostbite) SetHeldItems(main, off item.Stack) {
	b := f.state()
	b.main, b.off = main, off
	if e, ok := f.handle.Entity(f.tx); ok {
		viewEquipment(f.tx, e)
	}
}

func (f *Frostbite) EquipmentArmour() (item.Stack, item.Stack, item.Stack, item.Stack) {
	b := f.state()
	return b.head, b.chest, b.legs, b.feet
}

func (f *Frostbite) Health() float64        { return f.state().health.Health() }
func (f *Frostbite) MaxHealth() float64     { return f.state().health.MaxHealth() }
func (f *Frostbite) SetMaxHealth(v float64) { f.state().health.SetMaxHealth(v) }
func (f *Frostbite) Dead() bool             { return f.state().dead || f.Health() <= 0 }

func (f *Frostbite) Tick(tx *world.Tx, current int64) {
	f.state().effects.Tick(f, tx)
	f.Ent.Tick(tx, current)
}

func (f *Frostbite) Hurt(d float64, s world.DamageSource) (float64, bool) {
	if f.Dead() || d < 0 || (s.Fire() && f.hasEffect(effect.FireResistance)) {
		return 0, false
	}
	b := f.state()
	d, ok := b.ai.DamageCooldown(f.tx, d)
	if !ok {
		return 0, false
	}
	d = mobArmourAbsorb(b, frostbiteBaseArmour, d, s)
	if r, ok := b.effects.Effect(effect.Resistance); ok {
		d *= effect.Resistance.Multiplier(s, r.Level())
	}
	d = mobProtectionAbsorb(b, d, s)
	b.health.AddHealth(-d)
	b.ai.Hurt(s)
	f.viewAction(HurtAction{})
	onMobHurt(f.tx, f)
	if f.Dead() {
		b.dead = true
		f.viewAction(DeathAction{})
		f.dropDeathLoot(s)
		_ = f.CloseIn(f.tx)
	}
	return d, true
}

func (f *Frostbite) Heal(h float64, _ world.HealingSource) float64 {
	if h <= 0 || f.Dead() {
		return 0
	}
	old := f.Health()
	f.state().health.AddHealth(h)
	return f.Health() - old
}

func (f *Frostbite) KnockBack(src mgl64.Vec3, force, height float64) {
	b := f.state()
	knockBackResisted(f, src, force, height, b.attrs.get("minecraft:knockback_resistance", 0).value(0, 1))
}

func (f *Frostbite) AddEffect(e effect.Effect) {
	// Undead mobs are immune to Poison and FatalPoison; Frostbites are also immune to Freezing.
	if e.Type() == effect.Poison || e.Type() == effect.FatalPoison || e.Type() == effect.Freezing {
		return
	}
	f.state().effects.Add(e, f)
}

func (f *Frostbite) RemoveEffect(t effect.Type)   { f.state().effects.Remove(t, f) }
func (f *Frostbite) Effects() []effect.Effect     { return f.state().effects.Effects() }
func (f *Frostbite) hasEffect(t effect.Type) bool { _, ok := f.state().effects.Effect(t); return ok }
func (f *Frostbite) viewAction(a world.EntityAction) {
	world.BroadcastEntityAction(f.tx, f, a)
}

// dropDeathLoot handles Frostbite drops directly until the minecraft:entities/frostbite
// loot table and item.IceBall are wired into server/loot and server/item.
//
// INTEGRATION HOOK: Once minecraft:entities/frostbite is registered in server/loot and
// added to monsterTypes/mobXPReward/zombieClass in server/entity/mob_loot.go, replace
// this method with dropAllDeathLoot(f.tx, f, src).
func (f *Frostbite) dropDeathLoot(src world.DamageSource) {
	tx := f.tx
	recordDeath(tx, f)
	supportKiller(tx, f, src)
	killer, player := deathCredit(tx, f, src)
	if player != nil && killer == player {
		if named, ok := player.(interface{ Name() string }); ok {
			tx.World().Scoreboard().AddCriteria(scoreboard.TotalKillCount, named.Name(), 1)
		}
	}
	b := f.state()
	xpAmount := frostbiteXPReward
	if b.baby {
		xpAmount = int(float64(xpAmount) * 2.5)
	}
	for range f.experienceEquipment() {
		xpAmount += 1 + randInt(&b.random, 3)
	}
	xp := &world.DeathExperience{Amount: xpAmount, Eligible: true}
	tx.EmitGameEvent(world.GameEventEntityDie, f.Position(), world.GameEventContext{Source: f, Experience: xp})

	mobDrops := tx.World().GameRuleBool("mob_drops")
	if mobDrops {
		looting := 0
		if player != nil && killer == player {
			looting = mobLootContext(tx, f, src).Looting
		}
		// Java 26.4 data/minecraft/loot_table/entities/frostbite.json:
		// Pool 1: 0..2 minecraft:rotten_flesh (+0..looting)
		fleshCount := int(b.random.NextInt(3))
		if looting > 0 {
			fleshCount += int(b.random.NextInt(int32(looting + 1)))
		}
		if fleshCount > 0 {
			tx.AddEntity(NewItemDrop(tx, world.EntitySpawnOpts{Position: f.Position()}, item.NewStack(item.RottenFlesh{}, fleshCount)))
		}
		// Pool 2: 0..3 minecraft:ice_ball (+0..looting)
		iceCount := int(b.random.NextInt(4))
		if looting > 0 {
			iceCount += int(b.random.NextInt(int32(looting + 1)))
		}
		if iceCount > 0 {
			tx.AddEntity(NewItemDrop(tx, world.EntitySpawnOpts{Position: f.Position()}, item.NewStack(item.IceBall{}, iceCount)))
		}
		dropEquipmentOnDeath(tx, f, b, player != nil, looting)
	}
	if !xp.Consumed && player != nil && xp.Eligible && mobDrops && xp.Amount > 0 {
		for _, orb := range NewExperienceOrbs(tx, f.Position(), xp.Amount) {
			tx.AddEntity(orb)
		}
	}
	DropWitherRose(tx, f.Position(), src)
	onMobKilled(tx, f)
	if event.HasListeners[world.EntityDeathEvent](tx.Events()) {
		ev := world.EntityDeathEvent{Tx: tx, Entity: f, Source: src}
		event.Emit(tx.Events(), &ev)
	}
}

func (f *Frostbite) FinalizeSpawn(reason string, r *vanilla.Random) {
	if r == nil {
		return
	}
	b := f.state()
	var difficulty world.LocalDifficulty
	if f.tx != nil {
		difficulty = f.tx.LocalDifficulty(cube.PosFromVec3(f.Position()))
	}
	special := difficulty.SpecialMultiplier()
	b.attrs.get("minecraft:follow_range", 0).setModifier("minecraft:random_spawn_bonus", 0.11485*(r.NextDouble()-r.NextDouble()), "add_multiplied_base")
	// Left-handed roll (ignored).
	r.NextFloat()
	baby, doors, pickup, _ := finalizeZombieSpawn(reason, difficulty, r, f.H().SpawnGroup(), b, func() {
		// Java 26.4 Frostbite.populateDefaultEquipmentSlots:
		// if (random.nextFloat() > 0.75f) setItemSlot(MAINHAND, new ItemStack(Items.ICE_BALL));
		if r.NextFloat() > 0.75 {
			b.main = item.NewStack(item.IceBall{}, 1)
		}
	})
	b.baby = b.baby || baby
	b.canBreakDoors = doors
	if reason != "conversion" {
		b.canPickupLoot = pickup
	}
	if b.baby {
		b.speed = frostbiteSpeed * 1.5
	}
	_ = special
}

func (b *frostbiteState) mobAI() *MobAI                 { return &b.ai }
func (b *frostbiteState) effectManager() *EffectManager { return b.effects }
func (b *frostbiteState) headEmpty() bool               { return b.head.Empty() }
func (b *frostbiteState) canPickUpLoot() bool           { return b.canPickupLoot }
func (b *frostbiteState) setCanPickUpLoot(v bool)       { b.canPickupLoot = v }

// experienceEquipment counts the worn items that may drop, which
// Mob.getBaseExperienceReward rewards.
func (f *Frostbite) experienceEquipment() int {
	b, n := f.state(), 0
	for slot := range equipmentSlots {
		if !b.equipment(slot).Empty() && b.dropChance(slot) <= 1 {
			n++
		}
	}
	return n
}

func (b *frostbiteState) equipment(slot int) *item.Stack {
	return [...]*item.Stack{&b.main, &b.off, &b.feet, &b.legs, &b.chest, &b.head}[slot]
}

func (b *frostbiteState) dropChance(slot int) float32 {
	if chance, ok := b.dropChances[slot]; ok {
		return chance
	}
	return defaultDropChance
}

func (b *frostbiteState) setDropChance(slot int, chance float32) {
	if b.dropChances == nil {
		b.dropChances = make(map[int]float32)
	}
	b.dropChances[slot] = chance
}

func (b *frostbiteState) Tick(e *Ent, tx *world.Tx) *Movement {
	ai := &b.ai
	if b.baby {
		ai.EyeHeight = frostbiteBabyEyeHeight
	} else {
		ai.EyeHeight = frostbiteEyeHeight
	}
	self := &Frostbite{Ent: e}
	if sunBurnTick(e, tx) {
		if b.head.Empty() {
			if e.OnFireDuration() < 8*time.Second {
				e.SetOnFire(8 * time.Second)
			}
		} else if _, durable := b.head.Item().(item.Durable); durable {
			b.head = b.head.Damage(randInt(entRandom(tx, e), 2))
			if b.head.Empty() {
				viewEquipment(tx, self)
			}
		}
	}
	if b.tickDrowning(e, tx, self) {
		return nil
	}
	ai.MovementSpeed = b.speed
	ai.FollowRange = frostbiteFollowRange
	if a, ok := b.attrs["minecraft:follow_range"]; ok {
		a.Base = ai.FollowRange
		ai.FollowRange = a.value(0, 2048)
	}
	return ai.Tick(e, self, func(m *Mob) {
		// Java 26.4 Frostbite constructor:
		// setPathfindingMalus(PathType.POWDER_SNOW, 0.0f);
		// setPathfindingMalus(PathType.ON_TOP_OF_POWDER_SNOW, 0.0f);
		m.AI.SetPathfindingMalus(PathPowderSnow, 0)
		m.AI.SetPathfindingMalus(PathOnTopOfPowderSnow, 0)

		m.AI.Goals.Add(1, &frostbiteRangedAttackGoal{
			state:         b,
			speedModifier: 1,
			attackRadius:  frostbiteRangedMaxDist,
			attackTime:    -1,
		})
		m.AI.Goals.Add(2, newMeleeAttackGoal(1, false))
		m.AI.Goals.Add(3, newRandomStrollGoal(1))
		m.AI.Goals.Add(4, newLookAtPlayerGoal(8))
		m.AI.Goals.Add(5, newRandomLookAroundGoal())

		m.AI.Targets.Add(1, newHurtByTargetGoal())
		m.AI.Targets.Add(2, newNearestAttackableTargetGoal(isPlayerEntity, true))
		m.AI.Targets.Add(3, newNearestAttackableTargetGoal(isVillagerOrWanderer, false))
		m.AI.Targets.Add(3, newNearestAttackableTargetGoal(isIronGolem, true))
	})
}

func (b *frostbiteState) walkTargetValue(m *Mob, pos cube.Pos) float64 {
	return monsterWalkTarget(m, pos)
}

// tickDrowning ports Frostbite.convertsToWhenDrowning: after 600 ticks with eyes
// underwater, a Frostbite shakes for 300 ticks and converts to a regular Zombie.
func (b *frostbiteState) tickDrowning(e *Ent, tx *world.Tx, self world.Entity) bool {
	if b.ai.NoAI || b.dead || !b.ai.started {
		return false
	}
	m := b.ai.Mob(e, self)
	if !eyeInWater(m) {
		b.inWaterTime = -1
		if b.drownedConverting {
			b.drownedConverting = false
			e.updateState()
		}
		return false
	}
	if !b.drownedConverting {
		if b.inWaterTime++; b.inWaterTime >= 600 {
			b.drownedConversionTime, b.drownedConverting = 300, true
			e.updateState()
		}
		return false
	}
	if b.drownedConversionTime--; b.drownedConversionTime >= 0 {
		return false
	}
	opts := world.EntitySpawnOpts{Position: e.Position(), Rotation: e.Rotation(), SpawnReason: "conversion", SpawnFinalized: true}
	convertMob(tx, self, opts.New(zombieType, hostileConfig{kind: zombieType.id, baby: b.baby}), conversion{keepEquipment: true, preserveCanPickUpLoot: true})
	tx.PlaySound(e.Position(), sound.Custom{Name: "entity.frostbite.converted_to_zombie", Volume: 1, Pitch: 1})
	return true
}

// doHurtTarget ports Frostbite.doHurtTarget: melee attacks deal zombie damage
// and inflict 60 ticks (3s) of Freezing.
func (b *frostbiteState) doHurtTarget(m *Mob, target world.Entity) bool {
	l, ok := target.(Living)
	if !ok {
		return false
	}
	damage := b.attack
	if w, ok := b.main.Item().(item.Weapon); ok {
		damage += w.AttackDamage() - 1
	}
	_, hurt := l.Hurt(damage, AttackDamageSource{Attacker: m.Self})
	if !hurt {
		return false
	}
	l.KnockBack(m.data.Pos, 0.4, 0.4)
	if l.Dead() {
		b.convertVillager(m.tx, target)
	}
	l.AddEffect(effect.New(effect.Freezing, 1, frostbiteMeleeFreezeTicks*time.Second/20))
	return true
}

// convertVillager ports Zombie.convertVillagerToZombieVillager for a Frostbite
// that killed a villager.
func (b *frostbiteState) convertVillager(tx *world.Tx, target world.Entity) {
	if target.H().Type().EncodeEntity() != "minecraft:villager" {
		return
	}
	difficulty := tx.LocalDifficulty(cube.PosFromVec3(target.Position())).Base
	if difficulty != world.DifficultyNormal && difficulty != world.DifficultyHard {
		return
	}
	if difficulty == world.DifficultyNormal && !b.random.NextBoolean() {
		return
	}
	villager, ok := target.(*Villager)
	if !ok {
		return
	}
	v := villager.behaviour()
	opts := world.EntitySpawnOpts{Position: target.Position(), Rotation: target.Rotation(), SpawnReason: "conversion",
		SpawnGroup: &world.EntitySpawnGroup{Data: &zombieSpawnGroupData{canSpawnJockey: true}}}
	config := hostileConfig{kind: zombieVillagerType.id, baby: v.age < 0, profession: v.profession, villagerType: v.villagerType, villagerLevel: v.level, villagerXP: v.xp, villagerAge: v.age, offers: append([]MerchantOffer(nil), v.offers...)}
	convertMob(tx, target, opts.New(zombieVillagerType, config), conversion{keepEquipment: true, preserveCanPickUpLoot: true})
}

func (b *frostbiteState) shouldDoRangedAttack(m *Mob) bool {
	if b.main.Empty() {
		return false
	}
	name, _ := b.main.Item().EncodeItem()
	if name != "minecraft:ice_ball" {
		return false
	}
	target := m.Target()
	if target == nil || !entityAlive(target) {
		return false
	}
	distSqr := m.DistanceToSqr(target)
	if distSqr > frostbiteRangedMaxDist*frostbiteRangedMaxDist {
		return false
	}
	minDistSqr := 25.0
	if b.isRanged {
		minDistSqr = 9.0
	}
	return distSqr >= minDistSqr
}

func (b *frostbiteState) performRangedAttack(m *Mob, target world.Entity) {
	spawnPos := m.Position().Add(mgl64.Vec3{0, m.AI.EyeHeight - 0.1, 0})
	dx := target.Position()[0] - m.Position()[0]
	targetY := target.Position()[1] + target.H().Type().BBox(target).Max()[1]/3
	dy := targetY - spawnPos[1]
	dz := target.Position()[2] - m.Position()[2]
	horiz := math.Sqrt(dx*dx + dz*dz)
	vel := shootDirection(m, mgl64.Vec3{dx, dy + horiz*0.2, dz}, 1.6, rangedAttackUncertainty(m))
	opts := world.EntitySpawnOpts{Position: spawnPos, Velocity: vel}
	m.tx.AddEntity(NewIceBall(opts, m.Self))
	m.swing()
	r := m.Random()
	pitch := 1.0 / (float64(r.NextFloat())*0.4 + 0.8)
	m.tx.PlaySound(m.Position(), sound.Custom{Name: "entity.frostbite.throw", Volume: 1, Pitch: pitch})
}

func (b *frostbiteState) rangedAttackIntervals(m *Mob) (minTicks, maxTicks int) {
	switch m.tx.World().Difficulty() {
	case world.DifficultyEasy:
		return 60, 60
	case world.DifficultyHard:
		return 15, 30
	default:
		// Peaceful and Normal: 20..40 ticks.
		return 20, 40
	}
}

type frostbiteRangedAttackGoal struct {
	goalFlags
	state         *frostbiteState
	speedModifier float64
	attackRadius  float64
	target        *world.EntityHandle
	attackTime    int
	seeTime       int
}

func (g *frostbiteRangedAttackGoal) Flags() GoalFlag { return GoalMove | GoalLook }

func (g *frostbiteRangedAttackGoal) CanUse(m *Mob) bool {
	if !g.state.shouldDoRangedAttack(m) {
		return false
	}
	t := m.Target()
	g.target = t.H()
	return true
}

func (g *frostbiteRangedAttackGoal) CanContinueToUse(m *Mob) bool {
	if g.CanUse(m) {
		return true
	}
	if g.target == nil {
		return false
	}
	t, ok := g.target.Entity(m.tx)
	return ok && entityAlive(t) && g.state.shouldDoRangedAttack(m) && !m.AI.nav.IsDone()
}

func (g *frostbiteRangedAttackGoal) Start(m *Mob) {
	m.SetAggressive(true)
	g.state.isRanged = true
}

func (g *frostbiteRangedAttackGoal) Stop(m *Mob) {
	m.SetAggressive(false)
	g.state.isRanged = false
	g.target, g.seeTime, g.attackTime = nil, 0, -1
}

func (g *frostbiteRangedAttackGoal) RequiresUpdateEveryTick() bool { return true }

func (g *frostbiteRangedAttackGoal) Tick(m *Mob) {
	if g.target == nil {
		return
	}
	target, ok := g.target.Entity(m.tx)
	if !ok {
		return
	}
	distSqr := m.DistanceToSqr(target)
	sight := m.HasLineOfSight(target)
	if sight {
		g.seeTime++
	} else {
		g.seeTime = 0
	}
	if distSqr <= g.attackRadius*g.attackRadius && g.seeTime >= 5 {
		m.AI.nav.Stop()
	} else {
		m.AI.nav.MoveToEntity(m, target, g.speedModifier)
	}
	m.AI.look.SetLookAtEntityWith(target, 30, 30)
	minInt, maxInt := g.state.rangedAttackIntervals(m)
	span := float64(maxInt - minInt)
	if g.attackTime--; g.attackTime == 0 {
		if !sight {
			return
		}
		g.state.performRangedAttack(m, target)
		dist := math.Sqrt(distSqr) / g.attackRadius
		g.attackTime = int(math.Floor(dist*span)) + minInt
	} else if g.attackTime < 0 {
		g.attackTime = int(math.Floor(float64(minInt) + math.Sqrt(distSqr)/g.attackRadius*span))
	}
}

func isVillagerOrWanderer(e world.Entity) bool {
	id := e.H().Type().EncodeEntity()
	return id == "minecraft:villager" || id == "minecraft:wandering_trader"
}

func isIronGolem(e world.Entity) bool {
	return e.H().Type().EncodeEntity() == "minecraft:iron_golem"
}

var (
	_ Living           = (*Frostbite)(nil)
	_ freezable        = (*Frostbite)(nil)
	_ lootPicker       = (*frostbiteState)(nil)
	_ world.EntityType = frostbiteType{}
)
