package entity

import (
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item/potion"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"math"
	"time"
)

// AreaEffectCloudBehaviourConfig contains optional parameters for an area
// effect cloud entity.
type AreaEffectCloudBehaviourConfig struct {
	Potion potion.Potion
	// Radius specifies the initial radius of the cloud. Defaults to 3.0.
	Radius float64
	// RadiusUseGrowth is the value that is added to the radius every time the
	// effect cloud is used/consumed. This is typically a negative value. (-0.5)
	RadiusUseGrowth float64
	// RadiusTickGrowth is the value added to the radius every tick. This is
	// typically a negative value. (-0.005)
	RadiusTickGrowth float64
	// Duration specifies the initial duration of the cloud. Defaults to 30s.
	Duration time.Duration
	// DurationUseGrowth is the duration that is added to the effect cloud every
	// time it is used/consumed. This is 0 in normal situations.
	DurationUseGrowth time.Duration
	// ReapplicationDelay specifies the delay with which the effects from the
	// cloud can be re-applied to users.
	ReapplicationDelay time.Duration
	// WaitTime is how long the cloud waits after it spawns before it
	// spreads effects and its duration starts.
	WaitTime time.Duration
	// Effects are applied besides those of Potion, as the effects a creeper
	// leaves when it explodes.
	Effects []effect.Effect
	// DurationScale scales the duration of lasting effects. Zero means 1.
	DurationScale float64
	// Owner is the entity the cloud came from, if any, as the ender dragon
	// whose breath may be bottled.
	Owner *world.EntityHandle
	// Particle is the particle the cloud shows instead of that of its
	// potion, or CloudParticlePotion for that of its potion.
	Particle CloudParticle
}

// CloudParticle is a particle an area effect cloud shows instead of the
// particles of its potion. Its value is the ParticleId the Bedrock world format
// stores for the cloud, and a cloud read from a world keeps the value stored
// for it even when the game has no name for it.
type CloudParticle int32

const (
	// CloudParticlePotion shows the particles of the potion of the cloud. The
	// world format leaves ParticleId out for it.
	CloudParticlePotion CloudParticle = 0
	// CloudParticleDragonBreath shows the particles of dragon's breath. 47 is
	// its ParticleId in the world format.
	CloudParticleDragonBreath CloudParticle = 47
)

func (conf AreaEffectCloudBehaviourConfig) Apply(data *world.EntityData) {
	data.Data = conf.New()
}

const maxAreaEffectCloudRadius = 32.0

// New creates an AreaEffectCloudBehaviour using the parameter in conf and t.
func (conf AreaEffectCloudBehaviourConfig) New() *AreaEffectCloudBehaviour {
	if !isFiniteFloat(conf.Radius) || conf.Radius == 0 {
		conf.Radius = 3.0
	} else if conf.Radius > maxAreaEffectCloudRadius {
		conf.Radius = maxAreaEffectCloudRadius
	}
	if !isFiniteFloat(conf.RadiusUseGrowth) {
		conf.RadiusUseGrowth = 0
	}
	if !isFiniteFloat(conf.RadiusTickGrowth) {
		conf.RadiusTickGrowth = 0
	}
	if conf.Duration == 0 {
		conf.Duration = time.Second * 30
	}
	if !isFiniteFloat(conf.DurationScale) || conf.DurationScale == 0 {
		conf.DurationScale = 1
	}
	conf.Effects = append([]effect.Effect(nil), conf.Effects...)
	return &AreaEffectCloudBehaviour{
		conf:       conf,
		stationary: StationaryBehaviourConfig{}.New(),
		duration:   conf.Duration,
		radius:     conf.Radius,
		targets:    make(map[*world.EntityHandle]time.Duration),
	}
}

// AreaEffectCloudBehaviour is the cloud that is created when: lingering
// potions are thrown; creepers with potion effects explode; dragon fireballs
// hit the ground.
type AreaEffectCloudBehaviour struct {
	conf AreaEffectCloudBehaviourConfig

	stationary *StationaryBehaviour

	duration time.Duration
	radius   float64
	targets  map[*world.EntityHandle]time.Duration
}

// PortalTravelComputer returns the interdimensional travel state for the behaviour.
func (a *AreaEffectCloudBehaviour) PortalTravelComputer() *PortalTravelComputer {
	return a.stationary.PortalTravelComputer()
}

// Radius returns the current radius of the area effect cloud.
func (a *AreaEffectCloudBehaviour) Radius() float64 {
	return a.radius
}

// SetRadius sets the radius of the cloud, which disappears once it is under
// one half.
func (a *AreaEffectCloudBehaviour) SetRadius(r float64) {
	if !isFiniteFloat(r) {
		return
	}
	if r > maxAreaEffectCloudRadius {
		r = maxAreaEffectCloudRadius
	}
	a.radius = r
	if a.radius < .5 {
		a.stationary.close = true
	}
}

// Owner returns the entity the cloud came from, or nil.
func (a *AreaEffectCloudBehaviour) Owner() *world.EntityHandle {
	return a.conf.Owner
}

// Particle returns the particle the cloud shows instead of that of its potion,
// or CloudParticlePotion for that of its potion.
func (a *AreaEffectCloudBehaviour) Particle() CloudParticle {
	return a.conf.Particle
}

