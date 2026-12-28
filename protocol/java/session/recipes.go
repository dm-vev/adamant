package session

import (
	"slices"
	"strings"
	"sync"

	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/recipe"
	"github.com/dm-vev/adamant/server/world"
)

var stonecutterRecipesCache sync.Map // map[*javadata.Table]*v777.PlayS2CUpdateRecipesPacket

// stonecutterUpdateRecipesPacket returns a cached PlayS2CUpdateRecipesPacket
// populated with all stonecutter recipes in the same order matchStonecutterRecipe uses.
func stonecutterUpdateRecipesPacket(data *javadata.Table) *v777.PlayS2CUpdateRecipesPacket {
	if data == nil {
		data = javadata.Latest()
	}
	if cached, ok := stonecutterRecipesCache.Load(data); ok {
		return cached.(*v777.PlayS2CUpdateRecipesPacket)
	}
	cutter := recipesForBlock("stonecutter")
	displays := make([]v777.StonecutterRecipeDisplay, 0, len(cutter))
	for _, r := range cutter {
		inputs := r.Input()
		out := r.Output()
		if len(inputs) != 1 || len(out) == 0 {
			continue
		}
		ing, ok := stonecutterIngredient(data, inputs[0])
		if !ok {
			continue
		}
		encoded := encodeItemStack(data, out[0])
		if encoded.Count <= 0 || encoded.ItemID <= 0 {
			continue
		}
		result := v777.SlotDisplay{
			TypeID: v777.SlotDisplayItemStack,
			Stack:  encoded,
		}
		if out[0].Count() == 1 && len(encoded.Patch.Added) == 0 {
			result = v777.SlotDisplay{
				TypeID: v777.SlotDisplayItem,
				ItemID: encoded.ItemID,
			}
		}
		displays = append(displays, v777.StonecutterRecipeDisplay{
			Input:  ing,
			Result: result,
		})
	}
	pk := &v777.PlayS2CUpdateRecipesPacket{
		PropertySets:       buildRecipePropertySets(data),
		StonecutterRecipes: displays,
	}
	if len(cutter) > 0 {
		stonecutterRecipesCache.Store(data, pk)
	}
	return pk
}

func buildRecipePropertySets(data *javadata.Table) []v777.RecipePropertySet {
	sets := []struct {
		key  string
		kind item.CookingKind
	}{
		{"minecraft:campfire_input", item.CampfireCooking},
		{"minecraft:furnace_input", item.Smelting},
		{"minecraft:blast_furnace_input", item.Blasting},
		{"minecraft:smoker_input", item.Smoking},
	}
	byKey := make(map[string]map[int32]struct{}, len(sets)+3)
	items := world.Items()
	for _, s := range sets {
		ids := make(map[int32]struct{})
		for _, it := range items {
			if _, ok := item.CookingRecipeFor(s.kind, it); !ok {
				continue
			}
			if id, _, _, ok := data.ResolveItem(javaItemName(it)); ok && id > 0 {
				ids[id] = struct{}{}
			}
		}
		if len(ids) > 0 {
			byKey[s.key] = ids
		}
	}
	addSmithingPropertySets(data, byKey)
	keys := make([]string, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([]v777.RecipePropertySet, 0, len(keys))
	for _, k := range keys {
		ids := make([]int32, 0, len(byKey[k]))
		for id := range byKey[k] {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		out = append(out, v777.RecipePropertySet{Key: k, Items: ids})
	}
	return out
}

func addSmithingPropertySets(data *javadata.Table, byKey map[string]map[int32]struct{}) {
	smithing := recipesForBlock("smithing_table")
	if len(smithing) == 0 {
		return
	}
	slotKeys := [3]string{
		"minecraft:smithing_base",
		"minecraft:smithing_addition",
		"minecraft:smithing_template",
	}
	for _, r := range smithing {
		inputs := r.Input()
		for i := 0; i < len(inputs) && i < 3; i++ {
			ing, ok := stonecutterIngredient(data, inputs[i])
			if !ok {
				continue
			}
			set := byKey[slotKeys[i]]
			if set == nil {
				set = make(map[int32]struct{})
				byKey[slotKeys[i]] = set
			}
			for _, id := range ing.Items {
				if id > 0 {
					set[id] = struct{}{}
				}
			}
		}
	}
}

func stonecutterIngredient(data *javadata.Table, in recipe.Item) (v777.RecipeIngredient, bool) {
	switch exp := in.(type) {
	case item.Stack:
		if exp.Empty() {
			return v777.RecipeIngredient{}, false
		}
		id, _, _, ok := data.ResolveItem(javaItemName(exp.Item()))
		if !ok || id <= 0 {
			return v777.RecipeIngredient{}, false
		}
		return v777.RecipeIngredient{Items: []int32{id}}, true
	case recipe.ItemTag:
		if exp.Empty() {
			return v777.RecipeIngredient{}, false
		}
		tag := strings.TrimPrefix(exp.Tag(), "minecraft:")
		if ids, ok := data.VanillaTagIDs("item", tag); ok && len(ids) > 0 {
			return v777.RecipeIngredient{Items: ids}, true
		}
		return v777.RecipeIngredient{}, false
	default:
		return v777.RecipeIngredient{}, false
	}
}
