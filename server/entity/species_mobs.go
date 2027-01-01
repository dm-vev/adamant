package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

// Each species has its own registered type, constructor and source state. The common
// runtime below only shares living-mob plumbing; species transitions remain explicit.
type spiderType struct{}
type caveSpiderType struct{}
type creeperType struct{}
type endermanType struct{}
type silverfishType struct{}
type endermiteType struct{}
type slimeType struct{}

var entitySpiderType spiderType
var entityCaveSpiderType caveSpiderType
var entityCreeperType creeperType
var entityEndermanType endermanType
var entitySilverfishType silverfishType
var entityEndermiteType endermiteType
var entitySlimeType slimeType

type speciesKind uint8

const (
	spiderSpecies speciesKind = iota
	caveSpiderSpecies
	creeperSpecies
	endermanSpecies
	silverfishSpecies
	endermiteSpecies
	slimeSpecies
)

type speciesConfig struct {
	kind                                   speciesKind
	health                                 float64
	size                                   int
	fuse, swell, attackCooldown, jumpDelay int
	charged, ignited, climbing, loaded     bool
	carried                                world.Block
	angerTicks                             int
	angerTarget                            uuid.UUID
	effects                                []effect.Effect
	native                                 map[string]any
}
type speciesState struct {
	kind    speciesKind
	health  *HealthManager
	effects *EffectManager
	mc      *MovementComputer
	random  vanilla.Random
	// randomSeeded is set once random has been seeded.
	randomSeeded                                           bool
	speed, attack                                          float64
	fuse, swell, cooldown, jumpDelay, size                 int
	charged, ignited, climbing, dead, loaded, droppedSkull bool
	carried                                                world.Block
	passenger                                              *world.EntityHandle
	ai                                                     MobAI
	swellDir                                               int
	friends                                                *silverfishWakeUpFriendsGoal
	cubeAI                                                 cubeAI

	// The anger of an enderman as a NeutralMob, and the state it screams
	// and stares in.
	neutralAnger
	creepy, staredAt                 bool
	targetChangeTime, lastStareSound int
}
type spider struct{ *speciesMob }
type caveSpider struct{ *speciesMob }
type creeper struct{ *speciesMob }
type Enderman struct{ *speciesMob }
type silverfish struct{ *speciesMob }
type endermite struct{ *speciesMob }
type Slime struct{ *speciesMob }
type speciesMob struct {
	*Ent
	kind speciesKind
}

