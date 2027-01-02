package session

import (
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/item/recipe"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/world"
	"github.com/google/uuid"
)

const recipeCacheTTL = 5 * time.Second

var blockRecipeCache struct {
	mu       sync.Mutex
	built    bool
	loadedAt time.Time
	count    int
	crafting []recipe.Recipe
	cutter   []recipe.Recipe
	smithing []recipe.Recipe
}

func invalidateRecipeCache() {
	blockRecipeCache.mu.Lock()
	blockRecipeCache.built = false
	blockRecipeCache.count = -1
	blockRecipeCache.mu.Unlock()
}

func recipesForBlock(kind string) []recipe.Recipe {
	blockRecipeCache.mu.Lock()
	defer blockRecipeCache.mu.Unlock()
	if !blockRecipeCache.built || time.Since(blockRecipeCache.loadedAt) >= recipeCacheTTL {
		all := recipe.Recipes()
		blockRecipeCache.loadedAt = time.Now()
		blockRecipeCache.built = true
		if blockRecipeCache.count != len(all) {
			var crafting, cutter, smithing []recipe.Recipe
			for _, r := range all {
				switch r.Block() {
				case "crafting_table":
					crafting = append(crafting, r)
				case "stonecutter":
					cutter = append(cutter, r)
				case "smithing_table":
					smithing = append(smithing, r)
				}
			}
			blockRecipeCache.crafting = crafting
			blockRecipeCache.cutter = cutter
			blockRecipeCache.smithing = smithing
			blockRecipeCache.count = len(all)
		}
	}
	switch kind {
	case "crafting_table":
		return blockRecipeCache.crafting
	case "stonecutter":
		return blockRecipeCache.cutter
	case "smithing_table":
		return blockRecipeCache.smithing
	default:
		return nil
	}
}

func matchCraftingGrid(inv *inventory.Inventory, offset, size int, reg world.BlockRegistry) (r recipe.Recipe, isDynamic bool, preview item.Stack, ok bool) {
	if inv == nil || (size != 4 && size != 9) {
		return nil, false, item.Stack{}, false
	}
	grid := make([]item.Stack, size)
	dynIn := make([]recipe.Item, size)
	nonEmpty := 0
	for i := range size {
		st := slotItemOrEmpty(inv, offset+i)
		grid[i] = st
		if st.Empty() {
			dynIn[i] = item.Stack{}
		} else {
			dynIn[i] = st
			nonEmpty++
		}
	}
	if nonEmpty == 0 {
		return nil, false, item.Stack{}, false
	}
	for _, dr := range recipe.DynamicRecipes() {
		if dr.Block() != "crafting_table" {
			continue
		}
		if out, matched := dr.Match(dynIn); matched && len(out) > 0 && !out[0].Empty() {
			return nil, true, out[0], true
		}
	}
	side := 2
	if size == 9 {
		side = 3
	}
	for _, cand := range recipesForBlock("crafting_table") {
		switch rt := cand.(type) {
		case recipe.Shaped:
			if out := rt.Output(); len(out) > 0 && matchShapedGrid(rt, grid, side, nonEmpty) {
				return cand, false, out[0], true
			}
		case recipe.Shapeless:
			if p, matched := matchShapelessGrid(cand, grid, nonEmpty, false, reg); matched {
				return cand, false, p, true
			}
		case recipe.UserDataShapeless:
			if p, matched := matchShapelessGrid(cand, grid, nonEmpty, true, reg); matched {
				return cand, false, p, true
			}
		}
	}
	return nil, false, item.Stack{}, false
}

