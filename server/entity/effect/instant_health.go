package effect

import (
	"image/color"
	"math"

	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/world"
)

// InstantHealth is an instant effect that causes the player that it is applied
// to immediately regain some health. The amount of health regained depends on
// the effect level and potency.
var InstantHealth instantHealth

type instantHealth struct{}

// Apply instantly heals the world.Entity passed for a bit of health, depending on the effect level and
// potency. Undead entities (#minecraft:inverted_healing_and_harm) take magic damage instead.
func (i instantHealth) Apply(e world.Entity, eff Effect) {
	applyInstant(e, eff, true)
}

func applyInstant(e world.Entity, eff Effect, heal bool) {
	l, ok := e.(living)
	if !ok || eff.lvl <= 0 || !(eff.potency >= 0 && eff.potency <= math.MaxFloat64) {
		return
	}
	inverted, _ := gamedata.EntityTypeTagContains("inverted_healing_and_harm", world.CanonicalEntityID(e))
	// The full float64 exponent span takes even the smallest non-zero
	// potency to overflow. Bound the exponent before Ldexp adds to it.
	level := min(eff.lvl, 1024+1074)
	if heal != inverted {
		l.Heal(min(math.MaxFloat64, math.Ldexp(2*eff.potency, level)), InstantHealingSource{})
	} else {
		l.Hurt(min(math.MaxFloat64, math.Ldexp(3*eff.potency, level)), InstantDamageSource{})
	}
}

// RGBA ...
func (instantHealth) RGBA() color.RGBA {
	return color.RGBA{R: 0xf8, G: 0x24, B: 0x23, A: 0xff}
}

// InstantHealingSource is a healing source used when an entity regains
// health from an effect.instantHealth.
type InstantHealingSource struct{}

func (InstantHealingSource) HealingSource() {}
