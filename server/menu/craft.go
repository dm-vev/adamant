package menu

import (
	"fmt"
	"math"
	"slices"

	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/recipe"
	"github.com/dm-vev/adamant/server/world"
)

// Craft crafts a shaped, shapeless or user-data shapeless recipe of the
// crafting table times times from the crafting grid of the menu. Each input
// of the recipe takes the first slot of the grid that matches it and holds
// enough for every craft, and the grid must hold nothing else; a locked
// item is no input. A recipe the player has not unlocked is refused while
// limited_crafting is on. The output of a user-data shapeless recipe keeps
// the data of the input it is made of.
func (t *Tx) Craft(craft recipe.Recipe, timesCrafted int) error {
	if err := t.refused(); err != nil {
		return err
	}
	_, shaped := craft.(recipe.Shaped)
	_, shapeless := craft.(recipe.Shapeless)
	_, userDataShapeless := craft.(recipe.UserDataShapeless)
	if !shaped && !shapeless && !userDataShapeless {
		return fmt.Errorf("recipe is not a shaped or shapeless recipe")
	}
	if craft.Block() != "crafting_table" {
		return fmt.Errorf("recipe is not a crafting table recipe")
	}
	if t.recipeLocked(craft) {
		return fmt.Errorf("recipe is locked")
	}

	if timesCrafted < 1 {
		return fmt.Errorf("times crafted must be at least 1")
	}

	offset, size := t.o.Menu.Grid()
	input := make([]item.Stack, size)
	for slot := 0; slot < size; slot++ {
		input[slot], _ = t.o.Inv.UI.Item(offset + slot)
	}
	for _, expected := range craft.Input() {
		if expected.Count() > 0 && timesCrafted > math.MaxInt/expected.Count() {
			return fmt.Errorf("times crafted %v overflows input count %v", timesCrafted, expected.Count())
		}
	}
	type removal struct {
		slot  int
		stack item.Stack
	}
	var (
		consumedInputs []item.Stack
		removals       []removal
	)
	if shapedRecipe, ok := craft.(recipe.Shaped); ok {
		gridW, gridH := gridDims(size)
		matched, slots, err := matchShapedGrid(shapedRecipe, input, gridW, gridH, timesCrafted)
		if err != nil {
			return err
		}
		consumedInputs = matched
		removals = make([]removal, len(slots))
		for i, relSlot := range slots {
			removals[i] = removal{
				slot:  offset + relSlot,
				stack: input[relSlot].Grow(-matched[i].Count()),
			}
		}
	} else {
		var slots []int
		var err error
		consumedInputs, slots, err = matchShapelessGrid(craft, input, size, userDataShapeless, timesCrafted)
		if err != nil {
			return err
		}
		removals = make([]removal, len(slots))
		for i, relSlot := range slots {
			removals[i] = removal{
				slot:  offset + relSlot,
				stack: input[relSlot].Grow(-consumedInputs[i].Count()),
			}
		}
	}
	for _, o := range craft.Output() {
		if o.Count() > 0 && timesCrafted > math.MaxInt/o.Count() {
			return fmt.Errorf("output count overflows int")
		}
	}
	output, err := craftingResults(craft, consumedInputs, timesCrafted, t.o.Tx.World().BlockRegistry())
	if err != nil {
		return err
	}
	for _, removal := range removals {
		if err := t.set(t.named(Slot{Inv: t.o.Inv.UI, Index: removal.slot}, RoleCraftingGrid), removal.stack); err != nil {
			return err
		}
	}
	return t.createResults(output...)
}

func matchShapelessGrid(craft recipe.Recipe, input []item.Stack, size int, userDataShapeless bool, timesCrafted int) ([]item.Stack, []int, error) {
	if !recipeFitsGrid(craft, size) {
		return nil, nil, fmt.Errorf("recipe does not fit in crafting grid")
	}
	consumed := make([]bool, size)
	consumedInputs := make([]item.Stack, 0, len(craft.Input()))
	slots := make([]int, 0, len(craft.Input()))
	for _, expected := range craft.Input() {
		var (
			processed bool
			lockedErr error
		)
		for rel := 0; rel < size; rel++ {
			if consumed[rel] {
				continue
			}
			has := input[rel]
			if has.Empty() != expected.Empty() || has.Count() < expected.Count()*timesCrafted {
				continue
			}
			if !matchingCraftingStacks(has, expected, userDataShapeless) {
				continue
			}
			if err := ensureUnlockedForCrafting(has); err != nil {
				lockedErr = err
				continue
			}
			processed, consumed[rel] = true, true
			remove := expected.Count() * timesCrafted
			consumedInputs = append(consumedInputs, has.Grow(remove-has.Count()))
			slots = append(slots, rel)
			break
		}
		if !processed {
			if lockedErr != nil {
				return nil, nil, lockedErr
			}
			return nil, nil, fmt.Errorf("could not consume expected item: %v", expected)
		}
	}
	for slot, stack := range input {
		if !stack.Empty() && !consumed[slot] {
			return nil, nil, fmt.Errorf("crafting grid contains unexpected item: %v", stack)
		}
	}
	return consumedInputs, slots, nil
}

