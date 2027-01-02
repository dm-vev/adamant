package entity

import (
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// aquaticTouchesWater uses the AI's water contact once it has ticked.
// For items and unticked entities, test the slightly inset body instead.
func aquaticTouchesWater(tx *world.Tx, e world.Entity) bool {
	if m, ok := mobOf(e); ok && m.AI.started {
		return m.InWater()
	}
	box := e.H().Type().BBox(e).Translate(e.Position()).Grow(-.001)
	for pos := range cube.Range3D(cube.PosFromVec3(box.Min()), cube.PosFromVec3(box.Max())) {
		if pathWater(tx, pos) {
			return true
		}
	}
	return false
}

// aquaticBase holds the living and bucket state common to water animals.
// Each species supplies its own behaviour and entity type.
type aquaticBase struct {
	ai                             MobAI
	health                         *HealthManager
	effects                        *EffectManager
	speed                          float64
	airTicks, age, variant         int
	tags                           *aquaticBucketTags
	fromBucket, dead, randomSeeded bool
}

// Retain non-default bucket tags from Java and older saves even when a
// species doesn't use them. A pufferfish keeps its live puff state separately.
type aquaticBucketTags struct {
	bucketVariant, legacyPuff int32
}

type aquaticMob struct {
	*Ent
	state *aquaticBase
}

// open consumes the same region random draw on first open for each species.
// Only axolotls need to retain the stream for breeding.
func (b *aquaticBase) open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData, random *vanilla.Random) *Ent {
	if h != nil && !b.randomSeeded {
		r := openRandom(tx, h)
		if random != nil {
			*random = r
		}
		b.randomSeeded = true
	}
	return &Ent{tx: tx, handle: h, data: d}
}

// init returns true when the variant must be read from native Bedrock fields.
func (b *aquaticBase) init(nbt map[string]any, maxHealth, speed float64, puff *int) bool {
	health := maxHealth
	if _, ok := nbt["Health"]; ok {
		health = float64(nbtconv.Float32(nbt, "Health"))
	}
	b.health, b.effects = NewHealthManager(health, maxHealth), NewEffectManager()
	b.speed = speed
	if nbt == nil {
		return false
	}
	b.age = int(nbtconv.Int32(nbt, "Age"))
	b.fromBucket = nbtconv.Bool(nbt, "FromBucket")
	extra, java := aquaticExtraState(nbt)
	if java {
		if _, ok := extra["Variant"]; ok {
			b.variant = int(nbtconv.Int32(extra, "Variant"))
		}
		b.readBucketTags(extra, puff)
	}
	return !java
}

func (b *aquaticBase) readBucketTags(m map[string]any, puff *int) {
	variant, state := nbtconv.Int32(m, "BucketVariantTag"), nbtconv.Int32(m, "PuffState")
	if puff != nil {
		*puff, state = int(state), 0
	}
	b.tags = nil
	if variant != 0 || state != 0 {
		b.tags = &aquaticBucketTags{variant, state}
	}
}

func (b *aquaticBase) javaState() map[string]any {
	var tags aquaticBucketTags
	if b.tags != nil {
		tags = *b.tags
	}
	return map[string]any{"Variant": int32(b.variant), "BucketVariantTag": tags.bucketVariant, "PuffState": tags.legacyPuff}
}

func (b *aquaticBase) encodeNBT(variant, mark int32, color, color2 byte) map[string]any {
	return map[string]any{
		"Health": float32(b.health.Health()), "Age": int32(b.age), "FromBucket": boolByte(b.fromBucket),
		"Variant": variant, "MarkVariant": mark, "Color": color, "Color2": color2,
		"adamant:state": b.javaState(),
	}
}

// aquaticExtraState returns the map that holds the Java variant fields: the
// Java compound of a native save, or the top level of Java NBT and of saves
// from before Adamant wrote the Bedrock fields, which alone have PuffState
// at the top level.
func aquaticExtraState(nbt map[string]any) (map[string]any, bool) {
	if extra := readNativeMobExtraState(nbt); extra != nil {
		if _, ok := extra["Variant"]; ok {
			return extra, true
		}
	}
	_, hasCanonicalID := nbt["id"].(string)
	_, legacy := nbt["PuffState"]
	return nbt, hasCanonicalID || legacy
}

func (b *aquaticBase) mobAI() *MobAI { return &b.ai }

func (b *aquaticBase) effectManager() *EffectManager { return b.effects }

// pushedByFluid ports the AbstractFish and Axolotl overrides of
// Entity.isPushedByFluid.
func (*aquaticBase) pushedByFluid(*Mob) bool { return false }

func (*aquaticBase) keepsOwnAirSupply() {}

func (a *aquaticMob) Tick(tx *world.Tx, current int64) {
	a.state.effects.Tick(a, tx)
	a.Ent.Tick(tx, current)
}

func (a *aquaticMob) Health() float64 { return a.state.health.Health() }

func (a *aquaticMob) MaxHealth() float64 { return a.state.health.MaxHealth() }

