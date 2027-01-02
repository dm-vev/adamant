package entity

import (
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/loot"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// afterAiStep ports the item pickup of Mob.aiStep: a piglin picks up the
// items it wants lying within a block of it.
func (s *piglinState) afterAiStep(m *Mob) {
	if s.dead || mobGriefingDisabled(m.tx) {
		return
	}
	box := m.BBox().GrowVec3(mgl64.Vec3{1, 0, 1})
	for e := range m.tx.EntitiesOfTypesWithin(box.Grow(1), itemEntityTypes) {
		stack, ok := pickableItem(e)
		if !ok || !e.H().Type().BBox(e).Translate(e.Position()).IntersectsWith(box) || !s.wantsToPickUp(m, stack) {
			continue
		}
		if c, ok := m.Self.(Collector); ok {
			world.BroadcastEntityAction(m.tx, e, PickedUpAction{Collector: c})
		}
		if s.brute {
			// PiglinBrute only wants golden axes, which it equips.
			s.equipItemIfPossible(m, stack)
			takeItemEntity(m, e, 1)
			continue
		}
		piglinPickUpItem(m, s, e, stack)
	}
}

// Collect is never used by item entities: a piglin picks up items itself.
func (p *Piglin) Collect(item.Stack) (int, bool) { return 0, false }

// wantsToPickUp ports Piglin.wantsToPickUp and PiglinBrute's.
func (s *piglinState) wantsToPickUp(m *Mob, stack item.Stack) bool {
	if s.brute {
		if a, ok := stack.Item().(item.Axe); !ok || a.Tier != item.ToolTierGold {
			return false
		}
		return s.canReplaceCurrentItem(stack, s.main)
	}
	return piglinWantsToPickup(m, s, stack)
}

// netherBlockItemInTag checks block tags copied into the food, repellent
// and loved-item tags of hoglins and piglins.
func netherBlockItemInTag(stack item.Stack, tag string) bool {
	b, ok := stack.Item().(world.Block)
	return ok && !stack.Empty() && blockInTag(b, tag)
}

// piglinLovedItem ports PiglinAi.isLovedItem: an item in #piglin_loved.
func piglinLovedItem(s item.Stack) bool {
	return !s.Empty() && (inItemTag(s, "piglin_loved") || netherBlockItemInTag(s, "piglin_loved"))
}

// piglinBarterCurrency ports PiglinAi.isBarterCurrency: a gold ingot.
func piglinBarterCurrency(s item.Stack) bool {
	_, ok := s.Item().(item.GoldIngot)
	return ok && !s.Empty()
}

// piglinFood ports PiglinAi.isFood: an item in #piglin_food.
func piglinFood(s item.Stack) bool { return inItemTag(s, "piglin_food") }

// piglinPlayerHoldingLovedItem ports PiglinAi.isPlayerHoldingLovedItem.
func piglinPlayerHoldingLovedItem(e world.Entity) bool {
	if !isPlayerEntity(e) {
		return false
	}
	u, ok := e.(item.User)
	if !ok {
		return false
	}
	main, off := u.HeldItems()
	return piglinLovedItem(main) || piglinLovedItem(off)
}

// piglinWearingSafeArmour ports PiglinAi.isWearingSafeArmor: an entity in a
// piece of #piglin_safe_armor.
func piglinWearingSafeArmour(e world.Entity) bool {
	a, ok := e.(interface {
		EquipmentArmour() (item.Stack, item.Stack, item.Stack, item.Stack)
	})
	if ok {
		h, c, l, b := a.EquipmentArmour()
		for _, s := range []item.Stack{h, c, l, b} {
			if inItemTag(s, "piglin_safe_armor") {
				return true
			}
		}
		return false
	}
	if p, ok := e.(interface{ Armour() *inventory.Armour }); ok {
		for _, s := range p.Armour().Slots() {
			if inItemTag(s, "piglin_safe_armor") {
				return true
			}
		}
	}
	return false
}

// piglinWantsToPickup ports PiglinAi.wantsToPickup.
func piglinWantsToPickup(m *Mob, s *piglinState, stack item.Stack) bool {
	br := m.brain()
	switch {
	case s.baby && inItemTag(stack, "ignored_by_piglin_babies"):
		return false
	case inItemTag(stack, "piglin_repellents") || netherBlockItemInTag(stack, "piglin_repellents"):
		return false
	case br.has(memAdmiringDisabled) && br.has(memAttackTarget):
		return false
	case piglinBarterCurrency(stack):
		return !piglinLovedItem(s.off)
	}
	space := s.canAddToInventory(stack)
	if _, nugget := stack.Item().(item.GoldNugget); nugget {
		return space
	}
	if piglinFood(stack) {
		return !br.has(memAteRecently) && space
	}
	if !piglinLovedItem(stack) {
		return s.canReplaceCurrentItem(stack, s.slotFor(stack))
	}
	return !piglinLovedItem(s.off) && space
}

// piglinPickUpItem ports PiglinAi.pickUpItem: a piglin admires the gold it
// picks up, eats food, and equips or stows the rest.
func piglinPickUpItem(m *Mob, s *piglinState, e world.Entity, stack item.Stack) {
	piglinStopWalking(m)
	var taken item.Stack
	if _, nugget := stack.Item().(item.GoldNugget); nugget {
		taken = stack
		takeItemEntity(m, e, stack.Count())
	} else {
		taken = stack.Grow(1 - stack.Count())
		takeItemEntity(m, e, 1)
	}
	switch {
	case piglinLovedItem(taken):
		m.brain().erase(memTimeTryingToReachAdmireItem)
		piglinHoldInOffhand(m, s, taken)
		piglinAdmireGoldItem(m)
	case piglinFood(taken) && !m.brain().has(memAteRecently):
		m.brain().setWithExpiry(memAteRecently, true, 200)
	default:
		if s.equipItemIfPossible(m, taken).Empty() {
			piglinPutInInventory(m, s, taken)
		}
	}
}

// piglinHoldInOffhand ports PiglinAi.holdInOffhand.
func piglinHoldInOffhand(m *Mob, s *piglinState, stack item.Stack) {
	if !s.off.Empty() {
		m.tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: m.data.Pos}, s.off))
	}
	s.off, s.guaranteedOff = stack, true
	m.updateState()
}

