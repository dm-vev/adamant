package entity

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
)

// Only cod, salmon and tropical fish follow a school.
type schoolFishBehaviour struct {
	fishBehaviour
	leader                  *world.EntityHandle
	leaderState             *schoolFishBehaviour
	schoolSize, schoolLimit int
}

func fishBucket(t world.EntityType) item.Stack {
	return item.NewStack(item.FishBucket{MobBucket: item.MobBucket{Entity: t.EncodeEntity()}}, 1)
}

func fishBucketSound() world.Sound {
	return sound.Custom{Name: "item.bucket.fill_fish", Volume: 1, Pitch: 1}
}

// aquaticSchoolGroupData is AbstractSchoolingFish.SchoolSpawnGroupData: the
// first fish spawned with a group leads the others.
type aquaticSchoolGroupData struct {
	leader      *world.EntityHandle
	leaderState *schoolFishBehaviour
}
type tropicalFishSchoolGroupData struct {
	school  *aquaticSchoolGroupData
	variant int
}

// finalizeSchoolSpawn ports AbstractSchoolingFish.finalizeSpawn: the first
// fish of a spawn group leads it, and the others follow it.
func (b *schoolFishBehaviour) finalizeSchoolSpawn(e world.Entity) *aquaticSchoolGroupData {
	group := e.H().SpawnGroup()
	if group == nil {
		return nil
	}
	var school *aquaticSchoolGroupData
	switch data := group.Data.(type) {
	case *aquaticSchoolGroupData:
		school = data
	case *tropicalFishSchoolGroupData:
		school = data.school
	default:
		school = &aquaticSchoolGroupData{leader: e.H(), leaderState: b}
		group.Data = school
		return school
	}
	if school.leader != e.H() {
		b.startFollowing(school.leader, school.leaderState)
	}
	return school
}

var codType codEntityType

type codEntityType struct{}

func NewCod(opts world.EntitySpawnOpts) *world.EntityHandle {
	return opts.New(codType, codType)
}

func (codEntityType) EncodeEntity() string { return "minecraft:cod" }

func (t codEntityType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	if d.Data == nil {
		t.DecodeNBT(nil, d)
	}
	b := d.Data.(*codBehaviour)
	return b.entity(b.open(tx, h, d, nil))
}

func (t codEntityType) Apply(d *world.EntityData) { t.DecodeNBT(nil, d) }

type cod struct{ *aquaticMob }

func (a *cod) behaviour() *codBehaviour { return a.Behaviour().(*codBehaviour) }

func (b *codBehaviour) entity(e *Ent) *cod { return &cod{&aquaticMob{e, &b.aquaticBase}} }

var _ world.EntityType = codEntityType{}
var _ Bucketable = (*cod)(nil)

func (*cod) BucketItem() item.Stack { return fishBucket(codType) }

func (*cod) BucketPickupSound() world.Sound { return fishBucketSound() }

type codBehaviour struct {
	schoolFishBehaviour
}

func (a *cod) school() *schoolFishBehaviour { return &a.behaviour().schoolFishBehaviour }

func (b *codBehaviour) Tick(e *Ent, tx *world.Tx) *Movement {
	return b.tickFish(e, tx, b.entity(e), "entity.cod.flop", b.tickSchool, b.registerGoals)
}

func (codEntityType) DecodeNBT(nbt map[string]any, d *world.EntityData) {
	b := &codBehaviour{}
	b.schoolSize, b.schoolLimit = 1, 8
	b.init(nbt, 3, .7, nil)
	d.Data = b
}

func (codEntityType) EncodeNBT(d *world.EntityData) map[string]any {
	return d.Data.(*codBehaviour).encodeNBT(0, 0, 0, 0)
}

func (codEntityType) BBox(world.Entity) cube.BBox { return mobBBox(.5, .3) }

func (c *cod) FinalizeSpawn(_ string, _ *vanilla.Random) {
	c.behaviour().finalizeSchoolSpawn(c)
}

