package entity

import (
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/world"
)

// elemental holds the health, movement speed and AI common to ghasts,
// blazes and magma cubes. Each species supplies its own goals and physics.
type elemental struct {
	health       *HealthManager
	effects      *EffectManager
	ai           MobAI
	speed        float64
	dead, opened bool
}

func (s *elemental) init(health, maxHealth, speed float64) {
	if health <= 0 {
		health = maxHealth
	}
	s.health = NewHealthManager(health, maxHealth)
	s.effects = NewEffectManager()
	s.speed = speed
}

func (s *elemental) open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) *Ent {
	if h != nil && !s.opened {
		// Preserve the first-open draw from the world's random stream.
		// All subsequent draws use MobAI's own random source.
		_ = openRandom(tx, h)
		s.opened = true
	}
	return &Ent{tx: tx, handle: h, data: d}
}

func (s *elemental) mobAI() *MobAI                 { return &s.ai }
func (s *elemental) effectManager() *EffectManager { return s.effects }

func (s *elemental) Hurt(e *Ent, self world.Entity, d float64, src world.DamageSource) (float64, bool) {
	return s.hurt(e, self, d, src, 0)
}

func (s *elemental) hurt(e *Ent, self world.Entity, d float64, src world.DamageSource, armour float64) (float64, bool) {
	if s.dead || d < 0 {
		return 0, false
	}
	if src.Fire() && e.FireImmune() {
		return 0, false
	}
	d, ok := s.ai.DamageCooldown(e.tx, d)
	if !ok {
		return 0, false
	}
	if d, ok = mobEffectDamage(s.effects, d, src); !ok {
		return 0, false
	}
	d = damageAfterArmour(d, src, armour, 0)
	s.health.AddHealth(-d)
	s.ai.Hurt(src)
	world.BroadcastEntityAction(e.tx, e, HurtAction{})
	onMobHurt(e.tx, self)
	if s.health.Health() <= 0 {
		s.dead = true
		world.BroadcastEntityAction(e.tx, self, DeathAction{})
		dropAllDeathLoot(e.tx, self, src)
		e.CloseIn(e.tx)
	}
	return d, true
}

func (s *elemental) heal(h float64) float64 {
	if h <= 0 || s.dead {
		return 0
	}
	old := s.health.Health()
	s.health.AddHealth(h)
	return s.health.Health() - old
}

func decodeElementalNBT(n map[string]any, d *world.EntityData) float64 {
	d.NativeNBT = cloneNativeMobNBT(n)
	var health float64
	for _, a := range readNativeMobAttributes(n) {
		if a.Name == "minecraft:health" {
			health = a.Current
		}
	}
	return health
}

func (s *elemental) encodeNBT(d *world.EntityData, id string, maxHP, speed, attack float64) (native, extra map[string]any) {
	attrs := []nativeMobAttr{
		{Name: "minecraft:health", Base: maxHP, Current: s.health.Health(), DefaultMax: maxHP, Max: maxHP},
		{Name: "minecraft:movement", Base: speed, Current: s.speed, DefaultMax: 3, Max: 3},
		{Name: "minecraft:attack_damage", Base: attack, Current: attack, DefaultMax: 2048, Max: 2048},
	}
	// BDS saves positions, rotations and motion as floats.
	native = mergeNativeMobNBT(d.NativeNBT, map[string]any{
		"identifier": id,
		"Pos":        []float32{float32(d.Pos[0]), float32(d.Pos[1]), float32(d.Pos[2])},
		"Rotation":   []float32{float32(d.Rot[0]), float32(d.Rot[1])},
		"Motion":     []float32{float32(d.Vel[0]), float32(d.Vel[1]), float32(d.Vel[2])},
		"Attributes": encodeNativeMobAttributes(readNativeMobAttributes(d.NativeNBT), attrs),
	})
	// Older saves write all three keys for every species. Carry inactive
	// values through from the saved tags, then let the species update its own.
	extra = map[string]any{"Size": int32(1), "Charge": int32(0), "JumpDelay": int32(0)}
	if saved := readNativeMobExtraState(d.NativeNBT); saved != nil {
		for key := range extra {
			extra[key] = nbtconv.Int32(saved, key)
		}
	}
	return native, extra
}
