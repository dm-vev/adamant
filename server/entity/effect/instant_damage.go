package effect

import (
	"image/color"

	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/world"
)

// InstantDamage is an instant effect that causes a living entity to
// immediately take some damage, depending on the level and the potency of the
// effect.
var InstantDamage instantDamage

type instantDamage struct{}

// Apply damages living entities, or heals undead entities (#minecraft:inverted_healing_and_harm).
func (i instantDamage) Apply(e world.Entity, eff Effect) {
	l, ok := e.(living)
	if !ok {
		return
	}
	if inv, _ := gamedata.EntityTypeTagContains("inverted_healing_and_harm", world.CanonicalEntityID(e)); inv {
		base := 2 << eff.Level()
		l.Heal(float64(base)*eff.potency, InstantHealingSource{})
		return
	}
	base := 3 << eff.Level()
	l.Hurt(float64(base)*eff.potency, InstantDamageSource{})
}

// RGBA ...
func (instantDamage) RGBA() color.RGBA {
	return color.RGBA{R: 0xa9, G: 0x65, B: 0x6a, A: 0xff}
}

// InstantDamageSource is used for damage caused by an effect.instantDamage
// applied to an entity.
type InstantDamageSource struct{}

func (InstantDamageSource) ReducedByArmour() bool     { return false }
func (InstantDamageSource) ReducedByResistance() bool { return true }
func (InstantDamageSource) Fire() bool                { return false }
func (InstantDamageSource) IgnoreTotem() bool         { return false }
