package entity

import (
	"math"
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/potion"
	"github.com/dm-vev/adamant/server/world"
)

// mutableItemStack lets a hopper leave a partial stack on the same item
// entity, including the update that tells viewers its new count.
type mutableItemStack interface {
	Item() item.Stack
	setCount(e *Ent, count int, tx *world.Tx)
}

// cloudConfig supplies the entity type matching the cloud behaviour so
// callers can specify the effects without knowing the registered type.
type cloudConfig interface {
	world.EntityConfig
	cloudType() world.EntityType
}

func newCloud(opts world.EntitySpawnOpts, conf cloudConfig) *world.EntityHandle {
	return opts.New(conf.cloudType(), conf)
}

// newLingeringCloud returns the cloud ThrownLingeringPotion.onHitAsPotion
// leaves: radius 3 shrinking by 0.5 a use and 3/600 a tick for 600 ticks
// after a wait of 10, a quarter of the potion's durations, effects again
// after AreaEffectCloud's reapplication delay of 20 ticks.
func newLingeringCloud(opts world.EntitySpawnOpts, p potion.Potion, owner *world.EntityHandle) *world.EntityHandle {
	return newCloud(opts, AreaEffectCloudBehaviourConfig{
		Potion:             p,
		Radius:             3,
		RadiusUseGrowth:    -0.5,
		RadiusTickGrowth:   -3.0 / 600,
		Duration:           30 * time.Second,
		ReapplicationDelay: time.Second,
		WaitTime:           time.Second / 2,
		DurationScale:      0.25,
		Owner:              owner,
	})
}

// forEachPatternOrientation visits all 24 rotations of a block pattern in
// face order, stopping at the first match. The right axis is forward × up.
func forEachPatternOrientation(visit func(right, up, forward cube.Pos) bool) bool {
	for _, forwardFace := range cube.Faces() {
		forward := cube.Pos{}.Side(forwardFace)
		for _, upFace := range cube.Faces() {
			if upFace == forwardFace || upFace == forwardFace.Opposite() {
				continue
			}
			up := cube.Pos{}.Side(upFace)
			if visit(patternCross(forward, up), up, forward) {
				return true
			}
		}
	}
	return false
}

func patternCross(a, b cube.Pos) cube.Pos {
	return cube.Pos{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}

func scalePos(pos cube.Pos, n int) cube.Pos { return cube.Pos{pos[0] * n, pos[1] * n, pos[2] * n} }

// baseBehaviour provides shared runtime state for Ent behaviours.
type baseBehaviour struct {
	portalTravel *PortalTravelComputer
}

// newBaseBehaviour gives each behaviour its own portal travel state.
func newBaseBehaviour() baseBehaviour {
	return baseBehaviour{portalTravel: NewPortalTravelComputer()}
}

// PortalTravelComputer returns the portal travel state for a behaviour.
func (b *baseBehaviour) PortalTravelComputer() *PortalTravelComputer {
	if b.portalTravel == nil {
		b.portalTravel = NewPortalTravelComputer()
	}
	return b.portalTravel
}

// passiveBehaviourConfig controls movement and timed expiry for non-living entities.
type passiveBehaviourConfig struct {
	// Gravity is the amount of Y velocity subtracted every tick.
	Gravity float64
	// Drag is used to reduce all axes of the velocity every tick. Velocity is
	// multiplied with (1-Drag) every tick.
	Drag float64
	// ExistenceDuration is the duration that an entity with this behaviour
	// should last. Once this time expires, the entity is closed. If
	// ExistenceDuration is 0, the entity will never expire automatically.
	ExistenceDuration time.Duration
	// Expire is called when the entity expires due to its age reaching the
	// ExistenceDuration.
	Expire func(e *Ent, tx *world.Tx)
	// Tick is called for every tick that the entity is alive. Tick is called
	// after the entity moves on a tick.
	Tick func(e *Ent, tx *world.Tx)
	// Move, if set, moves the entity over a tick in place of the Gravity and
	// Drag. It may use mc to collide with blocks.
	Move func(e *Ent, tx *world.Tx, mc *MovementComputer) *Movement
}

func (conf passiveBehaviourConfig) Apply(data *world.EntityData) {
	data.Data = conf.New()
}

// New creates a passiveBehaviour using the parameters in conf.
func (conf passiveBehaviourConfig) New() *passiveBehaviour {
	if conf.ExistenceDuration == 0 {
		conf.ExistenceDuration = math.MaxInt64
	}
	return &passiveBehaviour{
		baseBehaviour: newBaseBehaviour(),
		conf:          conf,
		fuse:          conf.ExistenceDuration,
		mc: &MovementComputer{
			Gravity:           conf.Gravity,
			Drag:              conf.Drag,
			DragBeforeGravity: true,
		},
	}
}

// passiveBehaviour implements Behaviour for entities that act passively. This
// means that they can move, but only under influence of the environment, which
// includes, for example, falling, and flowing water.
type passiveBehaviour struct {
	baseBehaviour

	conf passiveBehaviourConfig
	mc   *MovementComputer

	close        bool
	fallDistance float64
	fuse         time.Duration
}

// Explode adds velocity to a passive entity to blast it away from the
// explosion's source.
func (p *passiveBehaviour) Explode(e *Ent, src world.ExplosionSource, impact float64) {
	e.data.Vel = e.data.Vel.Add(ExplosionImpulse(e, src, impact))
}

// Fuse returns the leftover time until passiveBehaviourConfig.Expire is called,
// or -1 if this function is not set.
func (p *passiveBehaviour) Fuse() time.Duration {
	if p.conf.Expire != nil {
		return p.fuse
	}
	return -1
}

// Tick implements the behaviour for a passive entity. It performs movement and
// updates its state.
func (p *passiveBehaviour) Tick(e *Ent, tx *world.Tx) *Movement {
	if p.close {
		_ = e.CloseIn(tx)
		return nil
	}

	var m *Movement
	if p.conf.Move != nil {
		m = p.conf.Move(e, tx, p.mc)
	} else {
		m = p.mc.TickMovement(e, e.data.Pos, e.data.Vel, e.data.Rot, e.data.Rot, tx)
	}
	e.data.Pos, e.data.Vel = m.pos, m.vel
	p.fallDistance = math.Max(p.fallDistance-m.dpos[1], 0)

	p.fuse = p.conf.ExistenceDuration - e.Age()

	if p.conf.Tick != nil {
		p.conf.Tick(e, tx)
	}

	if p.Fuse()%(time.Second/4) == 0 {
		world.BroadcastEntityState(tx, e)
	}

	if e.Age() > p.conf.ExistenceDuration {
		p.close = true
		if p.conf.Expire != nil {
			p.conf.Expire(e, tx)
		}
	}
	return m
}
