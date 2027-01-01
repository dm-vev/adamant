package entity

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/block/cube/trace"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"iter"
	"math"
	"time"
)

// FireworkBehaviourConfig holds optional parameters for a FireworkBehaviour.
type fireworkBehaviourConfig struct {
	Firework item.Firework
	Owner    *world.EntityHandle
	// ExistenceDuration is the duration that an entity with this behaviour
	// should last. Once this time expires, the entity is closed. If
	// ExistenceDuration is 0, the entity will never expire automatically.
	ExistenceDuration time.Duration
	// SidewaysVelocityMultiplier is a value that the sideways velocity (X/Z) is
	// multiplied with every tick. For normal fireworks this is 1.15.
	SidewaysVelocityMultiplier float64
	// UpwardsAcceleration is a value added to the firework's velocity every
	// tick. For normal fireworks, this is 0.04.
	UpwardsAcceleration float64
	// Attached specifies if the firework is attached to its owner. If true,
	// the firework will boost the speed of the owner while flying.
	Attached bool
}

func (conf fireworkBehaviourConfig) Apply(data *world.EntityData) {
	data.Data = conf.New()
}

// New creates a FireworkBehaviour for an fw and owner using the optional
// parameters in conf.
func (conf fireworkBehaviourConfig) New() *fireworkBehaviour {
	b := &fireworkBehaviour{conf: conf}
	dur := conf.ExistenceDuration
	if dur <= 0 {
		dur = time.Second / 20
	}
	b.passive = passiveBehaviourConfig{
		ExistenceDuration: dur,
		Expire:            b.explode,
		Tick:              b.tick,
		Move:              b.move,
	}.New()
	return b
}

// FireworkBehaviour implements Behaviour for a firework entity.
type fireworkBehaviour struct {
	conf    fireworkBehaviourConfig
	passive *passiveBehaviour
}

// PortalTravelComputer returns the interdimensional travel state for the behaviour.
func (f *fireworkBehaviour) PortalTravelComputer() *PortalTravelComputer {
	return f.passive.PortalTravelComputer()
}

// Firework returns the underlying item.Firework of the FireworkBehaviour.
func (f *fireworkBehaviour) Firework() item.Firework {
	return f.conf.Firework
}

// Attached specifies if the firework is attached to its owner.
func (f *fireworkBehaviour) Attached() bool {
	return f.conf.Attached
}

// Owner returns the world.Entity that launched the firework.
func (f *fireworkBehaviour) Owner() *world.EntityHandle {
	return f.conf.Owner
}

// Tick moves the firework and makes it explode when it reaches its maximum
// duration.
func (f *fireworkBehaviour) Tick(e *Ent, tx *world.Tx) *Movement {
	return f.passive.Tick(e, tx)
}

// move updates the firework's position without querying ungenerated blocks
// while attached to a gliding player or waiting on chunk generation.
func (f *fireworkBehaviour) move(e *Ent, tx *world.Tx, mc *MovementComputer) *Movement {
	if f.conf.Attached {
		if owner, ok := f.conf.Owner.Entity(tx); ok {
			if living, isLiving := owner.(Living); !isLiving || !living.Dead() {
				prevPos, prevVel, prevRot := e.data.Pos, e.data.Vel, e.data.Rot
				target := owner.Position()
				return &Movement{
					v:         tx.Viewers(prevPos),
					releaseTx: tx,
					e:         e,
					pos:       target,
					dpos:      target.Sub(prevPos),
					dvel:      prevVel.Mul(-1),
					rot:       prevRot,
				}
			}
		}
		f.conf.Attached = false
	}
	if !tx.EntityTicking(world.ChunkPosition(cube.PosFromVec3(e.data.Pos))) {
		return &Movement{
			v:         tx.Viewers(e.data.Pos),
			releaseTx: tx,
			e:         e,
			pos:       e.data.Pos,
			vel:       e.data.Vel,
			rot:       e.data.Rot,
		}
	}
	return mc.TickMovement(e, e.data.Pos, e.data.Vel, e.data.Rot, e.data.Rot, tx)
}

// tick ticks the entity, updating its velocity when unattached.
func (f *fireworkBehaviour) tick(e *Ent, tx *world.Tx) {
	if f.conf.Attached {
		if owner, ok := f.conf.Owner.Entity(tx); ok {
			if living, isLiving := owner.(Living); !isLiving || !living.Dead() {
				e.data.Pos = owner.Position()
				return
			}
		}
		f.conf.Attached = false
	}
	e.data.Vel[0] *= f.conf.SidewaysVelocityMultiplier
	e.data.Vel[1] += f.conf.UpwardsAcceleration
	e.data.Vel[2] *= f.conf.SidewaysVelocityMultiplier
}

// explode causes an explosion at the position of the firework, spawning
// particles and damaging nearby entities.
func (f *fireworkBehaviour) explode(e *Ent, tx *world.Tx) {
	owner, _ := f.conf.Owner.Entity(tx)
	pos, explosions := e.Position(), f.conf.Firework.Explosions

	world.BroadcastEntityAction(tx, e, FireworkExplosionAction{})
	for _, explosion := range explosions {
		if explosion.Shape == item.FireworkShapeHugeSphere() {
			tx.PlaySound(pos, sound.FireworkHugeBlast{})
		} else {
			tx.PlaySound(pos, sound.FireworkBlast{})
		}
		if explosion.Twinkle {
			tx.PlaySound(pos, sound.FireworkTwinkle{})
		}
	}

	if len(explosions) == 0 || !tx.EntityTicking(world.ChunkPosition(cube.PosFromVec3(pos))) {
		return
	}

	force := float64(len(explosions)*2) + 5.0
	for victim := range filterLiving(tx.EntitiesWithin(e.H().Type().BBox(e).Translate(pos).Grow(5.25))) {
		tpos := victim.Position()
		dist := pos.Sub(tpos).Len()
		if dist > 5.0 {
			// The maximum distance allowed is 5.0 blocks.
			continue
		}
		dmg := force * math.Sqrt((5.0-dist)/5.0)
		src := ProjectileDamageSource{Owner: owner, Projectile: e}

		if pos == tpos {
			victim.(Living).Hurt(dmg, src)
			continue
		}
		if _, ok := trace.Perform(pos, tpos, tx, victim.H().Type().BBox(victim).Grow(0.3), nil, trace.CollisionShape); ok {
			victim.(Living).Hurt(dmg, src)
		}
	}
}

func filterLiving(seq iter.Seq[world.Entity]) iter.Seq[world.Entity] {
	return func(yield func(world.Entity) bool) {
		for e := range seq {
			if _, living := e.(Living); !living {
				continue
			}
			if !yield(e) {
				return
			}
		}
	}
}
