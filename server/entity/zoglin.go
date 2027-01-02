package entity

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

var zoglinType zoglinEntityType

type zoglinEntityType struct{}
type zoglin struct{ *Ent }

func (zoglinEntityType) EncodeEntity() string { return "minecraft:zoglin" }

func (zoglinEntityType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	if d.Data == nil {
		zoglinConfig{}.Apply(d)
	}
	return &zoglin{&Ent{tx: tx, handle: h, data: d}}
}

func (zoglinEntityType) BBox(e world.Entity) cube.BBox {
	if z, ok := e.(*zoglin); ok && z.Baby() {
		return cube.Box(-.375, 0, -.375, .375, .85, .375)
	}
	return cube.Box(-.7, 0, -.7, .7, 1.4, .7)
}

func NewZoglin(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(zoglinType, zoglinConfig{})
}

func (z *zoglin) beast() *zoglinState           { return z.Behaviour().(*zoglinState) }
func (z *zoglin) SpeciesType() world.EntityType { return zoglinType }

type zoglinState struct {
	health  *HealthManager
	effects *EffectManager
	ai      MobAI
	br      *brain
	age     int
	// attackAnimation is HoglinBase.getAttackAnimationRemainingTicks.
	attackAnimation int
	speed           float64
	dead            bool
}

type zoglinConfig struct {
	health float64
	age    int
}

func (c zoglinConfig) Apply(d *world.EntityData) {
	h := 40.0
	if c.health > 0 {
		h = c.health
	}
	d.Data = &zoglinState{
		health: NewHealthManager(h, 40), effects: NewEffectManager(), speed: .3,
		age: c.age, br: newZoglinBrain(),
	}
}

func (zoglinEntityType) AttributeDefaults() []nativeMobAttr {
	const health, speed, damage = 40, .3, 6
	return []nativeMobAttr{
		{Name: "minecraft:health", Base: health, Current: health, DefaultMax: health, Max: health},
		{Name: "minecraft:movement", Base: speed, Current: speed, DefaultMax: speed, Max: speed},
		{Name: "minecraft:attack_damage", Base: damage, Current: damage, DefaultMax: damage, Max: damage},
	}
}

func (zoglinEntityType) DecodeNBT(n map[string]any, d *world.EntityData) {
	j := readNativeMobExtraState(n)
	if j == nil {
		j = n
	}
	age := int(nbtconv.Int32(j, "Age"))
	if age == 0 && nbtconv.Bool(j, "IsBaby") {
		age = -24000
	}
	c := zoglinConfig{age: age}
	if x, ok := nativeMobAttribute(n, "minecraft:health"); ok {
		c.health = x.Current
	} else if _, ok := j["Health"]; ok {
		c.health = float64(nbtconv.Float32(j, "Health"))
	}
	c.Apply(d)
}

func (t zoglinEntityType) EncodeNBT(d *world.EntityData) map[string]any {
	s := d.Data.(*zoglinState)
	attrs := t.AttributeDefaults()
	attrs[0].Current = s.health.Health()
	attrs[1].Current = s.speed
	native := map[string]any{
		"Attributes": encodeNativeMobAttributes(readNativeMobAttributes(d.NativeNBT), attrs),
		"IsBaby":     byte(boolByte(s.age < 0)),
	}
	out := mergeNativeMobNBT(d.NativeNBT, native)
	j := readNativeMobExtraState(d.NativeNBT)
	if j == nil {
		j = make(map[string]any)
	}
	j["Age"] = int32(s.age)
	delete(j, "AttackCooldown")
	return mergeNativeMobExtraState(out, j)
}

func (z *zoglin) Tick(tx *world.Tx, n int64)           { z.beast().effects.Tick(z, tx); z.Ent.Tick(tx, n) }
func (z *zoglin) Age() int                             { return z.beast().age }
func (z *zoglin) Baby() bool                           { return z.Age() < 0 }
func (z *zoglin) Health() float64                      { return z.beast().health.Health() }
func (z *zoglin) MaxHealth() float64                   { return z.beast().health.MaxHealth() }
func (z *zoglin) SetMaxHealth(v float64)               { z.beast().health.SetMaxHealth(v) }
func (z *zoglin) Dead() bool                           { return z.beast().dead || z.Health() <= 0 }
func (z *zoglin) KnockBack(p mgl64.Vec3, f, k float64) { knockBack(z, p, f, k) }
func (z *zoglin) AddEffect(e effect.Effect)            { z.beast().effects.Add(e, z) }
func (z *zoglin) RemoveEffect(t effect.Type)           { z.beast().effects.Remove(t, z) }
func (z *zoglin) Effects() []effect.Effect             { return z.beast().effects.Effects() }
func (z *zoglin) Speed() float64                       { return z.beast().speed }
func (z *zoglin) SetSpeed(v float64)                   { z.beast().speed = v }

func (z *zoglin) Heal(v float64, _ world.HealingSource) float64 {
	if v <= 0 {
		return 0
	}
	health := z.beast().health
	old := health.Health()
	health.AddHealth(v)
	return health.Health() - old
}

func (z *zoglin) viewAction(a world.EntityAction) {
	if mob, ok := z.handle.Entity(z.tx); ok {
		world.BroadcastEntityAction(z.tx, mob, a)
	}
}

