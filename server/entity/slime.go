package entity

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
)

type slimeType struct{}

var entitySlimeType slimeType

type Slime struct{ *speciesMob }

type slimeState struct {
	monsterState
	cubeAI cubeAI
	size   int
}

type slimeConfig struct{ size int }

func NewSlime(o world.EntitySpawnOpts) *world.EntityHandle {
	return NewSlimeWithSize(o, 2)
}

// NewSlimeWithSize returns a slime of a given size. Naturally spawned slimes
// have a size of 1, 2 or 4.
func NewSlimeWithSize(o world.EntitySpawnOpts, size int) *world.EntityHandle {
	return o.New(entitySlimeType, slimeConfig{size: size})
}

func (slimeType) EncodeEntity() string      { return "minecraft:slime" }
func (Slime) SpeciesType() world.EntityType { return entitySlimeType }
func (m *Slime) s() *slimeState             { return m.Behaviour().(*slimeState) }

// Size returns the size of the slime.
func (m *Slime) Size() int { return m.s().size }

// CubeSize returns the size used by the cube_mob loot predicate.
func (m Slime) CubeSize() int { return m.Size() }

func (slimeType) BBox(e world.Entity) cube.BBox {
	size := 2
	if m, ok := e.(*Slime); ok {
		size = m.Size()
	}
	w := float64(size) * .255
	return cube.Box(-w, 0, -w, w, float64(size)*.51, w)
}

func (slimeType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	m := &Slime{&speciesMob{}}
	m.open(tx, h, d, slimeConfig{}, m)
	return m
}

func slimeAttributes(size int) monsterAttributes {
	return monsterAttributes{float64(size * size), .2 + .1*float64(size), float64(size)}
}

func (c slimeConfig) Apply(d *world.EntityData) {
	size := min(c.size, 127)
	s := &slimeState{size: max(1, size)}
	// An unspecified size starts with size-two attributes.
	if size < 1 {
		size = 2
	}
	s.init(slimeAttributes(size))
	d.Data = s
}

func (slimeType) DecodeNBT(n map[string]any, d *world.EntityData) {
	// Size is zero-based, saved as a Bedrock byte or a legacy int.
	size, _ := nbtconv.Integer(mobStateWithFallback(n), "Size")
	slimeConfig{size: int(max(0, min(size, 126))) + 1}.Apply(d)
	d.Data.(*slimeState).decodeHostile(d, n)
}

func (slimeType) EncodeNBT(d *world.EntityData) map[string]any {
	s := d.Data.(*slimeState)
	n := s.encodeHostile(d, slimeAttributes(s.size))
	n["Size"] = uint8(s.size - 1)
	if extra := n["adamant:state"].(map[string]any); extra["Size"] != nil {
		extra["Size"] = n["Size"]
	}
	return n
}

func (m Slime) FinalizeSpawn(reason string, r *vanilla.Random) {
	if r == nil || m.tx == nil {
		return
	}
	// AbstractCubeMob.setSpawnSize makes larger slimes more likely on
	// harder local difficulties.
	scale := r.NextInt(3)
	if scale < 2 && r.NextFloat() < .5*m.tx.LocalDifficulty(cube.PosFromVec3(m.Position())).SpecialMultiplier() {
		scale++
	}
	s := m.s()
	s.size = 1 << scale
	a := slimeAttributes(s.size)
	s.health.SetMaxHealth(a.health)
	s.health.AddHealth(a.health)
	s.speed, s.attack = a.speed, a.attack
	m.updateState()
}

func (m *Slime) beforeDeath() {
	s := m.s()
	splitCube(s.ai.Mob(m.Ent, m), s.size, NewSlimeWithSize)
}

func (s *slimeState) Tick(e *Ent, _ *world.Tx) *Movement {
	s.ai.MovementSpeed, s.ai.FollowRange, s.ai.EyeHeight = s.speed, 16, .325*float64(s.size)
	self := monsterSelf(e, entitySlimeType)
	mov := s.ai.Tick(e, self, func(m *Mob) { registerCubeGoals(m, s) })
	if !s.dead {
		tickCube(s.ai.Mob(e, self), s)
	}
	return mov
}

func (s *slimeState) cube() *cubeAI   { return &s.cubeAI }
func (s *slimeState) cubeSize() int   { return s.size }
func (s *slimeState) cubeMagma() bool { return false }

// jumpFromGround makes a slime jump to the same height whatever moves it.
func (s *slimeState) jumpFromGround(m *Mob) bool {
	m.data.Vel[1] = m.AI.jumpPower(m)
	return true
}

func (s *slimeState) jumpInLiquid(*Mob, bool) bool { return false }
