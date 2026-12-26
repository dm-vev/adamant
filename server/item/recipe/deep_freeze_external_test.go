package recipe_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/potion"
	"github.com/dm-vev/adamant/server/item/recipe"
	"github.com/dm-vev/adamant/server/world"
)

func recipeKey(r recipe.Recipe) string {
	var b strings.Builder
	kind := fmt.Sprintf("%T", r)
	b.WriteString(kind)
	b.WriteByte('|')
	b.WriteString(r.Block())
	switch v := r.(type) {
	case recipe.Multi:
		fmt.Fprintf(&b, "|%s", v.UUID())
	case recipe.Shaped:
		fmt.Fprintf(&b, "|%dx%d", v.Shape().Width(), v.Shape().Height())
	}
	b.WriteString("|in:")
	for i, in := range r.Input() {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(recipeItemKey(in))
	}
	b.WriteString("|out:")
	for i, out := range r.Output() {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(recipeItemKey(out))
	}
	return b.String()
}

func recipeItemKey(it recipe.Item) string {
	if it == nil || it.Empty() {
		return ""
	}
	switch v := it.(type) {
	case item.Stack:
		name, meta := v.Item().EncodeItem()
		if _, variants := v.Value("variants"); variants {
			return fmt.Sprintf("%d %s:*", v.Count(), name)
		}
		return fmt.Sprintf("%d %s:%d", v.Count(), name, meta)
	case recipe.ItemTag:
		return fmt.Sprintf("%d #%s", v.Count(), v.Tag())
	default:
		return fmt.Sprintf("%d %T", v.Count(), v)
	}
}

func isCheckedForDuplicates(r recipe.Recipe) bool {
	if r.Block() == "stonecutter" {
		return true
	}
	switch r.(type) {
	case recipe.Potion, recipe.PotionContainerChange:
		return true
	}
	for _, out := range r.Output() {
		name, meta := out.Item().EncodeItem()
		if name == "minecraft:arrow" && meta >= 47 && meta <= 49 {
			return true
		}
		if strings.Contains(name, "calcite") || strings.Contains(name, "packed_ice_brick") || name == "minecraft:chiseled_packed_ice" || strings.Contains(name, "snow_brick") {
			return true
		}
	}
	return false
}