// piglinAdmireGoldItem ports PiglinAi.admireGoldItem.
func piglinAdmireGoldItem(m *Mob) { m.brain().setWithExpiry(memAdmiringItem, true, 119) }

// piglinStopWalking ports PiglinAi.stopWalking.
func piglinStopWalking(m *Mob) {
	m.brain().erase(memWalkTarget)
	m.AI.nav.Stop()
}

// piglinCanAdmire ports PiglinAi.canAdmire.
func piglinCanAdmire(m *Mob, s *piglinState, held item.Stack) bool {
	br := m.brain()
	return !br.has(memAdmiringDisabled) && !br.has(memAdmiringItem) && !s.baby && piglinBarterCurrency(held)
}

// piglinStopHoldingOffHandItem ports PiglinAi.stopHoldingOffHandItem: an
// adult barters away a gold ingot it admired and keeps other loved items, a
// baby takes up what it admired.
func piglinStopHoldingOffHandItem(m *Mob, s *piglinState, barter bool) {
	stack := s.off
	s.off, s.guaranteedOff = item.Stack{}, false
	m.updateState()
	if !s.baby {
		currency := piglinBarterCurrency(stack)
		switch {
		case barter && currency:
			piglinThrowItems(m, s, piglinBarterResponse(m))
		case !currency:
			if s.equipItemIfPossible(m, stack).Empty() {
				piglinPutInInventory(m, s, stack)
			}
		}
		return
	}
	if !s.equipItemIfPossible(m, stack).Empty() {
		return
	}
	if piglinLovedItem(s.main) {
		piglinPutInInventory(m, s, s.main)
	} else {
		piglinThrowItems(m, s, []item.Stack{s.main})
	}
	s.main, s.guaranteedMain = stack, true
	m.updateState()
}

// piglinCancelAdmiring ports PiglinAi.cancelAdmiring.
func piglinCancelAdmiring(m *Mob, s *piglinState) {
	if m.brain().has(memAdmiringItem) && !s.off.Empty() {
		m.tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: m.data.Pos}, s.off))
		s.off = item.Stack{}
		m.updateState()
	}
}

// piglinPutInInventory ports PiglinAi.putInInventory: what does not fit is
// thrown to a random spot nearby.
func piglinPutInInventory(m *Mob, s *piglinState, stack item.Stack) {
	if left := s.addToInventory(stack); !left.Empty() {
		piglinThrowItemsTowards(m, []item.Stack{left}, piglinRandomNearbyPos(m))
	}
}

// piglinThrowItems ports PiglinAi.throwItems: towards the player it sees, or
// a random spot nearby.
func piglinThrowItems(m *Mob, s *piglinState, stacks []item.Stack) {
	if p := m.brain().entity(m, memNearestVisiblePlayer); p != nil {
		piglinThrowItemsTowards(m, stacks, p.Position())
		return
	}
	piglinThrowItemsTowards(m, stacks, piglinRandomNearbyPos(m))
}

// piglinThrowItemsTowards ports PiglinAi.throwItemsTowardPos.
func piglinThrowItemsTowards(m *Mob, stacks []item.Stack, target mgl64.Vec3) {
	empty := true
	for _, st := range stacks {
		empty = empty && st.Empty()
	}
	if empty {
		return
	}
	m.swing()
	for _, st := range stacks {
		if !st.Empty() {
			const speed, handBelowEye = float64(float32(.3)), float64(float32(.3))
			dir := target.Add(mgl64.Vec3{0, 1, 0}).Sub(m.data.Pos)
			if dir.LenSqr() > 0 {
				dir = dir.Normalize()
			}
			pos := mgl64.Vec3{m.data.Pos[0], m.EyeY() - handBelowEye, m.data.Pos[2]}
			m.tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: pos, Velocity: dir.Mul(speed)}, st))
		}
	}
}