var salmonType salmonEntityType

type salmonEntityType struct{}

func NewSalmon(opts world.EntitySpawnOpts) *world.EntityHandle {
	return opts.New(salmonType, salmonType)
}

func (salmonEntityType) EncodeEntity() string { return "minecraft:salmon" }

func (t salmonEntityType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	if d.Data == nil {
		t.DecodeNBT(nil, d)
	}
	b := d.Data.(*salmonBehaviour)
	return b.entity(b.open(tx, h, d, nil))
}

func (t salmonEntityType) Apply(d *world.EntityData) { t.DecodeNBT(nil, d) }

type Salmon struct{ *aquaticMob }

func (a *Salmon) behaviour() *salmonBehaviour { return a.Behaviour().(*salmonBehaviour) }

func (b *salmonBehaviour) entity(e *Ent) *Salmon { return &Salmon{&aquaticMob{e, &b.aquaticBase}} }

var _ world.EntityType = salmonEntityType{}
var _ Bucketable = (*Salmon)(nil)

func (Salmon) BucketItem() item.Stack { return fishBucket(salmonType) }

func (Salmon) BucketPickupSound() world.Sound { return fishBucketSound() }

type salmonBehaviour struct {
	schoolFishBehaviour
}

func (a *Salmon) school() *schoolFishBehaviour { return &a.behaviour().schoolFishBehaviour }

func (b *salmonBehaviour) Tick(e *Ent, tx *world.Tx) *Movement {
	return b.tickFish(e, tx, b.entity(e), "entity.salmon.flop", b.tickSchool, b.registerGoals)
}

func (salmonEntityType) DecodeNBT(nbt map[string]any, d *world.EntityData) {
	b := &salmonBehaviour{}
	b.schoolSize, b.schoolLimit = 1, 5
	b.variant = 1
	if b.init(nbt, 3, .7, nil) {
		// Bedrock sizes salmon by component group.
		definitions, _ := nbt["definitions"].([]any)
		for _, definition := range definitions {
			if definition == "+scale_small" {
				b.variant = 0
				break
			}
			if definition == "+scale_large" {
				b.variant = 2
				break
			}
		}
	}
	d.Data = b
}

func (salmonEntityType) EncodeNBT(d *world.EntityData) map[string]any {
	return d.Data.(*salmonBehaviour).encodeNBT(0, 0, 0, 0)
}

func (salmonEntityType) BBox(e world.Entity) cube.BBox {
	scale := 1.0
	if m, ok := e.(*Salmon); ok {
		switch m.behaviour().variant {
		case 0:
			scale = .5
		case 2:
			scale = 1.5
		}
	}
	return mobBBox(.7*scale, .4*scale)
}

// FinalizeSpawn chooses Salmon's weighted size variant.
func (s *Salmon) FinalizeSpawn(_ string, random *vanilla.Random) {
	if random == nil {
		return
	}
	roll := random.NextInt(95)
	switch {
	case roll < 30:
		s.behaviour().variant = 0
	case roll < 80:
		s.behaviour().variant = 1
	default:
		s.behaviour().variant = 2
	}
	s.behaviour().finalizeSchoolSpawn(s)
}

var tropicalFishType tropicalFishEntityType

type tropicalFishEntityType struct{}

func NewTropicalFish(opts world.EntitySpawnOpts) *world.EntityHandle {
	return opts.New(tropicalFishType, tropicalFishType)
}

func (tropicalFishEntityType) EncodeEntity() string { return "minecraft:tropical_fish" }

func (t tropicalFishEntityType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	if d.Data == nil {
		t.DecodeNBT(nil, d)
	}
	b := d.Data.(*tropicalFishBehaviour)
	return b.entity(b.open(tx, h, d, nil))
}

func (t tropicalFishEntityType) Apply(d *world.EntityData) { t.DecodeNBT(nil, d) }

