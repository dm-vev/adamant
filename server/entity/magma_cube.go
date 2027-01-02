package entity

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

var entityMagmaCubeType magmaCubeType

type magmaCubeType struct{}
type MagmaCube struct{ *Ent }

func (magmaCubeType) EncodeEntity() string { return "minecraft:magma_cube" }
func (magmaCubeType) BBox(e world.Entity) cube.BBox {
	s := 1
	if m, ok := e.(*MagmaCube); ok {
		s = m.state().size
	}
	w := float64(s) * .255
	return cube.Box(-w, 0, -w, w, float64(s)*.51, w)
}

func (magmaCubeType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	if d.Data == nil {
		magmaCubeConfig{}.Apply(d)
	}
	return &MagmaCube{d.Data.(*magmaCubeState).open(tx, h, d)}
}

func NewMagmaCube(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(entityMagmaCubeType, magmaCubeConfig{})
}

func (m *MagmaCube) state() *magmaCubeState { return m.Behaviour().(*magmaCubeState) }

func NewMagmaCubeWithSize(o world.EntitySpawnOpts, size int) *world.EntityHandle {
	return o.New(entityMagmaCubeType, magmaCubeConfig{size: size})
}

type magmaCubeConfig struct {
	health          float64
	size, jumpDelay int
}

type magmaCubeState struct {
	elemental
	size   int
	cubeAI cubeAI
}

func (c magmaCubeConfig) Apply(d *world.EntityData) {
	s := &magmaCubeState{size: max(1, min(c.size, 127))}
	s.init(c.health, float64(s.size*s.size), s.baseSpeed())
	s.cubeAI.move.jumpDelay = c.jumpDelay
	d.Data = s
}

func (s *magmaCubeState) baseSpeed() float64 { return .2 + .1*float64(s.size) }

func (magmaCubeType) DecodeNBT(n map[string]any, d *world.EntityData) {
	// BDS stores size minus one.
	size, _ := nbtconv.Integer(n, "Size")
	extra := readNativeMobExtraState(n)
	magmaCubeConfig{
		health:    decodeElementalNBT(n, d),
		size:      int(max(0, min(size, 126))) + 1,
		jumpDelay: int(nbtconv.Int32(extra, "JumpDelay")),
	}.Apply(d)
}

func (t magmaCubeType) EncodeNBT(d *world.EntityData) map[string]any {
	s := d.Data.(*magmaCubeState)
	n, extra := s.encodeNBT(d, t.EncodeEntity(), float64(s.size*s.size), s.baseSpeed(), float64(s.size))
	n["Size"] = uint8(max(0, min(s.size-1, 126)))
	extra["Size"], extra["JumpDelay"] = int32(s.size), int32(s.cubeAI.move.jumpDelay)
	return mergeNativeMobExtraState(n, extra)
}

func (m *MagmaCube) Tick(tx *world.Tx, n int64) { m.state().effects.Tick(m, tx); m.Ent.Tick(tx, n) }
func (m *MagmaCube) Size() int                  { return m.state().size }
func (m *MagmaCube) Health() float64            { return m.state().health.Health() }
func (m *MagmaCube) MaxHealth() float64         { return m.state().health.MaxHealth() }
func (m *MagmaCube) SetMaxHealth(v float64)     { m.state().health.SetMaxHealth(v) }
func (m *MagmaCube) Dead() bool                 { return m.state().dead || m.Health() <= 0 }

func (m *MagmaCube) Hurt(d float64, s world.DamageSource) (float64, bool) {
	b := m.state()
	actual, ok := b.Hurt(m.Ent, m, d, s)
	if ok && m.Dead() {
		splitCube(b.ai.Mob(m.Ent, m), b.size, NewMagmaCubeWithSize)
	}
	return actual, ok
}

func (m *MagmaCube) Heal(h float64, _ world.HealingSource) float64 { return m.state().heal(h) }
func (m *MagmaCube) KnockBack(src mgl64.Vec3, f, h float64)        { knockBack(m.Ent, src, f, h) }
func (m *MagmaCube) AddEffect(e effect.Effect)                     { m.state().effects.Add(e, m) }
func (m *MagmaCube) RemoveEffect(t effect.Type)                    { m.state().effects.Remove(t, m) }
func (m *MagmaCube) Effects() []effect.Effect                      { return m.state().effects.Effects() }
func (m *MagmaCube) Speed() float64                                { return m.state().speed }
func (m *MagmaCube) SetSpeed(v float64)                            { m.state().speed = v }

// FinalizeSpawn ports AbstractCubeMob.setSpawnSize: larger magma cubes are
// likelier on harder local difficulties.
func (m *MagmaCube) FinalizeSpawn(_ string, r *vanilla.Random) {
	if r == nil || m.tx == nil {
		return
	}
	b := m.state()
	scale := r.NextInt(3)
	if scale < 2 && r.NextFloat() < .5*m.tx.LocalDifficulty(cube.PosFromVec3(m.Position())).SpecialMultiplier() {
		scale++
	}
	b.size = 1 << scale
	maximum := float64(b.size * b.size)
	b.health.SetMaxHealth(maximum)
	b.health.AddHealth(maximum)
	b.speed = b.baseSpeed()
	m.updateState()
}

// CubeSize returns the Java Slime.getSize of the magma cube.
func (m *MagmaCube) CubeSize() int { return m.state().size }

// MagmaCube.setSize grants three points of armour per size.
func (s *magmaCubeState) Hurt(e *Ent, self world.Entity, d float64, src world.DamageSource) (float64, bool) {
	return s.hurt(e, self, d, src, float64(s.size*3))
}

// Tick runs the MobAI of a magma cube.
func (s *magmaCubeState) Tick(e *Ent, tx *world.Tx) *Movement {
	ai := &s.ai
	ai.MovementSpeed = s.speed
	ai.EyeHeight = .325 * float64(s.size)
	self := &MagmaCube{e}
	mov := ai.Tick(e, self, func(m *Mob) { registerCubeGoals(m, s) })
	if !s.dead {
		tickCube(ai.Mob(e, self), s)
	}
	return mov
}

func (s *magmaCubeState) cube() *cubeAI   { return &s.cubeAI }
func (s *magmaCubeState) cubeSize() int   { return s.size }
func (s *magmaCubeState) cubeMagma() bool { return true }

// jumpFromGround ports MagmaCube.jumpFromGround: larger magma cubes jump
// higher.
func (s *magmaCubeState) jumpFromGround(m *Mob) bool {
	m.data.Vel[1] = m.AI.jumpPower(m) + float64(s.size)*.1
	return true
}

// jumpInLiquid ports MagmaCube.jumpInLiquid: magma cubes bob up through
// lava.
func (s *magmaCubeState) jumpInLiquid(m *Mob, lava bool) bool {
	if !lava {
		return false
	}
	m.data.Vel[1] = .22 + float64(s.size)*.05
	return true
}

var _ world.EntityType = magmaCubeType{}
var _ Living = (*MagmaCube)(nil)