func (z *zoglin) Hurt(d float64, src world.DamageSource) (float64, bool) {
	b := z.beast()
	if d < 0 || b.dead || (src.Fire() && z.FireImmune()) {
		return 0, false
	}
	var ok bool
	if d, ok = b.ai.DamageCooldown(z.tx, d); !ok {
		return 0, false
	}
	if d, ok = mobEffectDamage(b.effects, d, src); !ok {
		return 0, false
	}
	b.health.AddHealth(-d)
	b.ai.Hurt(src)
	z.viewAction(HurtAction{})
	onMobHurt(z.tx, z)
	if b.health.Health() <= 0 {
		b.dead = true
		z.viewAction(DeathAction{})
		dropAllDeathLoot(z.tx, z, src)
		_ = z.CloseIn(z.tx)
		return d, true
	}
	if attacker, ok := mobKiller(src).(Living); ok && attacker != nil {
		m := b.ai.Mob(z.Ent, z)
		if m.CanAttack(attacker) && !otherTargetMuchFurther(m, attacker, 4) {
			// Zoglin.hurtServer.
			m.brain().erase(memCantReachWalkTargetSince)
			m.brain().setWithExpiry(memAttackTarget, attacker.H(), 200)
		}
	}
	return d, true
}

// KnockbackResistance returns the knockback resistance of the zoglin.
func (z *zoglin) KnockbackResistance() float64 { return .6 }

func (z *zoglin) FinalizeSpawn(_ string, _ *vanilla.Random) {}

func (s *zoglinState) mobAI() *MobAI                 { return &s.ai }
func (s *zoglinState) brain() *brain                 { return s.br }
func (b *zoglinState) effectManager() *EffectManager { return b.effects }

func (s *zoglinState) Tick(e *Ent, tx *world.Tx) *Movement {
	self := &zoglin{e}
	s.ai.MovementSpeed = s.speed
	if s.age < 0 {
		// Hoglin.BABY_DIMENSIONS.
		s.ai.EyeHeight = .625
	} else {
		s.ai.EyeHeight = 0
	}
	return s.ai.Tick(e, self, nil)
}

func (s *zoglinState) customServerAiStep(m *Mob) {
	old, _ := s.br.activeNonCore()
	s.br.tick(m)
	// Zoglin.updateActivity.
	s.br.setActiveToFirstValid(activityFight, activityIdle)
	if now, _ := s.br.activeNonCore(); now == activityFight && old != activityFight {
		s.makeSound(m, "entity.zoglin.angry")
	}
	m.SetAggressive(s.br.has(memAttackTarget))
}

// afterAiStep counts down the attack animation of the zoglin, as aiStep.
func (s *zoglinState) afterAiStep(*Mob) {
	if s.attackAnimation > 0 {
		s.attackAnimation--
	}
}

// makeSound ports Mob.makeSound.
func (s *zoglinState) makeSound(m *Mob, name string) {
	r := m.Random()
	pitch := float64((r.NextFloat()-r.NextFloat())*.2 + 1)
	if s.age < 0 {
		pitch = float64((r.NextFloat()-r.NextFloat())*.2 + 1.5)
	}
	m.tx.PlaySound(m.data.Pos, sound.Custom{Name: name, Volume: 1, Pitch: pitch})
}

func (s *zoglinState) doHurtTarget(m *Mob, target world.Entity) bool {
	l, ok := target.(Living)
	if !ok {
		return false
	}
	s.attackAnimation = 10
	s.makeSound(m, "entity.zoglin.attack")
	return hoglinAttack(m, l, s.age < 0)
}

// newZoglinBrain ports the brain of Zoglin.
func newZoglinBrain() *brain {
	br := newBrain(nearestLivingEntitySensor{}, playerSensor{})
	br.addActivity(activityCore, 0, newLookAtTargetSink(45, 90), newMoveToTargetSink(150, 250, nil))
	br.addActivity(activityIdle, 10,
		newStartAttacking(nil, func(m *Mob) world.Entity {
			v := visibleLiving(m)
			if v == nil {
				return nil
			}
			return v.findClosest(m, func(e world.Entity) bool {
				return e.H().Type() != zoglinType && e.H().Type().EncodeEntity() != "minecraft:creeper" && sensorAttackable(m, e)
			})
		}),
		newSetEntityLookTargetSometimes(nil, 8, uniformInt{30, 60}),
		newRunOne(nil,
			weightedBehavior{newRandomStroll(.4, true), 2},
			weightedBehavior{newSetWalkTargetFromLookTarget(nil, constSpeed(.4), 3), 2},
			weightedBehavior{newDoNothing(30, 60), 1},
		),
	)
	br.addActivityWith(activityFight, prioritiesFrom(10,
		newSetWalkTargetFromAttackTargetIfTargetOutOfReach(constSpeed(1)),
		newTriggerIf(func(m *Mob) bool { return !mobBaby(m.Self) }, newMeleeAttack(40)),
		newTriggerIf(func(m *Mob) bool { return mobBaby(m.Self) }, newMeleeAttack(15)),
		newStopAttackingIfTargetInvalid(nil, nil, true),
	), []memoryCondition{{memAttackTarget, memPresent}}, []memoryType{memAttackTarget})
	return br
}

var _ world.EntityType = zoglinEntityType{}
var _ Living = (*zoglin)(nil)
