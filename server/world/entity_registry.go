package world

import (
	"maps"
	"slices"
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/go-gl/mathgl/mgl64"
)

// EntityRegistry is a mapping that EntityTypes may be registered to. It is used
// for loading entities from disk in a World's Provider.
type EntityRegistry struct {
	conf *EntityRegistryConfig
	ent  map[string]EntityType
}

// EntityRegistryConfig holds functions used by the block and item packages to
// create entities as a result of their behaviour. ALL functions of
// EntityRegistryConfig must be filled out for the behaviour of these blocks and
// items not to fail.
type EntityRegistryConfig struct {
	// SpawnMob creates a concrete registered living mob for a Java entity ID.
	// It returns nil for an ID without an implementation.
	SpawnMob func(id string, opts EntitySpawnOpts) *EntityHandle
	// SpawnEggOffspring spawns a baby of parent at its position, as
	// SpawnEggItem.spawnOffspringFromSpawnEgg. spawner may be nil. It returns
	// nil if the mob has no baby.
	SpawnEggOffspring func(tx *Tx, parent Entity, spawner Entity) *EntityHandle
	// SpawnMobFromNBT creates a concrete mob of a type of reg, the registry it
	// is called through, and applies its species codec before the handle is
	// published in a world.
	SpawnMobFromNBT func(reg EntityRegistry, id string, opts EntitySpawnOpts, data map[string]any) *EntityHandle
	// OminousItemSpawner creates a persistent item-spawner entity for trial spawners.
	OminousItemSpawner func(opts EntitySpawnOpts, stack any, delay int64) *EntityHandle
	// NaturalSpawnTick runs source-defined natural ecology once per world tick.
	NaturalSpawnTick func(*Tx)
	// EntityCollisions pushes overlapping entities apart once per world tick.
	EntityCollisions func(*Tx)
	// SpawnOriginalMobs spawns the creatures of a newly generated chunk, as
	// NaturalSpawner.spawnMobsForChunkGeneration.
	SpawnOriginalMobs func(tx *Tx, pos ChunkPos)
	// EncodeSharedNBT and DecodeSharedNBT persist state many entity types
	// share beside each type's own codec, such as the status effects of mobs.
	EncodeSharedNBT func(data *EntityData) map[string]any
	DecodeSharedNBT func(data *EntityData, m map[string]any)
	Item            func(opts EntitySpawnOpts, it any) *EntityHandle
	// Painting creates a painting occupying pos and facing away from its wall,
	// choosing a canvas that fits. It returns nil if none fits.
	Painting func(tx *Tx, pos cube.Pos, facing cube.Direction) *EntityHandle
	// EyeOfEnder throws an eye of ender signal towards a located stronghold.
	EyeOfEnder func(tx *Tx, opts EntitySpawnOpts, target mgl64.Vec3) *EntityHandle
	// TieLeashedEntities attaches entities held by a user to a fence knot.
	TieLeashedEntities func(pos cube.Pos, tx *Tx, user Entity) bool
	// ExperienceOrbs creates the source denominations for a block's XP reward.
	ExperienceOrbs func(tx *Tx, pos mgl64.Vec3, amount int) []*EntityHandle
	// NewFromBucket creates the mob a bucket holds, of a type of reg, the
	// registry it is called through.
	NewFromBucket func(reg EntityRegistry, opts EntitySpawnOpts, entityID string, data map[string]any) *EntityHandle
	EnderDragon   func(opts EntitySpawnOpts) *EntityHandle
	DragonFight   func(seed int64, data DragonFightData) DragonFightController
	// GolemPattern attempts source-defined constructed-mob patterns after a
	// carved pumpkin or jack-o'-lantern replaces a different block type.
	GolemPattern func(tx *Tx, pos cube.Pos) bool
	// WitherPattern attempts the source skull-and-soul-sand construction pattern.
	WitherPattern func(tx *Tx, pos cube.Pos) bool
	// EquipWithDispenser equips the item.Stack passed, of one item, onto the
	// entity if a dispenser gives it to the entity, as Java's
	// LivingEntity.canEquipWithDispenser and setItemSlot do for an armour
	// stand, a horse and the like, and reports whether it did.
	EquipWithDispenser func(tx *Tx, e Entity, stack any) bool
	// ShearWithDispenser shears the entity, which a dispenser with shears
	// reaches in the block at pos, as the body of Java's
	// ShearsDispenseItemBehavior.tryShearEntity does for each entity: the
	// leads it holds or is held by are cut, or it is sheared if it is
	// ready to be. It reports whether it did either.
	ShearWithDispenser func(tx *Tx, e Entity, pos cube.Pos) bool
	// ShearLeashes cuts the leads of the entity that a player with shears
	// uses them on, as Java's Entity.shearOffAllLeashConnections does: its
	// own lead and those of the mobs it holds drop, shears snip and the shear
	// game event comes from the player. It reports whether a lead was cut.
	ShearLeashes       func(tx *Tx, e Entity, by Entity) bool
	FallingBlock       func(opts EntitySpawnOpts, bl Block) *EntityHandle
	TNT                func(opts EntitySpawnOpts, fuse time.Duration, owner Entity) *EntityHandle
	Boat               func(opts EntitySpawnOpts, variant int) *EntityHandle
	ChestBoat          func(opts EntitySpawnOpts, variant int) *EntityHandle
	Minecart           func(opts EntitySpawnOpts) *EntityHandle
	MinecartChest      func(opts EntitySpawnOpts) *EntityHandle
	MinecartHopper     func(opts EntitySpawnOpts) *EntityHandle
	MinecartTNT        func(opts EntitySpawnOpts) *EntityHandle
	BottleOfEnchanting func(opts EntitySpawnOpts, owner Entity) *EntityHandle
	Arrow              func(opts EntitySpawnOpts, conf ArrowSpawnConfig) *EntityHandle
	Trident            func(opts EntitySpawnOpts, owner Entity, stack any, loyalty, impaling int, channeling bool) *EntityHandle
	Egg                func(opts EntitySpawnOpts, owner Entity) *EntityHandle
	EggVariant         func(opts EntitySpawnOpts, owner Entity, variant int) *EntityHandle
	EnderPearl         func(opts EntitySpawnOpts, owner Entity) *EntityHandle
	Firework           func(opts EntitySpawnOpts, firework Item, owner Entity, sidewaysVelocityMultiplier, upwardsAcceleration float64, attached bool) *EntityHandle
	LingeringPotion    func(opts EntitySpawnOpts, t any, owner Entity) *EntityHandle
	Snowball           func(opts EntitySpawnOpts, owner Entity) *EntityHandle
	SmallFireball      func(opts EntitySpawnOpts, owner Entity) *EntityHandle
	WindCharge         func(opts EntitySpawnOpts, owner Entity) *EntityHandle
	SplashPotion       func(opts EntitySpawnOpts, t any, owner Entity) *EntityHandle
	Lightning          func(opts EntitySpawnOpts) *EntityHandle
	// VisualLightning creates a bolt that neither damages nor lights fires,
	// as the bolt of a skeleton trap.
	VisualLightning func(opts EntitySpawnOpts) *EntityHandle
	EndCrystal      func(opts EntitySpawnOpts, showBase bool) *EntityHandle
	Shulker         func(opts EntitySpawnOpts) *EntityHandle
	ShulkerBullet   func(opts EntitySpawnOpts, owner, target *EntityHandle) *EntityHandle
	Cushion         func(opts EntitySpawnOpts, color int) *EntityHandle
	ArmourStand     func(opts EntitySpawnOpts) *EntityHandle
	FishingHook     func(opts EntitySpawnOpts, owner Entity, rod any) *EntityHandle
	// RaidSpawner creates a registered raider with its raid wave metadata before
	// the entity is published to world viewers.
	RaidSpawner func(opts EntitySpawnOpts, entityID string, raidID int64, wave int, leader bool) *EntityHandle
	// StartRiding makes an entity start riding a vehicle, as a raider gets on
	// a ravager.
	StartRiding func(tx *Tx, rider, vehicle Entity) bool
	// MinecartCommandBlock creates a command block minecart.
	MinecartCommandBlock func(opts EntitySpawnOpts) *EntityHandle
}

