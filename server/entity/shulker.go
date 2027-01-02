package entity

import (
	"math"
	"strings"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

// NewShulker creates a worldless shulker entity handle.
func NewShulker(opts world.EntitySpawnOpts, conf ShulkerBehaviourConfig) *world.EntityHandle {
	return opts.New(entityShulkerType, conf)
}

func shulkerFace(v any) cube.Face {
	switch value := v.(type) {
	case string:
		switch strings.ToLower(value) {
		case "down":
			return cube.FaceDown
		case "up":
			return cube.FaceUp
		case "north":
			return cube.FaceNorth
		case "south":
			return cube.FaceSouth
		case "west":
			return cube.FaceWest
		case "east":
			return cube.FaceEast
		}
	default:
		if value, ok := nativeNBTInt(v); ok && value >= 0 && value <= 5 {
			return cube.Face(value)
		}
	}
	return cube.FaceDown
}

// ShulkerType is the entity type for Java shulkers.
var entityShulkerType shulkerType

type shulkerType struct{}

func (shulkerType) Open(tx *world.Tx, handle *world.EntityHandle, data *world.EntityData) world.Entity {
	if data.Data == nil {
		ShulkerBehaviourConfig{}.Apply(data)
	}
	return &Shulker{Ent: &Ent{tx: tx, handle: handle, data: data}}
}
func (shulkerType) EncodeEntity() string { return "minecraft:shulker" }

// BBox ports Shulker.makeBoundingBox: the box of a shulker grows out of the
// face it is attached to as its shell opens.
func (shulkerType) BBox(entity world.Entity) cube.BBox {
	shulker, ok := entity.(*Shulker)
	if !ok {
		return cube.Box(-0.5, 0, -0.5, 0.5, 1, 0.5)
	}
	b := shulker.behaviour()
	return shulkerProgressBox(b.attachFace.Opposite(), -1, shulkerPhysicalPeek(b.peekAmount))
}

// shulkerPhysicalPeek ports Shulker.getPhysicalPeek.
func shulkerPhysicalPeek(amount float32) float64 {
	return float64(.5 - float32(math.Sin(float64((.5+amount)*math.Pi)))*.5)
}

// shulkerProgressBox ports Shulker.getProgressDeltaAabb for a shulker of
// size one at the origin.
func shulkerProgressBox(dir cube.Face, from, to float64) cube.BBox {
	step := cube.Pos{}.Side(dir).Vec3()
	maxM, minM := math.Max(from, to), math.Min(from, to)
	lo, hi := mgl64.Vec3{-.5, 0, -.5}, mgl64.Vec3{.5, 1, .5}
	for i := range 3 {
		// AABB.expandTowards.
		if d := step[i] * maxM; d < 0 {
			lo[i] += d
		} else {
			hi[i] += d
		}
		// AABB.contract by -step*(1+min).
		if d := -step[i] * (1 + minM); d < 0 {
			lo[i] -= d
		} else {
			hi[i] -= d
		}
	}
	return cube.Box(lo[0], lo[1], lo[2], hi[0], hi[1], hi[2])
}

func (shulkerType) DecodeNBT(m map[string]any, data *world.EntityData) {
	conf := ShulkerBehaviourConfig{}
	extraState := readNativeMobExtraState(m)
	source := m
	if extraState != nil {
		source = extraState
	}
	if value, ok := source["AttachFace"]; ok {
		conf.AttachFace = shulkerFace(value)
	}
	if value, ok := source["Peek"]; ok {
		conf.Peek = nativeNBTByte(value)
	} else if value, ok := m["Peek"]; ok {
		conf.Peek = nativeNBTByte(value)
	}
	// Bedrock stores the shell colour in Variant, not the generic Color tag.
	if variant, ok := nativeMobVariant(m); ok && variant >= 0 && variant <= 16 {
		conf.Color, conf.colorSet = uint8(variant), true
	} else if value, ok := source["Color"]; ok {
		conf.Color, conf.colorSet = shulkerColourSwap(nativeNBTByte(value)), true
	}
	if _, ok := source["Health"]; ok {
		conf.Health = float64(nbtconv.Float32(source, "Health"))
		conf.healthSet = true
	} else if health, ok := nativeMobAttribute(m, "minecraft:health"); ok {
		conf.Health, conf.healthSet = health.Current, true
	}
	if _, ok := source["MaxHealth"]; ok {
		conf.MaxHealth = float64(nbtconv.Float32(source, "MaxHealth"))
	} else if health, ok := nativeMobAttribute(m, "minecraft:health"); ok {
		conf.MaxHealth = health.Base
	}
	data.Data = conf.newBehaviour()
}
func (shulkerType) EncodeNBT(data *world.EntityData) map[string]any {
	b := data.Data.(*shulkerBehaviour)
	attributes := encodeNativeMobAttributes(readNativeMobAttributes(data.NativeNBT), []nativeMobAttr{{
		Name: "minecraft:health", Base: b.health.MaxHealth(), Current: b.health.Health(),
		DefaultMin: 0, DefaultMax: b.health.MaxHealth(), Min: 0, Max: b.health.MaxHealth(),
	}})
	native := map[string]any{"Attributes": attributes, "Variant": int32(b.color)}
	extraState := mergeNativeMobNBT(readNativeMobExtraState(data.NativeNBT), map[string]any{
		"AttachFace": b.attachFace.String(), "Peek": b.peek, "Color": shulkerColourSwap(b.color),
	})
	return mergeNativeMobExtraState(native, extraState)
}

// ShulkerBehaviourConfig configures shulker health and persisted shell state.
type ShulkerBehaviourConfig struct {
	Health, MaxHealth   float64
	AttachFace          cube.Face
	Peek, Color         uint8
	healthSet, colorSet bool
}

func (conf ShulkerBehaviourConfig) Apply(data *world.EntityData) { data.Data = conf.newBehaviour() }

// shulkerColourSwap converts between the Java dye colour of a shulker and
// its Bedrock variant, which number the colours in reverse. Both use 16 for
// an undyed shulker.
func shulkerColourSwap(c uint8) uint8 {
	if c > 15 {
		return 16
	}
	return 15 - c
}

func (conf ShulkerBehaviourConfig) newBehaviour() *shulkerBehaviour {
	if conf.MaxHealth <= 0 {
		conf.MaxHealth = 30
	}
	if !conf.healthSet && conf.Health <= 0 {
		conf.Health = conf.MaxHealth
	}
	if conf.AttachFace > cube.FaceEast {
		conf.AttachFace = cube.FaceDown
	}
	if !conf.colorSet && conf.Color == 0 {
		conf.Color = 16
	}
	return &shulkerBehaviour{health: NewHealthManager(conf.Health, conf.MaxHealth), effects: NewEffectManager(), attachFace: conf.AttachFace, peek: conf.Peek, peekAmount: float32(conf.Peek) * .01, color: conf.Color}
}

// Shulker is an immobile hostile living entity.
type Shulker struct{ *Ent }
type shulkerBehaviour struct {
	health     *HealthManager
	effects    *EffectManager
	ai         MobAI
	attachFace cube.Face
	// peek is the opening of the shell viewers see, Shulker.DATA_PEEK_ID,
	// and peekAmount how far it opened, Shulker.currentPeekAmount.
	peek       uint8
	peekAmount float32
	color      uint8
	dead       bool
}

func (s *Shulker) behaviour() *shulkerBehaviour { return s.Behaviour().(*shulkerBehaviour) }

// Tick ports Shulker.tick: a shulker that may no longer stay where it is
// finds another face or teleports, and its shell opens and closes a twentieth
// at a time.
func (s *Shulker) Tick(tx *world.Tx, current int64) {
	b := s.behaviour()
	face, peek, pos := b.attachFace, b.peek, s.Position()
	b.effects.Tick(s, tx)
	s.Ent.Tick(tx, current)
	if b.dead || s.tx == nil {
		return
	}
	if s.data.Riding == nil && !b.canStayAt(tx, s.H(), cube.PosFromVec3(s.Position()), b.attachFace) {
		b.findNewAttachment(s.Ent, tx)
	}
	if b.updatePeekAmount() {
		b.onPeekAmountChange(s.Ent, tx)
	}
	if b.attachFace != face || b.peek != peek || s.Position() != pos {
		s.updateState()
	}
}

// setRawPeek ports Shulker.setRawPeekAmount: a closed shell protects the
// shulker with 20 armour.
func (b *shulkerBehaviour) setRawPeek(m *Mob, amount uint8) {
	name := "entity.shulker.open"
	event := world.GameEventContainerOpen
	if amount == 0 {
		name, event = "entity.shulker.close", world.GameEventContainerClose
	}
	m.tx.PlaySound(m.data.Pos, sound.Custom{Name: name, Volume: 1, Pitch: 1})
	m.tx.EmitGameEvent(event, m.data.Pos, world.GameEventContext{Source: m.Self})
	b.peek = amount
}

// updatePeekAmount ports Shulker.updatePeekAmount.
func (b *shulkerBehaviour) updatePeekAmount() bool {
	target := float32(b.peek) * .01
	if b.peekAmount == target {
		return false
	}
	if b.peekAmount > target {
		b.peekAmount = min(max(b.peekAmount-.05, target), 1)
	} else {
		b.peekAmount = min(max(b.peekAmount+.05, 0), target)
	}
	return true
}

// onPeekAmountChange ports Shulker.onPeekAmountChange: an opening shell
// pushes the entities in its way.
func (b *shulkerBehaviour) onPeekAmountChange(e *Ent, tx *world.Tx) {
	now := shulkerPhysicalPeek(b.peekAmount)
	old := shulkerPhysicalPeek(b.peekAmount - .05)
	if b.peekAmount > float32(b.peek)*.01 {
		old = shulkerPhysicalPeek(b.peekAmount + .05)
	}
	push := now - old
	if push <= 0 {
		return
	}
	dir := b.attachFace.Opposite()
	box := shulkerProgressBox(dir, old, now).Translate(e.Position())
	step := cube.Pos{}.Side(dir).Vec3().Mul(push)
	for other := range tx.EntitiesWithin(box.Grow(1)) {
		if _, shulker := other.(*Shulker); shulker || spectator(other) || !other.H().Type().BBox(other).Translate(other.Position()).IntersectsWith(box) {
			continue
		}
		if v, ok := other.(interface {
			Velocity() mgl64.Vec3
			SetVelocity(mgl64.Vec3)
		}); ok {
			v.SetVelocity(v.Velocity().Add(step))
		}
	}
}

func (s *Shulker) Health() float64 { return s.behaviour().health.Health() }

// AttachFace returns the face of the block the shulker is attached to.
func (s *Shulker) AttachFace() cube.Face { return s.behaviour().attachFace }

// Peek returns how far the shell of the shulker opens, from 0 to 100.
func (s *Shulker) Peek() uint8 { return s.behaviour().peek }

func (s *Shulker) Color() uint8           { return s.behaviour().color }
func (s *Shulker) MaxHealth() float64     { return s.behaviour().health.MaxHealth() }
func (s *Shulker) SetMaxHealth(v float64) { s.behaviour().health.SetMaxHealth(v) }
func (s *Shulker) Dead() bool             { return s.behaviour().dead || s.Health() <= 0 }

// Hurt ports Shulker.hurtServer: arrows bounce off a closed shulker, which
// takes damage through 20 armour; a badly hurt shulker may teleport away, and
// one hit by a shulker bullet may teleport and leave a new shulker behind.
func (s *Shulker) Hurt(damage float64, src world.DamageSource) (float64, bool) {
	b := s.behaviour()
	if s.Dead() || damage < 0 || (src.Fire() && s.FireImmune()) {
		return 0, false
	}
	projectile, isProjectile := src.(ProjectileDamageSource)
	if b.peek == 0 && isProjectile && projectile.Projectile != nil && strings.Contains(projectile.Projectile.H().Type().EncodeEntity(), "arrow") {
		return 0, false
	}
	var ok bool
	if damage, ok = b.ai.DamageCooldown(s.tx, damage); !ok {
		return 0, false
	}
	if b.peek == 0 && src.ReducedByArmour() {
		armour := 20.0
		damage *= 1 - min(armour, max(armour/5, armour-damage/2))/25
	}
	if damage, ok = mobEffectDamage(b.effects, damage, src); !ok {
		return 0, false
	}
	b.health.AddHealth(-damage)
	b.ai.Hurt(src)
	s.viewAction(HurtAction{})
	onMobHurt(s.tx, s)
	if s.Dead() {
		s.die(src)
		return damage, true
	}
	if !b.ai.started {
		return damage, true
	}
	m := b.ai.Mob(s.Ent, s)
	if b.health.Health() < b.health.MaxHealth()*.5 && m.Random().NextInt(4) == 0 {
		b.teleportSomewhere(m)
	} else if isProjectile && projectile.Projectile != nil && projectile.Projectile.H().Type() == entityShulkerBulletType {
		b.hitByShulkerBullet(m)
	}
	return damage, true
}

// hitByShulkerBullet ports Shulker.hitByShulkerBullet: an open shulker that
// teleports away leaves a shulker of its colour behind, less often the more
// shulkers are near.
func (b *shulkerBehaviour) hitByShulkerBullet(m *Mob) {
	oldPos, oldBox := m.data.Pos, m.BBox()
	if b.peek == 0 || !b.teleportSomewhere(m) {
		return
	}
	count := 0
	for e := range m.tx.EntitiesWithin(oldBox.Grow(8)) {
		if s, ok := e.(*Shulker); ok && !s.Dead() && e.H().Type().BBox(e).Translate(e.Position()).IntersectsWith(oldBox.Grow(8)) {
			count++
		}
	}
	if m.tx.RegionRandom().NextFloat() < float32(count-1)/5 {
		return
	}
	m.tx.AddEntity(NewShulker(world.EntitySpawnOpts{Position: oldPos, SpawnReason: "breeding"}, ShulkerBehaviourConfig{Color: b.color, colorSet: true}))
}

func (s *Shulker) Heal(health float64, _ world.HealingSource) float64 {
	if s.Dead() || health <= 0 {
		return 0
	}
	old := s.Health()
	s.behaviour().health.AddHealth(health)
	return s.Health() - old
}

// KnockBack does nothing: a shulker never moves.
func (s *Shulker) KnockBack(mgl64.Vec3, float64, float64) {}
func (s *Shulker) AddEffect(e effect.Effect)              { s.behaviour().effects.Add(e, s) }
func (s *Shulker) RemoveEffect(t effect.Type)             { s.behaviour().effects.Remove(t, s) }
func (s *Shulker) Effects() []effect.Effect               { return s.behaviour().effects.Effects() }
func (s *Shulker) Speed() float64                         { return 0 }
func (s *Shulker) SetSpeed(float64)                       {}
func (s *Shulker) updateState() {
	world.BroadcastEntityState(s.tx, s)
}
func (s *Shulker) viewAction(action world.EntityAction) {
	world.BroadcastEntityAction(s.tx, s, action)
}
func (s *Shulker) die(src world.DamageSource) {
	b := s.behaviour()
	if b.dead {
		return
	}
	b.dead = true
	s.viewAction(DeathAction{})
	dropAllDeathLoot(s.tx, s, src)
	_ = s.CloseIn(s.tx)
}

// FinalizeSpawn applies the shulker's zero-yaw spawn pose.
func (s *Shulker) FinalizeSpawn(_ string, _ *vanilla.Random) {
	s.data.Rot = cube.Rotation{}
}

func (b *shulkerBehaviour) effectManager() *EffectManager { return b.effects }

// NewShulkerBullet creates a shulker bullet flying with the velocity of the
// spawn options at a target.
func NewShulkerBullet(opts world.EntitySpawnOpts, owner, target *world.EntityHandle) *world.EntityHandle {
	return opts.New(entityShulkerBulletType, shulkerBulletConf{owner: owner, target: target})
}

// ShulkerBullet is the homing bullet of a shulker, which players may
// destroy by hitting it.
type shulkerBullet struct{ *Ent }

// Destroy ports ShulkerBullet.hurtServer: a hit bullet breaks.
func (b *shulkerBullet) Destroy(tx *world.Tx, _ world.DamageSource, _ world.Entity) bool {
	tx.PlaySound(b.Position(), sound.Custom{Name: "entity.shulker_bullet.hurt", Volume: 1, Pitch: 1})
	tx.EmitGameEvent(world.GameEventEntityDamage, b.Position(), world.GameEventContext{Source: b})
	_ = b.CloseIn(tx)
	return true
}

var entityShulkerBulletType shulkerBulletType

type shulkerBulletType struct{}

func (shulkerBulletType) Open(tx *world.Tx, handle *world.EntityHandle, data *world.EntityData) world.Entity {
	if data.Data == nil {
		shulkerBulletConf{}.Apply(data)
	}
	return &shulkerBullet{Ent: &Ent{tx: tx, handle: handle, data: data}}
}
func (shulkerBulletType) EncodeEntity() string { return "minecraft:shulker_bullet" }
func (shulkerBulletType) BBox(world.Entity) cube.BBox {
	return cube.Box(-0.15625, -0.15625, -0.15625, 0.15625, 0.15625, 0.15625)
}
func (shulkerBulletType) DecodeNBT(_ map[string]any, data *world.EntityData) {
	shulkerBulletConf{}.Apply(data)
}
func (shulkerBulletType) EncodeNBT(*world.EntityData) map[string]any { return nil }