func matchShapedGrid(r recipe.Shaped, grid []item.Stack, side, nonEmpty int) bool {
	minX, minY := side, side
	maxX, maxY := -1, -1
	for i, st := range grid {
		if st.Empty() {
			continue
		}
		x, y := i%side, i/side
		minX, maxX = min(minX, x), max(maxX, x)
		minY, maxY = min(minY, y), max(maxY, y)
	}
	if maxX < 0 {
		return false
	}
	bw, bh := maxX-minX+1, maxY-minY+1
	sh := r.Shape()
	if bw != sh.Width() || bh != sh.Height() {
		return false
	}
	expected := r.Input()
	if len(expected) != bw*bh {
		return false
	}
	expNonEmpty := 0
	for _, e := range expected {
		if !e.Empty() {
			expNonEmpty++
		}
	}
	if expNonEmpty != nonEmpty {
		return false
	}
	return shapedOrientationMatches(grid, side, minX, minY, bw, bh, expected, false) ||
		shapedOrientationMatches(grid, side, minX, minY, bw, bh, expected, true)
}

func shapedOrientationMatches(grid []item.Stack, side, minX, minY, bw, bh int, expected []recipe.Item, mirror bool) bool {
	for ry := range bh {
		for rx := range bw {
			ex := rx
			if mirror {
				ex = bw - 1 - rx
			}
			if !recipeInputMatches(grid[(minY+ry)*side+(minX+rx)], expected[ry*bw+ex], false) {
				return false
			}
		}
	}
	return true
}

func matchShapelessGrid(r recipe.Recipe, grid []item.Stack, nonEmpty int, preserveUserData bool, reg world.BlockRegistry) (item.Stack, bool) {
	expected := r.Input()
	expNonEmpty := 0
	for _, e := range expected {
		if !e.Empty() {
			expNonEmpty++
		}
	}
	if expNonEmpty != nonEmpty {
		return item.Stack{}, false
	}
	used := make([]bool, len(grid))
	var firstNBT world.NBTer
	var firstSrc item.Stack
	for _, exp := range expected {
		if exp.Empty() {
			continue
		}
		found := -1
		for i, st := range grid {
			if !used[i] && !st.Empty() && recipeInputMatches(st, exp, preserveUserData) {
				found = i
				break
			}
		}
		if found < 0 {
			return item.Stack{}, false
		}
		used[found] = true
		if preserveUserData && firstNBT == nil {
			if nb, ok := grid[found].Item().(world.NBTer); ok {
				if es, ok := exp.(item.Stack); ok {
					if _, isNBT := es.Item().(world.NBTer); isNBT {
						firstNBT = nb
						firstSrc = grid[found]
					}
				}
			}
		}
	}
	out := r.Output()
	if len(out) == 0 {
		return item.Stack{}, false
	}
	res := out[0]
	if preserveUserData && firstNBT != nil {
		if outNBT, ok := res.Item().(world.NBTer); ok {
			if decoded, ok := world.DecodeNBT(outNBT, firstNBT.EncodeNBT(), reg).(world.Item); ok {
				res = firstSrc.WithItem(decoded).Grow(res.Count() - firstSrc.Count())
			}
		}
	}
	return res, true
}

func recipeInputMatches(has item.Stack, expected recipe.Item, preserveUserData bool) bool {
	if has.Empty() {
		return expected.Empty()
	}
	switch exp := expected.(type) {
	case item.Stack:
		if exp.Empty() {
			return false
		}
		name, meta := has.Item().EncodeItem()
		expName, expMeta := exp.Item().EncodeItem()
		if _, variants := exp.Value("variants"); variants {
			return name == expName
		}
		if preserveUserData {
			return name == expName && meta == expMeta
		}
		return has.Comparable(exp)
	case recipe.ItemTag:
		name, _ := has.Item().EncodeItem()
		return exp.Contains(name)
	default:
		return false
	}
}

func matchStonecutterRecipe(ui *inventory.Inventory, selected int) (recipe.Recipe, item.Stack, bool) {
	if ui == nil || selected < 0 {
		return nil, item.Stack{}, false
	}
	in := slotItemOrEmpty(ui, menu.UIStonecutterInput)
	if in.Empty() {
		return nil, item.Stack{}, false
	}
	idx := 0
	for _, r := range recipesForBlock("stonecutter") {
		inputs := r.Input()
		out := r.Output()
		if len(inputs) != 1 || len(out) == 0 {
			continue
		}
		if !recipeInputMatches(in, inputs[0], false) {
			continue
		}
		if idx == selected {
			return r, out[0], true
		}
		idx++
	}
	return nil, item.Stack{}, false
}

