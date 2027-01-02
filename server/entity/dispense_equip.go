package entity

import (
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
)

// equipWithDispenser is the EquipWithDispenser of the default registry. It
// equips the item.Stack passed onto an entity that wears it from a dispenser: an
// armour stand takes armour in a free slot, a tamed horse a saddle, horse armour
// or a carpet, and a donkey, mule or llama a chest. A mob that keeps six
// equipment slots takes the rest if it may pick up loot; other entities take
// nothing.
func equipWithDispenser(tx *world.Tx, e world.Entity, v any) bool {
	stack, ok := v.(item.Stack)
	if !ok {
		return false
	}
	switch e := e.(type) {
	case interface {
		dispenserEquip(*world.Tx, item.Stack) bool
	}:
		return e.dispenserEquip(tx, stack)
	case *Ent:
		if b, ok := e.Behaviour().(*armourStandBehaviour); ok {
			return b.dispenserEquip(e, tx, stack)
		}
	case interface {
		world.Entity
		Behaviour() Behaviour
		Age() int
		Dead() bool
		Saddled() bool
	}:
		// Striders and both nautilus variants expose their equipment
		// checks, but only their behaviours can set the saddle flag.
		switch b := e.Behaviour().(type) {
		case *striderState:
			if _, saddle := stack.Item().(item.Saddle); !saddle || e.Saddled() || e.Age() < 0 || e.Dead() {
				return false
			}
			b.saddled = true
			playSaddleEquip(tx, e, "entity.strider.saddle")
			return true
		case *nautilusBehaviour:
			if !b.tamed || e.Age() < 0 || e.Dead() {
				return false
			}
			switch it := stack.Item().(type) {
			case item.Saddle:
				if e.Saddled() {
					return false
				}
				b.saddle = true
				tx.PlaySound(e.Position(), sound.Custom{Name: "item.nautilus_saddle_equip", Volume: 1, Pitch: 1})
				return true
			case item.NautilusArmor:
				// Both nautilus variants only require a non-nil user.
				// The dispenser handles stack consumption.
				wearer, ok := e.(BodyArmorable)
				return ok && wearer.EquipBodyArmor(tx, e, it)
			}
			return false
		}
	}
	return dispenserEquipGear(tx, e, stack)
}

// dispenserWearer is implemented by the states of mobs that keep Java's six
// equipment slots and know whether they may pick up loot.
type dispenserWearer interface {
	equipmentHolder
	canPickUpLoot() bool
}

// dispenserSlot ports LivingEntity.getEquipmentSlotForItem for the items a
// dispenser equips: the Equippable component of armour, a skull, a carved
// pumpkin, an elytra and a shield, which is for the off hand.
func dispenserSlot(stack item.Stack) (int, bool) {
	switch it := stack.Item().(type) {
	case item.Shield:
		return slotOffhand, true
	case item.HelmetType:
		return slotHead, it.Helmet()
	case item.ChestplateType:
		return slotChest, it.Chestplate()
	case item.LeggingsType:
		return slotLegs, it.Leggings()
	case item.BootsType:
		return slotFeet, it.Boots()
	}
	return 0, false
}

// dispenserEquipGear ports LivingEntity.canEquipWithDispenser,
// Mob.canDispenserEquipIntoSlot and EquipmentDispenseItemBehavior.dispenseEquipment
// for a mob that keeps six equipment slots: it takes an Equippable item into
// its empty slot if it may pick up loot, and the item is then sure to drop and
// the mob stays in the world. A mob whose hands keep only a main-hand item has
// no slot for a shield and takes nothing.
func dispenserEquipGear(tx *world.Tx, e world.Entity, stack item.Stack) bool {
	if dead, ok := e.(interface{ Dead() bool }); ok && dead.Dead() {
		return false
	}
	ent, ok := entOf(e)
	if !ok {
		return false
	}
	wearer, ok := ent.Behaviour().(dispenserWearer)
	if !ok || !wearer.canPickUpLoot() {
		return false
	}
	slot, ok := dispenserSlot(stack)
	if !ok || !wearer.equipment(slot).Empty() {
		return false
	}
	*wearer.equipment(slot) = stack
	wearer.setDropChance(slot, 2)
	ent.SetPersistenceRequired(true)
	viewEquipment(tx, e)
	tx.PlaySound(e.Position(), sound.EquipItem{Item: stack.Item()})
	return true
}

// dispenserEquip ports LivingEntity.canEquipWithDispenser and setItemSlot for an
// armour stand: it wears a piece of armour, a pumpkin or a skull in the slot of
// the piece if that slot is free, and holds a shield in its off hand.
func (a *armourStandBehaviour) dispenserEquip(e *Ent, tx *world.Tx, stack item.Stack) bool {
	inv := a.armours
	switch i := stack.Item().(type) {
	case item.HelmetType:
		if !i.Helmet() || !inv.Helmet().Empty() {
			return false
		}
		inv.SetHelmet(stack)
	case item.ChestplateType:
		if !i.Chestplate() || !inv.Chestplate().Empty() {
			return false
		}
		inv.SetChestplate(stack)
	case item.LeggingsType:
		if !i.Leggings() || !inv.Leggings().Empty() {
			return false
		}
		inv.SetLeggings(stack)
	case item.BootsType:
		if !i.Boots() || !inv.Boots().Empty() {
			return false
		}
		inv.SetBoots(stack)
	case item.Shield:
		// A shield is equippable in the off hand.
		mainHand, offHand := a.HeldItems()
		if !offHand.Empty() {
			return false
		}
		a.SetHeldItems(e, mainHand, stack)
		tx.PlaySound(e.Position(), sound.EquipItem{Item: stack.Item()})
		return true
	default:
		return false
	}
	a.updateArmours(e)
	tx.PlaySound(e.Position(), sound.EquipItem{Item: stack.Item()})
	return true
}

// dispenserEquip ports LivingEntity.canEquipWithDispenser and
// Pig.canDispenserEquipIntoSlot: an adult pig takes a saddle, which it does not
// wear yet, whether tame or not.
func (p *Pig) dispenserEquip(tx *world.Tx, stack item.Stack) bool {
	if _, saddle := stack.Item().(item.Saddle); !saddle || !p.Saddle() {
		return false
	}
	playSaddleEquip(tx, p, "entity.pig.saddle")
	return true
}

// playSaddleEquip plays the sound a mob makes when it is saddled, as
// LivingEntity.onEquipItem does with the getEquipSound of the mob: Pig and
// Strider override the horse saddle sound of the Equippable of a saddle with
// their own.
func playSaddleEquip(tx *world.Tx, e world.Entity, name string) {
	tx.PlaySound(e.Position(), sound.Custom{Name: name, Volume: 1, Pitch: 1})
}