// Effects returns the effects the area effect cloud provides.
func (a *AreaEffectCloudBehaviour) Effects() []effect.Effect {
	return append(a.conf.Potion.Effects(), a.conf.Effects...)
}

// Potion IDs are bytes. Share their immutable effect templates across scans
// while Effects still returns an independent slice to callers.
var cloudPotionEffects = func() [256][]effect.Effect {
	var effects [256][]effect.Effect
	for id := range effects {
		effects[id] = potion.From(int32(id)).Effects()
	}
	return effects
}()

// Tick ports AreaEffectCloud.serverTick: after its wait time the cloud
// shrinks or grows every tick, ends once its duration has passed, and every
// five ticks gives its effects to the living entities in reach.
func (a *AreaEffectCloudBehaviour) Tick(e *Ent, tx *world.Tx) *Movement {
	a.stationary.Tick(e, tx)
	if a.stationary.close {
		return nil
	}
	if e.Age()-a.conf.WaitTime >= a.duration {
		a.stationary.close = true
		return nil
	}
	if e.Age() < a.conf.WaitTime {
		return nil
	}

	pos := e.Position()
	if a.conf.RadiusTickGrowth != 0 {
		a.radius += a.conf.RadiusTickGrowth
		if !isFiniteFloat(a.radius) || a.radius < 0.5 {
			a.stationary.close = true
			return nil
		}
		if a.radius > maxAreaEffectCloudRadius {
			a.radius = maxAreaEffectCloudRadius
		}
		a.viewState(e, tx)
	}

	if (e.Age()/(time.Second/20))%5 != 0 {
		return nil
	}
	for target, expiration := range a.targets {
		if e.Age() >= expiration {
			delete(a.targets, target)
		}
	}
	if a.applyEffects(pos, e, tx) {
		a.viewState(e, tx)
	}
	return nil
}

// viewState shows viewers the cloud's new radius.
func (a *AreaEffectCloudBehaviour) viewState(e *Ent, tx *world.Tx) {
	world.BroadcastEntityState(tx, e)
}

// applyEffects gives the cloud's effects to the living entities whose box
// meets the cloud's and whose position lies within its radius, unless they
// were given them within the reapplication delay. Instant effects apply at
// half strength. It reports if the cloud changed.
func (a *AreaEffectCloudBehaviour) applyEffects(pos mgl64.Vec3, ent *Ent, tx *world.Tx) bool {
	base := cloudPotionEffects[a.conf.Potion.Uint8()]
	if len(base) == 0 && len(a.conf.Effects) == 0 {
		clear(a.targets)
		return false
	}
	box := ent.H().Type().BBox(ent).Translate(pos)
	var update bool
	// EntitiesWithin goes by position, so the search reaches 4 blocks
	// further for the boxes of large mobs.
	for e := range tx.EntitiesWithin(box.Grow(4)) {
		l, living := e.(Living)
		if _, target := a.targets[e.H()]; !living || target || l.Dead() || spectator(e) || !e.H().Type().BBox(e).Translate(e.Position()).IntersectsWith(box) {
			continue
		}
		delta := e.Position().Sub(pos)
		if delta[0]*delta[0]+delta[2]*delta[2] > a.radius*a.radius {
			continue
		}
		a.targets[e.H()] = ent.Age() + a.conf.ReapplicationDelay
		a.giveEffects(l, base)
		a.giveEffects(l, a.conf.Effects)
		update = true
		if a.conf.RadiusUseGrowth != 0 {
			if a.radius += a.conf.RadiusUseGrowth; a.radius < 0.5 {
				a.stationary.close = true
				return true
			}
		}
		if a.conf.DurationUseGrowth != 0 {
			if a.duration += a.conf.DurationUseGrowth; a.duration <= 0 {
				a.stationary.close = true
				return true
			}
		}
	}
	return update
}

func (a *AreaEffectCloudBehaviour) giveEffects(l Living, effects []effect.Effect) {
	for _, eff := range effects {
		if lasting, ok := eff.Type().(effect.LastingType); ok {
			if eff.Infinite() {
				l.AddEffect(effect.NewInfinite(lasting, eff.Level()))
				continue
			}
			if dur, ok := scaleEffectDuration(eff.Duration(), a.conf.DurationScale); ok {
				l.AddEffect(effect.New(lasting, eff.Level(), dur))
			}
			continue
		}
		l.AddEffect(effect.NewInstantWithPotency(eff.Type(), eff.Level(), 0.5))
	}
}

// scaleEffectDuration scales a lasting effect duration for an area effect cloud,
// clamping overflow and skipping non-positive or NaN results so EffectManager.Add
// never receives a negative duration.
func scaleEffectDuration(d time.Duration, scale float64) (time.Duration, bool) {
	if d <= 0 || scale <= 0 || math.IsNaN(scale) {
		return 0, false
	}
	scaled := float64(d) * scale
	if math.IsNaN(scaled) || scaled <= 0 {
		return 0, false
	}
	if scaled >= float64(math.MaxInt64) {
		return math.MaxInt64, true
	}
	dur := time.Duration(scaled)
	if dur <= 0 {
		return 0, false
	}
	return dur, true
}
