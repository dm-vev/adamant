package entity

import (
	"math"
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/loot"
	"github.com/dm-vev/adamant/server/world"
)

// This file ports what Java's Mob does with its equipment: the armour it
// may spawn in, the enchantments its spawn gear may get, the items it picks
// up and equips, how its armour absorbs damage and what of it drops on
// death.

// equipmentSlotFor ports LivingEntity.getEquipmentSlotForItem for the
// humanoid slots: armour, carved pumpkins, heads and elytra are worn, the
// rest held in the main hand.
func equipmentSlotFor(stack item.Stack) int {
	switch it := stack.Item().(type) {
	case item.HelmetType:
		return slotHead
	case item.ChestplateType, item.Elytra:
		return slotChest
	case item.LeggingsType:
		return slotLegs
	case item.BootsType:
		return slotFeet
	case block.Skull:
		return slotHead
	case block.Pumpkin:
		if it.Carved {
			return slotHead
		}
	}
	return slotMainhand
}

// populateDefaultArmour ports Mob.populateDefaultEquipmentSlots: with a
// chance growing with the local difficulty a mob spawns in a set of armour
// of one material, the better ones rarer, which on hard is less often cut
// short after the helmet.
func populateDefaultArmour(h equipmentHolder, r *vanilla.Random, special float32, hard bool) {
	if r.NextFloat() >= .15*special {
		return
	}
	armourType := int(r.NextInt(3))
	for range 3 {
		if r.NextFloat() < .1087 {
			armourType++
		}
	}
	partial := float32(.25)
	if hard {
		partial = .1
	}
	for i, slot := range [...]int{slotHead, slotChest, slotLegs, slotFeet} {
		if i != 0 && r.NextFloat() < partial {
			break
		}
		if h.equipment(slot).Empty() {
			*h.equipment(slot) = item.NewStack(defaultArmour(slot, armourType), 1)
		}
	}
}

// defaultArmour ports Mob.getEquipmentForSlot.
func defaultArmour(slot, armourType int) world.Item {
	tier := [...]item.ArmourTier{item.ArmourTierLeather{}, item.ArmourTierCopper{}, item.ArmourTierGold{}, item.ArmourTierChain{}, item.ArmourTierIron{}, item.ArmourTierDiamond{}}[min(armourType, 5)]
	switch slot {
	case slotHead:
		return item.Helmet{Tier: tier}
	case slotChest:
		return item.Chestplate{Tier: tier}
	case slotLegs:
		return item.Leggings{Tier: tier}
	}
	return item.Boots{Tier: tier}
}

// populateDefaultEnchantments ports Mob.populateDefaultEquipmentEnchantments:
// the weapon of a new mob is enchanted with a chance of a quarter, each
// piece of its armour with one of a half, scaled by the local difficulty.
func populateDefaultEnchantments(h equipmentHolder, r *vanilla.Random, special float32) {
	enchant := func(slot int, chance float32) {
		stack := h.equipment(slot)
		if stack.Empty() || r.NextFloat() >= chance*special {
			return
		}
		if enchanted, err := loot.EnchantMobSpawnEquipment(*stack, special, r); err == nil {
			*stack = enchanted
		}
	}
	enchant(slotMainhand, .25)
	for _, slot := range [...]int{slotFeet, slotLegs, slotChest, slotHead} {
		enchant(slot, .5)
	}
}

// halloweenHead ports the pumpkin Zombie and AbstractSkeleton.finalizeSpawn
// put on a quarter of the mobs without headgear on Halloween, which never
// drops.
func halloweenHead(h equipmentHolder, r *vanilla.Random) {
	if !h.equipment(slotHead).Empty() || !halloween() || r.NextFloat() >= .25 {
		return
	}
	*h.equipment(slotHead) = item.NewStack(block.Pumpkin{Carved: true}, 1)
	if r.NextFloat() < .1 {
		*h.equipment(slotHead) = item.NewStack(block.LitPumpkin{}, 1)
	}
	h.setDropChance(slotHead, 0)
}

// halloween ports SpecialDates.isHalloween.
func halloween() bool {
	now := time.Now()
	return now.Month() == time.October && now.Day() == 31
}

// lootItem is the behaviour of an item entity, which mobs pick up loot from.
type lootItem interface {
	// lootStack returns the stack a mob may pick up: none while the pickup
	// delay lasts.
	lootStack() (item.Stack, bool)
	// takeLoot takes count items off the stack and reports if none are left.
	takeLoot(count int) (empty bool)
}

// pickableItem returns the stack of an item entity a mob may pick up: one
// without a pickup delay.
func pickableItem(e world.Entity) (item.Stack, bool) {
	ent, ok := e.(*Ent)
	if !ok {
		return item.Stack{}, false
	}
	i, ok := ent.Behaviour().(lootItem)
	if !ok {
		return item.Stack{}, false
	}
	return i.lootStack()
}

// viewEquipment shows the viewers of a mob what it holds and wears.
func viewEquipment(tx *world.Tx, e world.Entity) {
	viewers := tx.Viewers(e.Position())
	var itemsB, armourB world.Broadcast
	for _, v := range viewers {
		if bv, ok := v.(world.EntityBroadcastViewer); ok {
			bv.ViewEntityItemsShared(e, &itemsB)
			bv.ViewEntityArmourShared(e, &armourB)
		} else {
			v.ViewEntityItems(e)
			v.ViewEntityArmour(e)
		}
	}
	tx.ReleaseViewers(viewers)
}

// notSpear ports the wantsToPickUp of AbstractSkeleton and Drowned, which
// leave spears.
func notSpear(s item.Stack) bool { return !inItemTag(s, "spears") }