// ArrowSpawnConfig holds the options used to spawn an arrow entity.
type ArrowSpawnConfig struct {
	// Damage specifies the base damage dealt by the arrow.
	Damage float64
	// PowerLevel specifies the level of the Power enchantment applied to the arrow.
	PowerLevel int
	// Owner is the entity that fired the arrow.
	Owner Entity
	// Critical specifies if the arrow should deal critical damage.
	Critical bool
	// DisablePickup specifies if picking up the arrow should be disabled.
	DisablePickup bool
	// ObtainArrowOnPickup specifies if the arrow should be returned as an item when picked up.
	ObtainArrowOnPickup bool
	// PunchLevel specifies the level of punch knockback applied to the arrow.
	PunchLevel int
	// PiercingLevel is the crossbow Piercing enchantment level. The arrow passes
	// through PiercingLevel entities and damages PiercingLevel+1 in total. A
	// value of 0 means no piercing.
	PiercingLevel int
	// Tip specifies the potion tip carried by the arrow.
	Tip any
}

// New creates an EntityRegistry using conf and the EntityTypes passed.
func (conf EntityRegistryConfig) New(ent []EntityType) EntityRegistry {
	m := make(map[string]EntityType, len(ent))
	for _, e := range ent {
		name := e.EncodeEntity()
		if _, ok := m[name]; ok {
			panic("cannot register the same entity (" + name + ") twice")
		}
		m[name] = e
	}
	return EntityRegistry{conf: &conf, ent: m}
}

// Config returns the EntityRegistryConfig that was used to create the
// EntityRegistry.
func (reg EntityRegistry) Config() *EntityRegistryConfig {
	if reg.conf == nil {
		return &EntityRegistryConfig{}
	}
	return reg.conf
}

// Lookup looks up an EntityType by its name, or by the Bedrock identifier of
// a type whose name differs from it, as worlds saved by BDS hold. If found,
// the EntityType is returned and the bool is true. The bool is false otherwise.
func (reg EntityRegistry) Lookup(name string) (EntityType, bool) {
	t, ok := reg.ent[name]
	if !ok {
		if registered, alias := registeredEntityNames[name]; alias {
			t, ok = reg.ent[registered]
		} else if registered, alias := canonicalEntityNames[name]; alias {
			t, ok = reg.ent[registered]
		}
	}
	return t, ok
}

// Types returns all EntityTypes passed upon construction of the EntityRegistry.
func (reg EntityRegistry) Types() []EntityType {
	return slices.Collect(maps.Values(reg.ent))
}
