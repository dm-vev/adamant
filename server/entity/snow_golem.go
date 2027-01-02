package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/block/cube/trace"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

const snowGolemHealth = 4.0

type snowGolemState struct {
	golemBase
	pumpkin bool
}

type snowGolemConfig struct {
	health             float64
	healthSet, pumpkin bool
}

func (c snowGolemConfig) Apply(d *world.EntityData) {
	if !c.healthSet {
		c.health = snowGolemHealth
	}
	d.Data = &snowGolemState{
		golemBase: golemBase{health: NewHealthManager(c.health, snowGolemHealth), effects: NewEffectManager(), speed: .2},
		pumpkin:   c.pumpkin,
	}
}

func NewSnowGolem(opts world.EntitySpawnOpts) *world.EntityHandle {
	return opts.New(entitySnowGolemType, snowGolemConfig{pumpkin: true})
}

var entitySnowGolemType snowGolemType

type snowGolemType struct{}

func (snowGolemType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	if d.Data == nil {
		snowGolemConfig{pumpkin: true}.Apply(d)
	}
	return &snowGolem{Ent: &Ent{tx: tx, handle: h, data: d}}
}

func (snowGolemType) EncodeEntity() string        { return "minecraft:snow_golem" }
func (snowGolemType) BBox(world.Entity) cube.BBox { return cube.Box(-.35, 0, -.35, .35, 1.9, .35) }

func (snowGolemType) DecodeNBT(n map[string]any, d *world.EntityData) {
	source := readNativeMobExtraState(n)
	if source == nil {
		source = n
	}
	c := snowGolemConfig{pumpkin: true}
	if _, ok := source["Health"]; ok {
		c.health = float64(nbtconv.Float32(source, "Health"))
		c.healthSet = true
	}
	if health, ok := nativeMobAttribute(n, "minecraft:health"); ok {
		c.health, c.healthSet = health.Current, true
	}
	if _, ok := source["Pumpkin"]; ok {
		c.pumpkin = nbtconv.Bool(source, "Pumpkin")
	}
	c.Apply(d)
}

func (snowGolemType) EncodeNBT(d *world.EntityData) map[string]any {
	b := d.Data.(*snowGolemState)
	h := b.health
	attrs := encodeNativeMobAttributes(readNativeMobAttributes(d.NativeNBT), []nativeMobAttr{
		{Name: "minecraft:health", Base: snowGolemHealth, Current: h.Health(), DefaultMin: 0, DefaultMax: snowGolemHealth, Min: 0, Max: snowGolemHealth},
	})
	native := mergeNativeMobNBT(d.NativeNBT, map[string]any{"Health": float32(h.Health()), "Attributes": attrs,
		"Pumpkin": byte(boolByte(b.pumpkin))})
	extraState := mergeNativeMobNBT(readNativeMobExtraState(d.NativeNBT), map[string]any{"Health": float32(h.Health()), "Pumpkin": byte(boolByte(b.pumpkin))})
	return mergeNativeMobExtraState(native, extraState)
}

type snowGolem struct{ *Ent }

func (m *snowGolem) b() *snowGolemState         { return m.Behaviour().(*snowGolemState) }
func (m *snowGolem) Tick(tx *world.Tx, n int64) { m.b().effects.Tick(m, tx); m.Ent.Tick(tx, n) }

func (m *snowGolem) Health() float64        { return m.b().health.Health() }
func (m *snowGolem) MaxHealth() float64     { return m.b().health.MaxHealth() }
func (m *snowGolem) SetMaxHealth(h float64) { m.b().health.SetMaxHealth(h) }
func (m *snowGolem) Dead() bool             { return m.b().dead || m.Health() <= 0 }
func (m *snowGolem) Hurt(d float64, s world.DamageSource) (float64, bool) {
	return m.b().living(m.Ent).Hurt(d, s)
}
func (m *snowGolem) Heal(h float64, s world.HealingSource) float64 {
	return m.b().living(m.Ent).Heal(h, s)
}