func (a *aquaticMob) SetMaxHealth(h float64) { a.state.health.SetMaxHealth(h) }

func (a *aquaticMob) Dead() bool { return a.state.dead || a.Health() <= 0 }

func (a *aquaticMob) Hurt(d float64, src world.DamageSource) (float64, bool) {
	if a.Dead() || d < 0 {
		return 0, false
	}
	b := a.state
	old := a.Health()

	axolotl, _ := a.Behaviour().(*axolotlBehaviour)
	if axolotl != nil {
		axolotl.tryPlayDead(a.Ent, d, old, src)
	}
	var ok bool
	if d, ok = b.ai.DamageCooldown(a.tx, d); !ok {
		return 0, false
	}
	b.ai.Hurt(src)
	b.health.AddHealth(-d)

	if axolotl != nil {
		resetAquaticLove(&Axolotl{a})
	}
	dealt := old - a.Health()
	a.viewAction(HurtAction{})
	onMobHurt(a.tx, a)
	if a.Dead() {
		b.dead = true
		a.viewAction(DeathAction{})
		dropAllDeathLoot(a.tx, a, src)
		_ = a.CloseIn(a.tx)
	}
	return dealt, true
}

func (a *aquaticMob) Heal(h float64, _ world.HealingSource) float64 {
	if a.Dead() || h <= 0 {
		return 0
	}
	old := a.Health()
	a.state.health.AddHealth(h)
	return a.Health() - old
}

func (a *aquaticMob) KnockBack(src mgl64.Vec3, force, height float64) {
	knockBack(a, src, force, height)
}

func (a *aquaticMob) AddEffect(e effect.Effect) { a.state.effects.Add(e, a) }

func (a *aquaticMob) RemoveEffect(t effect.Type) { a.state.effects.Remove(t, a) }

func (a *aquaticMob) Effects() []effect.Effect { return a.state.effects.Effects() }

func (a *aquaticMob) Variant() int32 { return int32(a.state.variant) }

func (*aquaticMob) BedrockVariant() (variant, mark int32, color, color2 byte) { return 0, 0, 0, 0 }

func (a *aquaticMob) Baby() bool {
	_, axolotl := a.Behaviour().(*axolotlBehaviour)
	return axolotl && a.state.age < 0
}

func (a *aquaticMob) Breathing() bool { return a.AirSupply() > 0 }

func (a *aquaticMob) AirSupply() time.Duration {
	return max(a.MaxAirSupply()-time.Duration(a.state.airTicks)*time.Second/20, 0)
}

func (a *aquaticMob) MaxAirSupply() time.Duration {
	if _, ok := a.Behaviour().(*axolotlBehaviour); ok {
		return axolotlMaxAir * time.Second / 20
	}
	return 300 * time.Second / 20
}

func (a *aquaticMob) Speed() float64 { return a.state.speed }

func (a *aquaticMob) SetSpeed(v float64) { a.state.speed = v }

func (a *aquaticMob) CanBePickedUpWithBucket(bucket item.Bucket) bool {
	liquid, ok := bucket.Content.Liquid()
	return ok && liquid.LiquidType() == "water" && !a.Dead()
}

func (a *aquaticMob) FromBucket() bool { return a.state.fromBucket }

func (a *aquaticMob) SetFromBucket(v bool) { a.state.fromBucket = v }

func (a *aquaticMob) SaveToBucket(stack item.Stack) item.Stack {
	b := a.state
	data := b.javaState()
	data["Health"], data["Age"], data["FromBucket"] = float32(b.health.Health()), int32(b.age), byte(1)
	if extra, ok := a.Behaviour().(interface{ saveBucket(map[string]any) }); ok {
		extra.saveBucket(data)
	}
	switch bucket := stack.Item().(type) {
	case item.FishBucket:
		bucket.Data = data
		return item.NewStack(bucket, 1)
	case item.MobBucket:
		bucket.Data = data
		return item.NewStack(bucket, 1)
	default:
		return item.Stack{}
	}
}

func (b *aquaticBase) loadBucket(data map[string]any) {
	b.readBucketTags(data, nil)
}

func (a *aquaticMob) LoadFromBucket(stack item.Stack) {
	var data map[string]any
	switch bucket := stack.Item().(type) {
	case item.FishBucket:
		data = bucket.Data
	case item.MobBucket:
		data = bucket.Data
	}
	if data == nil {
		return
	}
	b := a.state
	b.variant = int(nbtconv.Int32(data, "Variant"))
	b.age = int(nbtconv.Int32(data, "Age"))

	a.Behaviour().(interface{ loadBucket(map[string]any) }).loadBucket(data)
	if _, ok := data["Health"]; ok {
		b.health.AddHealth(float64(nbtconv.Float32(data, "Health")) - b.health.Health())
	}
	b.fromBucket = true
}

func (a *aquaticMob) viewAction(action world.EntityAction) {
	world.BroadcastEntityAction(a.tx, a, action)
}

var _ Living = (*aquaticMob)(nil)
