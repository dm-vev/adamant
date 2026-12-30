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

// trySpawnWitherPattern recognises the Java T-shaped soul-sand and three-skull
// construction in every orientation accepted by the shared 24-way matcher.
func trySpawnWitherPattern(tx *world.Tx, head cube.Pos) bool {
	if tx.World().Difficulty() == world.DifficultyPeaceful {
		return false
	}
	skull, ok := tx.Block(head).(block.Skull)
	if !ok || skull.Type != block.WitherSkeletonSkull() {
		return false
	}
	return forEachGolemPatternOrientation(func(right, up, _ cube.Pos) bool {
		base := head.Sub(golemScale(up, 2))
		if !witherSoulMaterial(tx.Block(base)) || !witherSoulMaterial(tx.Block(base.Add(up))) {
			return false
		}
		for _, side := range []cube.Pos{right, golemScale(right, -1)} {
			if !witherSoulMaterial(tx.Block(base.Add(up).Add(side))) {
				return false
			}
			sideSkull, ok := tx.Block(head.Add(side)).(block.Skull)
			if !ok || sideSkull.Type != block.WitherSkeletonSkull() {
				return false
			}
		}
		for _, pos := range []cube.Pos{head, head.Add(right), head.Sub(right), base, base.Add(up), base.Add(up).Add(right), base.Add(up).Sub(right)} {
			tx.SetBlock(pos, nil, nil)
		}
		// WitherSkullBlock.checkSpawn: the wither appears at the bottom of the
		// pattern summoning, with a third of its health.
		yaw := 90.0
		if right[0] == 0 {
			yaw = 0
		}
		opts := world.EntitySpawnOpts{Position: base.Vec3Middle().Add(mgl64.Vec3{0, .55}), Rotation: cube.Rotation{yaw, 0}, SpawnReason: "construction"}
		tx.AddEntity(opts.New(entityWitherType, witherConfig{invulnerable: 220, health: 100}))
		return true
	})
}
func witherSoulMaterial(b world.Block) bool {
	switch b.(type) {
	case block.SoulSand, block.SoulSoil:
		return true
	default:
		return false
	}
}

const (
	wardenBaseMovementSpeed  = float64(float32(0.3))
	phantomBaseMovementSpeed = 0.7
	witherBaseMovementSpeed  = float64(float32(0.6))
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
	size := int(nbtconv.Int32(n, "Size"))
	if extra := readNativeMobExtraState(n); extra != nil {
		size = int(nbtconv.Int32(extra, "Size"))
	}
	phantomConfig{health: nativeBossHealth(n, 20), size: size, attack: int(nbtconv.Int32(n, "Attack")), target: nbtconv.Int64(n, "Target")}.Apply(d)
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
	c := witherConfig{health: nativeBossHealth(n, 300), invulnerable: int(nbtconv.Int32(n, "Invul")), charge: int(nbtconv.Int32(n, "Charge")), death: int(nbtconv.Int32(n, "Death"))}
	if j := readNativeMobExtraState(n); j != nil {
		c.invulnerable = int(nbtconv.Int32(j, "Invulnerability"))
		c.charge = int(nbtconv.Int32(j, "Charge"))
		c.death = int(nbtconv.Int32(j, "Death"))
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

func (p *phantom) dropSourceLoot(src world.DamageSource) { dropAllDeathLoot(p.tx, p, src) }
func (w *wither) dropSourceLoot(src world.DamageSource)  { dropAllDeathLoot(w.tx, w, src) }

func nativeBossMovementSpeed(n map[string]any, fallback float64) float64 {
	attributes, _ := n["Attributes"].([]any)
	for _, value := range attributes {
		attribute, ok := value.(map[string]any)
		if !ok || attribute["Name"] != "minecraft:movement" {
			continue
		}
		if current, ok := attribute["Current"]; ok {
			v := nativeNBTNumber(current)
			if !isFiniteFloat(v) {
				return fallback
			}
			return max(0, min(1024, v))
		}
	}
	return fallback
}

func nativeBossHealth(n map[string]any, fallback float64) float64 {
	for _, attr := range readNativeMobAttributes(n) {
		if attr.Name == "minecraft:health" && isFiniteFloat(attr.Current) && attr.Current > 0 {
			return attr.Current
		}
	}
	if _, ok := n["Health"]; ok {
		h := float64(nbtconv.Float32(n, "Health"))
		if isFiniteFloat(h) && h > 0 {
			return h
		}
	}
	return fallback
}
func encodeBossNBT(d *world.EntityData, attrs []nativeMobAttr, state map[string]any) map[string]any {
	native := cloneNativeMobNBT(d.NativeNBT)
	if native == nil {
		native = make(map[string]any)
	}
	native["Attributes"] = encodeNativeMobAttributes(readNativeMobAttributes(d.NativeNBT), attrs)
	return mergeNativeMobExtraState(native, state)
}

var _ world.EntityType = wardenType{}
var _ world.EntityType = phantomType{}
var _ world.EntityType = witherType{}
var _ Living = (*warden)(nil)
var _ Living = (*phantom)(nil)
var _ Living = (*wither)(nil)

func (b *phantomState) effectManager() *EffectManager { return b.effects }

func (b *witherState) effectManager() *EffectManager { return b.effects }
