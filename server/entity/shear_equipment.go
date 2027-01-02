package entity

import (
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

// This file ports Mob.attemptToShearEquipment for the mounts: shears take
// the shearable equipment off a mob nobody rides, its body armour or carpet
// before its saddle, as EquipmentSlot.VALUES orders them.

// ShearEquipment shears the carpet or horse armour, and otherwise the saddle,
// off a mount nobody rides.
func (m *Mount) ShearEquipment(tx *world.Tx, user world.Entity) bool {
	b := m.b()
	if b.vehicle() {
		return false
	}
	seat := m.H().Type().BBox(m).Height() * .75
	if armor := b.bodyItem(); !armor.Empty() {
		b.setBodyItem(item.Stack{})
		m.viewArmour(tx)
		m.updateState()
		shearOff(tx, m, user, armor, seat, "armor.unequip_generic")
		return true
	}
	if b.saddled {
		b.saddled = false
		m.updateState()
		shearOff(tx, m, user, item.NewStack(item.Saddle{}, 1), seat, "unsaddle")
		return true
	}
	return false
}

// ShearEquipment shears the saddle off a pig nobody rides.
func (p *Pig) ShearEquipment(tx *world.Tx, user world.Entity) bool {
	b := p.behaviour()
	if !b.saddled || b.passenger != nil {
		return false
	}
	b.saddled = false
	p.updateState()
	shearOff(tx, p, user, item.NewStack(item.Saddle{}, 1), .86875, "unsaddle")
	return true
}
