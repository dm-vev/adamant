package recipe_test

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/potion"
	"github.com/dm-vev/adamant/server/item/recipe"
	"github.com/dm-vev/adamant/server/world"
)

func TestDeepFreezeBrewingAndRecipes(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	registerVanilla()

	out, ok := recipe.Perform("brewing_stand", item.Potion{Type: potion.Awkward()}, item.IceBall{})
	if !ok || len(out) != 1 || out[0].Item() != (item.Potion{Type: potion.Freezing()}) {
		t.Fatalf("awkward potion + ice_ball = %v (%v), want Freezing potion", out, ok)
	}
	out, ok = recipe.Perform("brewing_stand", item.Potion{Type: potion.Freezing()}, block.RedstoneWire{})
	if !ok || len(out) != 1 || out[0].Item() != (item.Potion{Type: potion.LongFreezing()}) {
		t.Fatalf("freezing potion + redstone = %v (%v), want LongFreezing potion", out, ok)
	}

	wantOutputs := map[string]bool{
		"minecraft:calcite_pillar":          false,
		"minecraft:polished_calcite":        false,
		"minecraft:polished_calcite_bricks": false,
		"minecraft:packed_ice_bricks":       false,
		"minecraft:chiseled_packed_ice":     false,
		"minecraft:snow_bricks":             false,
		"minecraft:calcite_slab":            false,
		"minecraft:calcite_stairs":          false,
		"minecraft:calcite_wall":            false,
	}
	for _, r := range recipe.Recipes() {
		for _, o := range r.Output() {
			name, _ := o.Item().EncodeItem()
			if _, tracked := wantOutputs[name]; tracked {
				wantOutputs[name] = true
			}
		}
	}
	for name, found := range wantOutputs {
		if !found {
			t.Errorf("missing registered recipe producing %s", name)
		}
	}
}