func (m *snowGolem) KnockBack(p mgl64.Vec3, f, h float64) {
	m.b().living(m.Ent).KnockBack(p, f, h)
}

func (m *snowGolem) AddEffect(e effect.Effect)                  { m.b().effects.Add(e, m) }
func (m *snowGolem) RemoveEffect(t effect.Type)                 { m.b().effects.Remove(t, m) }
func (m *snowGolem) Effects() []effect.Effect                   { return m.b().effects.Effects() }
func (m *snowGolem) Speed() float64                             { return m.b().speed }
func (m *snowGolem) SetSpeed(v float64)                         { m.b().speed = v }
func (m *snowGolem) HasPumpkin() bool                           { return m.b().pumpkin }
func (m *snowGolem) SetPumpkin(v bool)                          { m.b().pumpkin = v }
func (m *snowGolem) RequiresCustomPersistence() bool            { return false }
func (m *snowGolem) CanBeHitByPiercingWeapon(world.Entity) bool { return true }
func (m *snowGolem) IsSensitiveToWater() bool                   { return true }

func (b *snowGolemState) Tick(e *Ent, tx *world.Tx) *Movement {
	ai := &b.ai
	ai.MovementSpeed = b.speed
	ai.EyeHeight = 1.7
	self := &snowGolem{Ent: e}
	mv := ai.Tick(e, self, b.registerGoals)
	if !b.dead && !e.handle.Closed() {
		b.afterAiStep(ai.Mob(e, self))
	}
	return mv
}

// registerGoals ports SnowGolem.registerGoals.
func (b *snowGolemState) registerGoals(m *Mob) {
	ai := m.AI
	ai.Goals.Add(1, newRangedAttackGoal(1.25, 20, 10, snowGolemThrow))
	stroll := newWaterAvoidingRandomStrollGoal(1)
	stroll.Probability = 1.0000001e-5
	ai.Goals.Add(2, stroll)
	ai.Goals.Add(3, newLookAtPlayerGoal(6))
	ai.Goals.Add(4, newRandomLookAroundGoal())
	ai.Targets.Add(1, newNearestAttackableTargetGoal(isEnemy, true))
}

// afterAiStep handles melting, water damage and the trail of snow.
func (b *snowGolemState) afterAiStep(m *Mob) {
	pos := m.BlockPos()
	if m.tx.Temperature(pos) > 1 {
		b.living(m.Ent).Hurt(1, golemFireDamage{})
	}
	// LivingEntity.baseTick: water and rain hurt a snow golem.
	top := cube.PosFromVec3(m.data.Pos.Add(mgl64.Vec3{0, m.BBox().Height()}))
	if m.InWater() || m.tx.RainingAt(pos) || m.tx.RainingAt(top) {
		b.living(m.Ent).Hurt(1, DrowningDamageSource{})
	}
	if mobGriefingDisabled(m.tx) {
		return
	}
	for i := range 4 {
		x := int(math.Floor(m.data.Pos[0] + float64(i%2*2-1)*.25))
		z := int(math.Floor(m.data.Pos[2] + float64(i/2%2*2-1)*.25))
		p := cube.Pos{x, int(math.Floor(m.data.Pos[1])), z}
		if _, air := m.tx.Block(p).(block.Air); air && snowLayerSurvives(m.tx, p) {
			m.tx.SetBlock(p, block.SnowLayer{Layers: 1}, nil)
			m.tx.EmitGameEvent(world.GameEventBlockPlace, p.Vec3Centre(), world.GameEventContext{Source: m.Self})
		}
	}
}