// mobCanReplaceItem ports Mob.canReplaceCurrentItem for an item in a slot that
// holds current: better armour and weapons, the preferred weapons first.
func mobCanReplaceItem(stack, current item.Stack, preferred func(item.Stack) bool) bool {
	if current.Empty() {
		return true
	}
	if _, armour := armourSlot(stack); armour {
		na, _ := stack.Item().(item.Armour)
		ca, _ := current.Item().(item.Armour)
		if na == nil || ca == nil {
			return false
		}
		if na.DefencePoints() != ca.DefencePoints() {
			return na.DefencePoints() > ca.DefencePoints()
		}
		if na.Toughness() != ca.Toughness() {
			return na.Toughness() > ca.Toughness()
		}
		return mobCanReplaceEqualItem(stack, current)
	}
	if preferred != nil {
		if preferred(current) && !preferred(stack) {
			return false
		}
		if !preferred(current) && preferred(stack) {
			return true
		}
	}
	nd, cd := stack.AttackDamage(), current.AttackDamage()
	if nd != cd {
		return nd > cd
	}
	return mobCanReplaceEqualItem(stack, current)
}

// mobCanReplaceEqualItem ports Mob.canReplaceEqualItem.
func mobCanReplaceEqualItem(stack, current item.Stack) bool {
	if n, c := len(stack.Enchantments()), len(current.Enchantments()); n != c {
		return n > c
	}
	damage := func(st item.Stack) int { return st.MaxDurability() - st.Durability() }
	if damage(stack) != damage(current) {
		return damage(stack) < damage(current)
	}
	return stack.CustomName() != "" && current.CustomName() == ""
}

// dropEquipmentOnDeath ports the equipment half of Mob.dropCustomDeathLoot:
// each item drops with its slot's chance, raised by Looting, if a player
// killed the mob or the item is preserved; an item that is not preserved
// drops badly damaged.
func dropEquipmentOnDeath(tx *world.Tx, e world.Entity, h equipmentHolder, killedByPlayer bool, looting int) {
	for slot := range equipmentSlots {
		stack := *h.equipment(slot)
		chance := h.dropChance(slot)
		if chance == 0 || stack.Empty() {
			continue
		}
		dropMobEquipment(tx, e, stack, chance, killedByPlayer, looting)
	}
}

// dropMobEquipment ports one slot of Mob.dropCustomDeathLoot: a worn item
// rolls its drop chance, raised by looting, when a player killed the mob or
// the chance exceeds 1 (a preserved item, which also keeps its durability).
func dropMobEquipment(tx *world.Tx, e world.Entity, stack item.Stack, chance float32, killedByPlayer bool, looting int) {
	if stack.Empty() {
		return
	}
	preserve := chance > 1
	if chance == 0 || (!killedByPlayer && !preserve) {
		return
	}
	if oceanStackEnchantmentLevel(stack, "Curse of Vanishing", "minecraft:vanishing_curse") > 0 {
		return
	}
	random := e.H().RegionRandomIn(tx)
	if random.NextFloat() >= oceanEquipmentDropChance(chance, looting) {
		return
	}
	if !preserve {
		if durable, ok := stack.Item().(item.Durable); ok {
			maxDamage := durable.DurabilityInfo().MaxDurability
			if maxDamage > 0 {
				remaining := random.NextInt(1 + random.NextInt(int32(max(maxDamage-3, 1))))
				stack = stack.WithDurability(int(remaining))
			}
		}
	}
	tx.AddEntity(NewItemDrop(tx, world.EntitySpawnOpts{Position: e.Position()}, stack))
}

func oceanEquipmentDropChance(chance float32, looting int) float32 {
	if looting > 0 {
		chance += float32(looting) * float32(.01)
	}
	return chance
}

// equipmentArmour returns the armour and armour toughness the equipment of a
// mob gives it.
func equipmentArmour(h equipmentHolder) (armour, toughness float64) {
	for _, slot := range [...]int{slotFeet, slotLegs, slotChest, slotHead} {
		if a, ok := h.equipment(slot).Item().(item.Armour); ok {
			armour += a.DefencePoints()
			toughness += a.Toughness()
		}
	}
	return armour, toughness
}

// equipmentEnchantments returns the enchantments on the armour of a mob.
func equipmentEnchantments(h equipmentHolder) []item.Enchantment {
	var out []item.Enchantment
	for _, slot := range [...]int{slotFeet, slotLegs, slotChest, slotHead} {
		out = append(out, h.equipment(slot).Enchantments()...)
	}
	return out
}

// mobArmourAbsorb ports LivingEntity.getDamageAfterArmorAbsorb for a mob
// with base armour of its own and what its equipment gives it: armour
// absorbs damage that is not past it, as CombatRules.getDamageAfterAbsorb
// does.
func mobArmourAbsorb(h equipmentHolder, baseArmour, damage float64, src world.DamageSource) float64 {
	if !src.ReducedByArmour() {
		return damage
	}
	armour, toughness := equipmentArmour(h)
	armour += baseArmour
	t := 2 + toughness/4
	real := math.Min(math.Max(armour-damage/t, armour*.2), 20)
	reduction := (real / 25) * armourEffectivenessMultiplier(src)
	return damage * (1 - reduction)
}

// mobProtectionAbsorb ports the enchantment half of
// LivingEntity.getDamageAfterMagicAbsorb.
func mobProtectionAbsorb(h equipmentHolder, damage float64, src world.DamageSource) float64 {
	if damage <= 0 {
		return 0
	}
	return damage * (1 - enchantment.ProtectionFactor(src, equipmentEnchantments(h)))
}