func (spiderType) EncodeEntity() string     { return "minecraft:spider" }
func (caveSpiderType) EncodeEntity() string { return "minecraft:cave_spider" }
func (creeperType) EncodeEntity() string    { return "minecraft:creeper" }
func (endermanType) EncodeEntity() string   { return "minecraft:enderman" }
func (silverfishType) EncodeEntity() string { return "minecraft:silverfish" }
func (endermiteType) EncodeEntity() string  { return "minecraft:endermite" }
func (slimeType) EncodeEntity() string      { return "minecraft:slime" }
func (t spiderType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	return openSpecies(tx, h, d, spiderSpecies)
}
func (t caveSpiderType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	return openSpecies(tx, h, d, caveSpiderSpecies)
}
func (t creeperType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	return openSpecies(tx, h, d, creeperSpecies)
}
func (t endermanType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	return openSpecies(tx, h, d, endermanSpecies)
}
func (t silverfishType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	return openSpecies(tx, h, d, silverfishSpecies)
}
func (t endermiteType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	return openSpecies(tx, h, d, endermiteSpecies)
}
func (t slimeType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	return openSpecies(tx, h, d, slimeSpecies)
}
func openSpecies(tx *world.Tx, h *world.EntityHandle, d *world.EntityData, k speciesKind) world.Entity {
	if d.Data == nil {
		(speciesConfig{kind: k}).Apply(d)
	}
	s := d.Data.(*speciesState)
	if h != nil && !s.randomSeeded {
		s.random, s.randomSeeded = openRandom(tx, h), true
	}
	m := &speciesMob{Ent: &Ent{tx: tx, handle: h, data: d}, kind: k}
	switch k {
	case spiderSpecies:
		return &spider{m}
	case caveSpiderSpecies:
		return &caveSpider{m}
	case creeperSpecies:
		return &creeper{m}
	case endermanSpecies:
		return &Enderman{m}
	case silverfishSpecies:
		return &silverfish{m}
	case endermiteSpecies:
		return &endermite{m}
	default:
		return &Slime{m}
	}
}
func (spiderType) BBox(world.Entity) cube.BBox     { return cube.Box(-.7, 0, -.7, .7, .9, .7) }
func (caveSpiderType) BBox(world.Entity) cube.BBox { return cube.Box(-.35, 0, -.35, .35, .45, .35) }
func (creeperType) BBox(world.Entity) cube.BBox    { return cube.Box(-.3, 0, -.3, .3, 1.7, .3) }
func (endermanType) BBox(world.Entity) cube.BBox   { return cube.Box(-.3, 0, -.3, .3, 2.9, .3) }
func (silverfishType) BBox(world.Entity) cube.BBox { return cube.Box(-.2, 0, -.2, .2, .3, .2) }
func (endermiteType) BBox(world.Entity) cube.BBox  { return cube.Box(-.2, 0, -.2, .2, .3, .2) }
func (slimeType) BBox(e world.Entity) cube.BBox {
	size := 2
	if m, ok := e.(*Slime); ok {
		size = m.s().size
	}
	w := float64(size) * .255
	return cube.Box(-w, 0, -w, w, float64(size)*.51, w)
}
func speciesType(k speciesKind) world.EntityType {
	switch k {
	case spiderSpecies:
		return entitySpiderType
	case caveSpiderSpecies:
		return entityCaveSpiderType
	case creeperSpecies:
		return entityCreeperType
	case endermanSpecies:
		return entityEndermanType
	case silverfishSpecies:
		return entitySilverfishType
	case endermiteSpecies:
		return entityEndermiteType
	default:
		return entitySlimeType
	}
}
func decodeSpecies(k speciesKind, n map[string]any, d *world.EntityData) {
	c := speciesConfig{kind: k, size: 2, fuse: int(nbtconv.Int32(n, "Fuse")), swell: int(nbtconv.Int32(n, "Swell")), charged: nbtconv.Bool(n, "powered"), ignited: nbtconv.Bool(n, "ignited")}
	for _, a := range readNativeMobAttributes(n) {
		if a.Name == "minecraft:health" {
			c.health = a.Current
		}
	}
	if c.health <= 0 {
		if _, ok := n["Health"]; ok {
			c.health = float64(nbtconv.Float32(n, "Health"))
		}
	}
	if j := readNativeMobExtraState(n); j != nil {
		c.fuse = int(nbtconv.Int32(j, "Fuse"))
		c.swell = int(nbtconv.Int32(j, "Swell"))
		c.attackCooldown = int(nbtconv.Int32(j, "AttackCooldown"))
		if c.kind == slimeSpecies {
			c.size = max(1, min(int(nbtconv.Int32(j, "Size")), 127))
		}
		if b, ok := j["Charged"].(bool); ok {
			c.charged = b
		}
		c.ignited = nbtconv.Bool(j, "Ignited")
		c.climbing = nbtconv.Bool(j, "Climbing")
		c.carried = decodeCarriedBlock(j["CarriedBlock"], "Name", "Properties")
		c.angerTicks = int(nbtconv.Int32(j, "AngerTime"))
		c.angerTarget, _ = uuid.Parse(golemUUIDString(j["AngryAt"]))
	}
	if b := decodeCarriedBlock(n["carriedBlock"], "name", "states"); b != nil {
		c.carried = b
	}
	if k == slimeSpecies {
		c.size = max(1, min(int(int64(nbtconv.Int32(n, "Size"))+1), 127))
	}
	c.Apply(d)
}
func encodeSpecies(k speciesKind, d *world.EntityData) map[string]any {
	s := d.Data.(*speciesState)
	health := 20.0
	speed := .25
	att := 3.0
	switch k {
	case spiderSpecies:
		health = 16
		speed = .3
		att = 2
	case caveSpiderSpecies:
		health = 12
		speed = .3
		att = 2
	case creeperSpecies:
		health = 20
		speed = .25
		att = 2
	case endermanSpecies:
		health = 40
		speed = .3
		att = 7
	case silverfishSpecies:
		health = 8
		speed = .25
		att = 1
	case endermiteSpecies:
		health = 8
		speed = .25
		att = 2
	case slimeSpecies:
		health = float64(s.size * s.size)
		speed = .2 + .1*float64(s.size)
		att = float64(s.size)
	}
	attrs := encodeNativeMobAttributes(readNativeMobAttributes(d.NativeNBT), []nativeMobAttr{{Name: "minecraft:health", Base: health, Current: s.health.Health(), DefaultMin: 0, DefaultMax: health, Min: 0, Max: health}, {Name: "minecraft:movement", Base: speed, Current: s.speed, DefaultMin: 0, DefaultMax: 4, Min: 0, Max: 4}, {Name: "minecraft:attack_damage", Base: att, Current: att, DefaultMin: 0, DefaultMax: 2048, Min: 0, Max: 2048}, {Name: "minecraft:follow_range", Base: 16, Current: 16, DefaultMin: 0, DefaultMax: 2048, Min: 0, Max: 2048}})
	m := cloneNativeMobNBT(d.NativeNBT)
	if m == nil {
		m = map[string]any{}
	}
	m["Attributes"] = attrs
	j := map[string]any{"Fuse": int32(s.fuse), "Swell": int32(s.swell), "AttackCooldown": int32(s.cooldown), "Charged": s.charged, "Ignited": s.ignited, "Climbing": s.climbing}
	if k == endermanSpecies {
		j["AngerTime"] = int32(s.angerTicks)
		if s.angerTarget != uuid.Nil {
			j["AngryAt"] = golemUUIDNBT(s.angerTarget.String())
		}
	}
	if k == slimeSpecies {
		m["Size"] = int32(s.size - 1)
	}
	return mergeNativeMobExtraState(m, j)
}
func (spiderType) DecodeNBT(n map[string]any, d *world.EntityData) {
	decodeSpecies(spiderSpecies, n, d)
}
func (spiderType) EncodeNBT(d *world.EntityData) map[string]any {
	return encodeSpeciesNative(spiderSpecies, d)
}
func (caveSpiderType) DecodeNBT(n map[string]any, d *world.EntityData) {
	decodeSpecies(caveSpiderSpecies, n, d)
}
func (caveSpiderType) EncodeNBT(d *world.EntityData) map[string]any {
	return encodeSpeciesNative(caveSpiderSpecies, d)
}
func (creeperType) DecodeNBT(n map[string]any, d *world.EntityData) {
	decodeSpecies(creeperSpecies, n, d)
}
func (creeperType) EncodeNBT(d *world.EntityData) map[string]any {
	return encodeSpeciesNative(creeperSpecies, d)
}
func (endermanType) DecodeNBT(n map[string]any, d *world.EntityData) {
	decodeSpecies(endermanSpecies, n, d)
}
func (endermanType) EncodeNBT(d *world.EntityData) map[string]any {
	return encodeSpeciesNative(endermanSpecies, d)
}
func (silverfishType) DecodeNBT(n map[string]any, d *world.EntityData) {
	decodeSpecies(silverfishSpecies, n, d)
}
func (silverfishType) EncodeNBT(d *world.EntityData) map[string]any {
	return encodeSpeciesNative(silverfishSpecies, d)
}
func (endermiteType) DecodeNBT(n map[string]any, d *world.EntityData) {
	decodeSpecies(endermiteSpecies, n, d)
}
func (endermiteType) EncodeNBT(d *world.EntityData) map[string]any {
	return encodeSpeciesNative(endermiteSpecies, d)
}
func (slimeType) DecodeNBT(n map[string]any, d *world.EntityData) { decodeSpecies(slimeSpecies, n, d) }
func (slimeType) EncodeNBT(d *world.EntityData) map[string]any {
	return encodeSpeciesNative(slimeSpecies, d)
}
func (c speciesConfig) Apply(d *world.EntityData) {
	health, maxHealth, speed, attack := 20.0, 20.0, .25, 3.0
	switch c.kind {
	case spiderSpecies:
		health, maxHealth, speed, attack = 16, 16, .3, 2
	case caveSpiderSpecies:
		health, maxHealth, speed, attack = 12, 12, .3, 2
	case creeperSpecies:
		health, maxHealth, speed, attack = 20, 20, .25, 2
	case endermanSpecies:
		health, maxHealth, speed, attack = 40, 40, .3, 7
	case silverfishSpecies:
		health, maxHealth, speed, attack = 8, 8, .25, 1
	case endermiteSpecies:
		health, maxHealth, speed, attack = 8, 8, .25, 2
	case slimeSpecies:
		size := c.size
		if size < 1 {
			size = 2
		}
		size = min(size, 127)
		health, maxHealth, speed, attack = float64(size*size), float64(size*size), .2+.1*float64(size), float64(size)
	}
	if c.health > 0 {
		health = c.health
	}
	fuse := c.fuse
	if fuse <= 0 {
		fuse = 30
	}
	size := c.size
	if size < 1 {
		size = 1
	}
	if c.kind == slimeSpecies {
		size = min(size, 127)
	}
	d.NativeNBT = cloneNativeMobNBT(c.native)
	d.Data = &speciesState{kind: c.kind, health: NewHealthManager(health, maxHealth), effects: NewEffectManager(), mc: &MovementComputer{Gravity: .08, Drag: .02, DragBeforeGravity: true}, random: vanilla.NewLegacyRandom(0), speed: speed, attack: attack, fuse: fuse, swell: c.swell, cooldown: c.attackCooldown, size: size, charged: c.charged, ignited: c.ignited, climbing: c.climbing, loaded: c.loaded, carried: c.carried, neutralAnger: neutralAnger{angerTicks: c.angerTicks, angerTarget: c.angerTarget}, lastStareSound: math.MinInt32}
}
func NewSpider(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(entitySpiderType, speciesConfig{kind: spiderSpecies, size: 1})
}
func NewCaveSpider(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(entityCaveSpiderType, speciesConfig{kind: caveSpiderSpecies, size: 1})
}
func NewCreeper(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(entityCreeperType, speciesConfig{kind: creeperSpecies, size: 1})
}
func NewEnderman(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(entityEndermanType, speciesConfig{kind: endermanSpecies, size: 1})
}
func NewSilverfish(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(entitySilverfishType, speciesConfig{kind: silverfishSpecies, size: 1})
}
func NewEndermite(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(entityEndermiteType, speciesConfig{kind: endermiteSpecies, size: 1})
}
func NewSlime(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(entitySlimeType, speciesConfig{kind: slimeSpecies, size: 2})
}

