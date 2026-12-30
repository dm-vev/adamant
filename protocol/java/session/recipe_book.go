package session

import (
	"strings"
	"sync"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/recipe"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/world"
)

type recipeBookRecord struct {
	recipe  recipe.Recipe
	display v777.RecipeDisplay
}

type recipeBookCatalog struct {
	packet *v777.PlayS2CRecipeBookAddPacket
	byID   map[int32]recipeBookRecord
}

var recipeBookCache sync.Map // map[*javadata.Table]*recipeBookCatalog

func craftingRecipeBookCatalog(data *javadata.Table) *recipeBookCatalog {
	if data == nil {
		data = javadata.Latest()
	}
	if cached, ok := recipeBookCache.Load(data); ok {
		return cached.(*recipeBookCatalog)
	}
	crafting := recipesForBlock("crafting_table")
	stationID, _, _, _ := data.ResolveItem("minecraft:crafting_table")
	station := v777.SlotDisplay{TypeID: v777.SlotDisplayItem, ItemID: stationID}

	entries := make([]v777.RecipeBookEntry, 0, len(crafting))
	byID := make(map[int32]recipeBookRecord, len(crafting))
	var nextID int32 = 1

	for _, r := range crafting {
		disp, reqs, outItem, ok := buildCraftingRecipeDisplay(data, r, station)
		if !ok {
			continue
		}
		id := nextID
		nextID++
		entries = append(entries, v777.RecipeBookEntry{
			Contents: v777.RecipeDisplayEntry{
				ID:                   id,
				Display:              disp,
				Group:                java.None[int32](),
				Category:             recipeBookCategoryForOutput(outItem),
				CraftingRequirements: java.Some(reqs),
			},
			Flags: 0,
		})
		byID[id] = recipeBookRecord{recipe: r, display: disp}
	}
	cat := &recipeBookCatalog{
		packet: &v777.PlayS2CRecipeBookAddPacket{Entries: entries, Replace: true},
		byID:   byID,
	}
	if len(entries) > 0 {
		recipeBookCache.Store(data, cat)
	}
	return cat
}

func craftingRecipeBookPacket(data *javadata.Table) *v777.PlayS2CRecipeBookAddPacket {
	return craftingRecipeBookCatalog(data).packet
}

func buildCraftingRecipeDisplay(data *javadata.Table, r recipe.Recipe, station v777.SlotDisplay) (v777.RecipeDisplay, []v777.RecipeIngredient, item.Stack, bool) {
	out := r.Output()
	if len(out) == 0 || out[0].Empty() {
		return v777.RecipeDisplay{}, nil, item.Stack{}, false
	}
	result, ok := recipeOutputSlotDisplay(data, out[0])
	if !ok {
		return v777.RecipeDisplay{}, nil, item.Stack{}, false
	}
	switch rt := r.(type) {
	case recipe.Shaped:
		sh := rt.Shape()
		w, h := sh.Width(), sh.Height()
		inputs := rt.Input()
		if w <= 0 || h <= 0 || len(inputs) != w*h {
			return v777.RecipeDisplay{}, nil, item.Stack{}, false
		}
		slots := make([]v777.SlotDisplay, len(inputs))
		reqs := make([]v777.RecipeIngredient, 0, len(inputs))
		for i, in := range inputs {
			if in.Empty() {
				slots[i] = v777.SlotDisplay{TypeID: v777.SlotDisplayEmpty}
				continue
			}
			sd, ing, ok := recipeInputDisplay(data, in)
			if !ok {
				return v777.RecipeDisplay{}, nil, item.Stack{}, false
			}
			slots[i] = sd
			reqs = append(reqs, ing)
		}
		if len(reqs) == 0 {
			return v777.RecipeDisplay{}, nil, item.Stack{}, false
		}
		return v777.RecipeDisplay{
			TypeID:          v777.RecipeDisplayCraftingShaped,
			Width:           int32(w),
			Height:          int32(h),
			Ingredients:     slots,
			Result:          result,
			CraftingStation: station,
		}, reqs, out[0], true

	case recipe.Shapeless, recipe.UserDataShapeless:
		inputs := r.Input()
		slots := make([]v777.SlotDisplay, 0, len(inputs))
		reqs := make([]v777.RecipeIngredient, 0, len(inputs))
		for _, in := range inputs {
			if in.Empty() {
				continue
			}
			sd, ing, ok := recipeInputDisplay(data, in)
			if !ok {
				return v777.RecipeDisplay{}, nil, item.Stack{}, false
			}
			slots = append(slots, sd)
			reqs = append(reqs, ing)
		}
		if len(reqs) == 0 {
			return v777.RecipeDisplay{}, nil, item.Stack{}, false
		}
		return v777.RecipeDisplay{
			TypeID:          v777.RecipeDisplayCraftingShapeless,
			Ingredients:     slots,
			Result:          result,
			CraftingStation: station,
		}, reqs, out[0], true
	default:
		return v777.RecipeDisplay{}, nil, item.Stack{}, false
	}
}

