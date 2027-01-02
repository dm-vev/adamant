package entity

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// PhantomType is the insomnia-spawned Phantom.
var entityPhantomType phantomType

type phantomType struct{}

func (phantomType) EncodeEntity() string { return "minecraft:phantom" }
func (phantomType) BBox(e world.Entity) cube.BBox {
	size := 0
	if ph, ok := e.(*phantom); ok {
		size = ph.state().size
	}
	scale := 1 + .15*float64(size)
	return cube.Box(-.45*scale, 0, -.45*scale, .45*scale, .5*scale, .45*scale)
}
func (phantomType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	if d.Data == nil {
		phantomConfig{}.Apply(d)
	}
	s := d.Data.(*phantomState)
	if h != nil && !s.randomSeeded {
		s.random, s.randomSeeded = openRandom(tx, h), true
	}
	return &phantom{Ent: &Ent{tx: tx, handle: h, data: d}}
}
func (phantomType) DecodeNBT(n map[string]any, d *world.EntityData) {
	c := phantomConfig{
		health: nativeBossHealth(n, 20),
		size:   int(nbtconv.Int32(n, "Size")),
		attack: int(nbtconv.Int32(n, "Attack")),
		target: nbtconv.Int64(n, "Target"),
	}
	if j := readNativeMobExtraState(n); j != nil {
		if _, ok := j["Size"]; ok {
			c.size = int(nbtconv.Int32(j, "Size"))
		}
		if _, ok := j["Attack"]; ok {
			c.attack = int(nbtconv.Int32(j, "Attack"))
		}
		if _, ok := j["Target"]; ok {
			c.target = nbtconv.Int64(j, "Target")
		}
	}
	c.Apply(d)
	d.Data.(*phantomState).speed = nativeBossMovementSpeed(n, phantomBaseMovementSpeed)
	if _, ok := n["AnchorX"]; ok {
		s := d.Data.(*phantomState)
		s.anchor = mgl64.Vec3{nbtconv.Float64(n, "AnchorX"), nbtconv.Float64(n, "AnchorY"), nbtconv.Float64(n, "AnchorZ")}
		s.anchorSet = true
	}
}
func (phantomType) EncodeNBT(d *world.EntityData) map[string]any {
	s := d.Data.(*phantomState)
	maxHealth := s.health.MaxHealth()
	attrs := []nativeMobAttr{
		{Name: "minecraft:health", Base: maxHealth, Current: s.health.Health(), DefaultMin: 0, DefaultMax: maxHealth, Min: 0, Max: maxHealth},
		{Name: "minecraft:movement", Base: phantomBaseMovementSpeed, Current: s.speed, DefaultMin: 0, DefaultMax: 1024, Min: 0, Max: 1024},
		{Name: "minecraft:follow_range", Base: 64, Current: 64, DefaultMin: 0, DefaultMax: 2048, Min: 0, Max: 2048},
		{Name: "minecraft:attack_damage", Base: float64(6 + s.size), Current: float64(6 + s.size), DefaultMin: 0, DefaultMax: 2048, Min: 0, Max: 2048},
	}
	n := encodeBossNBT(d, attrs, map[string]any{"Size": int32(s.size), "Attack": int32(s.attack), "Target": s.target})
	if s.anchorSet {
		n["AnchorX"], n["AnchorY"], n["AnchorZ"] = float64(s.anchor[0]), float64(s.anchor[1]), float64(s.anchor[2])
	}
	return n
}

type phantomConfig struct {
	health       float64
	size, attack int
	target       int64
}

func (c phantomConfig) Apply(d *world.EntityData) {
	size := max(0, min(64, c.size))
	const maxHealth = 20
	health := c.health
	if health <= 0 {
		health = maxHealth
	}
	d.Data = &phantomState{health: NewHealthManager(health, maxHealth), effects: NewEffectManager(), speed: phantomBaseMovementSpeed, mc: &MovementComputer{Gravity: 0, Drag: .02, DragBeforeGravity: true}, random: vanilla.NewLegacyRandom(0), size: size, attack: c.attack, target: c.target}
}