// CraftDynamic crafts the dynamic recipe of the crafting table that
// matches the crafting grid of the menu, at most times times: as many as the
// smallest stack of the grid allows. Every stack of the grid is an input.
func (t *Tx) CraftDynamic(timesCrafted int) error {
	if err := t.refused(); err != nil {
		return err
	}
	if timesCrafted < 1 {
		return fmt.Errorf("times crafted must be at least 1")
	}

	offset, size := t.o.Menu.Grid()

	// Collect all items from the crafting grid
	input := make([]recipe.Item, size)
	for i := 0; i < size; i++ {
		slot := offset + i
		it, _ := t.o.Inv.UI.Item(slot)
		if it.Empty() {
			input[i] = item.Stack{}
		} else {
			input[i] = it
		}
	}

	// Try to match with any dynamic recipe
	for _, dynamicRecipe := range recipe.DynamicRecipes() {
		if dynamicRecipe.Block() != "crafting_table" {
			continue
		}

		output, ok := dynamicRecipe.Match(input)
		if !ok {
			continue
		}

		// Found a matching dynamic recipe! Now validate ingredient counts and consume the items
		// For dynamic recipes, we consume all non-empty slots, but we need to ensure each slot
		// has enough items to craft timesCrafted times.
		minStackCount := math.MaxInt
		for i := 0; i < size; i++ {
			slot := offset + i
			it, _ := t.o.Inv.UI.Item(slot)
			if !it.Empty() {
				if err := ensureUnlockedForCrafting(it); err != nil {
					return err
				}
				if it.Count() < minStackCount {
					minStackCount = it.Count()
				}
			}
		}

		// Cap timesCrafted to the minimum available stack count to prevent item duplication
		if minStackCount < timesCrafted {
			timesCrafted = minStackCount
		}

		// Now consume the validated amount from each non-empty slot
		for i := 0; i < size; i++ {
			slot := offset + i
			it, _ := t.o.Inv.UI.Item(slot)
			if !it.Empty() {
				// Consume one item from this slot per craft
				st := it.Grow(-1 * timesCrafted)
				_ = t.set(t.named(Slot{Inv: t.o.Inv.UI, Index: slot}, RoleCraftingGrid), st)
			}
		}

		return t.createResults(repeatStacks(output, timesCrafted)...)
	}

	return fmt.Errorf("no matching recipe found for crafting grid")
}

// recipeLocked ports RecipeCraftingHolder.setRecipeUsed: with
// limited_crafting on, a player crafts a crafting recipe only once it is
// unlocked. Special recipes, which Bedrock serves as multi and dynamic
// recipes, are never locked.
func (t *Tx) recipeLocked(r recipe.Recipe) bool {
	if t.o.Tx == nil || !t.o.Tx.World().GameRuleBool("limited_crafting") {
		return false
	}
	unlocked := t.o.Owner.UnlockedRecipeIDs()
	for _, id := range recipe.RecipeIDs(r) {
		if slices.Contains(unlocked, id) {
			return false
		}
	}
	return true
}

// gridDims returns the width and height of a crafting grid with size slots.
func gridDims(size int) (width, height int) {
	if size == gridSizeLarge {
		return 3, 3
	}
	return 2, 2
}

// recipeFitsGrid reports whether craft fits within a crafting grid of size slots.
func recipeFitsGrid(craft recipe.Recipe, size int) bool {
	gridW, gridH := gridDims(size)
	if shaped, ok := craft.(recipe.Shaped); ok {
		shape := shaped.Shape()
		w, h := shape.Width(), shape.Height()
		if w <= 0 || h <= 0 || w*h != len(shaped.Input()) {
			return false
		}
		return w <= gridW && h <= gridH
	}
	nonEmpty := 0
	for _, in := range craft.Input() {
		if !in.Empty() {
			nonEmpty++
		}
	}
	return nonEmpty <= size
}

