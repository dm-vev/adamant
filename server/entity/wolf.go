package entity

import (
	"math"
	"strings"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

// NewWolf creates a worldless wolf handle.
func NewWolf(opts world.EntitySpawnOpts, conf WolfBehaviourConfig) *world.EntityHandle {
	return opts.New(entityWolfType, conf)
}

var entityWolfType wolfType

type wolfType struct{}

func (wolfType) Open(tx *world.Tx, handle *world.EntityHandle, data *world.EntityData) world.Entity {
	if data.Data == nil {
		WolfBehaviourConfig{}.Apply(data)
	}
	return &Wolf{Ent: &Ent{tx: tx, handle: handle, data: data}}
}
func (wolfType) EncodeEntity() string        { return "minecraft:wolf" }
func (wolfType) BBox(world.Entity) cube.BBox { return cube.Box(-0.4, 0, -0.4, 0.4, 0.85, 0.4) }

type WolfBehaviourConfig struct {
	Health, MaxHealth              float64
	Tamed, Angry, Sitting          bool
	OwnerUUID, SoundVariant        string
	CollarColor                    uint8
	Variant, AgeTicks, ArmorDamage int
	BodyArmor                      item.WolfArmor
	bodyArmorStack                 item.Stack
	healthSet, collarSet           bool
}

func (c WolfBehaviourConfig) Apply(data *world.EntityData) { data.Data = c.newBehaviour() }
func (c WolfBehaviourConfig) newBehaviour() *wolfBehaviour {
	maxHealth := c.MaxHealth
	if maxHealth <= 0 {
		if c.Tamed {
			maxHealth = 40
		} else {
			maxHealth = 8
		}
	}
	health := c.Health
	if !c.healthSet && health <= 0 {
		health = maxHealth
	}
	collar := c.CollarColor
	if !c.collarSet && collar == 0 {
		collar = 14
	}
	armor := c.bodyArmorStack
	if armor.Empty() && c.BodyArmor != (item.WolfArmor{}) {
		armor = item.NewStack(c.BodyArmor, 1).WithDurability(c.BodyArmor.DurabilityInfo().MaxDurability - c.ArmorDamage)
	}
	if !armor.Empty() && armor.MaxDurability() > 0 {
		armor = armor.WithDurability(armor.MaxDurability() - c.ArmorDamage)
	}
	soundVariant := strings.TrimPrefix(c.SoundVariant, "minecraft:")
	switch soundVariant {
	case "puglin", "sad", "angry", "grumpy", "big", "cute":
	default:
		soundVariant = "classic"
	}
	b := &wolfBehaviour{
		health: NewHealthManager(health, maxHealth), effects: NewEffectManager(),
		speed:       0.3,
		tamable:     tamable{tamed: c.Tamed, ownerUUID: c.OwnerUUID, orderedToSit: c.Sitting, inSittingPose: c.Sitting},
		collarColor: collar, variant: uint8(max(0, min(c.Variant, len(wolfVariantNames)-1))), ageTicks: c.AgeTicks,
		soundVariant: soundVariant, bodyArmor: armor,
	}
	if c.Angry {
		// Bedrock saves only whether a wolf is angry.
		b.angerTicks = 400
	}
	return b
}

type wolfBehaviour struct {
	health               *HealthManager
	effects              *EffectManager
	speed                float64
	dead                 bool
	collarColor, variant uint8
	soundVariant         string
	ageTicks             int
	bodyArmor            item.Stack
	breeding             breeding
	animalAI
	tamable
	neutralAnger
	shown wolfShownState
	// interested is set while BegGoal runs, wet and shaking while the wolf
	// is wet and shakes itself dry for shakeAnim / 0.05 ticks.
	interested, wet, shaking bool
	shakeAnim                float64
}

// Wolf is a tameable passive wolf with owner and body armour state.
type Wolf struct{ *Ent }

func (w *Wolf) behaviour() *wolfBehaviour { return w.Behaviour().(*wolfBehaviour) }
func (w *Wolf) Tick(tx *world.Tx, current int64) {
	w.behaviour().effects.Tick(w, tx)
	w.Ent.Tick(tx, current)
}
func (b *wolfBehaviour) Tick(e *Ent, tx *world.Tx) *Movement {
	w := &Wolf{Ent: e}
	ai := &b.ai
	ai.MovementSpeed, ai.EyeHeight, ai.MaxHeadPitch = b.speed, .68, 40
	if b.ageTicks < 0 {
		ai.EyeHeight = .34375
	}
	if b.inSittingPose {
		// Wolf.getMaxHeadXRot: a sitting wolf barely looks up or down.
		ai.MaxHeadPitch = 20
	}
	mv := animalTick(e, tx, w, &b.animalAI, b.registerGoals)
	if !w.Dead() {
		b.tickWetness(ai.Mob(e, w))
		b.updateShownState(w)
	}
	return mv
}
func (w *Wolf) Health() float64        { return w.behaviour().health.Health() }
func (w *Wolf) MaxHealth() float64     { return w.behaviour().health.MaxHealth() }
func (w *Wolf) SetMaxHealth(v float64) { w.behaviour().health.SetMaxHealth(v) }
func (w *Wolf) Dead() bool             { return w.behaviour().dead || w.Health() <= 0 }

// Panicking reports whether the wolf runs from fire or other hazards.
func (w *Wolf) Panicking() bool { return w.behaviour().panicking() }
func (w *Wolf) Hurt(damage float64, src world.DamageSource) (float64, bool) {
	b := w.behaviour()
	if w.Dead() || damage < 0 || (src.Fire() && w.hasEffect(effect.FireResistance)) {
		return 0, false
	}
	damage, ok := b.ai.DamageCooldown(w.tx, damage)
	if !ok {
		return 0, false
	}
	// Wolf.hurtServer: a hurt wolf stands up.
	b.orderedToSit = false
	if res, ok := b.effects.Effect(effect.Resistance); ok {
		damage *= effect.Resistance.Multiplier(src, res.Level())
	}
	if !b.bodyArmor.Empty() && !bypassesWolfArmour(src) {
		// Wolf.actuallyHurt: wolf armour takes the damage in place of the
		// wolf.
		b.bodyArmor = b.bodyArmor.Damage(int(math.Ceil(damage)))
		damage = 0
	}
	b.health.AddHealth(-damage)
	b.ai.Hurt(src)
	resetLove(w)
	w.viewAction(HurtAction{})
	onMobHurt(w.tx, w)
	if w.Dead() {
		w.die(src)
	}
	return damage, true
}

// bypassesWolfArmour reports if src is in Java's #bypasses_wolf_armor
// damage type tag.
func bypassesWolfArmour(src world.DamageSource) bool {
	if bypassesInvulnerability(src) {
		return true
	}
	switch src.(type) {
	case VoidDamageSource, StarvationDamageSource, DrowningDamageSource, SuffocationDamageSource, FreezeDamageSource,
		effect.FreezingDamageSource, IndirectMagicDamageSource, effect.InstantDamageSource, effect.PoisonDamageSource, effect.WitherDamageSource,
		enchantment.ThornsDamageSource:
		return true
	}
	return false
}
func (w *Wolf) Heal(h float64, _ world.HealingSource) float64 {
	if w.Dead() || h <= 0 {
		return 0
	}
	old := w.Health()
	w.behaviour().health.AddHealth(h)
	return w.Health() - old
}
func (w *Wolf) KnockBack(src mgl64.Vec3, force, height float64) {
	knockBack(w, src, force, height)
}
func (w *Wolf) AddEffect(e effect.Effect)    { w.behaviour().effects.Add(e, w) }
func (w *Wolf) RemoveEffect(t effect.Type)   { w.behaviour().effects.Remove(t, w) }
func (w *Wolf) Effects() []effect.Effect     { return w.behaviour().effects.Effects() }
func (w *Wolf) Speed() float64               { return w.behaviour().speed }
func (w *Wolf) SetSpeed(v float64)           { w.behaviour().speed = v }
func (w *Wolf) hasEffect(t effect.Type) bool { _, ok := w.behaviour().effects.Effect(t); return ok }
func (w *Wolf) Tamed() bool                  { return w.behaviour().tamed }
func (w *Wolf) Owner() *world.EntityHandle   { return w.behaviour().owner }
func (w *Wolf) Angry() bool                  { return w.behaviour().angry() }
func (w *Wolf) SetSitting(sit bool)          { w.behaviour().orderedToSit = sit }

// Interested reports if the wolf tilts its head at a player holding a bone
// or its food.
func (w *Wolf) Interested() bool { return w.behaviour().interested }
func (w *Wolf) Variant() uint8   { return w.behaviour().variant }

// BedrockVariant returns Bedrock's number of the variant of the wolf, which the
// world format saves and Bedrock clients are sent.
func (w *Wolf) BedrockVariant() int32 { return bedrockWolfVariants[w.behaviour().variant] }
func (w *Wolf) SoundVariant() string  { return w.behaviour().soundVariant }
func (w *Wolf) CollarColor() uint8    { return w.behaviour().collarColor }
func (w *Wolf) BodyArmor() item.Stack { return w.behaviour().bodyArmor }
func (w *Wolf) CanShearBodyArmor(user world.Entity) bool {
	b := w.behaviour()
	return user != nil && user.H() != nil && b.tamed && b.ownerUUID != "" &&
		b.ownerUUID == user.H().UUID().String() && !b.bodyArmor.Empty()
}

func (w *Wolf) RemoveBodyArmor(_ *world.Tx) item.Stack {
	b := w.behaviour()
	armor := b.bodyArmor
	b.bodyArmor = item.Stack{}
	return armor
}

func (w *Wolf) ArmorShearingSound() world.Sound {
	return sound.Custom{Name: "item.armor.unequip_wolf", Volume: 1, Pitch: 1}
}

// Interact ports Wolf.mobInteract: a hurt tamed wolf heals twice the
// nutrition of food it is fed, food otherwise breeds it or lets a pup grow
// up faster, and its owner makes it sit or stand.
func (w *Wolf) Interact(tx *world.Tx, user item.User, ctx *item.UseContext) bool {
	if user == nil || user.H() == nil {
		return false
	}
	b := w.behaviour()
	isOwner := b.tamed && b.ownerUUID != "" && b.ownerUUID == user.H().UUID().String()
	main, _ := user.HeldItems()
	if nutrition, food := wolfFoodNutrition(main.Item()); b.tamed && food && ctx != nil && w.Health() < w.MaxHealth() {
		w.Heal(2*float64(nutrition), nil)
		ctx.SubtractFromCount(1)
		return true
	}
	if feedBreeder(w, user, ctx) {
		return true
	}
	if !isOwner {
		return false
	}
	// Wolf.mobInteract: the owner orders the wolf to sit or stand up.
	b.orderedToSit = !b.orderedToSit
	m := b.ai.Mob(w.Ent, w)
	b.ai.jumping = false
	b.ai.nav.Stop()
	m.SetTarget(nil)
	return true
}

// Sitting reports whether the wolf sits as its owner ordered.
func (w *Wolf) Sitting() bool { return w.behaviour().inSittingPose }

// InLove reports whether the wolf is in love.
func (w *Wolf) InLove() bool { return w.behaviour().breeding.InLove() }

func (w *Wolf) breedingState() *breeding { return &w.behaviour().breeding }
func (w *Wolf) ageTicks() *int           { return &w.behaviour().ageTicks }

// breedingFood reports whether the stack is in #wolf_food.
func (w *Wolf) breedingFood(stack item.Stack) bool {
	_, food := wolfFoodNutrition(stack.Item())
	return food
}

// canMateWith ports Wolf.canMate: only tamed wolves breed, and not with a
// sitting partner.
func (w *Wolf) canMateWith(partner breeder) bool {
	p := partner.(*Wolf).behaviour()
	return w.behaviour().tamed && p.tamed && !p.inSittingPose
}

// breedOffspring ports Wolf.getBreedOffspring: the pup takes the variant of
// either parent and a random sound variant, and the pup of a tamed wolf
// belongs to its owner with the collar colours of the parents mixed.
func (w *Wolf) breedOffspring(_ *world.Tx, partner breeder) *world.EntityHandle {
	b, p := w.behaviour(), partner.(*Wolf).behaviour()
	r := randomOf(w.tx, w)
	sounds := [...]string{"classic", "puglin", "sad", "angry", "grumpy", "big", "cute"}
	conf := WolfBehaviourConfig{AgeTicks: babyStartAge, Variant: int(randomParent(r, b.variant, p.variant)), SoundVariant: sounds[randInt(r, len(sounds))]}
	if b.tamed {
		collar := mixedDyeColour(r, item.Colours()[b.collarColor%16], item.Colours()[p.collarColor%16])
		conf.Tamed, conf.OwnerUUID, conf.CollarColor, conf.collarSet = true, b.ownerUUID, collar.Uint8(), true
	}
	return babyAt(w).New(entityWolfType, conf)
}

// wolfFoodNutrition returns the nutrition of items in #wolf_food: meat, fish
// and rabbit stew.
func wolfFoodNutrition(food any) (int, bool) {
	switch foodItem := food.(type) {
	case item.Beef:
		if foodItem.Cooked {
			return 8, true
		}
		return 3, true
	case item.Porkchop:
		if foodItem.Cooked {
			return 8, true
		}
		return 3, true
	case item.Mutton:
		if foodItem.Cooked {
			return 6, true
		}
		return 2, true
	case item.Chicken:
		if foodItem.Cooked {
			return 6, true
		}
		return 2, true
	case item.Rabbit:
		if foodItem.Cooked {
			return 5, true
		}
		return 3, true
	case item.RottenFlesh:
		return 4, true
	case item.Cod:
		if foodItem.Cooked {
			return 5, true
		}
		return 2, true
	case item.Salmon:
		if foodItem.Cooked {
			return 6, true
		}
		return 2, true
	case item.TropicalFish, item.Pufferfish:
		return 1, true
	case item.RabbitStew:
		return 10, true
	}
	return 0, false
}
func (w *Wolf) TameWithBone(tx *world.Tx, user world.Entity) bool {
	b := w.behaviour()
	if b.tamed || b.angry() {
		return false
	}
	if randInt(randomOf(tx, w), 3) == 0 {
		// Wolf.tryToTame: a tamed wolf sits down and forgets its target.
		b.tamed, b.orderedToSit = true, true
		b.owner = user.H()
		b.ownerUUID = user.H().UUID().String()
		b.health.SetMaxHealth(40)
		b.health.AddHealth(40)
		b.ai.nav.Stop()
		b.ai.Mob(w.Ent, w).SetTarget(nil)
		w.viewAction(TameAction{Succeeded: true})
		w.updateState()
	} else {
		w.viewAction(TameAction{})
	}
	return true
}
func (w *Wolf) CanEquipBodyArmor(user world.Entity) bool {
	b := w.behaviour()
	return b.tamed && user != nil && user.H() != nil && b.ownerUUID != "" && b.ownerUUID == user.H().UUID().String() && b.ageTicks >= 0 && b.bodyArmor.Empty()
}
func (w *Wolf) EquipBodyArmor(tx *world.Tx, user world.Entity, armor world.Item) bool {
	if !w.CanEquipBodyArmor(user) {
		return false
	}
	if _, ok := armor.(item.WolfArmor); !ok {
		return false
	}
	w.behaviour().bodyArmor = item.NewStack(armor, 1)
	tx.PlaySound(w.Position(), sound.Custom{Name: "item.armor.equip_wolf", Volume: 1, Pitch: 1})
	return true
}
func (w *Wolf) viewAction(a world.EntityAction) {
	world.BroadcastEntityAction(w.tx, w, a)
}
func (w *Wolf) die(src world.DamageSource) {
	b := w.behaviour()
	if b.dead {
		return
	}
	b.dead = true
	w.viewAction(DeathAction{})
	if !b.bodyArmor.Empty() {
		w.tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: w.Position()}, b.bodyArmor))
	}
	dropAllDeathLoot(w.tx, w, src)
	_ = w.CloseIn(w.tx)
}