func TestDeepFreezeBrewingAndRecipes(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	registerVanilla()

	// All 6 Deep Freeze potion brewing recipes.
	brewCases := []struct {
		name    string
		in      world.Item
		reagent world.Item
		want    world.Item
	}{
		{"potion awkward+ice_ball", item.Potion{Type: potion.Awkward()}, item.IceBall{}, item.Potion{Type: potion.Freezing()}},
		{"potion freezing+redstone", item.Potion{Type: potion.Freezing()}, block.RedstoneWire{}, item.Potion{Type: potion.LongFreezing()}},
		{"splash awkward+ice_ball", item.SplashPotion{Type: potion.Awkward()}, item.IceBall{}, item.SplashPotion{Type: potion.Freezing()}},
		{"splash freezing+redstone", item.SplashPotion{Type: potion.Freezing()}, block.RedstoneWire{}, item.SplashPotion{Type: potion.LongFreezing()}},
		{"lingering awkward+ice_ball", item.LingeringPotion{Type: potion.Awkward()}, item.IceBall{}, item.LingeringPotion{Type: potion.Freezing()}},
		{"lingering freezing+redstone", item.LingeringPotion{Type: potion.Freezing()}, block.RedstoneWire{}, item.LingeringPotion{Type: potion.LongFreezing()}},
		// Container changes with gunpowder and dragon's breath.
		{"potion freezing+gunpowder", item.Potion{Type: potion.Freezing()}, item.Gunpowder{}, item.SplashPotion{Type: potion.Freezing()}},
		{"potion long_freezing+gunpowder", item.Potion{Type: potion.LongFreezing()}, item.Gunpowder{}, item.SplashPotion{Type: potion.LongFreezing()}},
		{"splash freezing+dragon_breath", item.SplashPotion{Type: potion.Freezing()}, item.DragonBreath{}, item.LingeringPotion{Type: potion.Freezing()}},
		{"splash long_freezing+dragon_breath", item.SplashPotion{Type: potion.LongFreezing()}, item.DragonBreath{}, item.LingeringPotion{Type: potion.LongFreezing()}},
	}
	for _, tc := range brewCases {
		out, ok := recipe.Perform("brewing_stand", tc.in, tc.reagent)
		if !ok || len(out) != 1 || out[0].Item() != tc.want {
			t.Errorf("%s: Perform = %v (%v), want %T(%+v)", tc.name, out, ok, tc.want, tc.want)
		}
	}

	// Music disc tag includes Flurry.
	if !recipe.NewItemTag("minecraft:music_disc", 1).Contains("minecraft:music_disc_flurry") {
		t.Errorf("minecraft:music_disc tag missing minecraft:music_disc_flurry")
	}

	all := recipe.Recipes()

	// Check tipped arrow recipes for Infestation (47, from vanilla only — no duplicate), Freezing (48), Long Freezing (49).
	arrowCounts := map[int16]int{}
	for _, r := range all {
		s, ok := r.(recipe.Shaped)
		if !ok || s.Block() != "crafting_table" || s.Shape().Width() != 3 || s.Shape().Height() != 3 {
			continue
		}
		outputs := s.Output()
		if len(outputs) != 1 {
			continue
		}
		name, meta := outputs[0].Item().EncodeItem()
		if name != "minecraft:arrow" || meta < 47 || meta > 49 {
			continue
		}
		if outputs[0].Count() != 8 {
			t.Errorf("arrow meta %d output count = %d, want 8", meta, outputs[0].Count())
		}
		inputs := s.Input()
		if len(inputs) != 9 {
			t.Errorf("arrow meta %d input len = %d, want 9", meta, len(inputs))
			continue
		}
		for i, in := range inputs {
			st, ok := in.(item.Stack)
			if !ok {
				t.Errorf("arrow meta %d slot %d = %T, want item.Stack", meta, i, in)
				continue
			}
			inName, inMeta := st.Item().EncodeItem()
			if i == 4 {
				wantPotionMeta := meta - 1
				if inName != "minecraft:lingering_potion" || inMeta != wantPotionMeta || st.Count() != 1 {
					t.Errorf("arrow meta %d center slot = %d %s:%d, want 1 minecraft:lingering_potion:%d", meta, st.Count(), inName, inMeta, wantPotionMeta)
				}
			} else if inName != "minecraft:arrow" || inMeta != 0 || st.Count() != 1 {
				t.Errorf("arrow meta %d slot %d = %d %s:%d, want 1 minecraft:arrow:0", meta, i, st.Count(), inName, inMeta)
			}
		}
		arrowCounts[meta]++
	}
	for _, meta := range []int16{47, 48, 49} {
		if got := arrowCounts[meta]; got != 1 {
			t.Errorf("minecraft:arrow meta %d recipe count = %d, want 1", meta, got)
		}
	}

	// Check exact registration counts and absence of duplicates for all Potion,
	// PotionContainerChange, stonecutter, and Deep Freeze / tipped arrow (47-49) recipes.
	registered := make(map[string]int, len(all))
	var duplicates []string
	for _, r := range all {
		k := recipeKey(r)
		registered[k]++
		if registered[k] == 2 && isCheckedForDuplicates(r) {
			duplicates = append(duplicates, k)
		}
	}
	if len(duplicates) > 0 {
		t.Errorf("found %d duplicate registered recipes:\n%s", len(duplicates), strings.Join(duplicates, "\n"))
	}

	// Verify exact registration count == 1 for all 6 Deep Freeze potion recipes.
	for _, p := range []struct {
		name   string
		inMeta int16
		reag   string
		out    int16
	}{
		{"minecraft:potion", 4, "minecraft:ice_ball", 47},
		{"minecraft:potion", 47, "minecraft:redstone", 48},
		{"minecraft:splash_potion", 4, "minecraft:ice_ball", 47},
		{"minecraft:splash_potion", 47, "minecraft:redstone", 48},
		{"minecraft:lingering_potion", 4, "minecraft:ice_ball", 47},
		{"minecraft:lingering_potion", 47, "minecraft:redstone", 48},
	} {
		key := fmt.Sprintf("recipe.Potion|brewing_stand|in:1 %s:%d,1 %s:0|out:1 %s:%d", p.name, p.inMeta, p.reag, p.name, p.out)
		if got := registered[key]; got != 1 {
			t.Errorf("potion recipe %s count = %d, want 1", key, got)
		}
	}

	// All 21 Deep Freeze shaped block recipes.
	type wantShaped struct {
		w, h     int
		in       []string
		outName  string
		outCount int
	}
	shapedCases := []wantShaped{
		{1, 2, []string{"1 minecraft:calcite:0", "1 minecraft:calcite:0"}, "minecraft:calcite_pillar", 2},
		{1, 2, []string{"1 minecraft:packed_ice_brick_slab:0", "1 minecraft:packed_ice_brick_slab:0"}, "minecraft:chiseled_packed_ice", 1},
		{2, 2, []string{"1 minecraft:packed_ice:0", "1 minecraft:packed_ice:0", "1 minecraft:packed_ice:0", "1 minecraft:packed_ice:0"}, "minecraft:packed_ice_bricks", 4},
		{2, 2, []string{"1 minecraft:calcite:0", "1 minecraft:calcite:0", "1 minecraft:calcite:0", "1 minecraft:calcite:0"}, "minecraft:polished_calcite", 4},
		{2, 2, []string{"1 minecraft:polished_calcite:0", "1 minecraft:polished_calcite:0", "1 minecraft:polished_calcite:0", "1 minecraft:polished_calcite:0"}, "minecraft:polished_calcite_bricks", 4},
		{2, 2, []string{"1 minecraft:snow:0", "1 minecraft:snow:0", "1 minecraft:snow:0", "1 minecraft:snow:0"}, "minecraft:snow_bricks", 4},
		{3, 1, []string{"1 minecraft:calcite:0", "1 minecraft:calcite:0", "1 minecraft:calcite:0"}, "minecraft:calcite_slab", 6},
		{3, 1, []string{"1 minecraft:packed_ice_bricks:0", "1 minecraft:packed_ice_bricks:0", "1 minecraft:packed_ice_bricks:0"}, "minecraft:packed_ice_brick_slab", 6},
		{3, 1, []string{"1 minecraft:polished_calcite_bricks:0", "1 minecraft:polished_calcite_bricks:0", "1 minecraft:polished_calcite_bricks:0"}, "minecraft:polished_calcite_brick_slab", 6},
		{3, 1, []string{"1 minecraft:polished_calcite:0", "1 minecraft:polished_calcite:0", "1 minecraft:polished_calcite:0"}, "minecraft:polished_calcite_slab", 6},
		{3, 1, []string{"1 minecraft:snow_bricks:0", "1 minecraft:snow_bricks:0", "1 minecraft:snow_bricks:0"}, "minecraft:snow_brick_slab", 6},
		{3, 2, []string{"1 minecraft:calcite:0", "1 minecraft:calcite:0", "1 minecraft:calcite:0", "1 minecraft:calcite:0", "1 minecraft:calcite:0", "1 minecraft:calcite:0"}, "minecraft:calcite_wall", 6},
		{3, 2, []string{"1 minecraft:packed_ice_bricks:0", "1 minecraft:packed_ice_bricks:0", "1 minecraft:packed_ice_bricks:0", "1 minecraft:packed_ice_bricks:0", "1 minecraft:packed_ice_bricks:0", "1 minecraft:packed_ice_bricks:0"}, "minecraft:packed_ice_brick_wall", 6},
		{3, 2, []string{"1 minecraft:polished_calcite_bricks:0", "1 minecraft:polished_calcite_bricks:0", "1 minecraft:polished_calcite_bricks:0", "1 minecraft:polished_calcite_bricks:0", "1 minecraft:polished_calcite_bricks:0", "1 minecraft:polished_calcite_bricks:0"}, "minecraft:polished_calcite_brick_wall", 6},
		{3, 2, []string{"1 minecraft:polished_calcite:0", "1 minecraft:polished_calcite:0", "1 minecraft:polished_calcite:0", "1 minecraft:polished_calcite:0", "1 minecraft:polished_calcite:0", "1 minecraft:polished_calcite:0"}, "minecraft:polished_calcite_wall", 6},
		{3, 2, []string{"1 minecraft:snow_bricks:0", "1 minecraft:snow_bricks:0", "1 minecraft:snow_bricks:0", "1 minecraft:snow_bricks:0", "1 minecraft:snow_bricks:0", "1 minecraft:snow_bricks:0"}, "minecraft:snow_brick_wall", 6},
		{3, 3, []string{"1 minecraft:calcite:0", "", "", "1 minecraft:calcite:0", "1 minecraft:calcite:0", "", "1 minecraft:calcite:0", "1 minecraft:calcite:0", "1 minecraft:calcite:0"}, "minecraft:calcite_stairs", 4},
		{3, 3, []string{"1 minecraft:packed_ice_bricks:0", "", "", "1 minecraft:packed_ice_bricks:0", "1 minecraft:packed_ice_bricks:0", "", "1 minecraft:packed_ice_bricks:0", "1 minecraft:packed_ice_bricks:0", "1 minecraft:packed_ice_bricks:0"}, "minecraft:packed_ice_brick_stairs", 4},
		{3, 3, []string{"1 minecraft:polished_calcite_bricks:0", "", "", "1 minecraft:polished_calcite_bricks:0", "1 minecraft:polished_calcite_bricks:0", "", "1 minecraft:polished_calcite_bricks:0", "1 minecraft:polished_calcite_bricks:0", "1 minecraft:polished_calcite_bricks:0"}, "minecraft:polished_calcite_brick_stairs", 4},
		{3, 3, []string{"1 minecraft:polished_calcite:0", "", "", "1 minecraft:polished_calcite:0", "1 minecraft:polished_calcite:0", "", "1 minecraft:polished_calcite:0", "1 minecraft:polished_calcite:0", "1 minecraft:polished_calcite:0"}, "minecraft:polished_calcite_stairs", 4},
		{3, 3, []string{"1 minecraft:snow_bricks:0", "", "", "1 minecraft:snow_bricks:0", "1 minecraft:snow_bricks:0", "", "1 minecraft:snow_bricks:0", "1 minecraft:snow_bricks:0", "1 minecraft:snow_bricks:0"}, "minecraft:snow_brick_stairs", 4},
	}
	for _, sc := range shapedCases {
		key := fmt.Sprintf("recipe.Shaped|crafting_table|%dx%d|in:%s|out:%d %s:0", sc.w, sc.h, strings.Join(sc.in, ","), sc.outCount, sc.outName)
		if got := registered[key]; got != 1 {
			t.Errorf("shaped recipe %s count = %d, want 1", key, got)
		}
	}

	// All 31 Deep Freeze stonecutter recipes.
	stonecutterCases := []struct {
		inName   string
		outName  string
		outCount int
	}{
		{"minecraft:calcite", "minecraft:calcite_pillar", 1},
		{"minecraft:calcite", "minecraft:calcite_slab", 2},
		{"minecraft:calcite", "minecraft:calcite_stairs", 1},
		{"minecraft:calcite", "minecraft:calcite_wall", 1},
		{"minecraft:packed_ice", "minecraft:chiseled_packed_ice", 1},
		{"minecraft:packed_ice_bricks", "minecraft:chiseled_packed_ice", 1},
		{"minecraft:packed_ice", "minecraft:packed_ice_brick_slab", 2},
		{"minecraft:packed_ice_bricks", "minecraft:packed_ice_brick_slab", 2},
		{"minecraft:packed_ice", "minecraft:packed_ice_brick_stairs", 1},
		{"minecraft:packed_ice_bricks", "minecraft:packed_ice_brick_stairs", 1},
		{"minecraft:packed_ice", "minecraft:packed_ice_brick_wall", 1},
		{"minecraft:packed_ice_bricks", "minecraft:packed_ice_brick_wall", 1},
		{"minecraft:packed_ice", "minecraft:packed_ice_bricks", 1},
		{"minecraft:calcite", "minecraft:polished_calcite_brick_slab", 2},
		{"minecraft:polished_calcite", "minecraft:polished_calcite_brick_slab", 2},
		{"minecraft:polished_calcite_bricks", "minecraft:polished_calcite_brick_slab", 2},
		{"minecraft:calcite", "minecraft:polished_calcite_brick_stairs", 1},
		{"minecraft:polished_calcite", "minecraft:polished_calcite_brick_stairs", 1},
		{"minecraft:polished_calcite_bricks", "minecraft:polished_calcite_brick_stairs", 1},
		{"minecraft:calcite", "minecraft:polished_calcite_brick_wall", 1},
		{"minecraft:polished_calcite", "minecraft:polished_calcite_brick_wall", 1},
		{"minecraft:polished_calcite_bricks", "minecraft:polished_calcite_brick_wall", 1},
		{"minecraft:calcite", "minecraft:polished_calcite_bricks", 1},
		{"minecraft:polished_calcite", "minecraft:polished_calcite_bricks", 1},
		{"minecraft:calcite", "minecraft:polished_calcite", 1},
		{"minecraft:calcite", "minecraft:polished_calcite_slab", 2},
		{"minecraft:polished_calcite", "minecraft:polished_calcite_slab", 2},
		{"minecraft:calcite", "minecraft:polished_calcite_stairs", 1},
		{"minecraft:polished_calcite", "minecraft:polished_calcite_stairs", 1},
		{"minecraft:calcite", "minecraft:polished_calcite_wall", 1},
		{"minecraft:polished_calcite", "minecraft:polished_calcite_wall", 1},
	}
	for _, sc := range stonecutterCases {
		key := fmt.Sprintf("recipe.Shapeless|stonecutter|in:1 %s:0|out:%d %s:0", sc.inName, sc.outCount, sc.outName)
		if got := registered[key]; got != 1 {
			t.Errorf("stonecutter recipe %s count = %d, want 1", key, got)
		}
	}
}