func recipeOutputSlotDisplay(data *javadata.Table, st item.Stack) (v777.SlotDisplay, bool) {
	encoded := encodeItemStack(data, st)
	if encoded.Count <= 0 || encoded.ItemID <= 0 {
		return v777.SlotDisplay{}, false
	}
	if st.Count() == 1 && len(encoded.Patch.Added) == 0 {
		return v777.SlotDisplay{TypeID: v777.SlotDisplayItem, ItemID: encoded.ItemID}, true
	}
	return v777.SlotDisplay{TypeID: v777.SlotDisplayItemStack, Stack: encoded}, true
}

func recipeInputDisplay(data *javadata.Table, in recipe.Item) (v777.SlotDisplay, v777.RecipeIngredient, bool) {
	ing, ok := stonecutterIngredient(data, in)
	if !ok || len(ing.Items) == 0 {
		return v777.SlotDisplay{}, v777.RecipeIngredient{}, false
	}
	if len(ing.Items) == 1 {
		return v777.SlotDisplay{TypeID: v777.SlotDisplayItem, ItemID: ing.Items[0]}, ing, true
	}
	if tag, ok := in.(recipe.ItemTag); ok {
		tagName := strings.TrimPrefix(tag.Tag(), "minecraft:")
		if ids, ok := data.VanillaTagIDs("item", tagName); ok && len(ids) > 0 {
			return v777.SlotDisplay{TypeID: v777.SlotDisplayTag, Tag: "minecraft:" + tagName}, ing, true
		}
	}
	children := make([]v777.SlotDisplay, 0, len(ing.Items))
	for _, id := range ing.Items {
		children = append(children, v777.SlotDisplay{TypeID: v777.SlotDisplayItem, ItemID: id})
	}
	return v777.SlotDisplay{TypeID: v777.SlotDisplayComposite, Contents: children}, ing, true
}

func recipeBookCategoryForOutput(st item.Stack) int32 {
	it := st.Item()
	switch it.(type) {
	case item.Bow, item.Crossbow, item.Shield, item.FishingRod, item.FlintAndSteel, item.Shears, item.Brush, item.Armour, item.Tool, item.Weapon:
		return v777.RecipeBookCatCraftingEquipment
	}
	name := javaItemName(it)
	switch {
	case strings.Contains(name, "redstone") || strings.Contains(name, "piston") ||
		strings.Contains(name, "repeater") || strings.Contains(name, "comparator") ||
		strings.Contains(name, "observer") || strings.Contains(name, "hopper") ||
		strings.Contains(name, "dropper") || strings.Contains(name, "dispenser") ||
		strings.Contains(name, "lever") || strings.Contains(name, "button") ||
		strings.Contains(name, "pressure_plate") || strings.Contains(name, "door") ||
		strings.Contains(name, "trapdoor") || strings.Contains(name, "fence_gate") ||
		strings.Contains(name, "rail") || strings.Contains(name, "tnt"):
		return v777.RecipeBookCatCraftingRedstone
	case isBlockItem(it):
		return v777.RecipeBookCatCraftingBuildingBlocks
	default:
		return v777.RecipeBookCatCraftingMisc
	}
}

func isBlockItem(it world.Item) bool {
	_, ok := it.(world.Block)
	return ok
}

func (s *Session) handlePlaceRecipe(pk *v777.PlayC2SPlaceRecipePacket, _ *world.Tx, c Controllable) error {
	if c == nil || s.ui == nil || s.inv == nil {
		return nil
	}
	m := s.menu.Load()
	if pk.ContainerID == 0 {
		m = nil
	} else if m == nil || m.Kind() != menu.Crafting || pk.ContainerID != s.currentMenuContainerID() {
		return nil
	}
	rec, ok := craftingRecipeBookCatalog(s.table()).byID[pk.RecipeID]
	if !ok {
		return nil
	}
	offset, size := m.Grid()
	side := 2
	if size == 9 {
		side = 3
	}
	gridSlots, fits := recipeTargetGridSlots(rec.recipe, side)
	if !fits {
		return nil
	}

	b := c.BeginMenu(s.nameMenuSlot)
	if err := s.returnCraftingGridToInv(b, offset, size); err != nil {
		b.Rollback()
		s.ResyncInventory()
		return nil
	}
	maxCrafts := 1
	if pk.UseMaxItems {
		maxCrafts = 64
	}
	placed := s.placeRecipeIngredients(b, offset, gridSlots, maxCrafts)
	if placed == 0 {
		b.Rollback()
		s.ResyncInventory()
		s.writePacket(&v777.PlayS2CPlaceGhostRecipePacket{
			ContainerID: pk.ContainerID,
			Display:     rec.display,
		})
		return nil
	}
	b.Commit()
	s.ResyncInventory()
	return nil
}

