package entity

import (
	"fmt"
	"math"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/player/bossbar"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

// WitherType is the constructible three-headed Wither boss.
var entityWitherType witherType

type witherType struct{}

func (witherType) EncodeEntity() string        { return "minecraft:wither" }
func (witherType) BBox(world.Entity) cube.BBox { return cube.Box(-.49, 0, -.49, .49, 3.5, .49) }
func (witherType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	if d.Data == nil {
		witherConfig{}.Apply(d)
	}
	s := d.Data.(*witherState)
	if h != nil {
		id := h.UUID()
		s.bar = bossbar.New("Wither").WithID(fmt.Sprintf("adamant:wither:%x", id[8:]))
		if !s.randomSeeded {
			s.random, s.randomSeeded = openRandom(tx, h), true
		}
	}
	return &wither{Ent: &Ent{tx: tx, handle: h, data: d}}
}
func (witherType) DecodeNBT(n map[string]any, d *world.EntityData) {
	c := witherConfig{
		health:       nativeBossHealth(n, 300),
		invulnerable: int(nbtconv.Int32(n, "Invul")),
		charge:       int(nbtconv.Int32(n, "Charge")),
		death:        int(nbtconv.Int32(n, "Death")),
	}
	if j := readNativeMobExtraState(n); j != nil {
		if _, ok := j["Invulnerability"]; ok {
			c.invulnerable = int(nbtconv.Int32(j, "Invulnerability"))
		}
		if _, ok := j["Charge"]; ok {
			c.charge = int(nbtconv.Int32(j, "Charge"))
		}
		if _, ok := j["Death"]; ok {
			c.death = int(nbtconv.Int32(j, "Death"))
		}
	}
	c.Apply(d)
	d.Data.(*witherState).speed = nativeBossMovementSpeed(n, witherBaseMovementSpeed)
}
func (witherType) EncodeNBT(d *world.EntityData) map[string]any {
	s := d.Data.(*witherState)
	attrs := []nativeMobAttr{
		{Name: "minecraft:health", Base: 300, Current: s.health.Health(), DefaultMin: 0, DefaultMax: 300, Min: 0, Max: 300},
		{Name: "minecraft:movement", Base: witherBaseMovementSpeed, Current: s.speed, DefaultMin: 0, DefaultMax: 1024, Min: 0, Max: 1024},
		{Name: "minecraft:follow_range", Base: 40, Current: 40, DefaultMin: 0, DefaultMax: 2048, Min: 0, Max: 2048},
		{Name: "minecraft:attack_damage", Base: 8, Current: 8, DefaultMin: 0, DefaultMax: 2048, Min: 0, Max: 2048},
	}
	return encodeBossNBT(d, attrs, map[string]any{"Invulnerability": int32(s.invulnerable), "Charge": int32(s.charge), "Death": int32(s.death)})
}

type witherConfig struct {
	health                      float64
	invulnerable, charge, death int
}

func (c witherConfig) Apply(d *world.EntityData) {
	h := c.health
	dead := c.death > 0
	if dead {
		h = 0
	} else if h <= 0 {
		h = 300
	}
	d.Data = &witherState{health: NewHealthManager(h, 300), effects: NewEffectManager(), speed: witherBaseMovementSpeed, invulnerable: max(0, c.invulnerable), charge: max(0, c.charge), death: max(0, c.death), dead: dead, bar: bossbar.New("Wither"), random: vanilla.NewLegacyRandom(0), viewers: make(map[*world.EntityHandle]bool)}
}

type witherState struct {
	health  *HealthManager
	effects *EffectManager
	ai      MobAI
	speed   float64
	random  vanilla.Random
	// randomSeeded is set once random has been seeded.
	randomSeeded                bool
	invulnerable, charge, death int
	// heads are the targets of the middle and side heads, the alternative
	// targets of WitherBoss.
	heads                           [3]*world.EntityHandle
	nextHeadUpdate, idleHeadUpdates [2]int
	destroyBlocksTick               int
	dead, barShown                  bool
	bar                             bossbar.BossBar
	viewers                         map[*world.EntityHandle]bool
}
type wither struct{ *Ent }

func NewWither(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(entityWitherType, witherConfig{})
}
func (w *wither) state() *witherState        { return w.Behaviour().(*witherState) }
func (w *wither) Tick(tx *world.Tx, n int64) { w.state().effects.Tick(w, tx); w.Ent.Tick(tx, n) }
func (w *wither) updateBossBar() {
	s := w.state()
	progress := w.Health() / w.MaxHealth()
	if s.invulnerable > 0 {
		// The bar fills up while the wither is summoned.
		progress = 1 - float64(s.invulnerable)/220
	}
	bar := s.bar.WithHealthPercentage(max(0, min(1, progress)))
	changed := !s.barShown || bar.HealthPercentage() != s.bar.HealthPercentage()
	s.bar, s.barShown = bar, true
	next := make(map[*world.EntityHandle]bool, len(s.viewers))
	for viewer := range w.tx.PlayersNear(w.Position(), 64*math.Sqrt(3)) {
		d := viewer.Position().Sub(w.Position())
		if math.Abs(d[0]) > 64 || math.Abs(d[1]) > 64 || math.Abs(d[2]) > 64 {
			continue
		}
		player, ok := viewer.(interface{ SendBossBar(bossbar.BossBar) })
		if !ok {
			continue
		}
		handle := viewer.H()
		if changed || !s.viewers[handle] {
			player.SendBossBar(bar)
		}
		next[handle] = true
	}
	for handle := range s.viewers {
		if next[handle] {
			continue
		}
		w.removeBossBarFromHandle(handle, bar.ID())
	}
	s.viewers = next
}
func (w *wither) removeBossBarFromHandle(handle *world.EntityHandle, id string) {
	if entity, ok := handle.Entity(w.tx); ok {
		if player, ok := entity.(interface{ RemoveBossBarID(string) }); ok {
			player.RemoveBossBarID(id)
		}
		return
	}
	if other := handle.World(); other != nil && other != w.tx.World() {
		other.Do(func(tx *world.Tx) {
			if entity, ok := handle.Entity(tx); ok {
				if player, ok := entity.(interface{ RemoveBossBarID(string) }); ok {
					player.RemoveBossBarID(id)
				}
			}
		})
	}
}
func (w *wither) removeBossBar() {
	s := w.state()
	id := s.bar.ID()
	for handle := range s.viewers {
		w.removeBossBarFromHandle(handle, id)
		delete(s.viewers, handle)
	}
}
func (w *wither) Health() float64        { return w.state().health.Health() }
func (w *wither) MaxHealth() float64     { return w.state().health.MaxHealth() }
func (w *wither) SetMaxHealth(v float64) { w.state().health.SetMaxHealth(v) }
func (w *wither) Dead() bool             { return w.state().dead || w.state().death >= 220 }

// Hurt ports WitherBoss.hurtServer: drowning, other withers and its undead
// friends never hurt the wither, nor anything while it is summoned but the
// void, nor arrows and wind charges once it is powered. A hit makes it break
// the blocks around it a second later and its idle heads restless.
func (w *wither) Hurt(d float64, src world.DamageSource) (float64, bool) {
	s := w.state()
	if w.Dead() || d < 0 || (src.Fire() && w.FireImmune()) {
		return 0, false
	}
	if _, drown := src.(DrowningDamageSource); drown {
		return 0, false
	}
	killer := mobKiller(src)
	if killer != nil && (killer.H().Type() == entityWitherType || witherFriend(killer)) {
		return 0, false
	}
	if _, void := src.(VoidDamageSource); s.invulnerable > 0 && !void {
		return 0, false
	}
	if w.Powered() {
		if p, ok := src.(ProjectileDamageSource); ok && p.Projectile != nil {
			switch p.Projectile.H().Type().EncodeEntity() {
			case "minecraft:arrow", "minecraft:wind_charge_projectile", "minecraft:breeze_wind_charge", "minecraft:thrown_trident", "minecraft:spectral_arrow":
				return 0, false
			}
		}
		if _, ok := src.(WindChargeDamageSource); ok {
			return 0, false
		}
	}
	if s.destroyBlocksTick <= 0 {
		s.destroyBlocksTick = 20
	}
	for i := range s.idleHeadUpdates {
		s.idleHeadUpdates[i] += 3
	}
	d, ok := s.ai.DamageCooldown(w.tx, d)
	if !ok {
		return 0, false
	}
	if src.ReducedByArmour() {
		// The 4 points of armour of the wither, as CombatRules.getDamageAfterAbsorb.
		d *= 1 - (math.Min(20, math.Max(4.0/5, 4-d/2))/25)*armourEffectivenessMultiplier(src)
	}
	s.health.AddHealth(-d)
	s.ai.Hurt(src)
	w.updateBossBar()
	w.viewAction(HurtAction{})
	onMobHurt(w.tx, w)
	if s.health.Health() <= 0 {
		s.dead = true
		s.death = 1
		w.viewAction(DeathAction{})
		w.removeBossBar()
		w.dropSourceLoot(src)
		w.tx.PlaySound(w.Position(), sound.Custom{Name: "entity.wither.death", Volume: 1, Pitch: 1})
	}
	return d, true
}
func (w *wither) Heal(v float64, _ world.HealingSource) float64 {
	if v <= 0 || w.Dead() {
		return 0
	}
	a := w.Health()
	w.state().health.AddHealth(v)
	w.updateBossBar()
	return w.Health() - a
}

// KnockBack ports LivingEntity.knockback, which WitherBoss leaves as it is.
func (w *wither) KnockBack(src mgl64.Vec3, force, height float64) {
	knockBack(w, src, force, height)
}

// AddEffect does nothing: WitherBoss.addEffect refuses every effect.
func (w *wither) AddEffect(effect.Effect)    {}
func (w *wither) RemoveEffect(t effect.Type) { w.state().effects.Remove(t, w) }
func (w *wither) Effects() []effect.Effect   { return w.state().effects.Effects() }
func (w *wither) Speed() float64             { return w.state().speed }
func (w *wither) SetSpeed(v float64) {
	if !isFiniteFloat(v) {
		return
	}
	w.state().speed = max(0, min(1024, v))
}
func (w *wither) viewAction(a world.EntityAction) {
	world.BroadcastEntityAction(w.tx, w, a)
}

func (w *wither) dropSourceLoot(src world.DamageSource) { dropAllDeathLoot(w.tx, w, src) }

func (b *witherState) effectManager() *EffectManager { return b.effects }

// trySpawnWitherPattern checks the T-shaped soul blocks and three skulls
// in all 24 orientations, with head at the centre skull.
func trySpawnWitherPattern(tx *world.Tx, head cube.Pos) bool {
	if tx.World().Difficulty() == world.DifficultyPeaceful || !witherSkullAt(tx, head) {
		return false
	}
	// Each of the six forward directions has four perpendicular up directions.
	for _, forwardFace := range cube.Faces() {
		forward := cube.Pos{}.Side(forwardFace)
		for _, upFace := range cube.Faces() {
			if upFace == forwardFace || upFace == forwardFace.Opposite() {
				continue
			}
			up := cube.Pos{}.Side(upFace)
			// Forward cross up points along the row of skulls.
			right := cube.Pos{
				forward[1]*up[2] - forward[2]*up[1],
				forward[2]*up[0] - forward[0]*up[2],
				forward[0]*up[1] - forward[1]*up[0],
			}
			if trySpawnWitherAt(tx, head, right, up) {
				return true
			}
		}
	}
	return false
}

func witherSkullAt(tx *world.Tx, pos cube.Pos) bool {
	skull, ok := tx.Block(pos).(block.Skull)
	return ok && skull.Type == block.WitherSkeletonSkull()
}

func trySpawnWitherAt(tx *world.Tx, head, right, up cube.Pos) bool {
	centre := head.Sub(up)
	base := centre.Sub(up)
	if !witherSoulMaterial(tx.Block(base)) || !witherSoulMaterial(tx.Block(centre)) ||
		!witherSoulMaterial(tx.Block(centre.Add(right))) || !witherSkullAt(tx, head.Add(right)) ||
		!witherSoulMaterial(tx.Block(centre.Sub(right))) || !witherSkullAt(tx, head.Sub(right)) {
		return false
	}
	for _, pos := range [...]cube.Pos{head, head.Add(right), head.Sub(right), base, centre, centre.Add(right), centre.Sub(right)} {
		tx.SetBlock(pos, nil, nil)
	}
	// WitherSkullBlock.checkSpawn places the wither at the bottom of the
	// pattern with a third of its health.
	yaw := 90.0
	if right[0] == 0 {
		yaw = 0
	}
	opts := world.EntitySpawnOpts{
		Position:    base.Vec3Middle().Add(mgl64.Vec3{0, .55}),
		Rotation:    cube.Rotation{yaw, 0},
		SpawnReason: "construction",
	}
	tx.AddEntity(opts.New(entityWitherType, witherConfig{invulnerable: 220, health: 100}))
	return true
}

func witherSoulMaterial(b world.Block) bool {
	switch b.(type) {
	case block.SoulSand, block.SoulSoil:
		return true
	default:
		return false
	}
}

var _ world.EntityType = witherType{}
var _ Living = (*wither)(nil)
