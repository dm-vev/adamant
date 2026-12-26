package entity

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"slices"
)

// orbSplitSizes contains split sizes used for dropping experience orbs.
var orbSplitSizes = []int{2477, 1237, 617, 307, 149, 73, 37, 17, 7, 3, 1}

const (
	maxExperienceOrbAmount = 100000
	maxExperienceOrbs      = 64
)

// NewExperienceOrbs takes in a position and an amount and automatically splits the amount into multiple orbs, returning
// a slice of the created orbs. Each orb is thrown in a direction drawn from the
// Level.random of the world of tx, as the constructor of ExperienceOrb does.
func NewExperienceOrbs(tx *world.Tx, pos mgl64.Vec3, amount int) (orbs []*world.EntityHandle) {
	if amount <= 0 {
		return nil
	}
	if amount > maxExperienceOrbAmount {
		amount = maxExperienceOrbAmount
	}
	r := tx.RegionRandom()
	for amount > 0 && len(orbs) < maxExperienceOrbs {
		size := orbSplitSizes[slices.IndexFunc(orbSplitSizes, func(value int) bool {
			return amount >= value
		})]

		velocity := mgl64.Vec3{(r.NextDouble()*0.2 - 0.1) * 2, r.NextDouble() * 0.4, (r.NextDouble()*0.2 - 0.1) * 2}
		orbs = append(orbs, NewExperienceOrb(world.EntitySpawnOpts{Position: pos, Velocity: velocity}, size))
		amount -= size
	}
	return
}

// NewExperienceOrb creates a new experience orb and returns it. The orb moves
// with the velocity of opts; NewExperienceOrbs throws the orbs it creates.
func NewExperienceOrb(opts world.EntitySpawnOpts, xp int) *world.EntityHandle {
	conf := experienceOrbConf
	conf.Experience = xp
	return opts.New(ExperienceOrbType, conf)
}

var experienceOrbConf = experienceOrbBehaviourConfig{
	// ExperienceOrb.getDefaultGravity.
	Gravity: 0.03,
	Drag:    0.02,
}

// ExperienceOrbType is a world.EntityType implementation for ExperienceOrb.
var ExperienceOrbType experienceOrbType

type experienceOrbType struct{}

func (t experienceOrbType) Open(tx *world.Tx, handle *world.EntityHandle, data *world.EntityData) world.Entity {
	return &Ent{tx: tx, handle: handle, data: data}
}

func (experienceOrbType) EncodeEntity() string { return "minecraft:xp_orb" }
func (experienceOrbType) BBox(world.Entity) cube.BBox {
	return cube.Box(-0.125, 0, -0.125, 0.125, 0.25, 0.125)
}

func (experienceOrbType) DecodeNBT(m map[string]any, data *world.EntityData) {
	conf := experienceOrbConf
	conf.Experience = int(nbtconv.Int32(m, "Value"))
	data.Data = conf.New()
}

func (experienceOrbType) EncodeNBT(data *world.EntityData) map[string]any {
	return map[string]any{"Value": int32(data.Data.(*ExperienceOrbBehaviour).Experience())}
}