func recipeTargetGridSlots(r recipe.Recipe, side int) ([]recipe.Item, bool) {
	slots := make([]recipe.Item, side*side)
	switch rt := r.(type) {
	case recipe.Shaped:
		sh := rt.Shape()
		w, h := sh.Width(), sh.Height()
		if w > side || h > side {
			return nil, false
		}
		inputs := rt.Input()
		for ry := range h {
			for rx := range w {
				slots[ry*side+rx] = inputs[ry*w+rx]
			}
		}
		return slots, true
	case recipe.Shapeless, recipe.UserDataShapeless:
		idx := 0
		for _, in := range r.Input() {
			if in.Empty() {
				continue
			}
			if idx >= len(slots) {
				return nil, false
			}
			slots[idx] = in
			idx++
		}
		return slots, idx > 0
	default:
		return nil, false
	}
}

func (s *Session) returnCraftingGridToInv(b *menu.Tx, offset, size int) error {
	for i := range size {
		srcSlot := menu.Slot{Inv: s.ui, Index: offset + i}
		st, err := b.Item(srcSlot)
		if err != nil || st.Empty() {
			continue
		}
		srcRef := menu.Ref{Slot: srcSlot, Name: s.nameMenuSlot(srcSlot, 0)}
		rem := st.Count()
		for invIdx := 0; invIdx < 36 && rem > 0; invIdx++ {
			dstSlot := menu.Slot{Inv: s.inv, Index: invIdx}
			dstSt, err := b.Item(dstSlot)
			if err != nil {
				continue
			}
			var space int
			if dstSt.Empty() {
				space = st.MaxCount()
			} else if dstSt.Comparable(st) {
				space = dstSt.MaxCount() - dstSt.Count()
			}
			if space <= 0 {
				continue
			}
			moveN := min(rem, space)
			dstRef := menu.Ref{Slot: dstSlot, Name: s.nameMenuSlot(dstSlot, 0)}
			if err := b.Move(srcRef, dstRef, moveN); err == nil {
				rem -= moveN
			}
		}
		if rem > 0 {
			return errNoInventorySpace
		}
	}
	return nil
}

var errNoInventorySpace = &recipePlaceError{"inventory full"}

type recipePlaceError struct{ msg string }

func (e *recipePlaceError) Error() string { return e.msg }

func (s *Session) placeRecipeIngredients(b *menu.Tx, offset int, gridSlots []recipe.Item, maxCrafts int) int {
	placed := 0
	for craft := 0; craft < maxCrafts; craft++ {
		moves := make([]struct{ invIdx, gridIdx int }, 0, len(gridSlots))
		usedCounts := make(map[int]int)
		okAll := true
		for gi, req := range gridSlots {
			if req == nil || req.Empty() {
				continue
			}
			gridSlot := menu.Slot{Inv: s.ui, Index: offset + gi}
			curGrid, _ := b.Item(gridSlot)
			if !curGrid.Empty() && curGrid.Count() >= curGrid.MaxCount() {
				okAll = false
				break
			}
			found := -1
			for invIdx := range 36 {
				st, err := b.Item(menu.Slot{Inv: s.inv, Index: invIdx})
				if err != nil || st.Empty() || st.Count()-usedCounts[invIdx] <= 0 {
					continue
				}
				if !curGrid.Empty() && !curGrid.Comparable(st) {
					continue
				}
				if recipeInputMatches(st, req, false) {
					found = invIdx
					break
				}
			}
			if found < 0 {
				okAll = false
				break
			}
			usedCounts[found]++
			moves = append(moves, struct{ invIdx, gridIdx int }{found, gi})
		}
		if !okAll || len(moves) == 0 {
			break
		}
		for _, mv := range moves {
			srcSlot := menu.Slot{Inv: s.inv, Index: mv.invIdx}
			dstSlot := menu.Slot{Inv: s.ui, Index: offset + mv.gridIdx}
			srcRef := menu.Ref{Slot: srcSlot, Name: s.nameMenuSlot(srcSlot, 0)}
			dstRef := menu.Ref{Slot: dstSlot, Name: s.nameMenuSlot(dstSlot, 0)}
			if err := b.Move(srcRef, dstRef, 1); err != nil {
				return placed
			}
		}
		placed++
	}
	return placed
}
