package recipe

import (
	"encoding/binary"
	"github.com/dm-vev/adamant/server/internal/sliceutil"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"slices"
	"sort"
	"strings"
	"sync"
)

// recipes is a list of each recipe.
var (
	recipeMu sync.RWMutex

	recipes []Recipe
	// dynamicRecipes is a list of each dynamic recipe.
	dynamicRecipes []DynamicRecipe
	// index maps an input hash to output stacks for each PotionContainerChange and Potion recipe.
	index = make(map[string]map[string]Recipe)
	// reagent maps the item name and an item.Stack.
	reagent = make(map[string]item.Stack)
)

// Recipes returns each recipe in a slice.
func Recipes() []Recipe {
	recipeMu.RLock()
	defer recipeMu.RUnlock()
	return slices.Clone(recipes)
}

// recipeCount returns the number of recipes registered.
func recipeCount() int {
	recipeMu.RLock()
	defer recipeMu.RUnlock()
	return len(recipes)
}

// DynamicRecipes returns each dynamic recipe in a slice.
func DynamicRecipes() []DynamicRecipe {
	recipeMu.RLock()
	defer recipeMu.RUnlock()
	return slices.Clone(dynamicRecipes)
}

// Register registers a new recipe.
func Register(recipe Recipe) {
	recipeMu.Lock()
	defer recipeMu.Unlock()

	recipes = append(recipes, recipe)

	_, ok := recipe.(PotionContainerChange)
	_, okTwo := recipe.(Potion)

	if ok || okTwo {
		// Both potion recipes and container changes name their reagent
		// second, and both make it a brewing reagent.
		if inputs := recipe.Input(); len(inputs) > 1 {
			if stack, isStack := inputs[1].(item.Stack); isStack && !stack.Empty() {
				name, _ := stack.Item().EncodeItem()
				reagent[name] = stack
			}
		}
	}

	if ok || okTwo {
		input := make([]world.Item, len(recipe.Input()))
		for i, stack := range recipe.Input() {
			if s, ok := stack.(item.Stack); ok {
				input[i] = s.Item()
			}
		}
		hash := hashItems(input, !ok)

		block := recipe.Block()
		if index[block] == nil {
			index[block] = make(map[string]Recipe)
		}
		index[block][hash] = recipe
	}
}

// Perform performs the recipe with the given block and inputs and returns the outputs. If the inputs do not map to
// any outputs, false is returned for the second return value.
func Perform(block string, input ...world.Item) (output []item.Stack, ok bool) {
	recipeMu.RLock()
	blockInd, ok := index[block]
	if !ok {
		recipeMu.RUnlock()
		// Block specific index didn't exist.
		return nil, false
	}
	r, ok := blockInd[hashItems(input, true)]
	if !ok {
		r, ok = blockInd[hashItems(input, false)]
		if !ok {
			recipeMu.RUnlock()
			return nil, false
		}
	}
	recipeMu.RUnlock()
	_, containerChange := r.(PotionContainerChange)
	for ind, it := range r.Output() {
		if containerChange && ind < len(input) && input[ind] != nil {
			name, _ := it.Item().EncodeItem()
			_, meta := input[ind].EncodeItem()
			if i, ok := world.ItemByName(name, meta); ok {
				it = item.NewStack(i, it.Count())
			}
		}
		output = append(output, it)
	}
	return output, ok
}

// hashItems hashes the given list of item types and returns it.
func hashItems(items []world.Item, useMeta bool) string {
	items = sliceutil.Filter(items, func(it world.Item) bool {
		return it != nil
	})
	sort.Slice(items, func(i, j int) bool {
		nameOne, metaOne := items[i].EncodeItem()
		nameTwo, metaTwo := items[j].EncodeItem()
		if nameOne == nameTwo {
			return metaOne < metaTwo
		}
		return nameOne < nameTwo
	})

	var b strings.Builder
	for _, it := range items {
		name, meta := it.EncodeItem()
		b.WriteString(name)
		if useMeta {
			var buf [2]byte
			binary.LittleEndian.PutUint16(buf[:], uint16(meta))
			b.Write(buf[:])
		}
	}
	return b.String()
}

// ValidBrewingReagent checks if the world.Item is a brewing reagent.
func ValidBrewingReagent(i world.Item) bool {
	name, _ := i.EncodeItem()
	recipeMu.RLock()
	_, exists := reagent[name]
	recipeMu.RUnlock()
	return exists
}

// RegisterDynamic registers a new dynamic recipe. Dynamic recipes are not sent to the client
// and are validated server-side.
func RegisterDynamic(recipe DynamicRecipe) {
	recipeMu.Lock()
	defer recipeMu.Unlock()
	dynamicRecipes = append(dynamicRecipes, recipe)
}
