package entity

import (
	"github.com/dm-vev/adamant/server/item"
)

// sameItem ports ItemStack.isSameItem: the same item, whatever its data.
func sameItem(a, b item.Stack) bool {
	an, _ := a.Item().EncodeItem()
	bn, _ := b.Item().EncodeItem()
	return an == bn
}

// spearAttackRange is the AttackRange of spears: a mob stabs from half of 2
// to half of 4.5 blocks ahead of its eyes.
var spearAttackRange = struct{ minReach, maxReach, margin, mobFactor float64 }{2, 4.5, .125, .5}

// kineticUseDuration ports KineticWeapon.computeDamageUseDuration.
func kineticUseDuration(s item.Stack) int {
	k, ok := s.Item().(item.KineticWeapon)
	if !ok {
		return 0
	}
	info := k.KineticWeaponInfo()
	return info.DelayTicks + info.Damage.MaxDurationTicks
}