type phantomState struct {
	health  *HealthManager
	effects *EffectManager
	speed   float64
	mc      *MovementComputer
	random  vanilla.Random
	// randomSeeded is set once random has been seeded.
	randomSeeded bool
	size, attack int
	target       int64
	anchor       mgl64.Vec3
	anchorSet    bool
	dead         bool

	ai         MobAI
	phase      phantomPhase
	moveTarget mgl64.Vec3
}
type phantom struct{ *Ent }

func NewPhantom(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(entityPhantomType, phantomConfig{})
}
func (*phantom) SpeciesType() world.EntityType { return entityPhantomType }
func (p *phantom) state() *phantomState        { return p.Behaviour().(*phantomState) }
func (p *phantom) Tick(tx *world.Tx, n int64)  { p.state().effects.Tick(p, tx); p.Ent.Tick(tx, n) }
func (p *phantom) Health() float64             { return p.state().health.Health() }
func (p *phantom) MaxHealth() float64          { return p.state().health.MaxHealth() }
func (p *phantom) SetMaxHealth(v float64)      { p.state().health.SetMaxHealth(v) }
func (p *phantom) Dead() bool                  { return p.state().dead || p.Health() <= 0 }
func (p *phantom) Heal(v float64, _ world.HealingSource) float64 {
	if v <= 0 || p.Dead() {
		return 0
	}
	old := p.Health()
	p.state().health.AddHealth(v)
	return p.Health() - old
}
func (p *phantom) KnockBack(src mgl64.Vec3, f, h float64) {
	knockBack(p, src, f, h)
}
func (p *phantom) AddEffect(e effect.Effect) {
	if e.Type() != effect.Poison && e.Type() != effect.FatalPoison {
		p.state().effects.Add(e, p)
	}
}
func (p *phantom) RemoveEffect(t effect.Type) { p.state().effects.Remove(t, p) }
func (p *phantom) Effects() []effect.Effect   { return p.state().effects.Effects() }
func (p *phantom) Speed() float64             { return p.state().speed }
func (p *phantom) SetSpeed(v float64) {
	if !isFiniteFloat(v) {
		return
	}
	p.state().speed = max(0, min(1024, v))
}
func (p *phantom) viewAction(a world.EntityAction) {
	world.BroadcastEntityAction(p.tx, p, a)
}
func (p *phantom) FinalizeSpawn(_ string, _ *vanilla.Random) {
	s := p.state()
	s.anchor = cube.PosFromVec3(p.Position()).Add(cube.Pos{0, 5, 0}).Vec3()
	s.anchorSet = true
}
func (s *phantomState) Tick(e *Ent, tx *world.Tx) *Movement { return s.aiTick(e, tx) }
func (p *phantom) Hurt(d float64, src world.DamageSource) (float64, bool) {
	if p.Dead() || d < 0 {
		return 0, false
	}
	s := p.state()
	d, ok := s.ai.DamageCooldown(p.tx, d)
	if !ok {
		return 0, false
	}
	if d, ok = mobEffectDamage(s.effects, d, src); !ok {
		return 0, false
	}
	s.health.AddHealth(-d)
	s.ai.Hurt(src)
	p.viewAction(HurtAction{})
	onMobHurt(p.tx, p)
	if p.Dead() {
		s.dead = true
		p.viewAction(DeathAction{})
		p.dropSourceLoot(src)
		_ = p.CloseIn(p.tx)
	}
	return d, true
}

func (p *phantom) dropSourceLoot(src world.DamageSource) { dropAllDeathLoot(p.tx, p, src) }

func (b *phantomState) effectManager() *EffectManager { return b.effects }

var _ world.EntityType = phantomType{}
var _ Living = (*phantom)(nil)
