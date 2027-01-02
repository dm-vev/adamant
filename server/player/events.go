package player

import (
	"net"
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/event"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

// PreLoginEvent is emitted on the server event bus before a connecting player
// is loaded and spawned into a world. Listeners may call Cancel and set Reason
// to reject the login cleanly.
type PreLoginEvent struct {
	event.Cancellable
	Name   string
	UUID   uuid.UUID
	XUID   string
	Addr   net.Addr
	Reason string
}

// JoinEvent is emitted on the server and world event buses when a player
// finishes joining and spawns into a world.
type JoinEvent struct {
	Player *Player
	Tx     *world.Tx
}

// QuitEvent is emitted when a player disconnects and leaves a world or server.
type QuitEvent struct {
	Player *Player
	Tx     *world.Tx
}

// MoveEvent is emitted before a player moves to a new position and rotation.
// Listeners may call Cancel to prevent the movement.
type MoveEvent struct {
	event.Cancellable
	Player *Player
	Tx     *world.Tx
	From   mgl64.Vec3
	To     mgl64.Vec3
	OldRot cube.Rotation
	NewRot cube.Rotation
}

// TeleportEvent is emitted before a player is teleported from From to To.
// Listeners may call Cancel to prevent the teleportation.
type TeleportEvent struct {
	event.Cancellable
	Player *Player
	Tx     *world.Tx
	From   mgl64.Vec3
	To     mgl64.Vec3
}

// ChatEvent is emitted before a player sends a chat message. Listeners may
// modify Message or call Cancel to prevent it from being sent.
type ChatEvent struct {
	event.Cancellable
	Player  *Player
	Tx      *world.Tx
	Message string
}

// BlockBreakEvent is emitted before a player breaks Block at Pos. Listeners may
// modify Drops and XP, or call Cancel to prevent breaking the block.
type BlockBreakEvent struct {
	event.Cancellable
	Player *Player
	Tx     *world.Tx
	Pos    cube.Pos
	Block  world.Block
	Drops  []item.Stack
	XP     int
}

// BlockPlaceEvent is emitted before a player places Block at Pos. Listeners may
// call Cancel to prevent the placement.
type BlockPlaceEvent struct {
	event.Cancellable
	Player *Player
	Tx     *world.Tx
	Pos    cube.Pos
	Block  world.Block
}

// AttackEntityEvent is emitted before a player attacks Target. Listeners may
// modify Force, Height, and Critical, or call Cancel to abort the attack.
type AttackEntityEvent struct {
	event.Cancellable
	Player   *Player
	Tx       *world.Tx
	Target   world.Entity
	Force    float64
	Height   float64
	Critical bool
}

// HurtEvent is emitted before a player takes damage from Source. Listeners may
// modify Damage and AttackImmunity, or call Cancel to prevent the damage.
type HurtEvent struct {
	event.Cancellable
	Player         *Player
	Tx             *world.Tx
	Damage         float64
	Immune         bool
	AttackImmunity time.Duration
	Source         world.DamageSource
}

// DeathEvent is emitted when a player dies to Source. Listeners may update
// KeepInventory to control whether items and experience are retained.
type DeathEvent struct {
	Player        *Player
	Tx            *world.Tx
	Source        world.DamageSource
	KeepInventory bool
}

// ItemUseEvent is emitted before a player uses the held Item in the air.
// Listeners may call Cancel to prevent the item use.
type ItemUseEvent struct {
	event.Cancellable
	Player *Player
	Tx     *world.Tx
	Item   item.Stack
}

// CommandEvent is emitted before a player executes Command with Args.
// Listeners may call Cancel to prevent command execution.
type CommandEvent struct {
	event.Cancellable
	Player  *Player
	Tx      *world.Tx
	Command cmd.Command
	Args    []string
}

// DropEvent is emitted before a player drops Item on the ground. Listeners may
// call Cancel to prevent dropping the item.
type DropEvent struct {
	event.Cancellable
	Player *Player
	Tx     *world.Tx
	Item   item.Stack
}

// ToggleSprintEvent is emitted before a player starts or stops sprinting.
// Listeners may call Cancel to prevent the sprint state change.
type ToggleSprintEvent struct {
	event.Cancellable
	Player    *Player
	Tx        *world.Tx
	Sprinting bool
}

// ToggleSneakEvent is emitted before a player starts or stops sneaking.
// Listeners may call Cancel to prevent the sneak state change.
type ToggleSneakEvent struct {
	event.Cancellable
	Player   *Player
	Tx       *world.Tx
	Sneaking bool
}

// RespawnEvent is emitted when a dead player respawns. Listeners may update
// Position and World to override the respawn destination.
type RespawnEvent struct {
	Player   *Player
	Tx       *world.Tx
	Position mgl64.Vec3
	World    *world.World
}

// ItemUseOnBlockEvent is emitted before a player uses the held Item on a block.
// Listeners may call Cancel to prevent block activation or placement.
type ItemUseOnBlockEvent struct {
	event.Cancellable
	Player   *Player
	Tx       *world.Tx
	Pos      cube.Pos
	Face     cube.Face
	ClickPos mgl64.Vec3
	Item     item.Stack
}

// ItemUseOnEntityEvent is emitted before a player interacts with Entity.
// Listeners may call Cancel to prevent the interaction.
type ItemUseOnEntityEvent struct {
	event.Cancellable
	Player *Player
	Tx     *world.Tx
	Entity world.Entity
	Item   item.Stack
}

// ItemPickupEvent is emitted before a player picks up Item from the ground.
// Listeners may modify Item or call Cancel to prevent pickup.
type ItemPickupEvent struct {
	event.Cancellable
	Player *Player
	Tx     *world.Tx
	Item   item.Stack
}

// ItemConsumeEvent is emitted before a player finishes consuming Item.
// Listeners may call Cancel to prevent consumption.
type ItemConsumeEvent struct {
	event.Cancellable
	Player *Player
	Tx     *world.Tx
	Item   item.Stack
}

// HealEvent is emitted before a player regains Health from Source.
// Listeners may modify Health or call Cancel to prevent healing.
type HealEvent struct {
	event.Cancellable
	Player *Player
	Tx     *world.Tx
	Health float64
	Source world.HealingSource
}

// FoodLossEvent is emitted before a player's food level drops from From to To.
// Listeners may modify To or call Cancel to prevent hunger loss.
type FoodLossEvent struct {
	event.Cancellable
	Player *Player
	Tx     *world.Tx
	From   int
	To     int
}

// ExperienceGainEvent is emitted before a player gains Amount experience points.
// Listeners may modify Amount or call Cancel to prevent the gain.
type ExperienceGainEvent struct {
	event.Cancellable
	Player *Player
	Tx     *world.Tx
	Amount int
}

// HeldSlotChangeEvent is emitted before a player switches hotbar slots.
// Listeners may call Cancel to keep the player on From.
type HeldSlotChangeEvent struct {
	event.Cancellable
	Player *Player
	Tx     *world.Tx
	From   int
	To     int
}

// WorldChangeEvent is emitted after a player transitions from Before to After.
type WorldChangeEvent struct {
	Player *Player
	Tx     *world.Tx
	Before *world.World
	After  *world.World
}

// SignEditEvent is emitted before a player edits text on a sign at Pos.
// Listeners may call Cancel to discard the edit.
type SignEditEvent struct {
	event.Cancellable
	Player    *Player
	Tx        *world.Tx
	Pos       cube.Pos
	FrontSide bool
	OldText   string
	NewText   string
}

// PunchAirEvent is emitted before a player punches the air.
// Listeners may call Cancel to prevent the air punch.
type PunchAirEvent struct {
	event.Cancellable
	Player *Player
	Tx     *world.Tx
}