func matchSmithingRecipe(ui *inventory.Inventory) (recipe.Recipe, item.Stack, bool) {
	if ui == nil {
		return nil, item.Stack{}, false
	}
	in := slotItemOrEmpty(ui, menu.UISmithingInput)
	mat := slotItemOrEmpty(ui, menu.UISmithingMaterial)
	tmpl := slotItemOrEmpty(ui, menu.UISmithingTemplate)
	if in.Empty() || mat.Empty() || tmpl.Empty() {
		return nil, item.Stack{}, false
	}
	for _, r := range recipesForBlock("smithing_table") {
		exp := r.Input()
		if len(exp) != 3 {
			continue
		}
		if !recipeInputMatches(in, exp[0], false) || !recipeInputMatches(mat, exp[1], false) || !recipeInputMatches(tmpl, exp[2], false) {
			continue
		}
		if out := smithingPreviewStack(r, in, mat, tmpl); !out.Empty() {
			return r, out, true
		}
	}
	return nil, item.Stack{}, false
}

func smithingPreviewStack(r recipe.Recipe, in, mat, tmpl item.Stack) item.Stack {
	res := in.Grow(1 - in.Count())
	if _, ok := r.(recipe.SmithingTrim); ok {
		var trim item.ArmourTrim
		st, ok1 := tmpl.Item().(item.SmithingTemplate)
		mm, ok2 := mat.Item().(item.ArmourTrimMaterial)
		tr, ok3 := in.Item().(item.Trimmable)
		if !ok1 || !ok2 || !ok3 {
			return item.Stack{}
		}
		trim.Template = st.Template
		trim.Material = mm
		return res.WithItem(tr.WithTrim(trim))
	}
	if out := r.Output(); len(out) > 0 {
		return res.WithItem(out[0].Item())
	}
	return item.Stack{}
}

var bannerPatternByName = func() map[string]block.BannerPatternType {
	all := block.BannerPatternTypes()
	m := make(map[string]block.BannerPatternType, len(all))
	for _, p := range all {
		m[p.String()] = p
	}
	return m
}()

// loomSelectablePatterns returns the banner patterns available for slot 2's
// current pattern item in the same order Java's LoomMenu presents them.
func loomSelectablePatterns(table *javadata.Table, ui *inventory.Inventory) []block.BannerPatternType {
	patStack := slotItemOrEmpty(ui, menu.UILoomPattern)
	var tag string
	var reqPat item.BannerPatternType
	hasReq := false
	if patStack.Empty() {
		tag = "no_item_required"
	} else if bp, ok := patStack.Item().(item.BannerPattern); ok {
		reqPat = bp.Type
		hasReq = true
		tag = "pattern_item/" + bp.Type.String()
	} else {
		return nil
	}
	if table != nil {
		if ids, ok := table.VanillaTagIDs("banner_pattern", tag); ok {
			out := make([]block.BannerPatternType, 0, len(ids))
			for _, id := range ids {
				if name, ok := table.RegistryName("banner_pattern", id); ok {
					if pat, ok := bannerPatternByName[strings.TrimPrefix(name, "minecraft:")]; ok {
						out = append(out, pat)
					}
				}
			}
			return out
		}
	}
	all := block.BannerPatternTypes()
	out := make([]block.BannerPatternType, 0, len(all))
	for _, pat := range all {
		req, needsItem := pat.Item()
		if !hasReq && !needsItem {
			out = append(out, pat)
		} else if hasReq && needsItem && req == reqPat {
			out = append(out, pat)
		}
	}
	return out
}

