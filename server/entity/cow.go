package entity

import (
	"maps"
	"strings"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

// NewCow creates a cow entity.
func NewCow(opts world.EntitySpawnOpts) *world.EntityHandle {
	return opts.New(CowType, CowConfig{})
}

// CowType is a world.EntityType implementation for cows.
var CowType cowType

type cowType struct{}

func (cowType) Open(tx *world.Tx, handle *world.EntityHandle, data *world.EntityData) world.Entity {
	if data.Data == nil {
		CowConfig{}.Apply(data)
	}
	return &Cow{Ent: &Ent{tx: tx, handle: handle, data: data}}
}

func (cowType) EncodeEntity() string { return "minecraft:cow" }

func (cowType) BBox(entity world.Entity) cube.BBox {
	if cow, ok := entity.(*Cow); ok && cow.behaviour().ageTicks < 0 {
		return cube.Box(-0.225, 0, -0.225, 0.225, 0.7, 0.225)
	}
	return cube.Box(-0.45, 0, -0.45, 0.45, 1.4, 0.45)
}

// mobStateWithFallback returns a read-only view for decoding. A save may have
// only a few tags in adamant:state and the rest at the root. Explicit zeros
// and false flags in the state take precedence.
func mobStateWithFallback(m map[string]any, aliases ...[2]string) map[string]any {
	state := readNativeMobExtraState(m)
	if state == nil {
		return m
	}
	out := maps.Clone(m)
	// Resolve the source of a field before choosing between its spellings.
	for _, pair := range aliases {
		if state[pair[0]] != nil || state[pair[1]] != nil {
			delete(out, pair[0])
			delete(out, pair[1])
		}
	}
	maps.Copy(out, state)
	return out
}

// mobHealthFromNBT reads the current and maximum health independently, as
// older saves may provide only one of the two scalar tags.
func mobHealthFromNBT(m, state map[string]any) (current, maximum float64, set bool) {
	if a, ok := nativeMobAttribute(m, "minecraft:health"); ok {
		current, maximum, set = a.Current, a.Base, true
		// Older saves with state may still carry stale root scalars. Only
		// explicit overrides in the state take priority over the attribute.
		if m["Health"] != nil || m["MaxHealth"] != nil {
			if extra := readNativeMobExtraState(m); extra != nil {
				state = extra
			}
		}
	}
	if v, ok := state["Health"].(float32); ok {
		current, set = float64(v), true
	}
	if v, ok := state["MaxHealth"].(float32); ok {
		maximum = float64(v)
	}
	return current, maximum, set
}

// Cows, pigs and sheep save health in Attributes. Refresh any retained
// scalar copies too, so a later load cannot restore outdated values.
func mergeFarmAnimalNBT(native, state map[string]any, health, maximum float64) map[string]any {
	extra := readNativeMobExtraState(native)
	for _, tags := range []map[string]any{native, extra} {
		if _, ok := tags["Health"].(float32); ok {
			tags["Health"] = float32(health)
		}
		if _, ok := tags["MaxHealth"].(float32); ok {
			tags["MaxHealth"] = float32(maximum)
		}
	}
	return mergeNativeMobExtraState(native, mergeNativeMobNBT(extra, state))
}

func (cowType) DecodeNBT(m map[string]any, data *world.EntityData) {
	source := mobStateWithFallback(m)
	conf := CowConfig{AgeTicks: int(nbtconv.Int32(source, "Age"))}
	conf.Health, conf.MaxHealth, conf.healthSet = mobHealthFromNBT(m, source)
	if value, ok := source["variant"].(string); ok {
		conf.Variant = cowVariant(value)
	}
	if value, ok := source["sound_variant"].(string); ok {
		conf.SoundVariant = value
	}
	data.Data = conf.New()
	data.Data.(*CowBehaviour).breeding.decodeNBT(source)
}
func (cowType) EncodeNBT(data *world.EntityData) map[string]any {
	cow := data.Data.(*CowBehaviour)
	health := cow.health
	attributes := encodeNativeMobAttributes(readNativeMobAttributes(data.NativeNBT), []nativeMobAttr{{
		Name: "minecraft:health", Base: health.MaxHealth(), Current: health.Health(),
		DefaultMin: 0, DefaultMax: health.MaxHealth(), Min: 0, Max: health.MaxHealth(),
	}})
	native := mergeNativeMobNBT(data.NativeNBT, map[string]any{"Attributes": attributes})
	extraState := cow.breeding.encodeNBT(map[string]any{
		"Age": int32(cow.ageTicks), "variant": "minecraft:" + [...]string{"temperate", "warm", "cold"}[min(cow.variant, 2)],
		"sound_variant": "minecraft:" + cow.soundVariant,
	})
	return mergeFarmAnimalNBT(native, extraState, health.Health(), health.MaxHealth())
}

func cowVariant(value string) int {
	switch strings.TrimPrefix(value, "minecraft:") {
	case "warm":
		return 1
	case "cold":
		return 2
	default:
		return 0
	}
}

// CowConfig configures a cow.
type CowConfig struct {
	Health, MaxHealth float64
	Variant, AgeTicks int
	SoundVariant      string
	healthSet         bool
}

// Apply applies the cow configuration to entity data.
func (conf CowConfig) Apply(data *world.EntityData) {
	data.Data = conf.New()
}

func (conf CowConfig) New() *CowBehaviour {
	if conf.MaxHealth <= 0 {
		conf.MaxHealth = 10
	}
	if !conf.healthSet && conf.Health <= 0 {
		conf.Health = conf.MaxHealth
	}
	soundVariant := strings.TrimPrefix(conf.SoundVariant, "minecraft:")
	if soundVariant != "moody" {
		soundVariant = "classic"
	}
	return &CowBehaviour{
		baseBehaviour: newBaseBehaviour(),
		health:        NewHealthManager(conf.Health, conf.MaxHealth),
		effects:       NewEffectManager(),
		variant:       max(0, min(conf.Variant, 2)),
		ageTicks:      conf.AgeTicks,
		soundVariant:  soundVariant,
		speed:         0.2,
	}
}

// Cow is a living cow entity.
type Cow struct{ *Ent }

type CowBehaviour struct {
	baseBehaviour
	health            *HealthManager
	effects           *EffectManager
	variant, ageTicks int
	soundVariant      string
	speed             float64
	breeding          breeding
	animalAI
	dead bool
}

// Variant returns the climate variant of the cow, 0 temperate, 1 warm and 2
// cold, as Bedrock clients are sent it. The world format saves its name.
func (c *CowBehaviour) Variant() int32 { return int32(c.variant) }
func (c *CowBehaviour) Baby() bool     { return c.ageTicks < 0 }

// SoundVariant returns the name of the sounds the cow makes.
func (c *CowBehaviour) SoundVariant() string { return c.soundVariant }

// ClimateVariant returns the name of the climate the cow is coloured for.
func (c *CowBehaviour) ClimateVariant() string {
	return [...]string{"temperate", "warm", "cold"}[min(c.variant, 2)]
}

func (c *Cow) behaviour() *CowBehaviour { return c.Behaviour().(*CowBehaviour) }

// Tick applies the cow's passive wandering goal and movement physics.
func (c *Cow) Tick(tx *world.Tx, current int64) {
	c.behaviour().effects.Tick(c, tx)
	c.Ent.Tick(tx, current)
}

func (b *CowBehaviour) Tick(e *Ent, tx *world.Tx) *Movement {
	cow, ok := e.living().(*Cow)
	if !ok {
		cow = &Cow{Ent: e}
	}
	b.ai.MovementSpeed, b.ai.EyeHeight = b.speed, animalEyeHeight(1.3, b.ageTicks < 0)
	if b.ai.started {
		return animalTick(e, tx, cow, &b.animalAI, nil)
	}
	return animalTick(e, tx, cow, &b.animalAI, func(m *Mob) {
		registerAnimalGoals(m, &b.animalAI, animalSpec{panic: 2, breed: 1, tempt: 1.25, tempting: cow.breedingFood, parent: 1.25, stroll: 1}, nil)
	})
}

// Health returns the cow's current health.
func (c *Cow) Health() float64 { return c.behaviour().health.Health() }

// MaxHealth returns the cow's maximum health.
func (c *Cow) MaxHealth() float64 { return c.behaviour().health.MaxHealth() }

// SetMaxHealth sets the cow's maximum health.
func (c *Cow) SetMaxHealth(v float64) { c.behaviour().health.SetMaxHealth(v) }

// Dead reports whether the cow has died.
func (c *Cow) Dead() bool { return c.behaviour().dead || c.Health() <= 0 }

// Panicking reports whether the cow runs from danger.
func (c *Cow) Panicking() bool { return c.behaviour().panicking() }

// Hurt damages the cow and kills it if its health is exhausted.
func (c *Cow) Hurt(damage float64, src world.DamageSource) (float64, bool) {
	if c.Dead() || damage < 0 || (src.Fire() && c.hasEffect(effect.FireResistance)) {
		return 0, false
	}
	b := c.behaviour()
	damage, ok := b.ai.DamageCooldown(c.tx, damage)
	if !ok {
		return 0, false
	}
	if resistance, ok := b.effects.Effect(effect.Resistance); ok {
		damage *= effect.Resistance.Multiplier(src, resistance.Level())
	}
	b.health.AddHealth(-damage)
	b.ai.Hurt(src)
	resetLove(c)
	c.viewAction(HurtAction{})
	onMobHurt(c.tx, c)
	if c.Dead() {
		c.die(src)
	}
	return damage, true
}

// Heal restores the cow's health up to its maximum and returns the amount restored.
func (c *Cow) Heal(health float64, _ world.HealingSource) float64 {
	if c.Dead() || health <= 0 {
		return 0
	}
	oldHealth := c.Health()
	c.behaviour().health.AddHealth(health)
	return c.Health() - oldHealth
}

// KnockBack applies velocity away from the source position.
func (c *Cow) KnockBack(src mgl64.Vec3, force, height float64) {
	if c.Dead() {
		return
	}
	knockBack(c, src, force, height)
}

// AddEffect adds an effect to the cow.
func (c *Cow) AddEffect(e effect.Effect) { c.behaviour().effects.Add(e, c) }

// RemoveEffect removes an effect from the cow.
func (c *Cow) RemoveEffect(t effect.Type) { c.behaviour().effects.Remove(t, c) }

// Effects returns the cow's active effects.
func (c *Cow) Effects() []effect.Effect { return c.behaviour().effects.Effects() }

// Speed returns the cow's movement speed.
func (c *Cow) Speed() float64 { return c.behaviour().speed }

// SetSpeed changes the cow's movement speed.
func (c *Cow) SetSpeed(speed float64) { c.behaviour().speed = speed }

func (c *Cow) hasEffect(t effect.Type) bool {
	_, ok := c.behaviour().effects.Effect(t)
	return ok
}

func (c *Cow) viewAction(action world.EntityAction) {
	world.BroadcastEntityAction(c.tx, c, action)
}

func (c *Cow) die(src world.DamageSource) {
	b := c.behaviour()
	if b.dead {
		return
	}
	b.dead = true
	c.viewAction(DeathAction{})
	dropAllDeathLoot(c.tx, c, src)
	_ = c.CloseIn(c.tx)
}

// Baby reports whether the cow is a calf.
func (c *Cow) Baby() bool { return c.behaviour().ageTicks < 0 }

// Milk returns whether an empty bucket can be used on the cow.
func (c *Cow) Milk(_ *world.Tx) bool {
	return !c.Dead() && c.behaviour().ageTicks >= 0
}

// MilkSound returns the vanilla cow milking sound.
func (c *Cow) MilkSound() world.Sound {
	return sound.Custom{Name: "entity.cow.milk", Volume: 1, Pitch: 1}
}

var _ Milkable = (*Cow)(nil)

// Interact feeds the cow wheat to breed it or let a calf grow up faster.
func (c *Cow) Interact(_ *world.Tx, user item.User, ctx *item.UseContext) bool {
	return feedBreeder(c, user, ctx)
}

// InLove reports whether the cow is in love.
func (c *Cow) InLove() bool { return c.behaviour().breeding.InLove() }

func (c *Cow) breedingState() *breeding { return &c.behaviour().breeding }
func (c *Cow) ageTicks() *int           { return &c.behaviour().ageTicks }

func (c *Cow) breedingFood(stack item.Stack) bool { return itemNamed(stack, "minecraft:wheat") }

// breedOffspring ports Cow.getBreedOffspring: the calf takes the variant of
// either parent.
func (c *Cow) breedOffspring(_ *world.Tx, partner breeder) *world.EntityHandle {
	return babyAt(c).New(CowType, CowConfig{AgeTicks: babyStartAge, Variant: randomParent(randomOf(c.tx, c), c.behaviour().variant, partner.(*Cow).behaviour().variant)})
}

// FinalizeSpawn ports Cow.finalizeSpawn: the biome selects the variant and
// the sound variant is random.
func (c *Cow) FinalizeSpawn(_ string, random *vanilla.Random) {
	if random == nil {
		return
	}
	c.behaviour().variant = farmVariantIndex(templateFarmTemperature(spawnBiome(c.Ent)), "temperate", "warm", "cold")
	if random.NextInt(2) == 0 {
		c.behaviour().soundVariant = "classic"
	} else {
		c.behaviour().soundVariant = "moody"
	}
}

func (b *CowBehaviour) effectManager() *EffectManager { return b.effects }