// NewSlimeWithSize returns a slime of a size: 1, 2 or 4 when it spawns
// naturally.
func NewSlimeWithSize(o world.EntitySpawnOpts, size int) *world.EntityHandle {
	return o.New(entitySlimeType, speciesConfig{kind: slimeSpecies, size: size})
}
func (m *speciesMob) s() *speciesState { return m.Behaviour().(*speciesState) }

// Size returns the size of the slime: 1, 2 or 4 when it spawned naturally.
func (m *Slime) Size() int { return m.s().size }
func (m *speciesMob) Tick(tx *world.Tx, n int64) {
	m.s().effects.Tick(m, tx)
	m.Ent.Tick(tx, n)
	m.updateJockey(tx)
}
func (s *speciesState) Tick(e *Ent, tx *world.Tx) *Movement { return s.aiTick(e, tx) }
func (m *speciesMob) kill()                                 { s := m.s(); s.dead = true; m.view(DeathAction{}); _ = m.CloseIn(m.tx) }

// CubeSize returns the Java Slime.getSize used by the cube_mob loot predicate.
func (m *speciesMob) CubeSize() int { return m.s().size }
func (m *speciesMob) view(a world.EntityAction) {
	world.BroadcastEntityAction(m.tx, m, a)
}
func (m *speciesMob) Health() float64        { return m.s().health.Health() }
func (m *speciesMob) MaxHealth() float64     { return m.s().health.MaxHealth() }
func (m *speciesMob) SetMaxHealth(v float64) { m.s().health.SetMaxHealth(v) }
func (m *speciesMob) Dead() bool             { return m.s().dead || m.Health() <= 0 }