// snowLayerSurvives ports SnowLayerBlock.canSurvive: snow lies on the full
// top face of a block, or on honey and soul sand, but never on ice.
func snowLayerSurvives(tx *world.Tx, pos cube.Pos) bool {
	below := pos.Side(cube.FaceDown)
	b := tx.Block(below)
	switch b := b.(type) {
	case block.Ice, block.PackedIce, block.Barrier:
		return false
	case block.HoneyBlock, block.SoulSand:
		return true
	case block.SnowLayer:
		return b.Layers == 8
	}
	for _, bb := range b.Model().BBox(below, tx) {
		if bb.Min()[0] <= 0 && bb.Min()[2] <= 0 && bb.Max()[0] >= 1 && bb.Max()[2] >= 1 && bb.Max()[1] >= 1 {
			return true
		}
	}
	return false
}

// snowGolemThrow ports SnowGolem.performRangedAttack: a snow golem throws a
// snowball at the eyes of its target, aimed a little higher with distance.
func snowGolemThrow(m *Mob, target world.Entity, _ float64) {
	tp := target.Position()
	xd := tp[0] - m.data.Pos[0]
	zd := tp[2] - m.data.Pos[2]
	pos := mgl64.Vec3{m.data.Pos[0], m.EyeY() - .1, m.data.Pos[2]}
	yd := entityEyeY(target) - 1.1 - pos[1]
	yo := math.Sqrt(xd*xd+zd*zd) * float64(float32(.2))
	// SnowGolem.rangedAttackUncertainty is 12.
	velocity := shootDirection(m, mgl64.Vec3{xd, yd + yo, zd}, 1.6, 12)
	m.tx.AddEntity(newGolemSnowball(world.EntitySpawnOpts{Position: pos, Velocity: velocity}, m.Self))
	r := m.Random()
	m.tx.PlaySound(m.data.Pos, sound.Custom{Name: "entity.snow_golem.shoot", Volume: 1, Pitch: float64(.4 / (r.NextFloat()*.4 + .8))})
}

type snowballConfigProvider interface {
	snowballConfig(world.Entity) ProjectileBehaviourConfig
}

func newGolemSnowball(opts world.EntitySpawnOpts, owner world.Entity) *world.EntityHandle {
	// Keep the normal snowball's target damage as well as the golem's
	// additional hit callback.
	snowball, _ := DefaultRegistry.Lookup("minecraft:snowball")
	provider, ok := snowball.(snowballConfigProvider)
	if !ok {
		// A replacement registry may supply its own entity type. Keep using
		// the built-in throw settings even when that type has no defaults.
		provider = NewSnowball(world.EntitySpawnOpts{}, nil).Type().(snowballConfigProvider)
	}
	conf := provider.snowballConfig(owner)
	conf.Hit = func(projectile *Ent, tx *world.Tx, result trace.Result) {
		hit, ok := result.(trace.EntityResult)
		if !ok || hit.Entity().H().Type().EncodeEntity() != "minecraft:blaze" {
			return
		}
		attacker, _ := conf.Owner.Entity(tx)
		if living, ok := hit.Entity().(Living); ok {
			living.Hurt(3, ProjectileDamageSource{Projectile: projectile, Owner: attacker})
		}
	}
	return opts.New(snowball, conf)
}

type golemFireDamage struct{}

func (golemFireDamage) ReducedByArmour() bool     { return false }
func (golemFireDamage) ReducedByResistance() bool { return true }
func (golemFireDamage) Fire() bool                { return true }
func (golemFireDamage) IgnoreTotem() bool         { return false }

var _ Living = (*snowGolem)(nil)
var _ world.EntityType = snowGolemType{}

// ShearIfReady ports SnowGolem.readyForShearing and shear: a snow golem that
// wears its pumpkin sheds it.
func (m *snowGolem) ShearIfReady(tx *world.Tx) bool {
	if m.Dead() || !m.HasPumpkin() {
		return false
	}
	m.SetPumpkin(false)
	tx.PlaySound(m.Position(), sound.Custom{Name: "entity.snow_golem.shear", Volume: 1, Pitch: 1})
	dropShorn(tx, EyePosition(m), item.NewStack(block.Pumpkin{Carved: true}, 1))
	return true
}