func matchLoomPreview(table *javadata.Table, ui *inventory.Inventory, selected int) (block.BannerPatternType, item.Stack, bool) {
	if ui == nil || selected < 0 {
		return block.BannerPatternType{}, item.Stack{}, false
	}
	patterns := loomSelectablePatterns(table, ui)
	if selected >= len(patterns) {
		return block.BannerPatternType{}, item.Stack{}, false
	}
	bannerStack := slotItemOrEmpty(ui, menu.UILoomBanner)
	b, ok := bannerStack.Item().(block.Banner)
	if !ok || b.Illager || len(b.Patterns) >= 6 {
		return block.BannerPatternType{}, item.Stack{}, false
	}
	dyeStack := slotItemOrEmpty(ui, menu.UILoomDye)
	d, ok := dyeStack.Item().(item.Dye)
	if !ok {
		return block.BannerPatternType{}, item.Stack{}, false
	}
	pat := patterns[selected]
	if reqPat, hasReq := pat.Item(); hasReq {
		patStack := slotItemOrEmpty(ui, menu.UILoomPattern)
		bp, ok := patStack.Item().(item.BannerPattern)
		if !ok || bp.Type != reqPat {
			return block.BannerPatternType{}, item.Stack{}, false
		}
	}
	b.Patterns = append(slices.Clone(b.Patterns), block.BannerPatternLayer{
		Type:   pat,
		Colour: d.Colour,
	})
	return pat, bannerStack.Grow(1 - bannerStack.Count()).WithItem(b), true
}

const (
	cartographyMapCloneUUID  = "442d85ed-8272-4543-a6f1-418f90ded05d"
	cartographyMapLockUUID   = "602234e4-cac1-4353-8bb7-b1ebff70024b"
	cartographyMapExtendUUID = "8b36268c-1829-483c-a0f1-993b7156a8f2"
)

func findMultiRecipeByUUID(id string) (recipe.Multi, bool) {
	for _, r := range recipesForBlock("crafting_table") {
		if mr, ok := r.(recipe.Multi); ok && mr.UUID().String() == id {
			return mr, true
		}
	}
	parsed, err := uuid.Parse(id)
	if err != nil {
		return recipe.Multi{}, false
	}
	return recipe.NewMulti(parsed), true
}

func matchCartographyRecipe(ui *inventory.Inventory) (recipe.Multi, item.Stack, bool) {
	if ui == nil {
		return recipe.Multi{}, item.Stack{}, false
	}
	in := slotItemOrEmpty(ui, menu.UICartographyInput)
	add := slotItemOrEmpty(ui, menu.UICartographyAdditional)
	if in.Empty() || add.Empty() {
		return recipe.Multi{}, item.Stack{}, false
	}
	inName, _ := in.Item().EncodeItem()
	addName, _ := add.Item().EncodeItem()
	if inName != "minecraft:filled_map" {
		return recipe.Multi{}, item.Stack{}, false
	}
	var id string
	outCount := 1
	switch addName {
	case "minecraft:paper":
		id = cartographyMapExtendUUID
	case "minecraft:empty_map":
		id = cartographyMapCloneUUID
		outCount = 2
	case "minecraft:glass_pane":
		id = cartographyMapLockUUID
	default:
		return recipe.Multi{}, item.Stack{}, false
	}
	mr, ok := findMultiRecipeByUUID(id)
	if !ok {
		return recipe.Multi{}, item.Stack{}, false
	}
	return mr, in.Grow(outCount - in.Count()), true
}

func previewGrindstoneResult(ui *inventory.Inventory) (item.Stack, bool) {
	if ui == nil {
		return item.Stack{}, false
	}
	first := slotItemOrEmpty(ui, menu.UIGrindstoneFirst)
	second := slotItemOrEmpty(ui, menu.UIGrindstoneSecond)
	if first.Empty() && second.Empty() || first.Count() > 1 || second.Count() > 1 {
		return item.Stack{}, false
	}
	res := first
	if res.Empty() {
		res = second
	}
	if !first.Empty() && !second.Empty() {
		n1, m1 := first.Item().EncodeItem()
		n2, m2 := second.Item().EncodeItem()
		if n1 != n2 || m1 != m2 {
			return item.Stack{}, false
		}
		if _, ok := first.Item().(item.Durable); !ok {
			return item.Stack{}, false
		}
		res = first.WithEnchantments(second.Enchantments()...)
		res = res.WithDurability(first.Durability() + second.Durability() + first.MaxDurability()*5/100)
	}
	for _, e := range res.Enchantments() {
		if c, ok := e.Type().(interface{ Curse() bool }); ok && c.Curse() {
			continue
		}
		res = res.WithoutEnchantments(e.Type())
	}
	return res, true
}

