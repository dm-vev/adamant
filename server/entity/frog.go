package entity

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

// FrogType is the Java frog entity type, used as the real destination of tadpole metamorphosis.
var entityFrogType frogType

type frogType struct{}

func (frogType) EncodeEntity() string { return "minecraft:frog" }
func (frogType) Open(tx *world.Tx, h *world.EntityHandle, data *world.EntityData) world.Entity {
	if data.Data == nil {
		frogConfig{}.Apply(data)
	}
	return &frog{Ent: &Ent{tx: tx, handle: h, data: data}}
}
func (frogType) BBox(world.Entity) cube.BBox { return cube.Box(-.25, 0, -.25, .25, .5, .25) }
func (frogType) DecodeNBT(nbt map[string]any, data *world.EntityData) {
	c := frogConfig{}
	if _, ok := nbt["Health"]; ok {
		c.health, c.healthSet = float64(nbtconv.Float32(nbt, "Health")), true
	}
	if _, ok := nbt["Variant"]; ok {
		c.variant = int(nbtconv.Int32(nbt, "Variant"))
	}
	if brain, ok := nbt["Brain"].(map[string]any); ok {
		if memories, ok := brain["memories"].(map[string]any); ok {
			_, c.pregnant = memories["minecraft:is_pregnant"]
		}
	}
	c.Apply(data)
	b := data.Data.(*frogBehaviour)
	b.age = readMobGrowth(nbt, &b.breeding)
}
func (frogType) EncodeNBT(data *world.EntityData) map[string]any {
	b := data.Data.(*frogBehaviour)
	m := writeMobGrowth(map[string]any{"Health": float32(b.health.Health()), "Variant": int32(b.variant)}, b.age, &b.breeding)
	if b.br.has(memIsPregnant) {
		m["Brain"] = map[string]any{"memories": map[string]any{"minecraft:is_pregnant": map[string]any{"value": map[string]any{}}}}
	}
	return m
}

type frogConfig struct {
	health              float64
	variant, age        int
	healthSet, pregnant bool
}

func (c frogConfig) Apply(data *world.EntityData) {
	h := c.health
	if !c.healthSet {
		h = 10
	}
	b := &frogBehaviour{health: NewHealthManager(h, 10), effects: NewEffectManager(), variant: c.variant, age: c.age, speed: 1}
	b.br = newFrogBrain(b)
	// FrogAi.initMemories runs in the first tick, which draws from the random
	// of the frog.
	if c.pregnant {
		b.br.set(memIsPregnant, true)
	}
	data.Data = b
}

// frogPose is the pose of a frog that its animations follow.
type frogPose uint8

const (
	frogStanding frogPose = iota
	frogCroaking
	frogUsingTongue
	frogLongJumping
)

type frogBehaviour struct {
	health  *HealthManager
	effects *EffectManager
	ai      MobAI
	br      *brain
	variant int
	speed   float64
	dead    bool
	// age is the breeding cooldown: frogs are never babies.
	age      int
	breeding breeding
	pose     frogPose
	// tongueTarget is Frog.DATA_TONGUE_TARGET_ID, what the frog reaches for
	// with its tongue.
	tongueTarget *world.EntityHandle
	// memoriesInit is set once the frog has run FrogAi.initMemories.
	memoriesInit bool
}

// Frog is a living amphibian runtime entity. Tadpoles convert into this runtime at Java's age threshold.
type frog struct{ *Ent }

func (f *frog) behaviour() *frogBehaviour { return f.Behaviour().(*frogBehaviour) }

// FinalizeSpawn ports Frog.finalizeSpawn: the biome selects the variant.
func (f *frog) FinalizeSpawn(_ string, r *vanilla.Random) {
	if r == nil {
		return
	}
	b := f.behaviour()
	b.variant = frogVariantAt(f.tx, f.Position())
	b.br.set(memLongJumpCooldownTicks, frogTimeBetweenLongJumps.min+int(r.NextInt(int32(frogTimeBetweenLongJumps.max-frogTimeBetweenLongJumps.min+1))))
}

// Variant returns the variant of the frog by Bedrock's number, which the world
// format saves and Bedrock clients are sent: 0 temperate, 1 cold, 2 warm.
func (f *frog) Variant() int32 { return int32(f.behaviour().variant) }

// LootComponents exposes the frog variant (Bedrock 0 temperate, 1 cold, 2 warm)
// to loot predicates such as the magma cube froglight drop.
func (f *frog) LootComponents() map[string]any {
	return map[string]any{"minecraft:frog/variant": "minecraft:" + []string{"temperate", "cold", "warm"}[max(0, min(f.behaviour().variant, 2))]}
}
func (f *frog) Tick(tx *world.Tx, current int64) {
	f.behaviour().effects.Tick(f, tx)
	f.Ent.Tick(tx, current)
}

