package entity

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// monsterState holds the living and AI state common to these monsters.
// Each concrete behaviour embeds it and implements its own Tick and goals.
type monsterState struct {
	ai                    MobAI
	health                *HealthManager
	effects               *EffectManager
	speed, attack         float64
	dead, opened, decoded bool
}

type monsterAttributes struct {
	health, speed, attack float64
}

func (s *monsterState) init(a monsterAttributes) {
	s.health = NewHealthManager(a.health, a.health)
	s.effects = NewEffectManager()
	s.speed, s.attack = a.speed, a.attack
}

func (s *monsterState) common() *monsterState         { return s }
func (s *monsterState) mobAI() *MobAI                 { return &s.ai }
func (s *monsterState) effectManager() *EffectManager { return s.effects }

func (s *monsterState) walkTargetValue(m *Mob, pos cube.Pos) float64 {
	return monsterWalkTarget(m, pos)
}

func (s *monsterState) doHurtTarget(m *Mob, target world.Entity) bool {
	l, ok := target.(Living)
	if !ok {
		return false
	}
	if _, hurt := l.Hurt(s.attack, AttackDamageSource{Attacker: m.Self}); !hurt {
		return false
	}
	l.KnockBack(m.data.Pos, .4, .4)
	return true
}

// speciesMob is the common living wrapper. Effects and loot must
// see the concrete wrapper so that they use its damage and death hooks.
type speciesMob struct {
	*Ent
	base *monsterState
	self Living
}

func (m *speciesMob) open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData, defaults world.EntityConfig, self Living) {
	if d.Data == nil {
		defaults.Apply(d)
	}
	s := d.Data.(interface{ common() *monsterState }).common()
	if h != nil && !s.opened {
		// Opening used to seed a separate, unused random stream. Keep the
		// same draw from the world before MobAI seeds its own stream.
		if tx != nil {
			tx.RegionRandom().NextLong()
		}
		s.opened = true
	}
	m.Ent, m.base, m.self = Open(tx, h, d), s, self
}

// monsterSelf reuses the world's wrapper, including the identity cached by
// MobAI. A worldless entity may also be ticked before it is added.
func monsterSelf(e *Ent, t world.EntityType) world.Entity {
	if w := e.living(); w != e {
		return w
	}
	return t.Open(e.tx, e.handle, e.data)
}

func (m *speciesMob) Tick(tx *world.Tx, n int64) {
	m.base.effects.Tick(m.self, tx)
	m.Ent.Tick(tx, n)
}

func (m *speciesMob) Health() float64            { return m.base.health.Health() }
func (m *speciesMob) MaxHealth() float64         { return m.base.health.MaxHealth() }
func (m *speciesMob) SetMaxHealth(v float64)     { m.base.health.SetMaxHealth(v) }
func (m *speciesMob) Dead() bool                 { return m.base.dead || m.Health() <= 0 }
func (m *speciesMob) Speed() float64             { return m.base.speed }
func (m *speciesMob) SetSpeed(v float64)         { m.base.speed = v }
func (m *speciesMob) AddEffect(e effect.Effect)  { m.base.effects.Add(e, m.self) }
func (m *speciesMob) RemoveEffect(t effect.Type) { m.base.effects.Remove(t, m.self) }
func (m *speciesMob) Effects() []effect.Effect   { return m.base.effects.Effects() }

func (m *speciesMob) Heal(h float64, _ world.HealingSource) float64 {
	if h <= 0 || m.Dead() {
		return 0
	}
	old := m.Health()
	m.base.health.AddHealth(h)
	return m.Health() - old
}

func (m *speciesMob) KnockBack(src mgl64.Vec3, f, h float64) {
	knockBack(m, src, f, h)
}

func (m *speciesMob) Hurt(d float64, src world.DamageSource) (float64, bool) {
	if m.Dead() || d < 0 {
		return 0, false
	}
	return m.applyDamage(d, src)
}

func (m *speciesMob) applyDamage(d float64, src world.DamageSource) (float64, bool) {
	s := m.base
	d, ok := s.ai.DamageCooldown(m.tx, d)
	if !ok {
		return 0, false
	}
	if d, ok = mobEffectDamage(s.effects, d, src); !ok {
		return 0, false
	}
	s.health.AddHealth(-d)
	s.ai.Hurt(src)
	world.BroadcastEntityAction(m.tx, m.self, HurtAction{})
	onMobHurt(m.tx, m.self)
	if m.Dead() {
		if dying, ok := m.self.(interface{ beforeDeath() }); ok {
			dying.beforeDeath()
		}
		m.kill()
		dropAllDeathLoot(m.tx, m.self, src)
	}
	return d, true
}

func (m *speciesMob) kill() {
	m.base.dead = true
	world.BroadcastEntityAction(m.tx, m.self, DeathAction{})
	_ = m.CloseIn(m.tx)
}

