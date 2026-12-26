package entity

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/block/cube/trace"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/particle"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/google/uuid"
)

func init() {
	item.IceBallProjectile = NewIceBall
}

// NewIceBall creates an ice ball projectile entity at a position with an optional owner entity.
// Ported from Java 26.4 IceBall (net.minecraft.world.entity.projectile.throwableitemprojectile.IceBall).
func NewIceBall(opts world.EntitySpawnOpts, owner world.Entity) *world.EntityHandle {
	conf := iceBallConf
	if owner != nil {
		conf.Owner = owner.H()
	}
	return opts.New(IceBallType, conf)
}

var iceBallConf = ProjectileBehaviourConfig{
	Gravity: 0.03,
	Drag:    0.01,
	// Java 26.4 IceBall.getDamage: ceil(clamp(speed * 1.3f, 0, Integer.MAX_VALUE)).
	// ProjectileBehaviour.hitEntity computes math.Ceil(Damage * vel.Len()).
	Damage: 1.3,
	// INTEGRATION HOOK: Replace particle.SnowballPoof{} with an item break particle
	// for item.IceBall once item.IceBall is registered.
	Particle:      particle.SnowballPoof{},
	ParticleCount: 8,
	// Java 26.4 IceBall.getHitSound: SoundEvents.ICE_BALL_BREAK.
	// INTEGRATION HOOK: Replace with typed sound.IceBallBreak{} if added.
	Sound: sound.Custom{Name: "entity.ice_ball.break", Volume: 0.5, Pitch: 1},
	Hit:   iceBallHit,
}

// iceBallHit runs additional impact logic when an IceBall collides with a block or entity.
// Note: In Java 26.4, IceBall extends ThrowableBallProjectile and does not apply
// MobEffects.FREEZING directly on hit (only Frostbite melee attacks apply FREEZING).
func iceBallHit(_ *Ent, _ *world.Tx, _ trace.Result) {
	// INTEGRATION HOOK: If Bedrock parity or gameplay tuning expects IceBall to apply
	// effect.Freezing on entity hit, handle trace.EntityResult here once effect.Freezing
	// is available.
}

// IceBallType is the world.EntityType implementation for minecraft:ice_ball.
var IceBallType iceBallType

type iceBallType struct{}

func (iceBallType) Open(tx *world.Tx, handle *world.EntityHandle, data *world.EntityData) world.Entity {
	if data.Data == nil {
		data.Data = iceBallConf.New()
	}
	return &Ent{tx: tx, handle: handle, data: data}
}

func (iceBallType) EncodeEntity() string { return "minecraft:ice_ball" }
func (iceBallType) BBox(world.Entity) cube.BBox {
	// Java 26.4 EntityTypes.ICE_BALL: sized(0.25f, 0.25f).
	return cube.Box(-0.125, 0, -0.125, 0.125, 0.25, 0.125)
}

func (iceBallType) DecodeNBT(m map[string]any, data *world.EntityData) {
	b := iceBallConf.New()
	if ownerID, ok := nativeMobOwnerID(m); ok && ownerID != -1 {
		b.ownerID, b.ownerIDSet = ownerID, true
	}
	if extra := readNativeMobExtraState(m); extra != nil {
		if raw, ok := extra["OwnerUUID"].(string); ok {
			if id, err := uuid.Parse(raw); err == nil {
				b.ownerUUID = id
			}
		}
	}
	data.Data = b
}

func (iceBallType) EncodeNBT(data *world.EntityData) map[string]any {
	b, ok := data.Data.(*ProjectileBehaviour)
	if !ok {
		return nil
	}
	native := map[string]any{}
	ownerID := int64(-1)
	if b.conf.Owner != nil {
		ownerID = b.conf.Owner.UniqueID()
		if id := b.conf.Owner.UUID(); id != uuid.Nil {
			native = mergeNativeMobExtraState(native, map[string]any{"OwnerUUID": id.String()})
		}
	} else {
		if b.ownerIDSet {
			ownerID = b.ownerID
		}
		if b.ownerUUID != uuid.Nil {
			native = mergeNativeMobExtraState(native, map[string]any{"OwnerUUID": b.ownerUUID.String()})
		}
	}
	return setNativeMobOwnerID(native, ownerID)
}

var _ world.EntityType = iceBallType{}
