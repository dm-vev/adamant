package menu

import (
	"fmt"
	"math"
	"math/rand/v2"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
)

// Repair takes the result of the anvil of the menu: the input repaired with
// the material, a unit of it for each quarter of its durability, or with a
// second item of its kind, the enchantments of the material merged onto it,
// and the input renamed to *name if name is not nil. It costs the levels
// of the work and those the input and material were worked before, at most
// 39 for a rename alone and less than 40 outside creative. Outside
// creative, the anvil may wear down a state (12%), which happens last.
func (t *Tx) Repair(name *string) (err error) {
	if err := t.refused(); err != nil {
		return err
	}
	// First check if there actually is an anvil opened.
	m := t.o.Menu
	if m == nil {
		return fmt.Errorf("no anvil container opened")
	}
	tx := t.o.Tx

	pos := m.Pos()
	// Re-read inside applyAnvilOutcome so deferred wear skips missing blocks.
	if _, ok := tx.Block(pos).(block.Anvil); !ok {
		return fmt.Errorf("no anvil container opened")
	}
	hasRename := name != nil

	input, _ := t.Item(Slot{Inv: t.o.Inv.UI, Index: UIAnvilInput})
	if err := ensureUnlockedForAnvil(input); err != nil {
		return err
	}
	if input.Empty() {
		return fmt.Errorf("no item in input input slot")
	}
	material, _ := t.Item(Slot{Inv: t.o.Inv.UI, Index: UIAnvilMaterial})
	if !material.Empty() {
		if err := ensureUnlockedForAnvil(material); err != nil {
			return err
		}
	}
	result := input
	co := t.o.Owner
	c := co.GameMode().CreativeInventory()

	// The sum of the input's anvil cost as well as the material's anvil cost.
	anvilCost := input.AnvilCost()
	if !material.Empty() {
		if anvilCost > math.MaxInt-material.AnvilCost() {
			anvilCost = math.MaxInt
		} else {
			anvilCost += material.AnvilCost()
		}
	}

	// The material input may be empty (if the player is only renaming, for example).
	var actionCost, renameCost, repairCount int
	if !material.Empty() {
		result, actionCost, repairCount, err = combineAnvilItems(input, material, c)
		if err != nil {
			return err
		}
	}

	// If we have a filter string, then the client is intending to rename the item.
	if hasRename {
		if !item.ValidText(*name, item.MaxCustomNameLength) {
			return fmt.Errorf("item name must be UTF-8 of at most %d characters", item.MaxCustomNameLength)
		}
		renameCost = 1
		actionCost += renameCost
		result = result.WithCustomName(*name)
	}

	// Calculate the total cost. (action cost + anvil cost)
	cost := saturatingAdd(actionCost, anvilCost)
	if actionCost <= 0 || cost <= 0 {
		return fmt.Errorf("no action was taken")
	}

	// If our only action was renaming, the cost should never exceed 40.
	if renameCost == actionCost && renameCost > 0 && cost >= 40 {
		cost = 39
	}

	// We can bypass the "impossible cost" limit if we're in creative mode.
	if cost >= 40 && !c {
		return fmt.Errorf("impossible cost")
	}

	// Ensure we have enough levels (or if we're in creative mode, ignore the cost) to perform the action.
	if !c && co.ExperienceLevel()-t.pendingLevelCost < cost {
		return fmt.Errorf("not enough experience")
	}

	// If we had a result item, we need to calculate the new anvil cost and update it on the item.
	if !result.Empty() {
		updatedAnvilCost := result.AnvilCost()
		if !material.Empty() && updatedAnvilCost < material.AnvilCost() {
			updatedAnvilCost = material.AnvilCost()
		}
		if renameCost != actionCost || renameCost == 0 {
			if updatedAnvilCost > (math.MaxInt-1)/2 {
				updatedAnvilCost = math.MaxInt
			} else {
				updatedAnvilCost = updatedAnvilCost*2 + 1
			}
		}
		result = result.WithAnvilCost(updatedAnvilCost)
	}

	if err := t.set(t.named(Slot{Inv: t.o.Inv.UI, Index: UIAnvilInput}, RoleAnvilInput), item.Stack{}); err != nil {
		return err
	}
	if repairCount > 0 {
		material = material.Grow(-repairCount)
	} else if !material.Empty() {
		material = material.Grow(-1)
	}
	if err := t.set(t.named(Slot{Inv: t.o.Inv.UI, Index: UIAnvilMaterial}, RoleAnvilMaterial), material); err != nil {
		return err
	}
	if err := t.createResults(result); err != nil {
		return err
	}
	if !c {
		t.pendingLevelCost += cost
	}
	// If we're not in creative mode, we have a 12% chance of the anvil degrading down one state.
	// Defer XP deduction, sounds and anvil damage until Commit so rollback loses nothing.
	shouldBreak := !c && rand.Float64() < 0.12
	t.deferCommit(func() {
		applyAnvilOutcome(tx, co, pos, cost, c, shouldBreak)
	})
	return nil
}

