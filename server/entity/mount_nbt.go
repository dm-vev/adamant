package entity

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

// These indices are used only by mountConfig. The entity type selects the
// concrete behaviour and supplies the defaults shared by a species.
const (
	mountHorse uint8 = iota
	mountDonkey
	mountMule
	mountSkeletonHorse
	mountZombieHorse
	mountLlama
	mountTraderLlama
	mountCamel
	mountCamelHusk
)

// MountConfig configures a horse, donkey, mule, skeleton or zombie horse,
// llama, trader llama, camel or camel husk. Zero attributes take the
// species' defaults.
type mountConfig struct {
	Kind                        uint8
	Tamed, Saddled, Chested     bool
	SkeletonTrap                bool
	Strength, Variant, AgeTicks int
	Health, MaxHealth           float64
	JumpStrength, Speed         float64
}

var mountTypes = [...]*mountType{
	mountHorse:         horseType,
	mountDonkey:        donkeyType,
	mountMule:          muleType,
	mountSkeletonHorse: skeletonHorseType,
	mountZombieHorse:   zombieHorseType,
	mountLlama:         llamaType,
	mountTraderLlama:   traderLlamaType,
	mountCamel:         camelType,
	mountCamelHusk:     camelHuskType,
}

func defaultMountConfig(kind uint8) mountConfig {
	return mountConfig{Kind: kind, Strength: 1}
}

func (c mountConfig) spawn(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(mountTypes[c.Kind], c)
}

func (c mountConfig) Apply(d *world.EntityData) { d.Data = c.New() }

func (c mountConfig) New() mountData {
	t := mountTypes[c.Kind]
	return t.newBehaviour(t, c)
}

// mountType holds immutable species defaults. Its address is the identity
// registered with the world and used by the breeding and spawn rules.
type mountType struct {
	native                    string
	width, height, babyScale  float64
	health, speed, jump       float64
	stepHeight                float64
	containerSize             int32
	maxTemper                 int
	rears, grazes, mobSteered bool
	canChest, canSaddle       bool
	newBehaviour              func(*mountType, mountConfig) mountData
	wrap                      func(*Mount) world.Entity
}

func (b *mountBase) init(t *mountType, c mountConfig, seats []*world.EntityHandle, body *item.Stack) {
	if c.MaxHealth <= 0 {
		c.MaxHealth = t.health
	}
	if c.Health <= 0 {
		c.Health = c.MaxHealth
	}
	if c.Speed <= 0 {
		c.Speed = t.speed
	}
	if c.JumpStrength <= 0 {
		c.JumpStrength = t.jump
	}
	b.species, b.passengers, b.body = t, seats, body
	b.tamed, b.saddled, b.chested = c.Tamed, c.Saddled, c.Chested
	b.variant, b.ageTicks = c.Variant, c.AgeTicks
	b.jumpStrength, b.movementSpeed = c.JumpStrength, c.Speed
	b.health = NewHealthManager(c.Health, c.MaxHealth)
	b.effects = NewEffectManager()
}

func mountFromEntity(e world.Entity) *Mount {
	if m, ok := e.(interface{ mount() *Mount }); ok {
		return m.mount()
	}
	return nil
}

func (t *mountType) EncodeEntity() string { return "minecraft:" + t.native }
func (t *mountType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	if d.Data == nil {
		d.Data = t.newBehaviour(t, mountConfig{})
	}
	return t.wrap(&Mount{Ent: &Ent{tx: tx, handle: h, data: d}})
}

func (t *mountType) BBox(e world.Entity) cube.BBox {
	w, h := t.width, t.height
	if m := mountFromEntity(e); m != nil {
		if f, ok := m.Behaviour().(interface{ dimensions() (float64, float64) }); ok {
			w, h = f.dimensions()
		} else if m.Baby() {
			w, h = w*t.babyScale, h*t.babyScale
		}
	}
	return cube.Box(-w/2, 0, -w/2, w/2, h, w/2)
}

func (t *mountType) DecodeNBT(n map[string]any, d *world.EntityData) {
	var c mountConfig
	state := readNativeMobExtraState(n)
	if state == nil {
		state = n
	}
	if _, ok := state["Tame"]; ok {
		c.Tamed = nbtconv.Bool(state, "Tame")
	} else if _, ok := state["Tamed"]; ok {
		c.Tamed = nbtconv.Bool(state, "Tamed")
	}
	if _, ok := state["Saddled"]; ok {
		c.Saddled = nbtconv.Bool(state, "Saddled")
	}
	if _, ok := state["ChestedHorse"]; ok {
		c.Chested = nbtconv.Bool(state, "ChestedHorse")
	} else if _, ok := state["Chested"]; ok {
		c.Chested = nbtconv.Bool(state, "Chested")
	}
	if _, ok := state["Strength"]; ok {
		c.Strength = int(nbtconv.Int32(state, "Strength"))
	}
	c.Variant = int(nbtconv.Int32(state, "Variant"))
	c.AgeTicks = int(nbtconv.Int32(state, "Age"))
	if _, ok := state["Health"]; ok {
		c.Health = float64(nbtconv.Float32(state, "Health"))
	}
	if b, ok := nativeMobAttribute(n, "minecraft:health"); ok {
		c.MaxHealth = b.Base
		if c.Health == 0 {
			c.Health = b.Current
		}
	}
	if speed, ok := nativeMobAttribute(n, "minecraft:movement"); ok {
		c.Speed = speed.Base
	}
	if jump, ok := nativeMobAttribute(n, "minecraft:horse.jump_strength"); ok {
		c.JumpStrength = jump.Base
	}

	family := t.newBehaviour(t, c)
	d.Data = family
	b := family.base()
	// AbstractHorse.finalizeSpawn replaces the max-health base after loading
	// Health; Source does not clamp that already-loaded health a second time.
	if _, loadedHealth := state["Health"]; loadedHealth {
		b.health.health = c.Health
	}

	family.readMountState(state)
	b.temper = int(nbtconv.Int32(state, "Temper"))
	b.bred = nbtconv.Bool(state, "Bred")
	b.eating = nbtconv.Bool(state, "EatingHaystack")
	b.owner = uuidString(state["Owner"])

	equipment := readNativeMobEquipment(n)
	b.setBodyItem(mountStackFromNative(equipment.Armor))
	if b.chested {
		b.chestItems = mountStacksFromNative(equipment.ChestItems, family.chestSize())
	}
	b.breeding.decodeNBT(state)
}