// FinalizeSpawn ports Wolf.finalizeSpawn: a pack shares the variant its biome
// selects, and every wolf gets a random sound variant.
func (w *Wolf) FinalizeSpawn(_ string, random *vanilla.Random) {
	if random == nil {
		return
	}
	b := w.behaviour()
	group := w.H().SpawnGroup()
	var shared any
	if group != nil {
		shared = group.Data
	}
	if pack, ok := shared.(wolfPackSpawnGroup); ok {
		b.variant = pack.variant
	} else {
		b.variant = wolfVariantIn(animalSpawnBiome(w.Ent))
		if group != nil {
			group.Data = wolfPackSpawnGroup{variant: b.variant}
		}
	}
	variants := [...]string{"classic", "puglin", "sad", "angry", "grumpy", "big", "cute"}
	b.soundVariant = variants[random.NextInt(int32(len(variants)))]
}

// wolfVariantIn ports the spawn conditions of the wolf variants: each but pale
// belongs to a biome or biome tag, and pale wolves spawn everywhere else.
func wolfVariantIn(biome string) uint8 {
	for _, c := range [...]struct {
		biome, tag string
		variant    uint8
	}{
		{tag: "is_savanna", variant: 1}, {biome: "minecraft:grove", variant: 2}, {biome: "minecraft:old_growth_pine_taiga", variant: 3},
		{biome: "minecraft:snowy_taiga", variant: 4}, {tag: "is_jungle", variant: 5}, {biome: "minecraft:forest", variant: 6},
		{biome: "minecraft:old_growth_spruce_taiga", variant: 7}, {tag: "is_badlands", variant: 8},
	} {
		if c.biome == biome {
			return c.variant
		}
		if c.tag != "" {
			if ok, _ := gamedata.BiomeTagContains(c.tag, biome); ok {
				return c.variant
			}
		}
	}
	return 0
}

type wolfPackSpawnGroup struct{ variant uint8 }

func (b *wolfBehaviour) effectManager() *EffectManager { return b.effects }

func (w *Wolf) forgive(id string) { b := w.behaviour(); b.forgiveAnger(&b.ai, id) }

// killCreditOwner returns the owner a tamed wolf credits with its kills.
func (w *Wolf) killCreditOwner() (string, bool) {
	if !w.Tamed() {
		return "", false
	}
	return w.behaviour().ownerUUID, true
}
