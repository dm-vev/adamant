package effect

import (
	"image/color"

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
	l, ok := e.(living)
	if !ok {
		return
	}
	if inv, _ := gamedata.EntityTypeTagContains("inverted_healing_and_harm", world.CanonicalEntityID(e)); inv {
		base := 3 << eff.Level()
		l.Hurt(float64(base)*eff.potency, InstantDamageSource{})
		return
	}
	base := 2 << eff.Level()
	l.Heal(float64(base)*eff.potency, InstantHealingSource{})
}

// RGBA ...
func (instantHealth) RGBA() color.RGBA {
	return color.RGBA{R: 0xf8, G: 0x24, B: 0x23, A: 0xff}
}

// InstantHealingSource is a healing source used when an entity regains
// health from an effect.instantHealth.
type InstantHealingSource struct{}

func (InstantHealingSource) HealingSource() {}
