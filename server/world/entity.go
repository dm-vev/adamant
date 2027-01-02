package world

import (
	"io"
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/ecs"
	"github.com/go-gl/mathgl/mgl64"
)

// EntityType is the type of Entity. It specifies the name, encoded Entity
// ID and bounding box of an Entity.
type EntityType interface {
	// Open returns an Entity implementation in a transaction.
	Open(tx *Tx, handle *EntityHandle, data *EntityData) Entity

	// EncodeEntity returns the name the type is registered and compared by,
	// for example 'minecraft:falling_block'. Vanilla types are named by
	// their Bedrock identifiers, except where BedrockEntityIdentifier gives
	// the identifier the world format saves the type by.
	EncodeEntity() string
	// BBox returns the bounding box of an Entity with this EntityType.
	BBox(e Entity) cube.BBox
	// DecodeNBT reads the fields from the NBT data map passed and converts it
	// to an Entity of the same EntityType.
	DecodeNBT(m map[string]any, data *EntityData)
	// EncodeNBT encodes the Entity of the same EntityType passed to a map of
	// properties that can be encoded to NBT.
	EncodeNBT(data *EntityData) map[string]any
}

// EntityConfig is used to configure the initial settings of an Entity upon
// creation using NewEntity.
type EntityConfig interface {
	Apply(data *EntityData)
}

// Controller controls the entity of a player from outside the world, as
// the client of the player does. The world the entity is in has it act at
// the start of each tick, before anything of the tick moves, so that what
// it does goes out with what the tick shows rather than in a transaction
// of its own for each thing it does.
type Controller interface {
	// Control has the controller act on e, its entity, in a tick of the
	// world e is in.
	Control(tx *Tx, e Entity)
}

// EntityData holds data shared by every entity. It is kept in an EntityHandle.
type EntityData struct {
	Pos, Vel          mgl64.Vec3
	Rot               cube.Rotation
	Name              string
	SpawnReason       string
	AlwaysShowNameTag bool
	FireDuration      time.Duration
	Age               time.Duration
	Riding            *EntityHandle
	// Seat is the seat of the vehicle the entity rides, or last rode: like
	// Bedrock, the entity keeps it after dismounting.
	Seat RiderSeat
	// FrozenTicks is Java's Entity.ticksFrozen: how far the entity froze in
	// powder snow, up to 140 when it is fully frozen.
	FrozenTicks int
	// InPowderSnow is set while the entity's box is inside powder snow during
	// the current tick.
	InPowderSnow bool
	// WasInPowderSnow is InPowderSnow of the previous tick.
	WasInPowderSnow bool
	// OnGround is set while the entity's last movement ended on a surface.
	OnGround bool
	// FallDistance is how far the entity fell since it last stood on the
	// ground.
	FallDistance float64

	// NativeNBT retains the original actor payload so entity serializers can
	// update known fields without discarding fields unknown to this server.
	NativeNBT map[string]any

	// Moves holds what the viewers of the entity were last shown of its
	// movement.
	Moves MoveTracker

	// Components stores typed ECS components attached to this entity.
	Components ecs.Bag

	Data any
}

// RiderSeat is the seat a rider takes on its vehicle, as a seat of Bedrock's
// minecraft:rideable component places it. Clients render riders from it.
type RiderSeat struct {
	// Position is the rider's offset from the vehicle.
	Position mgl64.Vec3
	// LockRotation reports whether the rider can turn only
	// LockRotationDegrees away from the vehicle. Seats without a lock
	// report 181 degrees.
	LockRotation        bool
	LockRotationDegrees float64
	// RotateRider reports whether the rider faces RotateRiderDegrees away
	// from the vehicle.
	RotateRider        bool
	RotateRiderDegrees float64
}

// Entity represents an Entity in the world, typically an object that may be moved around and can be
// interacted with by other entities.
// Viewers of a world may view an Entity when near it.
type Entity interface {
	io.Closer
	// H returns the EntityHandle that points to the entity.
	H() *EntityHandle
	// Position returns the current position of the Entity in the world.
	Position() mgl64.Vec3
	// Rotation returns the yaw (horizontal rotation) and pitch (vertical
	// rotation) of the entity in degrees.
	Rotation() cube.Rotation
}

// TickerEntity represents an Entity that has a Tick method which should be called every time the Entity is
// ticked every 20th of a second.
type TickerEntity interface {
	Entity
	// Tick ticks the Entity with the current World and tick passed.
	Tick(tx *Tx, current int64)
}

// EntityAction represents an action that may be performed by an Entity. Typically, these actions are sent to
// viewers in a world so that they can see these actions.
type EntityAction interface {
	EntityAction()
}

// DamageSource represents the source of the damage dealt to an Entity. This
// source may be passed to the Hurt() method of an Entity in order to deal
// damage to an Entity with a specific source.
type DamageSource interface {
	// ReducedByArmour checks if the source of damage may be reduced if the
	// receiver of the damage is wearing armour.
	ReducedByArmour() bool
	// ReducedByResistance specifies if the Source is affected by the resistance
	// effect. If false, damage dealt to an Entity with this source will not be
	// lowered if the Entity has the resistance effect.
	ReducedByResistance() bool
	// Fire specifies if the Source is fire related and should be ignored when
	// an Entity has the fire resistance effect.
	Fire() bool
	// IgnoreTotem specifies whether the totem will be ignored if the damage is lethal.
	IgnoreTotem() bool
}

// EntityDamageSource is a damage source that exposes its responsible entity.
// Block destruction callbacks can use it to inspect the player's held tool
// without depending on a concrete entity package.
type EntityDamageSource interface {
	DamageSource
	SourceEntity() Entity
}

// ArmourEffectivenessReducer exposes a multiplier that scales how much armour reduces
// incoming damage for a specific world.DamageSource.
type ArmourEffectivenessReducer interface {
	DamageSource
	// ArmourEffectivenessMultiplier returns a multiplier in the range [0, 1]
	// that scales the armour damage reduction. Values close to 0 drastically
	// reduce armour effectiveness, while 1 keeps vanilla behaviour.
	ArmourEffectivenessMultiplier() float64
}

// HealingSource represents a source of healing for an Entity. This source may
// be passed to the Heal() method of a living Entity.
type HealingSource interface {
	HealingSource()
}
