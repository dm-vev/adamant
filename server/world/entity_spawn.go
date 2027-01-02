package world

import (
	"sync"
	"sync/atomic"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

// EntitySpawnOpts holds spawning related options for entities created.
type EntitySpawnOpts struct {
	// Position is the position that an Entity should be spawned at.
	Position mgl64.Vec3
	// Rotation is the rotation that an Entity should be spawned with.
	Rotation cube.Rotation
	// Velocity specifies the initial velocity of the Entity.
	Velocity mgl64.Vec3
	// ID specifies the UUID of an entity. This field should usually be left
	// empty, as a valid UUID is generated when not set. Non-player entities
	// only have the last 8 bytes of the UUID set.
	ID uuid.UUID
	// NameTag is the name tag that the entity is spawned with.
	NameTag string
	// SpawnReason records the Java spawn origin and requests initialisation
	// on first insertion unless SpawnFinalized is set.
	SpawnReason string
	// SpawnFinalized marks Source state already prepared by a generation worker.
	// Origin metadata is retained, but owner activation must not repeat RNG draws.
	SpawnFinalized bool
	// EntityRandom carries the independent Entity.random continuation from
	// preparation. New copies it because entity state has a different owner.
	EntityRandom *vanilla.Random
	// Riding attaches a newly prepared passenger to its worldless vehicle.
	// The vehicle must be installed before the passenger.
	Riding *EntityHandle
	// SpawnSeed supplies the independent spawn random stream. It is not the
	// structure decoration stream used for processors and loot.
	SpawnSeed int64
	// SpawnRandom, if set, is the stream FinalizeSpawn draws from in place of
	// one seeded with SpawnSeed, as Mob.finalizeSpawn draws from the random of
	// the level the spawner shares with it.
	SpawnRandom *vanilla.Random
	// SpawnGroup carries species-specific cohort data between sequential spawns
	// on the same world thread. It is not retained by a published entity.
	SpawnGroup *EntitySpawnGroup
	// SpawnData retains the selected Java weighted spawn entry beside its
	// embedded entity compound during structure-driven entity construction.
	SpawnData map[string]any
}

// EntitySpawnGroup is the mutable group context shared by a spawn batch.
// Species own the concrete Data value, as with Java SpawnGroupData.
type EntitySpawnGroup struct {
	Data any
}

// entityTypeBit returns a 1-bit hash of an entity type ID for fast column-level
// presence filtering in entitiesOfTypesWithin.
func entityTypeBit(typeID string) uint64 {
	var h uint32 = 2166136261
	for i := range len(typeID) {
		h ^= uint32(typeID[i])
		h *= 16777619
	}
	return uint64(1) << (h & 63)
}

// New creates an EntityHandle using an EntityType and EntityConfig passed. The
// EntityHandle may be added to a world by calling Tx.AddEntity().
// The spawn conditions depend on the options set in opts.
func (opts EntitySpawnOpts) New(t EntityType, conf EntityConfig) *EntityHandle {
	if opts.ID == uuid.Nil {
		// Generate a new UUID with only the upper 8 bytes filled. This UUID
		// needs to be translatable to an int64.
		opts.ID = uuid.New()
		clear(opts.ID[:8])
	}
	var typeID string
	if t != nil {
		typeID = t.EncodeEntity()
	}
	handle := &EntityHandle{
		id:          opts.ID,
		t:           t,
		typeID:      typeID,
		typeBit:     entityTypeBit(typeID),
		cond:        sync.NewCond(&sync.Mutex{}),
		worldless:   &atomic.Bool{},
		closed:      make(chan struct{}),
		data:        EntityData{AlwaysShowNameTag: true, SpawnReason: opts.SpawnReason},
		spawnReason: opts.SpawnReason,
		spawnSeed:   opts.SpawnSeed,
		spawnRandom: opts.SpawnRandom,
		spawnGroup:  opts.SpawnGroup,
	}
	handle.worldless.Store(true)
	handle.data.Pos, handle.data.Rot, handle.data.Vel = opts.Position, opts.Rotation, opts.Velocity
	handle.data.Name = opts.NameTag
	conf.Apply(&handle.data)
	handle.data.Riding = opts.Riding
	if opts.SpawnFinalized {
		handle.spawnReason = ""
	}
	if opts.EntityRandom != nil {
		random := *opts.EntityRandom
		handle.vanillaRandom = &random
	}
	return handle
}

// finalizeSpawn consumes pending initialisation before viewers see the entity.
// Clearing first prevents transfers or re-entrant insertion from repeating it.
func (e *EntityHandle) finalizeSpawn(entity Entity) {
	if e.spawnReason == "" {
		e.spawnGroup = nil
		return
	}
	reason, seed, shared := e.spawnReason, e.spawnSeed, e.spawnRandom
	e.spawnReason, e.spawnSeed, e.spawnRandom = "", 0, nil
	defer func() { e.spawnGroup = nil }()
	if finalizer, ok := entity.(interface {
		FinalizeSpawn(string, *vanilla.Random)
	}); ok {
		if shared != nil {
			finalizer.FinalizeSpawn(reason, shared)
			return
		}
		random := vanilla.NewXoroshiroRandom(seed)
		finalizer.FinalizeSpawn(reason, &random)
	}
}

// SpawnGroup returns the current cohort context. It is only valid during the
// entity's owner-thread FinalizeSpawn callback.
func (e *EntityHandle) SpawnGroup() *EntitySpawnGroup {
	return e.spawnGroup
}

// SpawnReason reports the reason this entity was created, including after it is
// restored from the world's provider.
func (e *EntityHandle) SpawnReason() string {
	return e.data.SpawnReason
}

// NewEntity creates an EntityHandle using an EntityType and EntityConfig
// passed. The EntityHandle may be added to a world by calling Tx.AddEntity().
// NewEntity uses the zero value for EntitySpawnOpts.
func NewEntity(t EntityType, conf EntityConfig) *EntityHandle {
	var opts EntitySpawnOpts
	return opts.New(t, conf)
}
