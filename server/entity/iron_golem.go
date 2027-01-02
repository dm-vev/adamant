package entity

import (
	"encoding/binary"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

const ironGolemHealth = 100.0

type ironGolemState struct {
	golemBase
	neutralAnger
	playerCreated bool
	// offerFlowerTick counts down from 400 while the golem holds out a poppy.
	offerFlowerTick uint16
}

type ironGolemConfig struct {
	health                   float64
	healthSet, playerCreated bool
	angerTarget              string
	angerTicks               int
}

func (c ironGolemConfig) Apply(d *world.EntityData) {
	if !c.healthSet {
		c.health = ironGolemHealth
	}
	b := &ironGolemState{
		golemBase:     golemBase{health: NewHealthManager(c.health, ironGolemHealth), effects: NewEffectManager(), speed: .25},
		playerCreated: c.playerCreated,
	}
	if target, err := uuid.Parse(c.angerTarget); err == nil && c.angerTicks > 0 {
		b.angerTarget, b.angerTicks = target, c.angerTicks
	}
	d.Data = b
}

func NewIronGolem(opts world.EntitySpawnOpts) *world.EntityHandle {
	return opts.New(entityIronGolemType, ironGolemConfig{})
}

var entityIronGolemType ironGolemType

type ironGolemType struct{}

func (ironGolemType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	if d.Data == nil {
		ironGolemConfig{}.Apply(d)
	}
	return &ironGolem{Ent: &Ent{tx: tx, handle: h, data: d}}
}

func (ironGolemType) EncodeEntity() string        { return "minecraft:iron_golem" }
func (ironGolemType) BBox(world.Entity) cube.BBox { return cube.Box(-.7, 0, -.7, .7, 2.7, .7) }

func (ironGolemType) DecodeNBT(n map[string]any, d *world.EntityData) {
	source := readNativeMobExtraState(n)
	if source == nil {
		source = n
	}
	c := ironGolemConfig{}
	if _, ok := source["Health"]; ok {
		c.health = float64(nbtconv.Float32(source, "Health"))
		c.healthSet = true
	}
	if health, ok := nativeMobAttribute(n, "minecraft:health"); ok {
		c.health, c.healthSet = health.Current, true
	}
	c.playerCreated = nbtconv.Bool(source, "PlayerCreated")
	c.angerTarget = golemUUIDString(source["AngryAt"])
	c.angerTicks = int(nbtconv.Int32(source, "AngerTime"))
	c.Apply(d)
}

func (ironGolemType) EncodeNBT(d *world.EntityData) map[string]any {
	b := d.Data.(*ironGolemState)
	h := b.health
	attrs := encodeNativeMobAttributes(readNativeMobAttributes(d.NativeNBT), []nativeMobAttr{
		{Name: "minecraft:health", Base: ironGolemHealth, Current: h.Health(), DefaultMin: 0, DefaultMax: ironGolemHealth, Min: 0, Max: ironGolemHealth},
	})
	extraState := map[string]any{"Health": float32(h.Health()), "PlayerCreated": byte(boolByte(b.playerCreated)),
		"AngerTime": int32(b.angerTicks)}
	var target []int32
	if b.angerTarget != uuid.Nil {
		target = golemUUIDNBT(b.angerTarget.String())
	}
	if target != nil && b.angerTicks > 0 {
		extraState["AngryAt"] = target
	}
	native := mergeNativeMobNBT(d.NativeNBT, map[string]any{"Health": float32(h.Health()), "Attributes": attrs,
		"PlayerCreated": byte(boolByte(b.playerCreated)), "IsAngry": byte(boolByte(b.angerTicks > 0))})
	state := mergeNativeMobNBT(readNativeMobExtraState(d.NativeNBT), extraState)
	if target == nil || b.angerTicks <= 0 {
		delete(state, "AngryAt")
	}
	return mergeNativeMobExtraState(native, state)
}

func golemUUIDNBT(raw string) []int32 {
	id, err := uuid.Parse(raw)
	if err != nil {
		return nil
	}
	return []int32{int32(binary.BigEndian.Uint32(id[0:4])), int32(binary.BigEndian.Uint32(id[4:8])), int32(binary.BigEndian.Uint32(id[8:12])), int32(binary.BigEndian.Uint32(id[12:16]))}
}

func golemUUIDString(raw any) string {
	parts, ok := raw.([]int32)
	if !ok || len(parts) != 4 {
		if text, ok := raw.(string); ok {
			id, err := uuid.Parse(text)
			if err == nil {
				return id.String()
			}
		}
		return ""
	}
	var bytes [16]byte
	for i, part := range parts {
		binary.BigEndian.PutUint32(bytes[i*4:], uint32(part))
	}
	id, err := uuid.FromBytes(bytes[:])
	if err != nil {
		return ""
	}
	return id.String()
}

type ironGolem struct{ *Ent }

func (m *ironGolem) b() *ironGolemState         { return m.Behaviour().(*ironGolemState) }
func (m *ironGolem) Tick(tx *world.Tx, n int64) { m.b().effects.Tick(m, tx); m.Ent.Tick(tx, n) }

func (m *ironGolem) Health() float64        { return m.b().health.Health() }
func (m *ironGolem) MaxHealth() float64     { return m.b().health.MaxHealth() }
func (m *ironGolem) SetMaxHealth(h float64) { m.b().health.SetMaxHealth(h) }
func (m *ironGolem) Dead() bool             { return m.b().dead || m.Health() <= 0 }
func (m *ironGolem) Hurt(d float64, s world.DamageSource) (float64, bool) {
	return m.b().living(m.Ent).Hurt(d, s)
}
func (m *ironGolem) Heal(h float64, s world.HealingSource) float64 {
	return m.b().living(m.Ent).Heal(h, s)
}

// KnockBack does nothing: iron golems resist all knockback.
func (m *ironGolem) KnockBack(mgl64.Vec3, float64, float64) {}

func (m *ironGolem) AddEffect(e effect.Effect)                  { m.b().effects.Add(e, m) }
func (m *ironGolem) RemoveEffect(t effect.Type)                 { m.b().effects.Remove(t, m) }
func (m *ironGolem) Effects() []effect.Effect                   { return m.b().effects.Effects() }
func (m *ironGolem) Speed() float64                             { return m.b().speed }
func (m *ironGolem) SetSpeed(v float64)                         { m.b().speed = v }
func (m *ironGolem) PlayerCreated() bool                        { return m.b().playerCreated }
func (m *ironGolem) SetPlayerCreated(v bool)                    { m.b().playerCreated = v }
func (m *ironGolem) CanBeHitByPiercingWeapon(world.Entity) bool { return true }
func (m *ironGolem) IsSensitiveToWater() bool                   { return false }

// OfferFlower reports whether the golem is currently offering a flower.
func (m *ironGolem) OfferFlower() bool { return m.b().offerFlowerTick > 0 }

func (m *ironGolem) Interact(tx *world.Tx, u item.User, ctx *item.UseContext) bool {
	if u == nil {
		return false
	}
	main, _ := u.HeldItems()
	if _, ok := main.Item().(item.IronIngot); !ok || main.Empty() {
		return false
	}
	if m.Health() >= m.MaxHealth() {
		return false
	}
	m.Heal(25, nil)
	ctx.SubtractFromCount(1)
	tx.PlaySound(m.Position(), sound.Custom{Name: "entity.iron_golem.repair", Volume: 1, Pitch: 1})
	return true
}

func (m *ironGolem) forgive(id string) { b := m.b(); b.forgiveAnger(&b.ai, id) }

func (b *ironGolemState) Tick(e *Ent, tx *world.Tx) *Movement {
	ai := &b.ai
	ai.MovementSpeed = b.speed
	ai.EyeHeight, ai.StepHeight = 2.295, 1
	self := &ironGolem{Ent: e}
	mv := ai.Tick(e, self, b.registerGoals)
	if !b.dead && !e.handle.Closed() {
		b.afterAiStep(ai.Mob(e, self))
	}
	return mv
}

// registerGoals ports IronGolem.registerGoals.
func (b *ironGolemState) registerGoals(m *Mob) {
	ai := m.AI
	ai.Goals.Add(1, newMeleeAttackGoal(1, true))
	ai.Goals.Add(2, &moveTowardsTargetGoal{goalFlags: goalFlags{GoalMove}, speed: .9, within: 32})
	back := newRandomStrollGoal(.6)
	back.Interval, back.CheckNoActionTime = 10, false
	back.Position = moveBackToVillagePosition
	ai.Goals.Add(2, moveBackToVillageGoal{back})
	stroll := newRandomStrollGoal(.6)
	stroll.Interval, stroll.CheckNoActionTime = 240, false
	stroll.Position = golemStrollInVillagePosition
	ai.Goals.Add(4, stroll)
	ai.Goals.Add(5, &offerFlowerGoal{goalFlags: goalFlags{GoalMove | GoalLook}, golem: b})
	ai.Goals.Add(7, newLookAtPlayerGoal(6))
	ai.Goals.Add(8, newRandomLookAroundGoal())
	ai.Targets.Add(1, &defendVillageTargetGoal{targetGoal: newTargetGoal(false, true)})
	ai.Targets.Add(2, newHurtByTargetGoal())
	angry := newNearestAttackableTargetGoal(nil, true)
	angry.Selector = func(m *Mob, target world.Entity) bool { return b.angryAt(m, target) }
	ai.Targets.Add(3, angry)
	enemies := newNearestAttackableTargetGoal(func(e world.Entity) bool {
		return isEnemy(e) && e.H().Type().EncodeEntity() != "minecraft:creeper"
	}, false)
	enemies.RandomInterval = reducedTickDelay(5)
	ai.Targets.Add(3, enemies)
	ai.Targets.Add(4, &resetUniversalAngerTargetGoal{lastHurtByPlayer: -1})
}

// canAttackEntity ports IronGolem.canAttack: a golem a player built never
// attacks players, and no iron golem attacks creepers.
func (b *ironGolemState) canAttackEntity(_ *Mob, target world.Entity) bool {
	if b.playerCreated && isPlayerEntity(target) {
		return false
	}
	return target.H().Type().EncodeEntity() != "minecraft:creeper"
}

// doHurtTarget ports IronGolem.doHurtTarget: an iron golem hits for 7.5 to
// 21.5 damage and flings its target up.
func (b *ironGolemState) doHurtTarget(m *Mob, target world.Entity) bool {
	l, ok := target.(Living)
	if !ok {
		return false
	}
	b.living(m.Ent).viewAction(SwingArmAction{})
	damage := 7.5 + float64(m.Random().NextInt(15))
	if _, hurt := l.Hurt(damage, AttackDamageSource{Attacker: m.Self}); !hurt {
		return false
	}
	if isPlayerEntity(target) {
		// Vanilla IronGolem.doHurtTarget combines melee knockback (0.4) with
		// the extra +0.4 upward fling in a single impulse scaled by resistance.
		l.KnockBack(m.data.Pos, 0.4, 0.8)
	} else {
		l.KnockBack(m.data.Pos, 0.4, 0.4)
		if v, ok := target.(interface {
			Velocity() mgl64.Vec3
			SetVelocity(mgl64.Vec3)
		}); ok {
			fling := 0.4 * max(0, 1-entityKnockbackResistance(target))
			v.SetVelocity(v.Velocity().Add(mgl64.Vec3{0, fling}))
		}
	}
	m.tx.PlaySound(m.data.Pos, sound.Custom{Name: "entity.iron_golem.attack", Volume: 1, Pitch: 1})
	return true
}

// afterAiStep updates the flower offer, persistent anger and collision targets.
func (b *ironGolemState) afterAiStep(m *Mob) {
	if b.offerFlowerTick > 0 {
		b.offerFlowerTick--
	}
	b.updatePersistentAnger(m, true)
	// IronGolem.doPush: an enemy the golem pushes away one time in 20
	// becomes its target.
	box := m.BBox()
	for e := range m.tx.EntitiesWithin(box) {
		if e.H() == m.H() || !isEnemy(e) || e.H().Type().EncodeEntity() == "minecraft:creeper" || !pushable(e) {
			continue
		}
		if e.H().Type().BBox(e).Translate(e.Position()).IntersectsWith(box) && m.Random().NextInt(20) == 0 {
			m.SetTarget(e)
		}
	}
}

var _ Living = (*ironGolem)(nil)
var _ world.EntityType = ironGolemType{}