func saturatingAdd(a, b int) int {
	if b > 0 && a > math.MaxInt-b {
		return math.MaxInt
	}
	return a + b
}

func applyAnvilOutcome(tx *world.Tx, co Owner, pos cube.Pos, cost int, creative, shouldBreak bool) {
	if !creative {
		co.SetExperienceLevel(max(0, co.ExperienceLevel()-cost))
	}
	if !shouldBreak {
		tx.PlaySound(pos.Vec3Centre(), sound.AnvilUse{})
		return
	}
	anvil, ok := tx.Block(pos).(block.Anvil)
	if !ok {
		return
	}
	damaged := anvil.Break()
	if _, ok := damaged.(block.Air); ok {
		tx.PlaySound(pos.Vec3Centre(), sound.AnvilBreak{})
	} else {
		tx.PlaySound(pos.Vec3Centre(), sound.AnvilUse{})
	}
	tx.SetBlock(pos, damaged, nil)
}

// combineAnvilItems combines input with a non-empty material stack in an anvil
// and returns the resulting stack, action cost, and consumed material count.
func combineAnvilItems(input, material item.Stack, creative bool) (item.Stack, int, int, error) {
	if input.Count() > 1 {
		return item.Stack{}, 0, 0, fmt.Errorf("cannot combine stacked items")
	}
	// First check if we are trying to repair the item with a material.
	if repairable, ok := input.Item().(item.Repairable); ok && repairable.RepairableBy(material) {
		return repairItemWithMaterial(input, material, input)
	}
	_, book := material.Item().(item.EnchantedBook)
	_, durable := input.Item().(item.Durable)

	// Ensure that the input item is repairable, or the material item is an enchanted book. If not, this is an
	// invalid scenario, and we should return an error.
	enchantedBook := book && len(material.Enchantments()) > 0
	inName, inMeta := input.Item().EncodeItem()
	matName, matMeta := material.Item().EncodeItem()
	if !enchantedBook && (inName != matName || inMeta != matMeta || !durable) {
		return item.Stack{}, 0, 0, fmt.Errorf("input item is not repairable/same type or material item is not an enchanted book")
	}

	result := input
	var actionCost int
	// If the material is another durable item, we just need to increase the durability of the result by the
	// material's durability at 12%.
	if durable && !enchantedBook {
		result, actionCost = repairItemWithDurable(input, material, result)
	}

	repaired := actionCost > 0

	// Merge enchantments on the material item onto the result item.
	var hasCompatible, hasIncompatible bool
	result, hasCompatible, hasIncompatible, actionCost = mergeEnchantments(input, material, result, actionCost, enchantedBook, creative)

	// If the item wasn't repaired and only incompatible enchantments were present, reject the combination.
	if !repaired && hasIncompatible && !hasCompatible {
		return item.Stack{}, 0, 0, fmt.Errorf("no compatible enchantments but have incompatible ones")
	}
	if actionCost <= 0 {
		return item.Stack{}, 0, 0, fmt.Errorf("no action was taken")
	}
	return result, actionCost, 0, nil
}

// repairItemWithMaterial is a helper function that repairs an item stack with a given material stack. It returns the new item
// stack, the cost, and the repaired items count.
func repairItemWithMaterial(input item.Stack, material item.Stack, result item.Stack) (item.Stack, int, int, error) {
	// Calculate the durability delta using the maximum durability and the current durability.
	delta := min(input.MaxDurability()-input.Durability(), input.MaxDurability()/4)
	if delta <= 0 {
		return item.Stack{}, 0, 0, fmt.Errorf("input item is already fully repaired")
	}

	// While the durability delta is more than zero and the repaired count is under the material count, increase
	// the durability of the result by the durability delta.
	var cost, count int
	for ; delta > 0 && count < material.Count(); count, delta = count+1, min(result.MaxDurability()-result.Durability(), result.MaxDurability()/4) {
		result = result.WithDurability(result.Durability() + delta)
		cost++
	}
	return result, cost, count, nil
}