// matchShapedGrid checks whether input matches shaped at any valid offset and
// horizontal mirror orientation within a gridW x gridH grid.
func matchShapedGrid(shaped recipe.Shaped, input []item.Stack, gridW, gridH, timesCrafted int) (consumed []item.Stack, slots []int, err error) {
	shape := shaped.Shape()
	rw, rh := shape.Width(), shape.Height()
	if rw <= 0 || rh <= 0 || rw*rh != len(shaped.Input()) {
		return nil, nil, fmt.Errorf("invalid shaped recipe dimensions %dx%d", rw, rh)
	}
	if rw > gridW || rh > gridH {
		return nil, nil, fmt.Errorf("shaped recipe %dx%d does not fit in %dx%d crafting grid", rw, rh, gridW, gridH)
	}
	recipeInputs := shaped.Input()
	var lockedErr error
	for oy := 0; oy <= gridH-rh; oy++ {
		for ox := 0; ox <= gridW-rw; ox++ {
			for _, mirror := range []bool{false, true} {
				ok, curLocked := tryMatchShapedAt(recipeInputs, rw, rh, input, gridW, gridH, ox, oy, mirror, timesCrafted)
				if ok {
					slots = make([]int, 0, len(recipeInputs))
					consumed = make([]item.Stack, 0, len(recipeInputs))
					for ry := 0; ry < rh; ry++ {
						for rx := 0; rx < rw; rx++ {
							gx := ox + rx
							if mirror {
								gx = ox + (rw - 1 - rx)
							}
							expected := recipeInputs[ry*rw+rx]
							if expected.Empty() {
								continue
							}
							slot := (oy+ry)*gridW + gx
							has := input[slot]
							remove := expected.Count() * timesCrafted
							slots = append(slots, slot)
							consumed = append(consumed, has.Grow(remove-has.Count()))
						}
					}
					return consumed, slots, nil
				}
				if curLocked != nil {
					lockedErr = curLocked
				}
			}
		}
	}
	if lockedErr != nil {
		return nil, nil, lockedErr
	}
	return nil, nil, fmt.Errorf("crafting grid does not match shaped recipe")
}

func tryMatchShapedAt(recipeInputs []recipe.Item, rw, rh int, input []item.Stack, gridW, gridH, ox, oy int, mirror bool, timesCrafted int) (bool, error) {
	var lockedErr error
	for gy := 0; gy < gridH; gy++ {
		for gx := 0; gx < gridW; gx++ {
			slot := gy*gridW + gx
			has := input[slot]
			if gx < ox || gx >= ox+rw || gy < oy || gy >= oy+rh {
				if !has.Empty() {
					return false, nil
				}
				continue
			}
			rx := gx - ox
			if mirror {
				rx = rw - 1 - rx
			}
			ry := gy - oy
			expected := recipeInputs[ry*rw+rx]
			if has.Empty() != expected.Empty() {
				return false, nil
			}
			if expected.Empty() {
				continue
			}
			if has.Count() < expected.Count()*timesCrafted {
				return false, nil
			}
			if !matchingCraftingStacks(has, expected, false) {
				return false, nil
			}
			if err := ensureUnlockedForCrafting(has); err != nil {
				lockedErr = err
				return false, lockedErr
			}
		}
	}
	return true, nil
}

// matchingStacks returns true if the two stacks are the same in a crafting scenario.
func matchingStacks(has, expected recipe.Item) bool {
	if s, ok := has.(item.Stack); ok && s.Empty() {
		// The stack of an empty slot has no item to name: it matches the
		// blank of a shaped recipe only.
		return expected.Empty()
	}
	switch expected := expected.(type) {
	case item.Stack:
		switch has := has.(type) {
		case recipe.ItemTag:
			name, _ := expected.Item().EncodeItem()
			return has.Contains(name)
		case item.Stack:
			_, variants := expected.Value("variants")
			if !variants {
				return has.Comparable(expected)
			}
			nameOne, _ := has.Item().EncodeItem()
			nameTwo, _ := expected.Item().EncodeItem()
			return nameOne == nameTwo
		}
		// Unknown recipe item type: treat as a mismatch to avoid panicking on unexpected data.
		return false
	case recipe.ItemTag:
		switch has := has.(type) {
		case item.Stack:
			name, _ := has.Item().EncodeItem()
			return expected.Contains(name)
		case recipe.ItemTag:
			return has.Tag() == expected.Tag()
		}
		// Unknown recipe item type: treat as a mismatch to avoid panicking on unexpected data.
		return false
	default:
		// Unknown recipe item type: treat as a mismatch to avoid panicking on unexpected data.
		return false
	}
}