func previewAnvilResult(ui *inventory.Inventory, name string, nameSet bool) (item.Stack, bool) {
	if ui == nil {
		return item.Stack{}, false
	}
	in := slotItemOrEmpty(ui, menu.UIAnvilInput)
	mat := slotItemOrEmpty(ui, menu.UIAnvilMaterial)
	if in.Empty() {
		return item.Stack{}, false
	}
	renamed := nameSet && name != in.CustomName()
	if mat.Empty() {
		if !renamed {
			return item.Stack{}, false
		}
		return in.WithCustomName(name), true
	}
	n1, m1 := in.Item().EncodeItem()
	n2, m2 := mat.Item().EncodeItem()
	if n1 != n2 || m1 != m2 {
		return item.Stack{}, false
	}
	if _, ok := in.Item().(item.Durable); !ok {
		return item.Stack{}, false
	}
	out := in.WithDurability(in.Durability() + mat.Durability() + in.MaxDurability()*12/100)
	if renamed {
		out = out.WithCustomName(name)
	}
	return out, true
}

func previewMerchantResult(ex *sessionExtras, ui *inventory.Inventory) (item.Stack, bool) {
	if ex == nil || ui == nil {
		return item.Stack{}, false
	}
	ex.mu.Lock()
	sel := ex.selectedTrade
	if sel < 0 || sel >= len(ex.merchantOffers) {
		ex.mu.Unlock()
		return item.Stack{}, false
	}
	offer := ex.merchantOffers[sel]
	ex.mu.Unlock()
	if offer.MaxUses > 0 && offer.Uses >= offer.MaxUses || offer.Output.Empty() {
		return item.Stack{}, false
	}
	inA := slotItemOrEmpty(ui, menu.UITradeInputA)
	inB := slotItemOrEmpty(ui, menu.UITradeInputB)
	if offer.Input.Empty() || inA.Empty() || !inA.Comparable(offer.Input) || inA.Count() < offer.Input.Count() {
		return item.Stack{}, false
	}
	if !offer.SecondaryInput.Empty() && (inB.Empty() || !inB.Comparable(offer.SecondaryInput) || inB.Count() < offer.SecondaryInput.Count()) {
		return item.Stack{}, false
	}
	return offer.Output, true
}

func merchantPays(input, cost item.Stack) bool {
	if cost.Empty() {
		return true
	}
	return !input.Empty() && input.Comparable(cost) && input.Count() >= cost.Count()
}

func offerMatchesInputs(o entity.MerchantOffer, inA, inB item.Stack) bool {
	if (o.MaxUses > 0 && o.Uses >= o.MaxUses) || o.Input.Empty() || o.Output.Empty() {
		return false
	}
	return merchantPays(inA, o.CostA()) && merchantPays(inB, o.SecondaryInput)
}

func matchMerchantTradeOffers(offers []entity.MerchantOffer, ui *inventory.Inventory, selected int) (int, item.Stack, bool) {
	if ui == nil || len(offers) == 0 {
		return -1, item.Stack{}, false
	}
	inA := slotItemOrEmpty(ui, menu.UITradeInputA)
	inB := slotItemOrEmpty(ui, menu.UITradeInputB)
	if inA.Empty() && inB.Empty() {
		return -1, item.Stack{}, false
	}
	if selected >= 0 && selected < len(offers) && offerMatchesInputs(offers[selected], inA, inB) {
		return selected, offers[selected].Output, true
	}
	for i, o := range offers {
		if offerMatchesInputs(o, inA, inB) {
			return i, o.Output, true
		}
	}
	return -1, item.Stack{}, false
}