type TropicalFish struct{ *aquaticMob }

func (a *TropicalFish) behaviour() *tropicalFishBehaviour {
	return a.Behaviour().(*tropicalFishBehaviour)
}

func (b *tropicalFishBehaviour) entity(e *Ent) *TropicalFish {
	return &TropicalFish{&aquaticMob{e, &b.aquaticBase}}
}

var _ world.EntityType = tropicalFishEntityType{}
var _ Bucketable = (*TropicalFish)(nil)

func (TropicalFish) BucketItem() item.Stack { return fishBucket(tropicalFishType) }

func (TropicalFish) BucketPickupSound() world.Sound { return fishBucketSound() }

type tropicalFishBehaviour struct {
	schoolFishBehaviour
	// Rare variants spawn alone.
	lone bool
}

func (a *TropicalFish) school() *schoolFishBehaviour { return &a.behaviour().schoolFishBehaviour }

func (b *tropicalFishBehaviour) Tick(e *Ent, tx *world.Tx) *Movement {
	return b.tickFish(e, tx, b.entity(e), "entity.tropical_fish.flop", b.tickSchool, b.registerGoals)
}

func (tropicalFishEntityType) DecodeNBT(nbt map[string]any, d *world.EntityData) {
	b := &tropicalFishBehaviour{}
	b.schoolSize, b.schoolLimit = 1, 8
	if b.init(nbt, 3, .7, nil) {
		v, _ := nativeMobVariant(nbt)
		mark, _ := nbtconv.Integer(nbt, "MarkVariant")
		color, _ := nbtconv.Integer(nbt, "Color")
		color2, _ := nbtconv.Integer(nbt, "Color2")
		b.variant = int(v&0xff) | int(mark&0xff)<<8 | int(color&0xff)<<16 | int(color2&0xff)<<24
	}
	d.Data = b
}

func (tropicalFishEntityType) EncodeNBT(d *world.EntityData) map[string]any {
	b := d.Data.(*tropicalFishBehaviour)
	return b.encodeNBT(b.bedrockVariant())
}

func (tropicalFishEntityType) BBox(world.Entity) cube.BBox { return mobBBox(.5, .4) }

// Java packs the size, pattern and both colours into one variant.
func (b *tropicalFishBehaviour) bedrockVariant() (int32, int32, byte, byte) {
	return int32(b.variant & 0xff), int32(b.variant >> 8 & 0xff), byte(b.variant >> 16), byte(b.variant >> 24)
}

func (f TropicalFish) BedrockVariant() (variant, mark int32, color, color2 byte) {
	return f.behaviour().bedrockVariant()
}

var tropicalFishCommonVariants = [...]int32{
	0x07010101, 0x07070001, 0x0b070001, 0x07000501, 0x070b0100, 0x00010000,
	0x03060500, 0x040a0301, 0x0e000500, 0x04000500, 0x07000201, 0x01000501,
	0x06090300, 0x03050400, 0x000e0401, 0x0e070200, 0x000e0301, 0x04000001,
	0x000e0000, 0x00070100, 0x04090300, 0x04040001,
}
var tropicalFishPatterns = [...]int32{0, 0x100, 0x200, 0x300, 0x400, 0x500, 1, 0x101, 0x201, 0x301, 0x401, 0x501}

// FinalizeSpawn preserves Tropical Fish's spawn-cohort variant and schooling leader.
func (f *TropicalFish) FinalizeSpawn(reason string, random *vanilla.Random) {
	if reason == "bucket" || random == nil {
		return
	}
	school := f.behaviour().finalizeSchoolSpawn(f)
	group := f.H().SpawnGroup()
	if group != nil {
		if data, ok := group.Data.(*tropicalFishSchoolGroupData); ok {
			f.behaviour().variant = data.variant
			return
		}
	}
	variant := 0
	if random.NextFloat() < .9 {
		variant = int(tropicalFishCommonVariants[random.NextInt(int32(len(tropicalFishCommonVariants)))])
		if group != nil {
			group.Data = &tropicalFishSchoolGroupData{school: school, variant: variant}
		}
	} else {
		f.behaviour().lone = true
		pattern := tropicalFishPatterns[random.NextInt(int32(len(tropicalFishPatterns)))]
		base, colour := random.NextInt(16), random.NextInt(16)
		variant = int(pattern | base<<16 | colour<<24)
	}
	f.behaviour().variant = variant
}

