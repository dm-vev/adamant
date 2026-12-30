package entity

import (
	"math"
	"strings"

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

// NewSheep creates a sheep with Java's default white, adult state.
func NewSheep(opts world.EntitySpawnOpts) *world.EntityHandle {
	return opts.New(entitySheepType, sheepConfig{})
}

// SheepType is the registered Java sheep actor.
var entitySheepType sheepType

type sheepType struct{}

func (sheepType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	if d.Data == nil {
		sheepConfig{}.Apply(d)
	}
	return &Sheep{Ent: &Ent{tx: tx, handle: h, data: d}}
}
func (sheepType) EncodeEntity() string { return "minecraft:sheep" }
func (sheepType) BBox(e world.Entity) cube.BBox {
	if s, ok := e.(*Sheep); ok && s.behaviour().ageTicks < 0 {
		return cube.Box(-.225, 0, -.225, .225, .65, .225)
	}
	return cube.Box(-.45, 0, -.45, .45, 1.3, .45)
}
func (sheepType) DecodeNBT(m map[string]any, d *world.EntityData) {
	s := readNativeMobExtraState(m)
	if s == nil {
		s = m
	}
	c := sheepConfig{WoolColor: sheepNBTColor(s["Color"]), Sheared: nbtconv.Bool(s, "Sheared"), AgeTicks: int(nbtconv.Int32(s, "Age"))}
	if a, ok := nativeMobAttribute(m, "minecraft:health"); ok {
		c.Health, c.MaxHealth = a.Current, a.Base
	}
	if h, ok := s["Health"]; ok {
		c.Health = float64(nbtconv.Float32(map[string]any{"h": h}, "h"))
	}
	if h, ok := s["MaxHealth"]; ok {
		c.MaxHealth = float64(nbtconv.Float32(map[string]any{"h": h}, "h"))
	}
	d.Data = c.New()
	d.Data.(*sheepBehaviour).breeding.decodeNBT(s)
}
func (sheepType) EncodeNBT(d *world.EntityData) map[string]any {
	b := d.Data.(*sheepBehaviour)
	attr := encodeNativeMobAttributes(readNativeMobAttributes(d.NativeNBT), []nativeMobAttr{{Name: "minecraft:health", Base: b.maxHealth, Current: b.health, DefaultMin: 0, DefaultMax: b.maxHealth, Min: 0, Max: b.maxHealth}})
	native := mergeNativeMobNBT(d.NativeNBT, map[string]any{"Attributes": attr})
	return mergeNativeMobExtraState(native, mergeNativeMobNBT(readNativeMobExtraState(d.NativeNBT), b.breeding.encodeNBT(map[string]any{"Age": int32(b.ageTicks), "Color": byte(b.color), "Sheared": byte(boolByte(b.sheared))})))
}

// SheepConfig configures a sheep's saved source state.
type sheepConfig struct {
	Health, MaxHealth   float64
	AgeTicks, WoolColor int
	Sheared             bool
}

func (c sheepConfig) Apply(d *world.EntityData) { d.Data = c.New() }
func (c sheepConfig) New() *sheepBehaviour {
	if c.MaxHealth <= 0 {
		c.MaxHealth = 8
	}
	if c.Health <= 0 {
		c.Health = c.MaxHealth
	}
	return &sheepBehaviour{health: c.Health, maxHealth: c.MaxHealth, ageTicks: c.AgeTicks, color: max(0, min(c.WoolColor, 15)), sheared: c.Sheared, speed: .23, effects: NewEffectManager()}
}

// Sheep is a concrete Java sheep, including wool and grazing state.
type Sheep struct{ *Ent }
type sheepBehaviour struct {
	effects           *EffectManager
	health, maxHealth float64
	ageTicks, color   int
	sheared, dead     bool
	speed             float64
	breeding          breeding
	animalAI
}

func (s *sheepBehaviour) Baby() bool        { return s.ageTicks < 0 }
func (s *Sheep) behaviour() *sheepBehaviour { return s.Behaviour().(*sheepBehaviour) }
func (s *Sheep) Tick(tx *world.Tx, current int64) {
	s.behaviour().effects.Tick(s, tx)
	s.Ent.Tick(tx, current)
}
func (b *sheepBehaviour) Tick(e *Ent, tx *world.Tx) *Movement {
	sheep, ok := e.living().(*Sheep)
	if !ok {
		sheep = &Sheep{Ent: e}
	}
	b.ai.MovementSpeed, b.ai.EyeHeight = b.speed, animalEyeHeight(1.235, b.ageTicks < 0)
	if b.ai.started {
		return animalTick(e, tx, sheep, &b.animalAI, nil)
	}
	return animalTick(e, tx, sheep, &b.animalAI, func(m *Mob) {
		registerAnimalGoals(m, &b.animalAI, animalSpec{panic: 1.25, breed: 1, tempt: 1.1, tempting: sheep.breedingFood, parent: 1.1, stroll: 1}, newEatBlockGoal(b.ate))
	})
}

// ate ports Sheep.ate: grazing regrows the wool of a sheep and lets a lamb
// grow up faster.
func (b *sheepBehaviour) ate(m *Mob) {
	sheep := m.Self.(*Sheep)
	m.tx.EmitGameEvent(world.GameEventEat, m.data.Pos, world.GameEventContext{Source: sheep})
	if b.sheared {
		b.sheared = false
		viewBreederState(sheep)
	}
	if b.ageTicks < 0 && !b.breeding.ageLocked {
		ageUp(sheep, 60, false)
	}
}

// sheepGrass reports whether pos holds a grass block.
func sheepGrass(tx *world.Tx, pos cube.Pos) bool {
	_, ok := tx.Block(pos).(block.Grass)
	return ok
}
func (s *Sheep) Health() float64    { return s.behaviour().health }
func (s *Sheep) MaxHealth() float64 { return s.behaviour().maxHealth }
func (s *Sheep) SetMaxHealth(v float64) {
	b := s.behaviour()
	b.maxHealth = v
	b.health = math.Min(b.health, v)
}
func (s *Sheep) Dead() bool { return s.behaviour().dead || s.Health() <= 0 }

// Panicking reports whether the sheep runs from danger.
func (s *Sheep) Panicking() bool { return s.behaviour().panicking() }
func (s *Sheep) Hurt(v float64, src world.DamageSource) (float64, bool) {
	if s.Dead() || v < 0 {
		return 0, false
	}
	b := s.behaviour()
	var ok bool
	if v, ok = b.ai.DamageCooldown(s.tx, v); !ok {
		return 0, false
	}
	if v, ok = mobEffectDamage(b.effects, v, src); !ok {
		return 0, false
	}
	b.health -= v
	b.ai.Hurt(src)
	resetLove(s)
	s.viewAction(HurtAction{})
	onMobHurt(s.tx, s)
	if s.Dead() {
		b.dead = true
		s.viewAction(DeathAction{})
		dropAllDeathLoot(s.tx, s, src)
		_ = s.CloseIn(s.tx)
	}
	return v, true
}
func (s *Sheep) Heal(v float64, _ world.HealingSource) float64 {
	if s.Dead() || v <= 0 {
		return 0
	}
	b := s.behaviour()
	old := b.health
	b.health = math.Min(b.maxHealth, b.health+v)
	return b.health - old
}
func (s *Sheep) KnockBack(src mgl64.Vec3, force, height float64) {
	knockBack(s, src, force, height)
}
func (s *Sheep) viewAction(a world.EntityAction) {
	world.BroadcastEntityAction(s.tx, s, a)
}

// WoolColor reports the inherited fleece dye index (white is zero).
func (s *Sheep) WoolColor() int { return s.behaviour().color }

// Sheared reports whether the sheep currently has no fleece.
func (s *Sheep) Sheared() bool { return s.behaviour().sheared }

// Baby reports whether the sheep is a lamb.
func (s *Sheep) Baby() bool { return s.behaviour().ageTicks < 0 }

// LootComponents exposes the sheep colour to loot predicates.
func (s *Sheep) LootComponents() map[string]any {
	return map[string]any{"minecraft:sheep/color": item.Colours()[s.behaviour().color].String()}
}

// Shear returns the source wool drop and removes the sheep's fleece once.
func (s *Sheep) Shear(_ *world.Tx) item.Stack {
	b := s.behaviour()
	if s.Dead() || b.sheared {
		return item.Stack{}
	}
	b.sheared = true
	viewBreederState(s)
	stacks, err := loot.Generate("minecraft:shearing/sheep/"+item.Colours()[b.color].String(), randomOf(s.tx, s).NextLong(), loot.Context{Entity: "minecraft:sheep", Origin: s.Position()})
	if err != nil || len(stacks) == 0 {
		return item.Stack{}
	}
	total := 0
	for _, st := range stacks {
		total += st.Count()
	}
	return stacks[0].Grow(total - stacks[0].Count())
}

// Interact feeds the sheep wheat to breed it or let a lamb grow up faster,
// or dyes its fleece.
func (s *Sheep) Interact(tx *world.Tx, user item.User, ctx *item.UseContext) bool {
	if user == nil || ctx == nil {
		return false
	}
	if feedBreeder(s, user, ctx) {
		return true
	}
	held, _ := user.HeldItems()
	// DyeItem.interactLivingEntity: a living sheep with fleece takes a dye of
	// another colour.
	if dye, ok := held.Item().(item.Dye); ok && !s.Dead() && !s.behaviour().sheared {
		if color := sheepColor(dye.Colour.String()); color != s.behaviour().color {
			s.behaviour().color = color
			viewBreederState(s)
			tx.PlaySound(s.Position(), sound.Custom{Name: "item.dye.use", Volume: 1, Pitch: 1})
			ctx.SubtractFromCount(1)
			return true
		}
	}
	return false
}

// InLove reports whether the sheep is in love.
func (s *Sheep) InLove() bool { return s.behaviour().breeding.InLove() }

func (s *Sheep) breedingState() *breeding { return &s.behaviour().breeding }
func (s *Sheep) ageTicks() *int           { return &s.behaviour().ageTicks }

func (s *Sheep) breedingFood(stack item.Stack) bool { return itemNamed(stack, "minecraft:wheat") }

// breedOffspring ports Sheep.getBreedOffspring: the lamb's fleece has the
// colour two dyes of the parents' colours craft into, or the colour of
// either parent if they craft into none.
func (s *Sheep) breedOffspring(_ *world.Tx, partner breeder) *world.EntityHandle {
	colour := mixedDyeColour(randomOf(s.tx, s), item.Colours()[s.behaviour().color], item.Colours()[partner.(*Sheep).behaviour().color])
	return babyAt(s).New(entitySheepType, sheepConfig{AgeTicks: babyStartAge, WoolColor: sheepColor(colour.String())})
}

var _ Interactable = (*Sheep)(nil)
var _ interface{ Shear(*world.Tx) item.Stack } = (*Sheep)(nil)

// FinalizeSpawn ports Sheep.finalizeSpawn: the climate of the biome selects
// the common and rare fleece colours.
func (s *Sheep) FinalizeSpawn(_ string, r *vanilla.Random) {
	if r != nil {
		s.behaviour().color = templateSheepColour(r, spawnBiome(s.Ent))
	}
}
func sheepColor(s string) int {
	switch strings.TrimPrefix(s, "minecraft:") {
	case "orange":
		return 1
	case "magenta":
		return 2
	case "light_blue":
		return 3
	case "yellow":
		return 4
	case "lime":
		return 5
	case "pink":
		return 6
	case "gray":
		return 7
	case "light_gray":
		return 8
	case "cyan":
		return 9
	case "purple":
		return 10
	case "blue":
		return 11
	case "brown":
		return 12
	case "green":
		return 13
	case "red":
		return 14
	case "black":
		return 15
	}
	return 0
}
func sheepNBTColor(v any) int {
	switch color := v.(type) {
	case byte:
		return int(color)
	case int8:
		return int(color)
	case int32:
		return int(color)
	case int:
		return color
	default:
		return 0
	}
}

func (b *sheepBehaviour) effectManager() *EffectManager { return b.effects }