func (f *frog) Health() float64        { return f.behaviour().health.Health() }
func (f *frog) MaxHealth() float64     { return f.behaviour().health.MaxHealth() }
func (f *frog) SetMaxHealth(v float64) { f.behaviour().health.SetMaxHealth(v) }
func (f *frog) Dead() bool             { return f.behaviour().dead || f.Health() <= 0 }

// Panicking reports whether the frog runs from danger.
func (f *frog) Panicking() bool { return f.behaviour().panicking() }
func (f *frog) Hurt(d float64, src world.DamageSource) (float64, bool) {
	if f.Dead() || d < 0 {
		return 0, false
	}
	b := f.behaviour()
	d, ok := b.ai.DamageCooldown(f.tx, d)
	if !ok {
		return 0, false
	}
	if d, ok = mobEffectDamage(b.effects, d, src); !ok {
		return 0, false
	}
	before := b.health.Health()
	b.health.AddHealth(-d)
	b.ai.Hurt(src)
	resetAquaticLove(f)
	dealt := before - b.health.Health()
	f.viewAction(HurtAction{})
	onMobHurt(f.tx, f)
	if f.Dead() {
		b.dead = true
		f.viewAction(DeathAction{})
		dropAllDeathLoot(f.tx, f, src)
		_ = f.CloseIn(f.tx)
	}
	return dealt, true
}
func (f *frog) Heal(h float64, _ world.HealingSource) float64 {
	if f.Dead() || h <= 0 {
		return 0
	}
	before := f.Health()
	f.behaviour().health.AddHealth(h)
	return f.Health() - before
}
func (f *frog) KnockBack(src mgl64.Vec3, force, height float64) {
	knockBack(f, src, force, height)
}
func (f *frog) AddEffect(e effect.Effect)  { f.behaviour().effects.Add(e, f) }
func (f *frog) RemoveEffect(t effect.Type) { f.behaviour().effects.Remove(t, f) }
func (f *frog) Effects() []effect.Effect   { return f.behaviour().effects.Effects() }
func (f *frog) Speed() float64             { return f.behaviour().speed }
func (f *frog) SetSpeed(v float64)         { f.behaviour().speed = v }
func (f *frog) viewAction(action world.EntityAction) {
	world.BroadcastEntityAction(f.tx, f, action)
}

// Croaking reports if the frog croaks, as Bedrock shows.
func (f *frog) Croaking() bool { return f.behaviour().pose == frogCroaking }

// EatingMob reports if the frog pulls in prey with its tongue, as Bedrock
// shows.
func (f *frog) EatingMob() bool { return f.behaviour().pose == frogUsingTongue }

// JumpGoalJumping reports if the frog is in a long jump, as Bedrock shows.
func (f *frog) JumpGoalJumping() bool { return f.behaviour().pose == frogLongJumping }

// TongueTargetHandle returns what the frog reaches for with its tongue, or
// nil.
func (f *frog) TongueTargetHandle() *world.EntityHandle { return f.behaviour().tongueTarget }

func NewFrog(opts world.EntitySpawnOpts) *world.EntityHandle {
	return opts.New(entityFrogType, frogConfig{})
}

var _ world.EntityType = frogType{}
var _ Living = (*frog)(nil)

// Interact feeds the frog slime balls to breed it.
func (f *frog) Interact(_ *world.Tx, u item.User, ctx *item.UseContext) bool {
	if !feedBreeder(f, u, ctx) {
		return false
	}
	// Frog.playEatingSound.
	f.tx.PlaySound(f.Position(), sound.Custom{Name: "entity.frog.eat", Volume: 2, Pitch: 1})
	return true
}

// InLove reports whether the frog is in love.
func (f *frog) InLove() bool { return f.behaviour().breeding.InLove() }

// Pregnant reports whether the frog bred and is yet to lay frogspawn.
func (f *frog) Pregnant() bool { return f.behaviour().br.has(memIsPregnant) }

func (f *frog) breedingState() *breeding { return &f.behaviour().breeding }
func (f *frog) ageTicks() *int           { return &f.behaviour().age }

func (f *frog) breedingFood(stack item.Stack) bool { return inItemTag(stack, "frog_food") }

func (f *frog) breedOffspring(*world.Tx, breeder) *world.EntityHandle { return nil }

// spawnChildFromBreeding ports Frog.spawnChildFromBreeding: instead of a
// baby, the frog becomes pregnant and lays frogspawn later.
func (f *frog) spawnChildFromBreeding(tx *world.Tx, partner breeder) {
	restAquaticParents(f, partner)
	world.BroadcastEntityAction(f.currentTx(), f, LoveHeartsAction{})
	dropBreedingExperience(tx, f)
	f.behaviour().br.set(memIsPregnant, true)
}

func (b *frogBehaviour) effectManager() *EffectManager { return b.effects }