// matchingCraftingStacks is matchingStacks, but for an input of a recipe
// that keeps user data, which matches a stack of the same item whatever
// its data.
func matchingCraftingStacks(has, expected recipe.Item, preserveUserData bool) bool {
	if !preserveUserData {
		return matchingStacks(has, expected)
	}
	hasStack, hasOK := has.(item.Stack)
	expectedStack, expectedOK := expected.(item.Stack)
	if !hasOK || !expectedOK {
		return matchingStacks(has, expected)
	}
	name, meta := hasStack.Item().EncodeItem()
	expectedName, expectedMeta := expectedStack.Item().EncodeItem()
	if _, variants := expectedStack.Value("variants"); variants {
		return name == expectedName
	}
	return name == expectedName && meta == expectedMeta
}

// craftingResults returns the results of crafting craft timesCrafted times
// of the inputs consumed. The output of a user-data shapeless recipe is
// decoded, with br, of the NBT of the input it is made of, one result for
// each such input.
func craftingResults(craft recipe.Recipe, consumed []item.Stack, timesCrafted int, br world.BlockRegistry) ([]item.Stack, error) {
	if _, ok := craft.(recipe.UserDataShapeless); !ok {
		return repeatStacks(craft.Output(), timesCrafted), nil
	}
	if len(craft.Output()) != 1 {
		return nil, fmt.Errorf("user-data shapeless recipe must have exactly one output")
	}
	output := craft.Output()[0]
	outputNBT, ok := output.Item().(world.NBTer)
	if !ok {
		return nil, fmt.Errorf("user-data shapeless recipe output %T cannot retain user data", output.Item())
	}

	results := make([]item.Stack, 0, timesCrafted)
	crafted := 0
	for _, expected := range craft.Input() {
		expectedStack, ok := expected.(item.Stack)
		if !ok || expectedStack.Count() < 1 {
			continue
		}
		if _, ok := expectedStack.Item().(world.NBTer); !ok {
			continue
		}
		for _, source := range consumed {
			if !matchingCraftingStacks(source, expected, true) || source.Count()%expectedStack.Count() != 0 {
				continue
			}
			sourceNBT, ok := source.Item().(world.NBTer)
			if !ok {
				continue
			}
			n := source.Count() / expectedStack.Count()
			decoded, ok := world.DecodeNBT(outputNBT, sourceNBT.EncodeNBT(), br).(world.Item)
			if !ok {
				return nil, fmt.Errorf("user-data shapeless recipe output %T decoded to a non-item", output.Item())
			}
			results = append(results, source.WithItem(decoded).Grow(output.Count()*n-source.Count()))
			crafted += n
		}
	}
	if crafted != timesCrafted {
		return nil, fmt.Errorf("user-data shapeless recipe retained data for %v crafts, want %v", crafted, timesCrafted)
	}
	return results, nil
}

// repeatStacks multiplies the count of all item stacks provided by the number of repetitions provided. Item
// stacks where the new count would exceed the item's max count are split into multiple item stacks.
func repeatStacks(items []item.Stack, repetitions int) []item.Stack {
	if repetitions < 1 {
		return nil
	}
	output := make([]item.Stack, 0, len(items))
	for _, o := range items {
		count, maxCount := o.Count(), o.MaxCount()
		if count <= 0 || maxCount <= 0 || repetitions > math.MaxInt/count {
			continue
		}
		total := count * repetitions

		stacks := int(math.Ceil(float64(total) / float64(maxCount)))
		for i := 0; i < stacks; i++ {
			inc := min(total, maxCount)
			total -= inc

			output = append(output, o.Grow(inc-count))
		}
	}
	return output
}

// grow returns i with count more items.
func grow(i recipe.Item, count int) recipe.Item {
	switch i := i.(type) {
	case item.Stack:
		return i.Grow(count)
	case recipe.ItemTag:
		return recipe.NewItemTag(i.Tag(), i.Count()+count)
	}
	// TODO: Support growing custom recipe item types if they are ever introduced.
	return i
}
