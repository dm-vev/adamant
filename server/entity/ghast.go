package entity

import (
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/block/cube/trace"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

var entityGhastType ghastType

type ghastType struct{}
type ghast struct{ *Ent }

func (ghastType) EncodeEntity() string        { return "minecraft:ghast" }
func (ghastType) BBox(world.Entity) cube.BBox { return cube.Box(-2, 0, -2, 2, 4, 2) }

func (ghastType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	if d.Data == nil {
		ghastConfig{}.Apply(d)
	}
	return &ghast{d.Data.(*ghastState).open(tx, h, d)}
}

func NewGhast(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(entityGhastType, ghastConfig{})
}

func (m *ghast) state() *ghastState { return m.Behaviour().(*ghastState) }

const (
	ghastMaxHealth = 10
	ghastBaseSpeed = .06
)

type ghastConfig struct {
	health         float64
	explosionPower int32
}

type ghastState struct {
	elemental
	ghastMove      ghastMoveControl
	explosionPower int32
	charging       bool
}

func (c ghastConfig) Apply(d *world.EntityData) {
	s := &ghastState{explosionPower: max(1, c.explosionPower)}
	s.init(c.health, ghastMaxHealth, ghastBaseSpeed)
	d.Data = s
}

func (ghastType) DecodeNBT(n map[string]any, d *world.EntityData) {
	ghastConfig{
		health:         decodeElementalNBT(n, d),
		explosionPower: nbtconv.Int32(n, "ExplosionPower"),
	}.Apply(d)
}

func (t ghastType) EncodeNBT(d *world.EntityData) map[string]any {
	s := d.Data.(*ghastState)
	n, extra := s.encodeNBT(d, t.EncodeEntity(), ghastMaxHealth, ghastBaseSpeed, 0)
	n["ExplosionPower"], extra["Charge"] = s.explosionPower, s.explosionPower
	return mergeNativeMobExtraState(n, extra)
}

func (m *ghast) Tick(tx *world.Tx, n int64) { m.state().effects.Tick(m, tx); m.Ent.Tick(tx, n) }
func (m *ghast) Health() float64            { return m.state().health.Health() }
func (m *ghast) MaxHealth() float64         { return m.state().health.MaxHealth() }
func (m *ghast) SetMaxHealth(v float64)     { m.state().health.SetMaxHealth(v) }
func (m *ghast) Dead() bool                 { return m.state().dead || m.Health() <= 0 }

func (m *ghast) Hurt(d float64, s world.DamageSource) (float64, bool) {
	if p, ok := s.(ProjectileDamageSource); ok && p.Projectile != nil && p.Projectile.H().Type().EncodeEntity() == "minecraft:fireball" && p.Owner != nil && p.Owner.H().Type().EncodeEntity() == "minecraft:player" {
		return m.state().Hurt(m.Ent, m, 1000, s)
	}
	return m.state().Hurt(m.Ent, m, d, s)
}

func (m *ghast) Heal(h float64, _ world.HealingSource) float64 { return m.state().heal(h) }
func (m *ghast) KnockBack(src mgl64.Vec3, f, h float64)        { knockBack(m.Ent, src, f, h) }
func (m *ghast) AddEffect(e effect.Effect)                     { m.state().effects.Add(e, m) }
func (m *ghast) RemoveEffect(t effect.Type)                    { m.state().effects.Remove(t, m) }
func (m *ghast) Effects() []effect.Effect                      { return m.state().effects.Effects() }
func (m *ghast) Speed() float64                                { return m.state().speed }
func (m *ghast) SetSpeed(v float64)                            { m.state().speed = v }

// Charging reports if the ghast opens its mouth to shoot a fireball.
func (m *ghast) Charging() bool { return m.state().charging }

type ghastFireballBehaviour struct{ *ProjectileBehaviour }
type ghastFireballType struct{}

func (b *ghastFireballBehaviour) Apply(d *world.EntityData) { d.Data = b }
func (b *ghastFireballBehaviour) Attack(e *Ent, attacker world.Entity, tx *world.Tx) {
	if attacker == nil || attacker.H().Type().EncodeEntity() != "minecraft:player" {
		return
	}
	deflectGhastFireball(b, e, attacker, tx)
}

type deflectableProjectile interface {
	resetProjectileOwner(*world.EntityHandle)
}

func deflectGhastFireball(b deflectableProjectile, e *Ent, attacker world.Entity, tx *world.Tx) {
	direction := attacker.Rotation().Vec3()
	if direction.LenSqr() == 0 {
		direction = e.Position().Sub(EyePosition(attacker))
		if direction.LenSqr() == 0 {
			return
		}
	}
	b.resetProjectileOwner(attacker.H())
	e.SetVelocity(direction.Normalize().Mul(1.5))
	tx.PlaySound(e.Position(), sound.Custom{Name: "entity.ghast.shoot", Volume: 1, Pitch: 1})
}

var entityGhastFireballType ghastFireballType

func ghastFireballHit(e *Ent, tx *world.Tx, target trace.Result) {
	if entityResult, ok := target.(trace.EntityResult); ok {
		if gh, ok := entityResult.Entity().(*ghast); ok {
			if behaviour, ok := e.Behaviour().(*ghastFireballBehaviour); ok && behaviour.Owner() != nil {
				if owner, ok := behaviour.Owner().Entity(tx); ok && owner.H().Type().EncodeEntity() == "minecraft:player" {
					gh.Hurt(1000, ProjectileDamageSource{Projectile: e, Owner: owner})
					return
				}
			}
		}
	}
	(block.ExplosionConfig{SpawnFire: true, NoBlockDamage: mobGriefingDisabled(tx)}).Explode(tx, world.NewEntityExplosionSource(e, 1))
	tx.PlaySound(e.Position(), sound.Custom{Name: "entity.generic.explode", Volume: 1, Pitch: 1})
}
func (ghastFireballType) EncodeEntity() string { return "minecraft:fireball" }
func (ghastFireballType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	if d.Data == nil {
		d.Data = (&ghastFireballBehaviour{ProjectileBehaviour: (&ProjectileBehaviourConfig{Acceleration: .1, Damage: -1, Hit: ghastFireballHit}).New()})
	}
	return &Ent{tx: tx, handle: h, data: d}
}
func (ghastFireballType) BBox(world.Entity) cube.BBox { return cube.Box(-.25, 0, -.25, .25, .5, .25) }
func (ghastFireballType) DecodeNBT(_ map[string]any, d *world.EntityData) {
	d.Data = &ghastFireballBehaviour{ProjectileBehaviour: (&ProjectileBehaviourConfig{Acceleration: .1, Damage: -1, Hit: ghastFireballHit}).New()}
}
func (ghastFireballType) EncodeNBT(*world.EntityData) map[string]any { return nil }
func NewGhastFireball(o world.EntitySpawnOpts, owner world.Entity) *world.EntityHandle {
	var ownerHandle *world.EntityHandle
	if owner != nil {
		ownerHandle = owner.H()
	}
	conf := ProjectileBehaviourConfig{Owner: ownerHandle, Acceleration: .1, Damage: -1, Hit: ghastFireballHit}
	return o.New(entityGhastFireballType, &ghastFireballBehaviour{ProjectileBehaviour: conf.New()})
}

var _ world.EntityType = ghastType{}
var _ world.EntityType = ghastFireballType{}
var _ Living = (*ghast)(nil)
