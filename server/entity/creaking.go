package entity

import (
	"encoding/binary"
	"math"
	"math/rand/v2"
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/particle"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

// CreakingType is the Java Creaking entity type.
var entityCreakingType creakingType

type creakingType struct{}

func (creakingType) Open(tx *world.Tx, handle *world.EntityHandle, data *world.EntityData) world.Entity {
	if data.Data == nil {
		creakingConfig{}.Apply(data)
	}
	state := data.Data.(*creakingState)
	if state.bound && !state.homeDimensionSet {
		if id, ok := world.DimensionID(tx.World().Dimension()); ok {
			state.homeDimension, state.homeDimensionSet = int32(id), true
		}
	}
	return &creaking{Ent: &Ent{tx: tx, handle: handle, data: data}}
}
func (creakingType) EncodeEntity() string { return "minecraft:creaking" }
func (creakingType) BBox(world.Entity) cube.BBox {
	halfWidth, height := float64(float32(.9))/2, float64(float32(2.7))
	return cube.Box(-halfWidth, 0, -halfWidth, halfWidth, height, halfWidth)
}
func (creakingType) DecodeNBT(n map[string]any, data *world.EntityData) {
	conf := creakingConfig{}
	for _, attr := range readNativeMobAttributes(n) {
		switch attr.Name {
		case "minecraft:health":
			conf.health, conf.healthSet = attr.Current, true
		case "minecraft:movement":
			conf.speed = attr.Current
		}
	}
	if !conf.healthSet {
		if _, ok := n["Health"]; ok {
			conf.health, conf.healthSet = float64(nbtconv.Float32(n, "Health")), true
		}
	}
	if home, ok := n["home_pos"].([]int32); ok && len(home) == 3 {
		conf.home = cube.Pos{int(home[0]), int(home[1]), int(home[2])}
		conf.bound = true
	}
	if home, ok := n["home_pos"].([]any); ok && len(home) == 3 {
		coords := make([]int, 3)
		valid := true
		for i, v := range home {
			switch n := v.(type) {
			case int32:
				coords[i] = int(n)
			case int64:
				coords[i] = int(n)
			default:
				valid = false
			}
		}
		if valid {
			conf.home, conf.bound = cube.Pos{coords[0], coords[1], coords[2]}, true
		}
	}
	homePos, ok := n["HomePos"].([]float32)
	if !ok {
		if list, listOK := n["HomePos"].([]any); listOK && len(list) == 3 {
			coords := make([]float32, 3)
			valid := true
			for i, value := range list {
				coords[i], valid = value.(float32)
				if !valid {
					break
				}
			}
			if valid {
				homePos, ok = coords, true
			}
		}
	}
	if ok && len(homePos) == 3 {
		conf.home = cube.PosFromVec3(mgl64.Vec3{float64(homePos[0]), float64(homePos[1]), float64(homePos[2])})
		conf.bound = true
	}
	if dim, ok := n["HomeDimensionId"].(int32); ok {
		conf.homeDimension, conf.homeDimensionSet = dim, true
	}
	if extra := readNativeMobExtraState(n); extra != nil {
		if home, ok := extra["home_pos"].([]int32); ok && len(home) == 3 {
			conf.home = cube.Pos{int(home[0]), int(home[1]), int(home[2])}
			conf.bound = true
		}
	}
	// Java restores home/health, not gaze, sway or teardown animation state.
	// Bedrock properties are emitted for clients but do not change reload rules.
	if conf.bound {
		data.FireDuration = 0
	}
	state := conf.New()
	extra := readNativeMobExtraState(n)
	if extra == nil {
		extra = n
	}
	if words, ok := extra["last_hurt_by_player"].([]int32); ok && len(words) == 4 {
		for i, word := range words {
			binary.BigEndian.PutUint32(state.lastHurtByPlayer[i*4:], uint32(word))
		}
	}
	state.lastHurtByPlayerMemoryTime = int(nbtconv.Int32(extra, "last_hurt_by_player_memory_time"))
	state.persistenceRequired = nbtconv.Uint8(extra, "PersistenceRequired") != 0
	data.Data = state
}
func (creakingType) EncodeNBT(data *world.EntityData) map[string]any {
	b := data.Data.(*creakingState)
	native := cloneNativeMobNBT(data.NativeNBT)
	if native == nil {
		native = make(map[string]any)
	}
	native["Attributes"] = encodeNativeMobAttributes(readNativeMobAttributes(data.NativeNBT), []nativeMobAttr{
		{Name: "minecraft:health", Base: 1, Current: b.health.Health(), DefaultMin: 0, DefaultMax: 1, Min: 0, Max: 1},
		{Name: "minecraft:movement", Base: .4, Current: b.speed, DefaultMin: 0, DefaultMax: math.MaxFloat32, Min: 0, Max: math.MaxFloat32},
	})
	if b.bound {
		native["HomePos"] = []any{float32(b.home.X()), float32(b.home.Y()), float32(b.home.Z())}
		if b.homeDimensionSet {
			native["HomeDimensionId"] = b.homeDimension
		}
	} else {
		delete(native, "HomePos")
		delete(native, "HomeDimensionId")
	}
	state, sway := b.nativeState()
	switch {
	case b.active && !b.canMove:
		native["definitions"] = []any{"+minecraft:creaking", b.spawnDefinition(), "-minecraft:neutral", "-minecraft:hostile_unobserved", "-minecraft:mobile", "+minecraft:hostile", "+minecraft:immobile"}
	case b.active && b.canMove:
		native["definitions"] = []any{"+minecraft:creaking", b.spawnDefinition()}
	default:
		native["definitions"] = []any{"+minecraft:creaking", b.spawnDefinition(), "-minecraft:hostile_unobserved", "-minecraft:immobile", "+minecraft:neutral", "+minecraft:mobile"}
	}
	native["properties"] = map[string]any{
		"minecraft:creaking_state":         creakingNativeStateName(state),
		"minecraft:creaking_swaying_ticks": int32(sway),
	}
	// A zero reference explicitly clears an expired memory in retained native NBT.
	words := make([]int32, 4)
	for i := range words {
		words[i] = int32(binary.BigEndian.Uint32(b.lastHurtByPlayer[i*4:]))
	}
	extraState := map[string]any{"last_hurt_by_player": words, "last_hurt_by_player_memory_time": int32(b.lastHurtByPlayerMemoryTime)}
	extraState["PersistenceRequired"] = uint8(0)
	if b.persistenceRequired {
		extraState["PersistenceRequired"] = uint8(1)
	}
	if b.bound {
		extraState["home_pos"] = []int32{int32(b.home.X()), int32(b.home.Y()), int32(b.home.Z())}
	}
	return mergeNativeMobExtraState(native, extraState)
}

type creakingConfig struct {
	health, speed    float64
	healthSet        bool
	home             cube.Pos
	homeDimension    int32
	homeDimensionSet bool
	bound            bool
}

func (c creakingConfig) Apply(data *world.EntityData) { data.Data = c.New() }
func (c creakingConfig) New() *creakingState {
	health := c.health
	if !c.healthSet {
		health = 1
	}
	speed := c.speed
	if speed <= 0 {
		speed = float64(float32(.4))
	}
	s := &creakingState{health: NewHealthManager(health, 1), effects: NewEffectManager(), speed: speed, home: c.home, homeDimension: c.homeDimension, homeDimensionSet: c.homeDimensionSet, bound: c.bound, canMove: true}
	s.br = newCreakingBrain(s)
	return s
}

type creakingState struct {
	health           *HealthManager
	effects          *EffectManager
	ai               MobAI
	br               *brain
	speed            float64
	home             cube.Pos
	bound, active    bool
	tearingDown      bool
	dead             bool
	homeDimension    int32
	homeDimensionSet bool
	// attackTicks and swayTicks are Creaking.attackAnimationRemainingTicks
	// and invulnerabilityAnimationRemainingTicks.
	attackTicks, swayTicks     int
	deathTicks, stuckCounter   int
	canMove                    bool
	lastHurtByPlayer           uuid.UUID
	lastHurtByPlayerMemoryTime int
	persistenceRequired        bool
}
type creaking struct{ *Ent }

func NewCreaking(opts world.EntitySpawnOpts) *world.EntityHandle {
	return opts.New(entityCreakingType, creakingConfig{})
}
func (*creaking) SpeciesType() world.EntityType { return entityCreakingType }
func (c *creaking) state() *creakingState       { return c.Behaviour().(*creakingState) }
func (c *creaking) Tick(tx *world.Tx, current int64) {
	c.state().effects.Tick(c, tx)
	c.Ent.Tick(tx, current)
}

func (c *creaking) RemoveProtector(source world.DamageSource) {
	s := c.state()
	if s.dead || s.tearingDown {
		return
	}
	if source == nil {
		s.dieNow(c.Ent, c.tx)
		return
	}
	s.tearingDown = true
	s.health.AddHealth(-s.health.Health())
	s.deathTicks = 0
	c.viewAction(DeathAction{})
	c.Ent.updateState()
}
func (c *creaking) RemoveProtectorByExplosion(source world.ExplosionSource) {
	c.RemoveProtector(ExplosionDamageSource{Source: source})
}
func (s *creakingState) tearDown(e *Ent, tx *world.Tx) {
	box := entityCreakingType.BBox(e)
	center := box.Min().Add(box.Max()).Mul(.5).Add(e.Position())
	xSpread := float64(float32(box.Width() * .3))
	ySpread := float64(float32(box.Height() * .3))
	zSpread := float64(float32(box.Length() * .3))
	// ServerLevel.sendParticles sends a spread/count packet without advancing
	// Level.random. Bedrock presentation sampling must not consume gameplay RNG.
	for range 100 {
		position := center.Add(mgl64.Vec3{
			rand.NormFloat64() * xSpread,
			rand.NormFloat64() * ySpread,
			rand.NormFloat64() * zSpread,
		})
		tx.AddParticle(position, particle.BlockBreak{Block: block.Wood{Wood: block.PaleOakWood(), Axis: cube.Y}})
	}
	for range 10 {
		position := center.Add(mgl64.Vec3{
			rand.NormFloat64() * xSpread,
			rand.NormFloat64() * ySpread,
			rand.NormFloat64() * zSpread,
		})
		tx.AddParticle(position, particle.BlockBreak{Block: block.CreakingHeart{State: block.CreakingHeartAwake}})
	}
	s.dead = true
	_ = e.CloseIn(tx)
}
func (s *creakingState) dieNow(e *Ent, tx *world.Tx) {
	s.dead = true
	s.tearDown(e, tx)
}

func (c *creaking) Health() float64        { return c.state().health.Health() }
func (c *creaking) MaxHealth() float64     { return c.state().health.MaxHealth() }
func (c *creaking) SetMaxHealth(v float64) { c.state().health.SetMaxHealth(v) }
func (c *creaking) Dead() bool             { return c.state().dead || c.Health() <= 0 }
func (c *creaking) Hurt(d float64, src world.DamageSource) (float64, bool) {
	s := c.state()
	if c.Dead() {
		return 0, false
	}
	bypass := false
	if _, ok := src.(VoidDamageSource); ok {
		bypass = true
	}
	if source, ok := src.(interface{ BypassesInvulnerability() bool }); ok && source.BypassesInvulnerability() {
		bypass = true
	}
	if s.bound && !bypass {
		if src.Fire() || s.swayTicks > 0 {
			return 0, false
		}
		_, responsible := s.responsiblePlayer(src, c.tx)
		if !creakingDamageHasDirectAttacker(src) && !responsible {
			return 0, false
		}
		s.swayTicks = 8
		c.tx.EmitGameEvent(world.GameEventEntityAction, c.Position(), world.GameEventContext{Source: c})
		if responsible && (block.CreakingHeart{}).IsCreakingProtector(s.home, c.tx, c.H()) {
			(block.CreakingHeart{}).CreakingHurt(s.home, c.tx)
		}
		c.Ent.updateState()
		return 0, true
	}
	if d < 0 {
		return 0, false
	}
	if src.Fire() {
		if _, ok := s.effects.Effect(effect.FireResistance); ok {
			return 0, false
		}
	}
	if resistance, ok := s.effects.Effect(effect.Resistance); ok {
		d *= effect.Resistance.Multiplier(src, resistance.Level())
	}
	s.health.AddHealth(-d)
	return d, true
}
func creakingDamageHasDirectAttacker(src world.DamageSource) bool {
	switch source := src.(type) {
	case AttackDamageSource:
		_, ok := source.Attacker.(Living)
		return ok && source.Attacker != nil
	case SpearDamageSource:
		_, ok := source.Attacker.(Living)
		return ok && source.Attacker != nil
	case MaceSmashDamageSource:
		_, ok := source.Attacker.(Living)
		return ok && source.Attacker != nil
	case ProjectileDamageSource:
		return source.Projectile != nil
	case ExplosionDamageSource:
		var direct world.Entity
		switch explosion := source.Source.(type) {
		case world.EntityExplosionSource:
			direct = explosion.Entity
		case *world.EntityExplosionSource:
			if explosion != nil {
				direct = explosion.Entity
			}
		}
		if _, living := direct.(Living); living {
			return true
		}
		if projectile, ok := direct.(*Ent); ok {
			_, ok = projectile.Behaviour().(*ProjectileBehaviour)
			return ok
		}
		return false
	}
	return false
}
func (s *creakingState) responsiblePlayer(src world.DamageSource, tx *world.Tx) (world.Entity, bool) {
	var source world.Entity
	switch damage := src.(type) {
	case AttackDamageSource:
		source = damage.Attacker
	case SpearDamageSource:
		source = damage.Attacker
	case MaceSmashDamageSource:
		source = damage.Attacker
	case ProjectileDamageSource:
		source = damage.Owner
	case ExplosionDamageSource:
		source = world.ExplosionCausingEntity(damage.Source, tx)
	}
	if source != nil && source.H().Type().EncodeEntity() == "minecraft:player" {
		s.lastHurtByPlayer, s.lastHurtByPlayerMemoryTime = source.H().UUID(), 100
	} else if wolf, ok := source.(*Wolf); ok && wolf.Tamed() {
		s.lastHurtByPlayer, _ = uuid.Parse(wolf.behaviour().ownerUUID)
		if s.lastHurtByPlayer != uuid.Nil {
			s.lastHurtByPlayerMemoryTime = 100
		} else {
			s.lastHurtByPlayerMemoryTime = 0
		}
	}
	if s.lastHurtByPlayer == uuid.Nil {
		return nil, false
	}
	player, ok := tx.EntityByUUID(s.lastHurtByPlayer)
	return player, ok && player.H().Type().EncodeEntity() == "minecraft:player"
}
func (c *creaking) Heal(v float64, _ world.HealingSource) float64 {
	if c.Dead() || v <= 0 {
		return 0
	}
	old := c.Health()
	c.state().health.AddHealth(v)
	return c.Health() - old
}
func (c *creaking) KnockBack(src mgl64.Vec3, force, height float64) {
	if !c.state().canMove {
		return
	}
	knockBack(c, src, force, height)
}
func (c *creaking) AddEffect(v effect.Effect)  { c.state().effects.Add(v, c) }
func (c *creaking) RemoveEffect(v effect.Type) { c.state().effects.Remove(v, c) }
func (c *creaking) Effects() []effect.Effect   { return c.state().effects.Effects() }
func (c *creaking) Speed() float64             { return c.state().speed }
func (c *creaking) SetSpeed(v float64)         { c.state().speed = v }
func (c *creaking) FireImmune() bool           { return c.state().bound }
func (c *creaking) SetOnFire(duration time.Duration) {
	if c.state().bound {
		c.data.FireDuration = 0
		return
	}
	c.Ent.SetOnFire(duration)
}
func (c *creaking) CanUsePortal() bool { return !c.state().bound }
func (c *creaking) TravelThroughPortal(tx *world.Tx, target world.Dimension) {
	if !c.state().bound {
		c.Ent.TravelThroughPortal(tx, target)
	}
}
func (c *creaking) PersistenceRequired() bool { return c.state().persistenceRequired }

// SetPersistenceRequired controls Java's named/persistent mob lifetime rule.
func (c *creaking) SetPersistenceRequired(required bool) { c.state().persistenceRequired = required }
func (c *creaking) viewAction(action world.EntityAction) {
	world.BroadcastEntityAction(c.tx, c, action)
}

func playCreakingSound(e *Ent, tx *world.Tx, soundType string) {
	playCreakingSoundAt(e, tx, soundType, e.Position())
}
func playCreakingSoundAt(e *Ent, tx *world.Tx, soundType string, position mgl64.Vec3) {
	tx.PlaySound(position, sound.Event{Name: soundType, Entity: "minecraft:creaking", Source: e.H()})
}

var _ Living = (*creaking)(nil)
var _ world.EntityType = creakingType{}

func (b *creakingState) effectManager() *EffectManager { return b.effects }