// piglinRandomNearbyPos ports PiglinAi.getRandomNearbyPos.
func piglinRandomNearbyPos(m *Mob) mgl64.Vec3 {
	if p, ok := landRandomPos(m, 4, 2); ok {
		return p
	}
	return m.data.Pos
}

// piglinBarterResponse ports PiglinAi.getBarterResponseItems: the loot of
// the piglin bartering table.
func piglinBarterResponse(m *Mob) []item.Stack {
	stacks, err := loot.Generate("minecraft:gameplay/piglin_bartering", m.Random().NextLong(), loot.Context{Entity: "minecraft:piglin", Origin: m.data.Pos})
	if err != nil {
		return nil
	}
	return stacks
}

// canAddToInventory ports SimpleContainer.canAddItem for the inventory of a
// piglin.
func (s *piglinState) canAddToInventory(stack item.Stack) bool {
	for _, slot := range s.inventory {
		if slot.Empty() || slot.Comparable(stack) && slot.Count() < slot.MaxCount() {
			return true
		}
	}
	return false
}

// addToInventory ports SimpleContainer.addItem, returning what did not fit.
func (s *piglinState) addToInventory(stack item.Stack) item.Stack {
	for i, slot := range s.inventory {
		if stack.Empty() {
			break
		}
		if !slot.Empty() && slot.Comparable(stack) && slot.Count() < slot.MaxCount() {
			merged, left := slot.AddStack(stack)
			s.inventory[i], stack = merged, left
		}
	}
	for i, slot := range s.inventory {
		if stack.Empty() {
			break
		}
		if slot.Empty() {
			s.inventory[i], stack = stack, item.Stack{}
		}
	}
	return stack
}

// slotFor returns what the piglin holds or wears where it would put a stack,
// as LivingEntity.getEquipmentSlotForItem.
func (s *piglinState) slotFor(stack item.Stack) item.Stack {
	if i, ok := armourSlot(stack); ok {
		return s.armor[i]
	}
	return s.main
}

// canReplaceCurrentItem ports Piglin.canReplaceCurrentItem and Mob's: loved
// items and preferred weapons go first, then better armour and weapons.
func (s *piglinState) canReplaceCurrentItem(stack, current item.Stack) bool {
	preferred := func(st item.Stack) bool {
		return !s.baby && !s.brute && inItemTag(st, "piglin_preferred_weapons")
	}
	wanted := func(st item.Stack) bool { return piglinLovedItem(st) || preferred(st) }
	if current.Empty() {
		return true
	}
	newWanted, currentWanted := wanted(stack), wanted(current)
	if newWanted && !currentWanted {
		return true
	}
	if !newWanted && currentWanted {
		return false
	}
	return mobCanReplaceItem(stack, current, preferred)
}

// equipItemIfPossible ports Mob.equipItemIfPossible: the piglin equips the
// stack if it is better than what it holds or wears there, maybe dropping
// that, and returns it, or nothing.
func (s *piglinState) equipItemIfPossible(m *Mob, stack item.Stack) item.Stack {
	slot, armour := armourSlot(stack)
	var current item.Stack
	if armour {
		current = s.armor[slot]
	} else {
		current = s.main
	}
	replace := s.canReplaceCurrentItem(stack, current)
	if armour && !replace {
		armour, current = false, s.main
		replace = current.Empty()
	}
	if !replace {
		return item.Stack{}
	}
	guaranteed := s.guaranteedMain
	if armour {
		guaranteed = false
	}
	if !current.Empty() && max(float64(m.Random().NextFloat())-.1, 0) < map[bool]float64{true: 2, false: .085}[guaranteed] {
		m.tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: m.data.Pos}, current))
	}
	toEquip := stack.Grow(1 - stack.Count())
	if armour {
		s.armor[slot] = toEquip
	} else {
		s.main, s.guaranteedMain = toEquip, true
	}
	m.updateState()
	return toEquip
}

// newStopHoldingItemIfNoLongerAdmiring ports StopHoldingItemIfNoLongerAdmiring.
func newStopHoldingItemIfNoLongerAdmiring(s *piglinState) *oneShot {
	return newOneShot([]memoryCondition{{memAdmiringItem, memAbsent}}, func(m *Mob, _ *brain, _ int64) bool {
		if s.off.Empty() {
			return false
		}
		if _, shield := s.off.Item().(item.Shield); shield {
			return false
		}
		piglinStopHoldingOffHandItem(m, s, true)
		return true
	})
}

// itemEntityStackOf sets the stack of an item entity, even one with a
// pickup delay.
func itemEntityStackOf(e world.Entity, stack *item.Stack) bool {
	ent, ok := e.(*Ent)
	if !ok {
		return false
	}
	i, ok := ent.Behaviour().(*ItemBehaviour)
	if !ok {
		return false
	}
	*stack = i.Item()
	return true
}