// maxGroupSizeReached ports TropicalFish.isMaxGroupSizeReached: a fish of a
// rare variant spawns alone rather than in a school.
func (f *TropicalFish) maxGroupSizeReached(int) bool { return f.behaviour().lone }

var pufferfishType pufferfishEntityType

type pufferfishEntityType struct{}

func NewPufferfish(opts world.EntitySpawnOpts) *world.EntityHandle {
	return opts.New(pufferfishType, pufferfishType)
}

func (pufferfishEntityType) EncodeEntity() string { return "minecraft:pufferfish" }

func (t pufferfishEntityType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	if d.Data == nil {
		t.DecodeNBT(nil, d)
	}
	b := d.Data.(*pufferfishBehaviour)
	return b.entity(b.open(tx, h, d, nil))
}

func (t pufferfishEntityType) Apply(d *world.EntityData) { t.DecodeNBT(nil, d) }

type pufferfish struct{ *aquaticMob }

func (a *pufferfish) behaviour() *pufferfishBehaviour { return a.Behaviour().(*pufferfishBehaviour) }

func (b *pufferfishBehaviour) entity(e *Ent) *pufferfish {
	return &pufferfish{&aquaticMob{e, &b.aquaticBase}}
}

var _ world.EntityType = pufferfishEntityType{}
var _ Bucketable = (*pufferfish)(nil)

func (*pufferfish) BucketItem() item.Stack { return fishBucket(pufferfishType) }

func (*pufferfish) BucketPickupSound() world.Sound { return fishBucketSound() }

type pufferfishBehaviour struct {
	fishBehaviour
	puffState, inflateCounter, deflateTimer int
}

func (b *pufferfishBehaviour) Tick(e *Ent, tx *world.Tx) *Movement {
	return b.tickFish(e, tx, b.entity(e), "entity.puffer_fish.flop", b.tickPuffState, b.registerGoals)
}

func (pufferfishEntityType) DecodeNBT(nbt map[string]any, d *world.EntityData) {
	b := &pufferfishBehaviour{}
	if b.init(nbt, 3, .7, &b.puffState) {
		v, _ := nativeMobVariant(nbt)
		b.puffState = int(max(0, min(v, 2)))
	}
	d.Data = b
}

func (pufferfishEntityType) EncodeNBT(d *world.EntityData) map[string]any {
	b := d.Data.(*pufferfishBehaviour)
	m := b.encodeNBT(int32(b.puffState), 0, 0, 0)
	b.saveBucket(m["adamant:state"].(map[string]any))
	return m
}

func (pufferfishEntityType) BBox(e world.Entity) cube.BBox {
	scale := 1.0
	if m, ok := e.(*pufferfish); ok {
		switch m.behaviour().puffState {
		case 0:
			scale = .5
		case 1:
			scale = .7
		}
	}
	return mobBBox(.7*scale, .7*scale)
}

func (p *pufferfish) Variant() int32 { return int32(p.behaviour().puffState) }

func (p *pufferfish) BedrockVariant() (variant, mark int32, color, color2 byte) {
	return p.Variant(), 0, 0, 0
}

func (b *pufferfishBehaviour) saveBucket(data map[string]any) { data["PuffState"] = int32(b.puffState) }

func (b *pufferfishBehaviour) loadBucket(data map[string]any) { b.readBucketTags(data, &b.puffState) }