// Keep the exported methods previously promoted on every monster. Only
// the species that use them override these defaults.
func (*speciesMob) IsSensitiveToWater() bool                                        { return false }
func (*speciesMob) Ignited() bool                                                   { return false }
func (*speciesMob) Powered() bool                                                   { return false }
func (*speciesMob) WallClimbing() bool                                              { return false }
func (*speciesMob) Interact(_ *world.Tx, user item.User, ctx *item.UseContext) bool { return false }
func (*speciesMob) FinalizeSpawn(reason string, r *vanilla.Random)                  {}
func (*speciesMob) Mount(tx *world.Tx, passenger world.Entity) bool                 { return false }
func (*speciesMob) addMobPassenger(*world.Tx, world.Entity, bool) bool              { return false }
func (*speciesMob) Dismount(tx *world.Tx, passenger world.Entity)                   {}
func (*speciesMob) DismountAll(_ *Ent, tx *world.Tx)                                {}
func (*speciesMob) Links() []Link                                                   { return nil }
func (m *speciesMob) CubeSize() int {
	if m.base.decoded {
		return 2
	}
	return 1
}
func (m *speciesMob) FuseTicks() int {
	extra, _ := m.data.NativeNBT["adamant:state"].(map[string]any)
	return monsterFuse(extra)
}

// decode restores health and keeps inactive legacy tags in the NBT payload,
// so that they survive a save without taking space in every live behaviour.
func (s *monsterState) decode(d *world.EntityData, n map[string]any) map[string]any {
	s.decoded = true
	var health float64
	for _, a := range readNativeMobAttributes(n) {
		if a.Name == "minecraft:health" {
			health = a.Current
		}
	}
	if health <= 0 {
		health = float64(nbtconv.Float32(n, "Health"))
	}
	if health > 0 && health != s.health.MaxHealth() {
		s.health = NewHealthManager(health, s.health.MaxHealth())
	}
	j := readNativeMobExtraState(n)
	// Extra flags are Go bools before serialisation and bytes afterwards.
	// Only override native fields that are present in the extra state.
	charged, ignited := nbtBool(n, "powered"), nbtBool(n, "ignited")
	if _, ok := j["Charged"]; ok {
		charged = nbtBool(j, "Charged")
	}
	if _, ok := j["Ignited"]; ok {
		ignited = nbtBool(j, "Ignited")
	}
	fuse, swell := monsterFuse(n), nbtconv.Int32(n, "Swell")
	if _, ok := j["Fuse"]; ok {
		fuse = monsterFuse(j)
	}
	if v, ok := j["Swell"].(int32); ok {
		swell = v
	}
	cooldown, climbing := nbtconv.Int32(j, "AttackCooldown"), nbtBool(j, "Climbing")
	d.NativeNBT = nil
	if fuse != defaultCreeperFuse || swell != 0 || cooldown != 0 || charged || ignited || climbing {
		d.NativeNBT = map[string]any{"adamant:state": map[string]any{
			"Fuse": int32(fuse), "Swell": swell, "AttackCooldown": cooldown,
			"Charged": charged, "Ignited": ignited, "Climbing": climbing,
		}}
	}
	return j
}

func monsterFuse(values map[string]any) int {
	if fuse := nbtconv.Int32(values, "Fuse"); fuse > 0 {
		return int(fuse)
	}
	return defaultCreeperFuse
}

func (s *monsterState) encode(d *world.EntityData, a monsterAttributes) map[string]any {
	attrs := encodeNativeMobAttributes(readNativeMobAttributes(d.NativeNBT), []nativeMobAttr{
		{Name: "minecraft:health", Base: a.health, Current: s.health.Health(), DefaultMax: a.health, Max: a.health},
		{Name: "minecraft:movement", Base: a.speed, Current: s.speed, DefaultMax: 4, Max: 4},
		{Name: "minecraft:attack_damage", Base: a.attack, Current: a.attack, DefaultMax: 2048, Max: 2048},
		{Name: "minecraft:follow_range", Base: 16, Current: 16, DefaultMax: 2048, Max: 2048},
	})
	n := cloneNativeMobNBT(d.NativeNBT)
	if n == nil {
		n = make(map[string]any)
	}
	n["Attributes"] = attrs
	delete(n, "adamant:java")
	if n["adamant:state"] == nil {
		n["adamant:state"] = map[string]any{
			"Fuse": int32(defaultCreeperFuse), "Swell": int32(0), "AttackCooldown": int32(0),
			"Charged": false, "Ignited": false, "Climbing": false,
		}
	}
	return n
}

// lightLevelDependentMagicValue returns the brightness at the mob's eyes.
func lightLevelDependentMagicValue(m *Mob) float64 {
	return pathfindingLightCost(m.tx, cube.PosFromVec3(mgl64.Vec3{m.data.Pos[0], m.EyeY(), m.data.Pos[2]})) + .5
}