// IsSensitiveToWater reports whether water hurts the mob, as it hurts
// endermen.
func (m *speciesMob) IsSensitiveToWater() bool { return m.s().kind == endermanSpecies }
func (m *speciesMob) Hurt(d float64, src world.DamageSource) (float64, bool) {
	s := m.s()
	if m.Dead() || d < 0 {
		return 0, false
	}
	if _, ok := src.(LightningDamageSource); ok && s.kind == creeperSpecies {
		if !s.charged {
			s.charged = true
			m.updateState()
		}
	}
	if s.kind == endermanSpecies {
		after, ok := m.endermanHurt(src)
		if after != nil {
			defer after()
		}
		if !ok {
			return 0, false
		}
	}
	if s.kind == silverfishSpecies && (damageAttacker(src) != nil || silverfishAlwaysTriggered(src)) {
		// Java registers the goal when the silverfish is made, so it
		// hears of damage taken before its first tick.
		if s.friends == nil {
			s.friends = &silverfishWakeUpFriendsGoal{}
		}
		s.friends.notifyHurt()
	}
	d, ok := s.ai.DamageCooldown(m.tx, d)
	if !ok {
		return 0, false
	}
	if d, ok = mobEffectDamage(s.effects, d, src); !ok {
		return 0, false
	}
	s.health.AddHealth(-d)
	s.ai.Hurt(src)
	m.view(HurtAction{})
	onMobHurt(m.tx, m)
	if m.Dead() {
		if s.kind == slimeSpecies {
			splitCube(s.ai.Mob(m.Ent, speciesSelf(m.Ent, s.kind)), s.size, NewSlimeWithSize)
		}
		m.kill()
		dropAllDeathLoot(m.tx, m, src)
	}
	return d, true
}

