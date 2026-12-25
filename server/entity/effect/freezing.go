package effect

import (
	"image/color"

	"github.com/dm-vev/adamant/server/world"
)

const (
	// freezingBuildupTicks matches powder snow's 7-second (140 tick) freeze buildup.
	freezingBuildupTicks = 140
	// freezingDamageInterval is the 2-second (40 tick) interval between freeze damage ticks.
	freezingDamageInterval = 40
	// freezingSpeedFactor reduces movement speed to half while Freezing is active.
	freezingSpeedFactor = 0.5
)

// Freezing is a lasting effect introduced in Deep Freeze (Java 26.4 / Bedrock 1.26.70)
// that slows affected living entities and deals periodic frost damage after a buildup period.
var Freezing freezing

type freezing struct {
	nopLasting
}

// Start ...
func (freezing) Start(e world.Entity, _ int) {
	if l, ok := e.(living); ok {
		l.SetSpeed(l.Speed() * freezingSpeedFactor)
	}
}

// End ...
func (freezing) End(e world.Entity, _ int) {
	if l, ok := e.(living); ok {
		l.SetSpeed(l.Speed() / freezingSpeedFactor)
	}
}

// Apply deals frost damage every 40 ticks once the 140-tick buildup has completed.
// Entities vulnerable to freezing (blaze, strider, magma cube) take five times the damage.
func (freezing) Apply(e world.Entity, eff Effect) {
	if eff.Tick() < freezingBuildupTicks || (eff.Tick()-freezingBuildupTicks)%freezingDamageInterval != 0 {
		return
	}
	l, ok := e.(living)
	if !ok {
		return
	}
	damage := 1.0
	if h := e.H(); h != nil {
		switch h.Type().EncodeEntity() {
		case "minecraft:strider", "minecraft:blaze", "minecraft:magma_cube":
			damage = 5.0
		}
	}
	l.Hurt(damage, FreezingDamageSource{})
}

// RGBA returns the icy cyan particle colour for the Freezing effect.
func (freezing) RGBA() color.RGBA {
	return color.RGBA{R: 0x9e, G: 0xee, B: 0xee, A: 0xff}
}

// FreezingDamageSource is used for damage caused by effect.Freezing applied to an entity.
type FreezingDamageSource struct{}

func (FreezingDamageSource) ReducedByResistance() bool { return true }
func (FreezingDamageSource) ReducedByArmour() bool     { return false }
func (FreezingDamageSource) Fire() bool                { return false }
func (FreezingDamageSource) IgnoreTotem() bool         { return false }
