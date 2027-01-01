package world

import (
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

// Viewer is a viewer in the world. It can view changes that are made in the world, such as the addition of
// entities and the changes of blocks.
type Viewer interface {
	// ViewEntity views the Entity passed. It is called for every Entity that the viewer may encounter in the
	// world, either by moving entities or by moving the viewer using a world.Loader.
	ViewEntity(e Entity)
	// HideEntity stops viewing the Entity passed. It is called for every Entity that leaves the viewing range
	// of the viewer, either by its movement or the movement of the viewer using a world.Loader.
	HideEntity(e Entity)
	// ViewEntityGameMode views the game mode of the Entity passed. This is necessary for game-modes like spectator,
	// which may update how the Entity is viewed for others.
	ViewEntityGameMode(e Entity)
	// ViewEntityMovement views the movement of an Entity. The Entity is moved with a delta position, yaw and
	// pitch, which, when applied to the respective values of the Entity, will result in the final values.
	ViewEntityMovement(e Entity, pos mgl64.Vec3, rot cube.Rotation, onGround bool)
	// ViewEntityDisplacement views server-authoritative movement of an Entity to an absolute position. Unlike regular
	// movement, displacement must also be sent to the controlling session.
	ViewEntityDisplacement(e Entity, pos mgl64.Vec3, rot cube.Rotation, onGround bool)
	// ViewEntityVelocity views the velocity of an Entity. It is called right before a call to
	// ViewEntityMovement so that the Viewer may interpolate the movement itself.
	ViewEntityVelocity(e Entity, vel mgl64.Vec3)
	// ViewEntityMove views a move of an Entity that every viewer of it is shown alike on a tick: the
	// parts of it that changed since they were last shown one, over a number of ticks.
	ViewEntityMove(e Entity, m *EntityMove)
	// ViewEntityTeleport views the teleportation of an Entity. The Entity is immediately moved to a different
	// target position.
	ViewEntityTeleport(e Entity, pos mgl64.Vec3)
	// ViewFurnaceUpdate updates a furnace for the associated session based on previous times.
	ViewFurnaceUpdate(prevCookTime, cookTime, prevRemainingFuelTime, remainingFuelTime, prevMaxFuelTime, maxFuelTime time.Duration)
	// ViewBrewingUpdate updates a brewing stand for the associated session based on previous times.
	ViewBrewingUpdate(prevBrewTime, brewTime time.Duration, prevFuelAmount, fuelAmount, prevFuelTotal, fuelTotal int32)
	// ViewChunk views the chunk passed at a particular position. It is called for every chunk loaded using
	// the world.Loader.
	ViewChunk(pos ChunkPos, dim Dimension, col *Column)
	// ViewTime views the time of the world. It is called every time the time is changed or otherwise every
	// second.
	ViewTime(t int)
	// ViewTimeCycle controls the automatic time-of-day cycle (day and night) in the world for this viewer.
	ViewTimeCycle(doDayLightCycle bool)
	// ViewEntityItems views the items currently held by an Entity that is able to equip items.
	ViewEntityItems(e Entity)
	// ViewEntityArmour views the items currently equipped as armour by the Entity.
	ViewEntityArmour(e Entity)
	// ViewEntityAction views an action performed by an Entity. Available actions may be found in the `action`
	// package, and include things such as swinging an arm.
	ViewEntityAction(e Entity, a EntityAction)
	// ViewEntityState views the current state of an Entity. It is called whenever an Entity changes its
	// physical appearance, for example when sprinting.
	ViewEntityState(e Entity)
	// ViewEntityAnimation starts viewing an animation performed by an Entity.
	ViewEntityAnimation(e Entity, a EntityAnimation)
	// ViewParticle views a particle spawned at a given position in the world. It is called when a particle,
	// for example a block breaking particle, is spawned near the player.
	ViewParticle(pos mgl64.Vec3, p Particle)
	// ViewSound is called when a sound is played in the world.
	ViewSound(pos mgl64.Vec3, s Sound)
	// ViewBlockUpdate views a block at the position passed at once, as one the viewer alone is shown again
	// after the client of a player predicted another.
	ViewBlockUpdate(pos cube.Pos, b Block, layer int)
	// ViewBlockUpdates views the changes of the blocks of a column that every viewer of it is shown alike
	// once the transaction that made them ends.
	ViewBlockUpdates(u *BlockUpdates)
	// ViewBlockAction views an action performed by a block. Available actions may be found in the `action`
	// package, and include things such as a chest opening.
	ViewBlockAction(pos cube.Pos, a BlockAction)
	// ViewEmote views an emote being performed by another Entity. Emotes are a
	// feature of Bedrock Edition: adapters of other editions may show nothing.
	ViewEmote(e Entity, emote uuid.UUID)
	// ViewSkin views the current skin of a player.
	ViewSkin(e Entity)
	// ViewWorldSpawn views the current spawn location of the world.
	ViewWorldSpawn(pos cube.Pos)
	// ViewWeather views the weather of the world, including rain and thunder.
	ViewWeather(raining, thunder bool)
	// ViewEntityWake views an entity waking up from a bed.
	ViewEntityWake(e Entity)
}

// Broadcast is what the viewers of one event share of it: the first viewer
// that is shown the event the same way as the others keeps what it made of
// it there, so that the rest send those bytes rather than encode them
// again. It is used on the goroutine of the world alone.
type Broadcast struct{ v any }

// Load returns what a viewer kept, or nil.
func (b *Broadcast) Load() any { return b.v }

// Store keeps v for the other viewers.
func (b *Broadcast) Store(v any) { b.v = v }

// SharedViewer is a Viewer shown sounds, particles and animations through
// a Broadcast that the viewers of each share.
type SharedViewer interface {
	// ViewSoundShared views a sound played at a position.
	ViewSoundShared(pos mgl64.Vec3, s Sound, b *Broadcast)
	// ViewParticleShared views a particle spawned at a position.
	ViewParticleShared(pos mgl64.Vec3, p Particle, b *Broadcast)
	// ViewEntityAnimationShared views an animation an entity plays.
	ViewEntityAnimationShared(e Entity, a EntityAnimation, b *Broadcast)
}

// EntityStateSharedViewer is a Viewer shown entity metadata state updates through
// a shared Broadcast so encoded packets or payloads can be reused across viewers.
type EntityStateSharedViewer interface {
	// ViewEntityStateShared views the current state of an entity using b to share work across viewers.
	ViewEntityStateShared(e Entity, b *Broadcast)
}

// LightViewer is an optional Viewer interface implemented by viewers (such as
// Java Edition sessions) that require server-authoritative chunk light updates
// whenever block changes or cross-chunk light spreading modify a loaded chunk.
type LightViewer interface {
	ViewLightUpdate(pos ChunkPos, dim Dimension, col *Column)
}

// EntityBroadcastViewer is a Viewer shown entity state, actions, velocities,
// items, and armour through a shared Broadcast so encoded packets or payloads
// can be reused across viewers.
type EntityBroadcastViewer interface {
	EntityStateSharedViewer
	// ViewEntityActionShared views an action performed by an entity using b to share work across viewers.
	ViewEntityActionShared(e Entity, a EntityAction, b *Broadcast)
	// ViewEntityVelocityShared views the velocity of an entity using b to share work across viewers.
	ViewEntityVelocityShared(e Entity, vel mgl64.Vec3, b *Broadcast)
	// ViewEntityItemsShared views the items held by an entity using b to share work across viewers.
	ViewEntityItemsShared(e Entity, b *Broadcast)
	// ViewEntityArmourShared views the armour equipped by an entity using b to share work across viewers.
	ViewEntityArmourShared(e Entity, b *Broadcast)
}

// BatchViewer is a Viewer that may hold what it is shown while its world
// ticks and pass it on at once when the tick ends, as Java flushes the
// connection of a player once a tick rather than with every packet.
type BatchViewer interface {
	Viewer
	// BeginBatch is called before the world of the viewer ticks.
	BeginBatch()
	// EndBatch is called once the tick ended.
	EndBatch()
}

// NopViewer is a Viewer implementation that does not implement any behaviour. It may be embedded by other structs to
// prevent having to implement all of Viewer's methods.
type NopViewer struct{}

// Compile time check to make sure NopViewer implements Viewer.
var _ Viewer = NopViewer{}

func (NopViewer) ViewEntity(Entity)                                                          {}
func (NopViewer) HideEntity(Entity)                                                          {}
func (NopViewer) ViewEntityGameMode(Entity)                                                  {}
func (NopViewer) ViewEntityMovement(Entity, mgl64.Vec3, cube.Rotation, bool)                 {}
func (NopViewer) ViewEntityDisplacement(Entity, mgl64.Vec3, cube.Rotation, bool)             {}
func (NopViewer) ViewEntityVelocity(Entity, mgl64.Vec3)                                      {}
func (NopViewer) ViewEntityMove(Entity, *EntityMove)                                         {}
func (NopViewer) ViewEntityTeleport(Entity, mgl64.Vec3)                                      {}
func (NopViewer) ViewChunk(ChunkPos, Dimension, *Column)                                     {}
func (NopViewer) ViewTime(int)                                                               {}
func (NopViewer) ViewTimeCycle(bool)                                                         {}
func (NopViewer) ViewEntityItems(Entity)                                                     {}
func (NopViewer) ViewEntityArmour(Entity)                                                    {}
func (NopViewer) ViewEntityAction(Entity, EntityAction)                                      {}
func (NopViewer) ViewEntityState(Entity)                                                     {}
func (NopViewer) ViewEntityAnimation(Entity, EntityAnimation)                                {}
func (NopViewer) ViewParticle(mgl64.Vec3, Particle)                                          {}
func (NopViewer) ViewSound(mgl64.Vec3, Sound)                                                {}
func (NopViewer) ViewBlockUpdate(cube.Pos, Block, int)                                       {}
func (NopViewer) ViewBlockUpdates(*BlockUpdates)                                             {}
func (NopViewer) ViewBlockAction(cube.Pos, BlockAction)                                      {}
func (NopViewer) ViewEmote(Entity, uuid.UUID)                                                {}
func (NopViewer) ViewSkin(Entity)                                                            {}
func (NopViewer) ViewWorldSpawn(cube.Pos)                                                    {}
func (NopViewer) ViewWeather(bool, bool)                                                     {}
func (NopViewer) ViewEntityWake(Entity)                                                      {}
func (NopViewer) ViewBrewingUpdate(time.Duration, time.Duration, int32, int32, int32, int32) {}
func (NopViewer) ViewFurnaceUpdate(time.Duration, time.Duration, time.Duration, time.Duration, time.Duration, time.Duration) {
}