func (c *creeper) tryDropMobSkull() bool {
	s := c.s()
	if !s.charged || s.droppedSkull {
		return false
	}
	s.droppedSkull = true
	return true
}
func (m *speciesMob) Heal(h float64, _ world.HealingSource) float64 {
	if h <= 0 || m.Dead() {
		return 0
	}
	old := m.Health()
	m.s().health.AddHealth(h)
	return m.Health() - old
}
func (m *speciesMob) KnockBack(src mgl64.Vec3, f, h float64) {
	knockBack(m, src, f, h)
}
func (m *speciesMob) AddEffect(e effect.Effect) {
	if m.kind == spiderSpecies && (e.Type() == effect.Poison || e.Type() == effect.FatalPoison) {
		return
	}
	m.s().effects.Add(e, m)
}
func (m *speciesMob) RemoveEffect(t effect.Type) { m.s().effects.Remove(t, m) }
func (m *speciesMob) Effects() []effect.Effect   { return m.s().effects.Effects() }
func (m *speciesMob) Speed() float64             { return m.s().speed }
func (m *speciesMob) SetSpeed(v float64)         { m.s().speed = v }
func (m *speciesMob) Interact(_ *world.Tx, user item.User, ctx *item.UseContext) bool {
	if m.kind != creeperSpecies || m.s().ignited {
		return false
	}
	main, _ := user.HeldItems()
	switch main.Item().(type) {
	case item.FlintAndSteel:
		m.s().ignited = true
		ctx.DamageItem(1)
		m.tx.PlaySound(m.Position(), sound.Custom{Name: "item.flintandsteel.use", Volume: 1, Pitch: 1})
		return true
	case item.FireCharge:
		m.s().ignited = true
		ctx.SubtractFromCount(1)
		m.tx.PlaySound(m.Position(), sound.Custom{Name: "item.firecharge.use", Volume: 1, Pitch: 1})
		return true
	}
	return false
}
func (m *speciesMob) FinalizeSpawn(reason string, r *vanilla.Random) {
	s := m.s()
	if r == nil || s.loaded {
		return
	}
	if s.kind == creeperSpecies {
		s.charged = false
	}
	if s.kind == spiderSpecies && r.NextInt(100) == 0 && m.tx != nil {
		opts := world.EntitySpawnOpts{Position: m.Position(), Rotation: m.Rotation(), SpawnReason: "jockey"}
		passenger := m.tx.AddEntity(NewSkeleton(opts))
		if passenger != nil {
			m.Mount(m.tx, passenger)
		}
	}
	if s.kind == slimeSpecies && m.tx != nil {
		// AbstractCubeMob.setSpawnSize: larger slimes are likelier on
		// harder local difficulties.
		scale := r.NextInt(3)
		if scale < 2 && r.NextFloat() < .5*m.tx.LocalDifficulty(cube.PosFromVec3(m.Position())).SpecialMultiplier() {
			scale++
		}
		s.size = 1 << scale
		maximum := float64(s.size * s.size)
		s.health.SetMaxHealth(maximum)
		s.health.AddHealth(maximum)
		s.speed = .2 + .1*float64(s.size)
		s.attack = float64(s.size)
		m.updateState()
	}
}
func (m *speciesMob) SpeciesType() world.EntityType { return speciesType(m.kind) }

var _ world.EntityType = spiderType{}
var _ world.EntityType = caveSpiderType{}
var _ world.EntityType = creeperType{}
var _ world.EntityType = endermanType{}
var _ world.EntityType = silverfishType{}
var _ world.EntityType = endermiteType{}
var _ world.EntityType = slimeType{}
var _ Living = (*speciesMob)(nil)

func (b *speciesState) effectManager() *EffectManager { return b.effects }

func (e *Enderman) forgive(id string) { s := e.s(); s.forgiveAnger(&s.ai, id) }

// observeFall ports Creeper.causeFallDamage: a creeper that falls swells by
// one and a half for every block, up to five short of its fuse.
func (s *speciesState) observeFall(distance float64) {
	if s.kind == creeperSpecies {
		s.swell = min(s.swell+int(distance*1.5), s.fuse-5)
	}
}
