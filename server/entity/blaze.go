package entity

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

var entityBlazeType blazeType

type blazeType struct{}
type blaze struct{ *Ent }

func (blazeType) EncodeEntity() string        { return "minecraft:blaze" }
func (blazeType) BBox(world.Entity) cube.BBox { return cube.Box(-.3, 0, -.3, .3, 1.8, .3) }

func (blazeType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	if d.Data == nil {
		blazeConfig{}.Apply(d)
	}
	return &blaze{d.Data.(*blazeState).open(tx, h, d)}
}

func NewBlaze(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(entityBlazeType, blazeConfig{})
}

func (m *blaze) state() *blazeState { return m.Behaviour().(*blazeState) }

const (
	blazeMaxHealth    = 20
	blazeBaseSpeed    = .23
	blazeAttackDamage = 6
)

type blazeConfig struct {
	health float64
}

type blazeState struct {
	elemental
	// A blaze changes the height it seeks above its target every five seconds.
	heightOffset float64
	heightTimer  int
	charging     bool
}

func (c blazeConfig) Apply(d *world.EntityData) {
	s := &blazeState{heightOffset: .5}
	s.init(c.health, blazeMaxHealth, blazeBaseSpeed)
	d.Data = s
}

func (blazeType) DecodeNBT(n map[string]any, d *world.EntityData) {
	blazeConfig{health: decodeElementalNBT(n, d)}.Apply(d)
}

func (t blazeType) EncodeNBT(d *world.EntityData) map[string]any {
	s := d.Data.(*blazeState)
	n, extra := s.encodeNBT(d, t.EncodeEntity(), blazeMaxHealth, blazeBaseSpeed, blazeAttackDamage)
	return mergeNativeMobExtraState(n, extra)
}

func (m *blaze) Tick(tx *world.Tx, n int64) { m.state().effects.Tick(m, tx); m.Ent.Tick(tx, n) }
func (m *blaze) Health() float64            { return m.state().health.Health() }
func (m *blaze) MaxHealth() float64         { return m.state().health.MaxHealth() }
func (m *blaze) SetMaxHealth(v float64)     { m.state().health.SetMaxHealth(v) }
func (m *blaze) Dead() bool                 { return m.state().dead || m.Health() <= 0 }

func (m *blaze) Hurt(d float64, s world.DamageSource) (float64, bool) {
	return m.state().Hurt(m.Ent, m, d, s)
}

func (m *blaze) Heal(h float64, _ world.HealingSource) float64 { return m.state().heal(h) }
func (m *blaze) KnockBack(src mgl64.Vec3, f, h float64)        { knockBack(m.Ent, src, f, h) }
func (m *blaze) AddEffect(e effect.Effect)                     { m.state().effects.Add(e, m) }
func (m *blaze) RemoveEffect(t effect.Type)                    { m.state().effects.Remove(t, m) }
func (m *blaze) Effects() []effect.Effect                      { return m.state().effects.Effects() }
func (m *blaze) Speed() float64                                { return m.state().speed }
func (m *blaze) SetSpeed(v float64)                            { m.state().speed = v }

// IsSensitiveToWater reports that water hurts blazes, as Blaze does.
func (m *blaze) IsSensitiveToWater() bool { return true }

// Burning reports if the blaze burns, which it does while it charges its
// fireballs.
func (m *blaze) Burning() bool { return m.state().charging }

var _ world.EntityType = blazeType{}
var _ Living = (*blaze)(nil)
