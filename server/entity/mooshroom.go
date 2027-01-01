package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/loot"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

// NewMooshroom creates a red, adult mooshroom.
func NewMooshroom(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(entityMooshroomType, mooshroomConfig{})
}

// MooshroomType is the registered Java mushroom cow entity type.
var entityMooshroomType mooshroomType

type mooshroomType struct{}

func (mooshroomType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	if d.Data == nil {
		mooshroomConfig{}.Apply(d)
	}
	return &Mooshroom{Ent: &Ent{tx: tx, handle: h, data: d}}
}
func (mooshroomType) EncodeEntity() string { return "minecraft:mooshroom" }
func (mooshroomType) BBox(e world.Entity) cube.BBox {
	if m, ok := e.(*Mooshroom); ok && m.behaviour().age < 0 {
		return cube.Box(-.225, 0, -.225, .225, .7, .225)
	}
	return cube.Box(-.45, 0, -.45, .45, 1.4, .45)
}
func (mooshroomType) DecodeNBT(m map[string]any, d *world.EntityData) {
	s := readNativeMobExtraState(m)
	if s == nil {
		s = m
	}
	c := mooshroomConfig{Variant: 0, Age: int(nbtconv.Int32(s, "Age")), LastLightningBolt: nbtconv.String(s, "LastLightningBolt")}
	if n, ok := s["Type"].(string); ok && n == "brown" {
		c.Variant = 1
	}
	if a, ok := nativeMobAttribute(m, "minecraft:health"); ok {
		c.Health, c.MaxHealth = a.Current, a.Base
	}
	d.Data = c.New()
	d.Data.(*mooshroomBehaviour).breeding.decodeNBT(s)
}
func (mooshroomType) EncodeNBT(d *world.EntityData) map[string]any {
	b := d.Data.(*mooshroomBehaviour)
	a := encodeNativeMobAttributes(readNativeMobAttributes(d.NativeNBT), []nativeMobAttr{{Name: "minecraft:health", Base: b.maxHealth, Current: b.health, DefaultMin: 0, DefaultMax: b.maxHealth, Min: 0, Max: b.maxHealth}})
	variant := "red"
	if b.variant == 1 {
		variant = "brown"
	}
	return mergeNativeMobExtraState(map[string]any{"Attributes": a}, mergeNativeMobNBT(readNativeMobExtraState(d.NativeNBT), b.breeding.encodeNBT(map[string]any{"Age": int32(b.age), "Type": variant, "LastLightningBolt": b.lastLightningBolt})))
}

// MooshroomConfig configures variant and age.
type mooshroomConfig struct {
	Health, MaxHealth float64
	Variant, Age      int
	LastLightningBolt string
}

func (c mooshroomConfig) Apply(d *world.EntityData) { d.Data = c.New() }
func (c mooshroomConfig) New() *mooshroomBehaviour {
	if c.MaxHealth <= 0 {
		c.MaxHealth = 10
	}
	if c.Health <= 0 {
		c.Health = c.MaxHealth
	}
	return &mooshroomBehaviour{health: c.Health, maxHealth: c.MaxHealth, variant: max(0, min(c.Variant, 1)), age: c.Age, lastLightningBolt: c.LastLightningBolt, speed: .2, effects: NewEffectManager()}
}

// Mooshroom is a separately modeled mushroom-field bovine with red/brown type and bowl milking.
type Mooshroom struct{ *Ent }
type mooshroomBehaviour struct {
	effects           *EffectManager
	health, maxHealth float64
	variant, age      int
	dead              bool
	lastLightningBolt string
	speed             float64
	breeding          breeding
	animalAI
}

func (m *Mooshroom) behaviour() *mooshroomBehaviour { return m.Behaviour().(*mooshroomBehaviour) }
func (m *Mooshroom) Tick(tx *world.Tx, t int64) {
	m.behaviour().effects.Tick(m, tx)
	m.Ent.Tick(tx, t)
}
func (b *mooshroomBehaviour) Tick(e *Ent, tx *world.Tx) *Movement {
	m := &Mooshroom{Ent: e}
	b.ai.MovementSpeed, b.ai.EyeHeight = b.speed, animalEyeHeight(1.3, b.age < 0)
	return animalTick(e, tx, m, &b.animalAI, func(mob *Mob) {
		registerAnimalGoals(mob, &b.animalAI, animalSpec{panic: 2, breed: 1, tempt: 1.25, tempting: m.breedingFood, parent: 1.25, stroll: 1}, nil)
	})
}
func (m *Mooshroom) Health() float64    { return m.behaviour().health }
func (m *Mooshroom) MaxHealth() float64 { return m.behaviour().maxHealth }
func (m *Mooshroom) SetMaxHealth(v float64) {
	b := m.behaviour()
	b.maxHealth = v
	b.health = math.Min(v, b.health)
}
func (m *Mooshroom) Dead() bool { return m.behaviour().dead || m.Health() <= 0 }

// walkTargetValue ports MushroomCow.getWalkTargetValue: mooshrooms stroll to
// mycelium rather than grass.
func (b *mooshroomBehaviour) walkTargetValue(m *Mob, pos cube.Pos) float64 {
	if _, ok := m.tx.Block(pos.Side(cube.FaceDown)).(block.Mycelium); ok {
		return 10
	}
	return pathfindingLightCost(m.tx, pos)
}