func (t *mountType) EncodeNBT(d *world.EntityData) map[string]any {
	family := d.Data.(mountData)
	b := family.base()
	native := map[string]any{}
	maxHealth := b.health.MaxHealth()
	native["Attributes"] = encodeNativeMobAttributes(readNativeMobAttributes(d.NativeNBT), []nativeMobAttr{
		{Name: "minecraft:health", Base: maxHealth, Current: b.health.Health(), DefaultMax: maxHealth, Max: maxHealth},
		{Name: "minecraft:movement", Base: b.movementSpeed, Current: b.movementSpeed, DefaultMax: b.movementSpeed, Max: b.movementSpeed},
		{Name: "minecraft:horse.jump_strength", Base: b.jumpStrength, Current: b.jumpStrength, DefaultMax: 2, Max: 2},
	})
	equipment := readNativeMobEquipment(d.NativeNBT)
	if body := b.bodyItem(); !body.Empty() {
		equipment.Armor = []nativeMobItem{nativeMobItemFromStack(body)}
	} else if equipment.Armor != nil {
		equipment.Armor = []nativeMobItem{}
	}
	if b.chested {
		equipment.ChestItems = make([]nativeMobItem, len(b.chestItems))
		for i, s := range b.chestItems {
			slot := int32(i)
			entry := nativeMobItemFromStack(s)
			entry.Slot = &slot
			equipment.ChestItems[i] = entry
		}
	}
	for k, v := range encodeNativeMobEquipment(equipment) {
		native[k] = v
	}

	// Older saves write the full set of keys for every species. Start with
	// those defaults, then let the family supply the values it owns.
	state := b.breeding.encodeNBT(map[string]any{
		"Tame": b.tamed, "Saddled": b.saddled, "ChestedHorse": b.chested,
		"Variant": int32(b.variant), "Age": int32(b.ageTicks), "Health": float32(b.health.Health()),
		"JumpStrength": b.jumpStrength, "Temper": int32(b.temper), "Bred": b.bred, "EatingHaystack": b.eating,
		"Strength": int32(1), "Sitting": false, "LastPoseTick": int64(0), "DashCooldown": int32(0),
		"SkeletonTrap": false, "SkeletonTrapTime": int32(0),
	})
	family.writeMountState(state)
	if b.owner != "" {
		state["Owner"] = uuidIntArray(b.owner)
	}
	return mergeNativeMobExtraState(mergeNativeMobNBT(d.NativeNBT, native), state)
}

func mountStackFromNative(items []nativeMobItem) item.Stack {
	for _, v := range items {
		if v.Name != "" && v.Count > 0 {
			if s := item.ReadNBT(v.Raw); !s.Empty() {
				return s
			}
		}
	}
	return item.Stack{}
}

func mountStacksFromNative(items []nativeMobItem, maxLen int) []item.Stack {
	if maxLen < 0 {
		maxLen = 0
	}
	if len(items) > maxLen {
		items = items[:maxLen]
	}
	out := make([]item.Stack, len(items))
	for i, v := range items {
		if v.Name != "" && v.Count > 0 {
			out[i] = item.ReadNBT(v.Raw)
		}
	}
	return out
}

// mountSpawnGroup is the SpawnGroupData of horses and llamas: the colour the
// group shares and AgeableMobGroupData's group size.
type mountSpawnGroup struct {
	species       *mountType
	variant, size int
}

// FinalizeSpawn ports finalizeSpawn of the horse species.
func (m *Mount) FinalizeSpawn(reason string, random *vanilla.Random) {
	if random == nil {
		return
	}
	b := m.b()
	group := m.H().SpawnGroup()
	data, grouped := mountSpawnGroup{}, false
	if group != nil {
		data, grouped = group.Data.(mountSpawnGroup)
		grouped = grouped && data.species == b.species
	}
	babyChance, babies := m.mountData().finalizeMount(m, reason, random, &data, grouped)
	b.health.AddHealth(b.health.MaxHealth())
	// AgeableMob.finalizeSpawn: in a spawn group every mount but the first
	// may be a foal.
	if group != nil {
		if babies && data.size > 0 && random.NextFloat() <= babyChance {
			b.ageTicks = babyStartAge
		}
		data.species = b.species
		data.size++
		group.Data = data
	}
}