// repairItemWithDurable is a helper function that repairs an item with another durable item stack.
func repairItemWithDurable(input item.Stack, durable item.Stack, result item.Stack) (item.Stack, int) {
	durability := input.Durability() + durable.Durability() + input.MaxDurability()*12/100
	if durability > input.MaxDurability() {
		durability = input.MaxDurability()
	}

	// Ensure the durability is higher than the input's current durability.
	var cost int
	if durability > input.Durability() {
		result = result.WithDurability(durability)
		cost += 2
	}
	return result, cost
}

// mergeEnchantments merges the enchantments of the material item stack onto the result item stack and returns the result
// item stack, booleans indicating whether the enchantments had any compatible or incompatible enchantments, and the cost.
// In creative, an enchantment goes on any input, as AnvilMenu.createResult
// takes any enchantment from a player with infinite materials.
func mergeEnchantments(input item.Stack, material item.Stack, result item.Stack, cost int, enchantedBook, creative bool) (item.Stack, bool, bool, int) {
	var hasCompatible, hasIncompatible bool
	for _, enchant := range material.Enchantments() {
		// First ensure that the enchantment type is compatible with the input item.
		enchantType := enchant.Type()
		compatible := creative || enchantType.CompatibleWithItem(input.Item())
		if _, ok := input.Item().(item.EnchantedBook); ok {
			compatible = true
		}
		if !compatible {
			hasIncompatible = true
			continue
		}

		// Then ensure that each input enchantment is compatible with this material enchantment. If one is not compatible,
		// increase the cost by one.
		for _, otherEnchant := range input.Enchantments() {
			if otherType := otherEnchant.Type(); enchantType != otherType && (!enchantType.CompatibleWithEnchantment(otherType) || !otherType.CompatibleWithEnchantment(enchantType)) {
				compatible = false
				cost++
			}
		}

		// Skip the enchantment if it isn't compatible with enchantments on the input item.
		if !compatible {
			hasIncompatible = true
			continue
		}

		resultLevel := enchant.Level()
		levelCost := resultLevel

		// Check if we have an enchantment of the same type on the input item.
		if existingEnchant, ok := input.Enchantment(enchantType); ok {
			if existingEnchant.Level() > resultLevel || (existingEnchant.Level() == resultLevel && resultLevel == enchantType.MaxLevel()) {
				// The result level is either lower than the existing enchantment's level or is higher than the maximum
				// level, so skip this enchantment.
				hasIncompatible = true
				continue
			} else if existingEnchant.Level() == resultLevel {
				// If the input level is equal to the material level, increase the result level by one.
				resultLevel++
			}
			// Update the level cost. (result level - existing level)
			levelCost = resultLevel - existingEnchant.Level()
		}
		hasCompatible = true

		// Now calculate the rarity cost. This is just the application cost of the rarity, however if the
		// material is an enchanted book, then the rarity cost gets halved. If the new rarity cost is under one,
		// it is set to one.
		rarityCost := enchantType.Rarity().Cost()
		if enchantedBook {
			rarityCost = max(1, rarityCost/2)
		}

		// Update the result item with the new enchantment.
		result = withEnchantment(result, item.NewEnchantment(enchantType, resultLevel))

		// Update the cost appropriately.
		cost += rarityCost * levelCost
		if input.Count() > 1 {
			cost = 40
		}
	}
	return result, hasCompatible, hasIncompatible, cost
}

// withEnchantment returns s with e, as Stack.WithEnchantments does, except
// that it keeps e on an item e does not go on, which an anvil in creative
// allows. s still refuses e beside an enchantment exclusive with it.
func withEnchantment(s item.Stack, e item.Enchantment) item.Stack {
	if _, book := s.Item().(item.EnchantedBook); book || e.Type().CompatibleWithItem(s.Item()) {
		return s.WithEnchantments(e)
	}
	for _, other := range s.Enchantments() {
		if o := other.Type(); o != e.Type() && (!o.CompatibleWithEnchantment(e.Type()) || !e.Type().CompatibleWithEnchantment(o)) {
			return s
		}
	}
	return s.WithForcedEnchantments(e)
}

// ensureUnlockedForAnvil refuses a stack locked in the inventory or in its
// slot as an input of the anvil.
func ensureUnlockedForAnvil(stack item.Stack) error {
	if !stack.Locked() {
		return nil
	}
	return fmt.Errorf("item is locked and cannot be renamed or combined in an anvil")
}