// Panicking reports whether the mooshroom runs from danger.
func (m *Mooshroom) Panicking() bool { return m.behaviour().panicking() }
func (m *Mooshroom) Hurt(v float64, src world.DamageSource) (float64, bool) {
	if m.Dead() || v < 0 {
		return 0, false
	}
	if bolt, ok := src.(LightningDamageSource); ok {
		b := m.behaviour()
		if bolt.BoltUUID != b.lastLightningBolt {
			b.lastLightningBolt = bolt.BoltUUID
			b.variant = 1 - b.variant
			return 0, true
		}
	}
	b := m.behaviour()
	var ok bool
	if v, ok = b.ai.DamageCooldown(m.tx, v); !ok {
		return 0, false
	}
	if v, ok = mobEffectDamage(b.effects, v, src); !ok {
		return 0, false
	}
	b.health -= v
	b.ai.Hurt(src)
	resetLove(m)
	m.viewAction(HurtAction{})
	onMobHurt(m.tx, m)
	if m.Dead() {
		b.dead = true
		m.viewAction(DeathAction{})
		dropAllDeathLoot(m.tx, m, src)
		_ = m.CloseIn(m.tx)
	}
	return v, true
}
func (m *Mooshroom) Heal(v float64, _ world.HealingSource) float64 {
	if m.Dead() || v <= 0 {
		return 0
	}
	b := m.behaviour()
	old := b.health
	b.health = math.Min(b.maxHealth, b.health+v)
	return b.health - old
}
func (m *Mooshroom) KnockBack(src mgl64.Vec3, f, h float64) {
	knockBack(m, src, f, h)
}
func (m *Mooshroom) viewAction(a world.EntityAction) {
	world.BroadcastEntityAction(m.tx, m, a)
}
func (m *Mooshroom) Variant() int { return m.behaviour().variant }

// Milk allows source bowl and bucket harvesting only for adult animals.
func (m *Mooshroom) Milk(_ *world.Tx) bool { return !m.Dead() && m.behaviour().age >= 0 }
func (m *Mooshroom) MilkSound() world.Sound {
	return sound.Custom{Name: "entity.mooshroom.milk", Volume: 1, Pitch: 1}
}

// Interact fills a bowl with stew from an adult, or feeds the mooshroom wheat
// to breed it or let a calf grow up faster.
func (m *Mooshroom) Interact(_ *world.Tx, u item.User, ctx *item.UseContext) bool {
	if u == nil || ctx == nil {
		return false
	}
	held, _ := u.HeldItems()
	if _, ok := held.Item().(item.Bowl); ok && m.Milk(m.tx) {
		ctx.SubtractFromCount(1)
		ctx.NewItem = item.NewStack(item.MushroomStew{}, 1)
		return true
	}
	return feedBreeder(m, u, ctx)
}

// InLove reports whether the mooshroom is in love.
func (m *Mooshroom) InLove() bool { return m.behaviour().breeding.InLove() }

func (m *Mooshroom) breedingState() *breeding { return &m.behaviour().breeding }
func (m *Mooshroom) ageTicks() *int           { return &m.behaviour().age }

func (m *Mooshroom) breedingFood(stack item.Stack) bool { return itemNamed(stack, "minecraft:wheat") }

// breedOffspring ports MushroomCow.getOffspringVariant: the calf takes the
// type of either parent, and parents of one type have a 1 in 1024 chance of
// a calf of the other type.
func (m *Mooshroom) breedOffspring(_ *world.Tx, partner breeder) *world.EntityHandle {
	own, other := m.behaviour().variant, partner.(*Mooshroom).behaviour().variant
	r := randomOf(m.tx, m)
	variant := randomParent(r, own, other)
	if own == other && randInt(r, 1024) == 0 {
		variant = 1 - own
	}
	return babyAt(m).New(entityMooshroomType, mooshroomConfig{Age: babyStartAge, Variant: variant})
}
func (m *Mooshroom) Shear(tx *world.Tx) item.Stack {
	if m.Dead() {
		return item.Stack{}
	}
	name := "red"
	if m.behaviour().variant == 1 {
		name = "brown"
	}
	stacks, err := loot.Generate("minecraft:shearing/mooshroom/"+name, randomOf(tx, m).NextLong(), loot.Context{Entity: "minecraft:mooshroom", Origin: m.Position()})
	opts := world.EntitySpawnOpts{Position: m.Position(), Rotation: m.Rotation()}
	convertMob(tx, m, NewCow(opts), conversion{})
	if err != nil || len(stacks) == 0 {
		return item.Stack{}
	}
	total := 0
	for _, st := range stacks {
		total += st.Count()
	}
	return stacks[0].Grow(total - stacks[0].Count())
}

// FinalizeSpawn chooses Java's rare brown mushroom-cow variant.
func (m *Mooshroom) FinalizeSpawn(_ string, r *vanilla.Random) {
	if r != nil && r.NextInt(1024) == 0 {
		m.behaviour().variant = 1
	}
}

func (b *mooshroomBehaviour) effectManager() *EffectManager { return b.effects }
