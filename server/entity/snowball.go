package entity

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/particle"
)

// NewSnowball creates a snowball entity at a position with an owner entity.
func NewSnowball(opts world.EntitySpawnOpts, owner world.Entity) *world.EntityHandle {
	return opts.New(entitySnowballType, entitySnowballType.snowballConfig(owner))
}

// Each throw gets a copy so the thrower can add a hit callback independently.
func (snowballType) snowballConfig(owner world.Entity) ProjectileBehaviourConfig {
	conf := snowballConf
	if owner != nil {
		conf.Owner = owner.H()
	}
	return conf
}

var snowballConf = ProjectileBehaviourConfig{
	Gravity: 0.03,
	Drag:    0.01,
	// Snowball.onHitEntity: blazes take 3 damage, others none.
	targetDamage: func(target world.Entity) float64 {
		if target.H().Type().EncodeEntity() == "minecraft:blaze" {
			return 3
		}
		return 0
	},
	Particle:      particle.SnowballPoof{},
	ParticleCount: 6,
}

// SnowballType is a world.EntityType implementation for snowballs.
var entitySnowballType snowballType

type snowballType struct{}

func (t snowballType) Open(tx *world.Tx, handle *world.EntityHandle, data *world.EntityData) world.Entity {
	return &Ent{tx: tx, handle: handle, data: data}
}

func (snowballType) EncodeEntity() string { return "minecraft:snowball" }
func (snowballType) BBox(world.Entity) cube.BBox {
	return cube.Box(-0.125, 0, -0.125, 0.125, 0.25, 0.125)
}

func (snowballType) DecodeNBT(_ map[string]any, data *world.EntityData) {
	data.Data = snowballConf.New()
}
func (snowballType) EncodeNBT(*world.EntityData) map[string]any { return nil }