func (s *Session) matchMerchantTrade(m *menu.Menu) (int, item.Stack, bool) {
	if m == nil || m.Kind() != menu.Merchant || s.ui == nil {
		return -1, item.Stack{}, false
	}
	ex := s.extras()
	ex.mu.Lock()
	offers := ex.merchantOffers
	sel := ex.selectedTrade
	ex.mu.Unlock()
	return matchMerchantTradeOffers(offers, s.ui, sel)
}

func (s *Session) previewMenuResult(m *menu.Menu) (item.Stack, bool) {
	if s.ui == nil {
		return item.Stack{}, false
	}
	if existing := slotItemOrEmpty(s.ui, menu.UIResult); !existing.Empty() {
		return existing, true
	}
	if m == nil || m.Kind() == menu.Crafting {
		offset, size := m.Grid()
		_, _, preview, ok := matchCraftingGrid(s.ui, offset, size, s.blockRegistry())
		return preview, ok
	}
	switch m.Kind() {
	case menu.Cartography:
		_, preview, ok := matchCartographyRecipe(s.ui)
		return preview, ok
	case menu.Grindstone:
		return previewGrindstoneResult(s.ui)
	case menu.Anvil:
		ex := s.extras()
		ex.mu.Lock()
		name, nameSet := ex.anvilName, ex.anvilNameSet
		ex.mu.Unlock()
		return previewAnvilResult(s.ui, name, nameSet)
	case menu.Stonecutter:
		ex := s.extras()
		ex.mu.Lock()
		sel := ex.selectedStonecutter
		ex.mu.Unlock()
		_, preview, ok := matchStonecutterRecipe(s.ui, sel)
		return preview, ok
	case menu.Smithing:
		_, preview, ok := matchSmithingRecipe(s.ui)
		return preview, ok
	case menu.Loom:
		ex := s.extras()
		ex.mu.Lock()
		sel := ex.selectedLoom
		ex.mu.Unlock()
		_, preview, ok := matchLoomPreview(s.table(), s.ui, sel)
		return preview, ok
	case menu.Merchant:
		_, preview, ok := s.matchMerchantTrade(m)
		return preview, ok
	}
	return item.Stack{}, false
}

func (s *Session) sendCraftingPreviewForUISlot(m *menu.Menu, uiSlot int) {
	if s.ui == nil {
		return
	}
	if m == nil && uiSlot >= menu.UICraftingSmall && uiSlot < menu.UICraftingSmall+4 {
		_, _, preview, _ := matchCraftingGrid(s.ui, menu.UICraftingSmall, 4, s.blockRegistry())
		if res := slotItemOrEmpty(s.ui, menu.UIResult); !res.Empty() {
			preview = res
		}
		s.sendPlayerSlot(0, preview)
		return
	}
	if m == nil {
		return
	}
	var outSlot int16 = -1
	switch m.Kind() {
	case menu.Crafting:
		if uiSlot >= menu.UICraftingLarge && uiSlot < menu.UICraftingLarge+9 {
			outSlot = 0
		}
	case menu.Cartography:
		if uiSlot == menu.UICartographyInput || uiSlot == menu.UICartographyAdditional {
			outSlot = 2
		}
	case menu.Grindstone:
		if uiSlot == menu.UIGrindstoneFirst || uiSlot == menu.UIGrindstoneSecond {
			outSlot = 2
		}
	case menu.Anvil:
		if uiSlot == menu.UIAnvilInput || uiSlot == menu.UIAnvilMaterial {
			outSlot = 2
		}
	case menu.Merchant:
		if uiSlot == menu.UITradeInputA || uiSlot == menu.UITradeInputB {
			outSlot = 2
		}
	case menu.Stonecutter:
		if uiSlot == menu.UIStonecutterInput {
			outSlot = 1
		}
	case menu.Smithing:
		if uiSlot >= menu.UISmithingInput && uiSlot <= menu.UISmithingTemplate {
			outSlot = 3
		}
	case menu.Loom:
		if uiSlot >= menu.UILoomBanner && uiSlot <= menu.UILoomPattern {
			outSlot = 3
		}
	}
	if outSlot >= 0 {
		preview, _ := s.previewMenuResult(m)
		s.sendOpenMenuSlot(outSlot, preview)
	}
}
