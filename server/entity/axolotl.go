package entity

import (
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
)

var axolotlType axolotlEntityType

type axolotlEntityType struct{}

func NewAxolotl(opts world.EntitySpawnOpts) *world.EntityHandle {
	return opts.New(axolotlType, axolotlConfig{})
}

func (axolotlEntityType) EncodeEntity() string { return "minecraft:axolotl" }

func (t axolotlEntityType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	if d.Data == nil {
		t.DecodeNBT(nil, d)
	}
	b := d.Data.(*axolotlBehaviour)
	return b.entity(b.open(tx, h, d, &b.random))
}

type Axolotl struct{ *aquaticMob }

func (a *Axolotl) behaviour() *axolotlBehaviour { return a.Behaviour().(*axolotlBehaviour) }

func (b *axolotlBehaviour) entity(e *Ent) *Axolotl { return &Axolotl{&aquaticMob{e, &b.aquaticBase}} }

var _ world.EntityType = axolotlEntityType{}
var _ Bucketable = (*Axolotl)(nil)

type axolotlBehaviour struct {
	aquaticBase
	breeding    breeding
	br          *brain
	random      vanilla.Random
	playingDead bool
}

type axolotlConfig struct{ variant, age int }

func (c axolotlConfig) Apply(d *world.EntityData) {
	b := &axolotlBehaviour{br: newAxolotlBrain(), random: vanilla.NewLegacyRandom(int64(c.variant))}
	b.init(nil, 14, 1, nil)
	b.variant, b.age = c.variant, c.age
	d.Data = b
}

func (axolotlEntityType) BBox(e world.Entity) cube.BBox {
	if a, ok := e.(*Axolotl); ok && a.Baby() {
		return mobBBox(.375, .21)
	}
	return mobBBox(.75, .42)
}

// bedrockAxolotlVariants holds the Bedrock variant of each Java axolotl
// variant. The mapping is its own inverse.
var bedrockAxolotlVariants = [...]int32{0, 3, 2, 1, 4}

func (axolotlEntityType) DecodeNBT(nbt map[string]any, d *world.EntityData) {
	b := &axolotlBehaviour{br: newAxolotlBrain()}
	if b.init(nbt, 14, 1, nil) {
		v, _ := nativeMobVariant(nbt)
		if v >= 0 && int(v) < len(bedrockAxolotlVariants) {
			b.variant = int(bedrockAxolotlVariants[v])
		}
	}
	b.random = vanilla.NewLegacyRandom(int64(b.variant))
	b.age = readMobGrowth(nbt, &b.breeding)
	d.Data = b
}

func (axolotlEntityType) EncodeNBT(d *world.EntityData) map[string]any {
	b := d.Data.(*axolotlBehaviour)
	m := b.encodeNBT(b.bedrockVariant())
	return writeMobGrowth(m, b.age, &b.breeding)
}

func (b *axolotlBehaviour) bedrockVariant() (int32, int32, byte, byte) {
	return bedrockAxolotlVariants[max(0, min(b.variant, len(bedrockAxolotlVariants)-1))], 0, 0, 0
}

func (a Axolotl) BedrockVariant() (variant, mark int32, color, color2 byte) {
	return a.behaviour().bedrockVariant()
}

func (Axolotl) BucketItem() item.Stack {
	return item.NewStack(item.MobBucket{Entity: axolotlType.EncodeEntity()}, 1)
}

func (Axolotl) BucketPickupSound() world.Sound {
	return sound.Custom{Name: "item.bucket.fill_axolotl", Volume: 1, Pitch: 1}
}

func (b *axolotlBehaviour) saveBucket(data map[string]any) {
	data["AgeLocked"] = boolByte(b.breeding.ageLocked)
	if b.br.has(memHasHuntingCooldown) {
		// Axolotl.saveToBucketTag.
		data["HuntingCooldown"] = b.br.timeUntilExpiry(memHasHuntingCooldown)
	}
}

func (b *axolotlBehaviour) loadBucket(data map[string]any) {
	b.aquaticBase.loadBucket(data)
	b.breeding.ageLocked = nbtconv.Bool(data, "AgeLocked")
	// Axolotl.loadFromBucketTag.
	if _, ok := data["HuntingCooldown"]; ok {
		b.br.setWithExpiry(memHasHuntingCooldown, true, nbtconv.Int64(data, "HuntingCooldown"))
	} else {
		b.br.erase(memHasHuntingCooldown)
	}
}

func (b *axolotlBehaviour) brain() *brain { return b.br }

// Rehydrate ports Axolotl.rehydrate: a splash of water gives an axolotl out
// of water 1800 more ticks of air, up to its maximum.
func (a *Axolotl) Rehydrate() {
	b := a.behaviour()
	b.airTicks = max(b.airTicks-1800, 0)
}

// AcceptItem ports Animal.mobInteract and Axolotl.usePlayerItem for
// axolotls: a bucket of tropical fish feeds them and leaves a water bucket.
func (b *axolotlBehaviour) AcceptItem(e *Ent, from world.Entity, _ *world.Tx, ctx *item.UseContext) bool {
	user, ok := from.(item.User)
	if ctx == nil || !ok {
		return false
	}
	a := b.entity(e)
	held, _ := user.HeldItems()
	if !feedBreeder(a, user, ctx) {
		return false
	}
	if a.breedingFood(held) {
		ctx.NewItem = item.NewStack(item.Bucket{Content: item.LiquidBucketContent(block.Water{Still: true, Depth: 8})}, 1)
		ctx.ReplaceHeldItem = true
	}
	return true
}

// InLove reports whether the axolotl is in love.
func (a *Axolotl) InLove() bool { return a.behaviour().breeding.InLove() }

func (a *Axolotl) breedingState() *breeding { return &a.behaviour().breeding }

func (a *Axolotl) ageTicks() *int { return &a.behaviour().age }

// breedingFood reports whether the stack is in #axolotl_food, a bucket of
// tropical fish.
func (a *Axolotl) breedingFood(stack item.Stack) bool {
	bucket, ok := stack.Item().(item.FishBucket)
	return ok && !stack.Empty() && bucket.Entity == "minecraft:tropical_fish"
}

// breedOffspring ports Axolotl.getBreedOffspring: the baby takes the variant
// of either parent, or is blue with a chance of 1 in 1200.
func (a *Axolotl) breedOffspring(_ *world.Tx, partner breeder) *world.EntityHandle {
	b := a.behaviour()
	variant := randomParent(&b.random, b.variant, partner.(*Axolotl).behaviour().variant)
	if b.random.NextInt(1200) == 0 {
		variant = 4
	}
	return newbornAt(a).New(axolotlType, axolotlConfig{variant: variant, age: newbornAge})
}

type axolotlSpawnGroupData struct {
	variants [2]int
	size     int
}

// FinalizeSpawn applies the shared AgeableMob group variant selection.
func (a *Axolotl) FinalizeSpawn(reason string, random *vanilla.Random) {
	if reason == "bucket" || random == nil {
		return
	}
	group := a.H().SpawnGroup()
	var data *axolotlSpawnGroupData
	if group != nil {
		data, _ = group.Data.(*axolotlSpawnGroupData)
	}
	if data == nil {
		data = &axolotlSpawnGroupData{variants: [2]int{int(random.NextInt(4)), int(random.NextInt(4))}}
		if group != nil {
			group.Data = data
		}
	}
	if data.size >= 2 {
		a.behaviour().age = newbornAge
	}
	a.behaviour().variant = data.variants[random.NextInt(2)]
	data.size++
}
