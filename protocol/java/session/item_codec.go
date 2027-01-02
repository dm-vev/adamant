package session

import (
	"image/color"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	javatext "github.com/dm-vev/adamant/protocol/java/text"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/potion"
	"github.com/dm-vev/adamant/server/text"
	"github.com/dm-vev/adamant/server/world"
)

var (
	bedrockToJavaAlias  = buildBedrockToJavaAliases()
	canonicalEnchByName = buildEnchantmentMap()
	trimMaterialsByName = buildTrimMaterialMap()
	trimPatternsByName  = buildTrimPatternMap()
)

func buildBedrockToJavaAliases() map[string]string {
	// These entries correspond 1:1 with Bedrock-named items whose Java registry ID differs.
	return map[string]string{
		"minecraft:brick_block":              "minecraft:bricks",
		"minecraft:stone_stairs":             "minecraft:cobblestone_stairs",
		"minecraft:web":                      "minecraft:cobweb",
		"minecraft:deadbush":                 "minecraft:dead_bush",
		"minecraft:grass_path":               "minecraft:dirt_path",
		"minecraft:end_bricks":               "minecraft:end_stone_bricks",
		"minecraft:end_brick_stairs":         "minecraft:end_stone_brick_stairs",
		"minecraft:azalea_leaves_flowered":   "minecraft:flowering_azalea_leaves",
		"minecraft:frog_spawn":               "minecraft:frogspawn",
		"minecraft:glow_frame":               "minecraft:glow_item_frame",
		"minecraft:frame":                    "minecraft:item_frame",
		"minecraft:lit_pumpkin":              "minecraft:jack_o_lantern",
		"adamant:knowledge_book":             "minecraft:knowledge_book",
		"minecraft:silver_glazed_terracotta": "minecraft:light_gray_glazed_terracotta",
		"minecraft:light_block_15":           "minecraft:light",
		"minecraft:waterlily":                "minecraft:lily_pad",
		"minecraft:magma":                    "minecraft:magma_block",
		"minecraft:empty_map":                "minecraft:map",
		"minecraft:melon_block":              "minecraft:melon",
		"minecraft:netherbrick":              "minecraft:nether_brick",
		"minecraft:nether_brick":             "minecraft:nether_bricks",
		"minecraft:quartz_ore":               "minecraft:nether_quartz_ore",
		"minecraft:noteblock":                "minecraft:note_block",
		"minecraft:wooden_button":            "minecraft:oak_button",
		"minecraft:wooden_door":              "minecraft:oak_door",
		"minecraft:fence_gate":               "minecraft:oak_fence_gate",
		"minecraft:wooden_pressure_plate":    "minecraft:oak_pressure_plate",
		"minecraft:trapdoor":                 "minecraft:oak_trapdoor",
		"minecraft:golden_rail":              "minecraft:powered_rail",
		"minecraft:prismarine_bricks_stairs": "minecraft:prismarine_brick_stairs",
		"minecraft:red_nether_brick":         "minecraft:red_nether_bricks",
		"minecraft:dirt_with_roots":          "minecraft:rooted_dirt",
		"minecraft:undyed_shulker_box":       "minecraft:shulker_box",
		"minecraft:slime":                    "minecraft:slime_block",
		"minecraft:small_dripleaf_block":     "minecraft:small_dripleaf",
		"minecraft:snow":                     "minecraft:snow_block",
		"minecraft:mob_spawner":              "minecraft:spawner",
		"minecraft:stonecutter_block":        "minecraft:stonecutter",
		"minecraft:normal_stone_slab":        "minecraft:stone_slab",
		"minecraft:normal_stone_stairs":      "minecraft:stone_stairs",
		"minecraft:hardened_clay":            "minecraft:terracotta",
		"minecraft:waxed_copper":             "minecraft:waxed_copper_block",
		"minecraft:zombie_pigman_spawn_egg":  "minecraft:zombified_piglin_spawn_egg",
	}
}

func buildEnchantmentMap() map[string]item.EnchantmentType {
	all := item.Enchantments()
	m := make(map[string]item.EnchantmentType, len(all))
	for _, e := range all {
		m[item.CanonicalEnchantmentID(e)] = e
	}
	return m
}

func buildTrimMaterialMap() map[string]item.ArmourTrimMaterial {
	all := item.ArmourTrimMaterials()
	m := make(map[string]item.ArmourTrimMaterial, len(all))
	for _, it := range all {
		if mat, ok := it.(item.ArmourTrimMaterial); ok {
			m["minecraft:"+mat.TrimMaterial()] = mat
		}
	}
	return m
}

func buildTrimPatternMap() map[string]item.SmithingTemplateType {
	all := item.SmithingTemplates()
	m := make(map[string]item.SmithingTemplateType, len(all))
	for _, t := range all {
		m["minecraft:"+t.String()] = t
	}
	return m
}

// encodeItemStack converts a server item.Stack into a wire ItemStack for data,
// falling back to a compatible item with a non-italic display name when missing.
func encodeItemStack(data *javadata.Table, it item.Stack) v777.ItemStack {
	if it.Empty() {
		return v777.ItemStack{}
	}
	if data == nil {
		data = javadata.Latest()
	}
	name := javaItemName(it.Item())
	id, _, fallbackUsed, ok := data.ResolveItem(name)
	if !ok {
		return v777.ItemStack{}
	}
	return v777.ItemStack{
		Count:  int32(it.Count()),
		ItemID: id,
		Patch:  encodeItemPatch(data, it, name, fallbackUsed),
	}
}

func fallbackItemLabel(name string) string {
	if idx := strings.IndexByte(name, ':'); idx >= 0 {
		name = name[idx+1:]
	}
	parts := strings.Split(name, "_")
	var b strings.Builder
	for _, p := range parts {
		if p == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(strings.ToUpper(p[:1]))
		b.WriteString(p[1:])
	}
	return b.String()
}

func javaItemName(it world.Item) string {
	switch v := it.(type) {
	case item.FilledMap:
		if v.Variant.Valid() {
			return v.Variant.CanonicalItemID()
		}
		return "minecraft:filled_map"
	case item.KnowledgeBook:
		return "minecraft:knowledge_book"
	case item.Arrow:
		if v.Tip != (potion.Potion{}) {
			return "minecraft:tipped_arrow"
		}
		return "minecraft:arrow"
	}
	name, meta := it.EncodeItem()
	switch name {
	case "minecraft:bed":
		if colours := item.Colours(); int(meta) >= 0 && int(meta) < len(colours) {
			return "minecraft:" + colours[meta].String() + "_bed"
		}
	case "minecraft:banner":
		if colours := item.Colours(); int(^meta&0xf) < len(colours) {
			return "minecraft:" + colours[^meta&0xf].String() + "_banner"
		}
	}
	if canonical, ok := bedrockToJavaAlias[name]; ok {
		return canonical
	}
	return name
}

func encodeItemPatch(data *javadata.Table, it item.Stack, itemName string, fallbackUsed bool) v777.DataComponentPatch {
	var added []v777.DataComponent
	if customName := it.CustomName(); customName != "" {
		if cid, ok := data.DataComponentTypeID("minecraft:custom_name"); ok {
			added = append(added, v777.DataComponent{
				TypeID: cid,
				Value:  javatext.NBT(text.ParseLegacy(customName)),
			})
		}
	} else if fallbackUsed {
		if cid, ok := data.DataComponentTypeID("minecraft:custom_name"); ok {
			label := text.Literal(fallbackItemLabel(itemName)).WithStyle(text.Style{Off: text.Italic})
			added = append(added, v777.DataComponent{
				TypeID: cid,
				Value:  javatext.NBT(label),
			})
		}
	}
	if lore := it.Lore(); len(lore) > 0 {
		if cid, ok := data.DataComponentTypeID("minecraft:lore"); ok {
			lines := make([]any, len(lore))
			for i, line := range lore {
				lines[i] = javatext.NBT(text.ParseLegacy(line))
			}
			added = append(added, v777.DataComponent{TypeID: cid, Value: lines})
		}
	}
	if maxDur := it.MaxDurability(); maxDur > 0 {
		if dmg := maxDur - it.Durability(); dmg > 0 {
			if cid, ok := data.DataComponentTypeID("minecraft:damage"); ok {
				added = append(added, v777.DataComponent{TypeID: cid, Value: int32(dmg)})
			}
		}
	}
	if it.Unbreakable() {
		if cid, ok := data.DataComponentTypeID("minecraft:unbreakable"); ok {
			added = append(added, v777.DataComponent{TypeID: cid, Value: struct{}{}})
		}
	}
	added = appendEnchantmentComponents(data, added, it)
	added = appendItemSpecificComponents(data, added, it)
	return v777.DataComponentPatch{Added: added}
}

func appendEnchantmentComponents(data *javadata.Table, added []v777.DataComponent, it item.Stack) []v777.DataComponent {
	enchs := it.Enchantments()
	if len(enchs) == 0 {
		return added
	}
	entries := make([]v777.EnchantmentEntry, 0, len(enchs))
	for _, e := range enchs {
		if id, ok := data.EnchantmentID(item.CanonicalEnchantmentID(e.Type())); ok {
			entries = append(entries, v777.EnchantmentEntry{ID: id, Level: int32(e.Level())})
		}
	}
	if len(entries) == 0 {
		return added
	}
	compName := "minecraft:enchantments"
	canonicalID := v777.ComponentEnchantments
	if _, isBook := it.Item().(item.EnchantedBook); isBook {
		compName = "minecraft:stored_enchantments"
		canonicalID = v777.ComponentStoredEnchantments
	}
	cid, ok := data.DataComponentTypeID(compName)
	if !ok {
		return added
	}
	var raw []byte
	if cid != canonicalID {
		raw = encodeEnchantmentsRaw(entries)
	}
	return append(added, v777.DataComponent{TypeID: cid, Value: entries, Raw: raw})
}

func appendItemSpecificComponents(data *javadata.Table, added []v777.DataComponent, st item.Stack) []v777.DataComponent {
	it := st.Item()
	if cb, ok := it.(item.Crossbow); ok && !cb.Item.Empty() {
		if proj := encodeItemStack(data, cb.Item); proj.Count > 0 && proj.ItemID > 0 {
			cid, exists := data.DataComponentTypeID("minecraft:charged_projectiles")
			if !exists {
				cid = v777.ComponentChargedProjectiles
			}
			added = append(added, v777.DataComponent{TypeID: cid, Value: []v777.ItemStack{proj}})
		}
	}
	if b, ok := it.(item.Bundle); ok {
		contents := b.Contents(st)
		if len(contents.Items) > 0 {
			if cid, exists := data.DataComponentTypeID("minecraft:bundle_contents"); exists {
				wireItems := make([]v777.ItemStack, 0, len(contents.Items))
				for _, entry := range contents.Items {
					if entry.Empty() {
						continue
					}
					if encoded := encodeItemStack(data, entry); encoded.Count > 0 {
						wireItems = append(wireItems, encoded)
					}
				}
				if len(wireItems) > 0 {
					added = append(added, v777.DataComponent{TypeID: cid, Value: wireItems})
				}
			}
		}
	}
	if rgb, ok := itemDyedColor(it); ok {
		if cid, exists := data.DataComponentTypeID("minecraft:dyed_color"); exists {
			var raw []byte
			if cid != v777.ComponentDyedColor {
				var w java.Writer
				w.Int32(rgb)
				raw = w.B
			}
			added = append(added, v777.DataComponent{TypeID: cid, Value: rgb, Raw: raw})
		}
	}
	if trim, ok := itemTrim(it); ok && !trim.Zero() {
		if cid, exists := data.DataComponentTypeID("minecraft:trim"); exists {
			if raw := encodeArmorTrimRaw(data, trim); raw != nil {
				added = append(added, v777.DataComponent{TypeID: cid, Raw: raw})
			}
		}
	}
	if p, ok := itemPotion(it); ok {
		if cid, exists := data.DataComponentTypeID("minecraft:potion_contents"); exists {
			if potID, found := data.RegistryID("minecraft:potion", p.ID()); found {
				pc := v777.PotionContents{Potion: java.Some(potID)}
				var raw []byte
				if cid != v777.ComponentPotionContents {
					raw = encodePotionContentsRaw(pc)
				}
				added = append(added, v777.DataComponent{TypeID: cid, Value: pc, Raw: raw})
			}
		}
	}
	if m, ok := it.(item.FilledMap); ok && (m.HasCanonicalID || m.HasNativeID) {
		if cid, exists := data.DataComponentTypeID("minecraft:map_id"); exists {
			id := m.CanonicalID
			if !m.HasCanonicalID {
				id = int32(m.NativeID)
			}
			var raw []byte
			if cid != v777.ComponentMapID {
				var w java.Writer
				w.VarInt(id)
				raw = w.B
			}
			added = append(added, v777.DataComponent{TypeID: cid, Value: id, Raw: raw})
		}
	}
	if bq, ok := it.(item.BookAndQuill); ok && len(bq.Pages) > 0 {
		if comp, ok := encodeWritableBookComponent(data, bq); ok {
			added = append(added, comp)
		}
	}
	if wb, ok := it.(item.WrittenBook); ok && (wb.Title != "" || wb.Author != "" || len(wb.Pages) > 0 || wb.Generation.Uint8() != 0) {
		if comp, ok := encodeWrittenBookComponent(data, wb); ok {
			added = append(added, comp)
		}
	}
	return added
}

func encodeWritableBookComponent(data *javadata.Table, bq item.BookAndQuill) (v777.DataComponent, bool) {
	cid, exists := data.DataComponentTypeID("minecraft:writable_book_content")
	if !exists {
		return v777.DataComponent{}, false
	}
	n := min(len(bq.Pages), 100)
	pages := make([]v777.FilterableString, n)
	for i := range n {
		pages[i] = v777.FilterableString{Raw: bq.Pages[i]}
	}
	bc := v777.WritableBookContent{Pages: pages}
	var raw []byte
	if cid != v777.ComponentWritableBookContent {
		var w java.Writer
		v777.EncodeDataComponentValueWith(&w, v777.DataComponent{TypeID: v777.ComponentWritableBookContent, Value: bc}, nil)
		if w.Err() != nil {
			return v777.DataComponent{}, false
		}
		raw = w.B
	}
	return v777.DataComponent{TypeID: cid, Value: bc, Raw: raw}, true
}

func encodeWrittenBookComponent(data *javadata.Table, wb item.WrittenBook) (v777.DataComponent, bool) {
	cid, exists := data.DataComponentTypeID("minecraft:written_book_content")
	if !exists {
		return v777.DataComponent{}, false
	}
	n := min(len(wb.Pages), 100)
	pages := make([]v777.FilterableNBT, n)
	for i := range n {
		pages[i] = v777.FilterableNBT{Raw: javatext.NBT(text.ParseLegacy(wb.Pages[i]))}
	}
	bc := v777.WrittenBookContent{
		Title:      v777.FilterableString{Raw: wb.Title},
		Author:     wb.Author,
		Generation: int32(wb.Generation.Uint8()),
		Pages:      pages,
		Resolved:   true,
	}
	var raw []byte
	if cid != v777.ComponentWrittenBookContent {
		var w java.Writer
		v777.EncodeDataComponentValueWith(&w, v777.DataComponent{TypeID: v777.ComponentWrittenBookContent, Value: bc}, nil)
		if w.Err() != nil {
			return v777.DataComponent{}, false
		}
		raw = w.B
	}
	return v777.DataComponent{TypeID: cid, Value: bc, Raw: raw}, true
}

func encodeEnchantmentsRaw(entries []v777.EnchantmentEntry) []byte {
	var w java.Writer
	java.WriteSlice(&w, entries, func(w *java.Writer, e v777.EnchantmentEntry) {
		w.VarInt(e.ID)
		w.VarInt(e.Level)
	})
	return w.B
}

func encodePotionContentsRaw(p v777.PotionContents) []byte {
	var w java.Writer
	java.WriteOptional(&w, p.Potion, (*java.Writer).VarInt)
	java.WriteOptional(&w, p.CustomColor, (*java.Writer).Int32)
	java.WriteSlice(&w, p.CustomEffects, func(w *java.Writer, e v777.MobEffectInstance) {
		w.VarInt(e.EffectID)
		writeMobEffectDetailsRaw(w, &e.Details)
	})
	java.WriteOptional(&w, p.CustomName, (*java.Writer).String)
	return w.B
}

func writeMobEffectDetailsRaw(w *java.Writer, d *v777.MobEffectDetails) {
	w.VarInt(d.Amplifier)
	w.VarInt(d.Duration)
	w.Bool(d.Ambient)
	w.Bool(d.ShowParticles)
	w.Bool(d.ShowIcon)
	w.Bool(d.Hidden != nil)
	if d.Hidden != nil {
		writeMobEffectDetailsRaw(w, d.Hidden)
	}
}

func itemPotion(it world.Item) (potion.Potion, bool) {
	switch v := it.(type) {
	case item.Potion:
		return v.Type, true
	case item.SplashPotion:
		return v.Type, true
	case item.LingeringPotion:
		return v.Type, true
	case item.Arrow:
		if v.Tip != (potion.Potion{}) {
			return v.Tip, true
		}
	}
	return potion.Potion{}, false
}

func itemDyedColor(it world.Item) (int32, bool) {
	var c color.RGBA
	switch v := it.(type) {
	case item.Helmet:
		if l, ok := v.Tier.(item.ArmourTierLeather); ok {
			c = l.Colour
		}
	case item.Chestplate:
		if l, ok := v.Tier.(item.ArmourTierLeather); ok {
			c = l.Colour
		}
	case item.Leggings:
		if l, ok := v.Tier.(item.ArmourTierLeather); ok {
			c = l.Colour
		}
	case item.Boots:
		if l, ok := v.Tier.(item.ArmourTierLeather); ok {
			c = l.Colour
		}
	case item.WolfArmor:
		c = v.Colour
	case item.LeatherHorseArmour:
		c = v.Colour
	}
	if c == (color.RGBA{}) {
		return 0, false
	}
	return (int32(c.R) << 16) | (int32(c.G) << 8) | int32(c.B), true
}

func itemTrim(it world.Item) (item.ArmourTrim, bool) {
	switch v := it.(type) {
	case item.Helmet:
		return v.Trim, true
	case item.Chestplate:
		return v.Trim, true
	case item.Leggings:
		return v.Trim, true
	case item.Boots:
		return v.Trim, true
	}
	return item.ArmourTrim{}, false
}

func encodeArmorTrimRaw(data *javadata.Table, trim item.ArmourTrim) []byte {
	if trim.Zero() {
		return nil
	}
	matID, ok := data.RegistryID("minecraft:trim_material", "minecraft:"+trim.Material.TrimMaterial())
	if !ok {
		return nil
	}
	patID, ok := data.RegistryID("minecraft:trim_pattern", "minecraft:"+trim.Template.String())
	if !ok {
		return nil
	}
	var w java.Writer
	w.VarInt(matID + 1)
	w.VarInt(patID + 1)
	return w.B
}

const (
	maxDecodedItemCount  = 99
	maxCustomNameBytes   = 256
	maxLoreLines         = 32
	maxLoreLineBytes     = 256
	maxLegacyNBTDepth    = 16
	maxLegacyNBTOutBytes = 1024
)

// decodeItemStack converts a protocol-aware wire ItemStack into a server item.Stack.
func decodeItemStack(data *javadata.Table, st v777.ItemStack) item.Stack {
	return decodeItemStackWithDepth(data, st, 0)
}

func decodeItemStackWithDepth(data *javadata.Table, st v777.ItemStack, depth int) item.Stack {
	if st.Count <= 0 {
		return item.Stack{}
	}
	if data == nil {
		data = javadata.Latest()
	}
	name, ok := data.ItemName(st.ItemID)
	if !ok {
		return item.Stack{}
	}
	it, ok := item.CanonicalItem(name)
	if !ok {
		if variant, isMap := item.FilledMapVariantFromID(name); isMap {
			it = item.FilledMap{Variant: variant}
		} else {
			return item.Stack{}
		}
	}
	count := min(int(st.Count), maxDecodedItemCount)
	s := item.NewStack(it, count)
	if maxC := s.MaxCount(); maxC > 0 && s.Count() > maxC {
		s = item.NewStack(it, maxC)
	}
	maxDur := s.MaxDurability()
	var customMaxDur int
	maxDmgID, hasMaxDmg := data.DataComponentTypeID("minecraft:max_damage")
	for _, c := range st.Patch.Added {
		if hasMaxDmg && c.TypeID == maxDmgID {
			if n, ok := decodeVarIntComponent(c); ok && n > 0 {
				customMaxDur = int(n)
			}
		}
	}
	for _, c := range st.Patch.Added {
		s = applyDecodedComponent(data, s, c, maxDur, customMaxDur, depth)
	}
	return s
}

func applyDecodedFireworks(s item.Stack, c v777.DataComponent) item.Stack {
	if fw, ok := s.Item().(item.Firework); ok {
		if flight, ok := fireworkFlightDuration(c.Raw); ok && flight >= 1 && flight <= 3 {
			fw.Duration = time.Duration(flight) * (time.Second / 2)
			return s.WithItem(fw)
		}
	}
	return s
}

func applyDecodedComponent(data *javadata.Table, s item.Stack, c v777.DataComponent, maxDur, customMaxDur, depth int) item.Stack {
	compName, ok := data.DataComponentTypeName(c.TypeID)
	if !ok {
		return s
	}
	switch compName {
	case "minecraft:custom_name", "minecraft:item_name":
		if name := truncateUTF8Bytes(decodeNBTComponentLegacy(c), maxCustomNameBytes); name != "" {
			s = s.WithCustomName(name)
		}
	case "minecraft:lore":
		if rawLines, ok := c.Value.([]any); ok {
			n := min(len(rawLines), maxLoreLines)
			lines := make([]string, 0, n)
			for _, line := range rawLines[:n] {
				lines = append(lines, truncateUTF8Bytes(nbtComponentToLegacy(line), maxLoreLineBytes))
			}
			s = s.WithLore(lines...)
		}
	case "minecraft:damage":
		if dmg, ok := decodeVarIntComponent(c); ok && dmg >= 0 && maxDur > 0 {
			effectiveMax := maxDur
			if customMaxDur > 0 && customMaxDur < effectiveMax {
				effectiveMax = customMaxDur
			}
			clamped := min(int(dmg), effectiveMax-1)
			s = s.WithDurability(maxDur - clamped)
		}
	case "minecraft:unbreakable":
		s = s.AsUnbreakable()
	case "minecraft:enchantments", "minecraft:stored_enchantments":
		s = applyDecodedEnchantments(data, s, c)
	case "minecraft:dyed_color":
		if rgb, ok := decodeInt32Component(c); ok {
			s = applyDecodedDyedColor(s, color.RGBA{
				R: uint8((rgb >> 16) & 0xff),
				G: uint8((rgb >> 8) & 0xff),
				B: uint8(rgb & 0xff),
				A: 0xff,
			})
		}
	case "minecraft:potion_contents":
		if potID, ok := decodePotionIDComponent(c); ok {
			if name, exists := data.RegistryName("minecraft:potion", potID); exists {
				if p, valid := potion.FromID(name); valid {
					s = applyDecodedPotion(s, p)
				}
			}
		}
	case "minecraft:map_id":
		if id, ok := decodeVarIntComponent(c); ok && id >= 0 {
			if m, ok := s.Item().(item.FilledMap); ok {
				m.CanonicalID, m.HasCanonicalID = id, true
				s = s.WithItem(m)
			}
		}
	case "minecraft:fireworks":
		s = applyDecodedFireworks(s, c)
	case "minecraft:trim":
		if len(c.Raw) > 0 {
			if trim, ok := decodeArmorTrimRaw(data, c.Raw); ok {
				if trimmable, ok := s.Item().(item.Trimmable); ok {
					s = s.WithItem(trimmable.WithTrim(trim))
				}
			}
		}
	case "minecraft:writable_book_content", "minecraft:written_book_content":
		if ns, ok := applyDecodedBookComponent(s, compName, c); ok {
			s = ns
		}
	case "minecraft:charged_projectiles", "minecraft:bundle_contents":
		if ns, ok := applyDecodedNestedComponent(data, s, compName, c, depth); ok {
			return ns
		}
	}
	return s
}

// applyDecodedBookComponent applies writable/written book content components.
func applyDecodedBookComponent(s item.Stack, compName string, c v777.DataComponent) (item.Stack, bool) {
	switch compName {
	case "minecraft:writable_book_content":
		bq, ok := s.Item().(item.BookAndQuill)
		if !ok {
			return s, false
		}
		pages, ok := decodeWritableBookPages(c)
		if !ok {
			return s, false
		}
		bq.Pages = pages
		return s.WithItem(bq), true
	case "minecraft:written_book_content":
		wb, ok := s.Item().(item.WrittenBook)
		if !ok {
			return s, false
		}
		decoded, ok := decodeWrittenBookComponent(c, wb)
		if !ok {
			return s, false
		}
		return s.WithItem(decoded), true
	}
	return s, false
}

// applyDecodedNestedComponent applies components that embed nested item
// stacks (charged projectiles, bundle contents), bounded by depth.
func applyDecodedNestedComponent(data *javadata.Table, s item.Stack, compName string, c v777.DataComponent, depth int) (item.Stack, bool) {
	if depth >= maxCreativeNestingDepth {
		return s, false
	}
	switch compName {
	case "minecraft:charged_projectiles":
		cb, ok := s.Item().(item.Crossbow)
		wireItems, okWire := c.Value.([]v777.ItemStack)
		if !ok || !okWire || len(wireItems) == 0 {
			return s, false
		}
		proj := decodeItemStackWithDepth(data, wireItems[0], depth+1)
		if proj.Empty() {
			return s, false
		}
		cb.Item = proj
		return s.WithItem(cb), true
	case "minecraft:bundle_contents":
		b, ok := s.Item().(item.Bundle)
		wireItems, okWire := c.Value.([]v777.ItemStack)
		if !ok || !okWire {
			return s, false
		}
		decoded := make([]item.Stack, 0, len(wireItems))
		for _, wireItem := range wireItems {
			if entry := decodeItemStackWithDepth(data, wireItem, depth+1); !entry.Empty() {
				decoded = append(decoded, entry)
			}
		}
		return b.WithContents(s, item.BundleContents{Items: decoded, Selected: -1}), true
	}
	return s, false
}

func decodeWritableBookPages(c v777.DataComponent) ([]string, bool) {
	bc, ok := c.Value.(v777.WritableBookContent)
	if !ok {
		return nil, false
	}
	n := min(len(bc.Pages), item.MaxBookPages)
	pages := make([]string, 0, n)
	for _, p := range bc.Pages[:n] {
		pages = append(pages, truncateUTF8Bytes(p.Raw, item.MaxBookPageLength))
	}
	return pages, true
}

func decodeWrittenBookComponent(c v777.DataComponent, wb item.WrittenBook) (item.WrittenBook, bool) {
	bc, ok := c.Value.(v777.WrittenBookContent)
	if !ok {
		return wb, false
	}
	wb.Title = truncateUTF8Bytes(bc.Title.Raw, item.MaxBookTitleLength)
	wb.Author = truncateUTF8Bytes(bc.Author, 32)
	switch bc.Generation {
	case 1:
		wb.Generation = item.CopyGeneration()
	case 2:
		wb.Generation = item.CopyOfCopyGeneration()
	default:
		wb.Generation = item.OriginalGeneration()
	}
	n := min(len(bc.Pages), item.MaxBookPages)
	pages := make([]string, 0, n)
	for _, p := range bc.Pages[:n] {
		pages = append(pages, truncateUTF8Bytes(nbtComponentToLegacy(p.Raw), item.MaxBookPageLength))
	}
	wb.Pages = pages
	return wb, true
}

func applyDecodedEnchantments(data *javadata.Table, s item.Stack, c v777.DataComponent) item.Stack {
	entries, ok := c.Value.([]v777.EnchantmentEntry)
	if !ok && len(c.Raw) > 0 {
		r := java.NewReader(c.Raw)
		entries = java.ReadSlice(r, 256, func(r *java.Reader) v777.EnchantmentEntry {
			return v777.EnchantmentEntry{ID: r.VarInt(), Level: r.VarInt()}
		})
		ok = r.Err() == nil
	}
	if !ok {
		return s
	}
	var enchs []item.Enchantment
	for _, entry := range entries {
		if name, exists := data.EnchantmentName(entry.ID); exists {
			if et, valid := canonicalEnchByName[name]; valid && entry.Level > 0 {
				enchs = append(enchs, item.NewEnchantment(et, int(min(entry.Level, 255))))
			}
		}
	}
	if len(enchs) > 0 {
		s = s.WithForcedEnchantments(enchs...)
	}
	return s
}

func decodeNBTComponentLegacy(c v777.DataComponent) string {
	if c.Value != nil {
		return nbtComponentToLegacy(c.Value)
	}
	if len(c.Raw) > 0 {
		r := java.NewReader(c.Raw)
		r.SetMaxNBTElements(4096)
		v := r.NetworkNBT()
		if r.Err() == nil {
			return nbtComponentToLegacy(v)
		}
	}
	return ""
}

func decodeVarIntComponent(c v777.DataComponent) (int32, bool) {
	if n, ok := int32FromAny(c.Value); ok {
		return n, true
	}
	if len(c.Raw) > 0 {
		r := java.NewReader(c.Raw)
		n := r.VarInt()
		if r.Err() == nil {
			return n, true
		}
	}
	return 0, false
}

func decodeInt32Component(c v777.DataComponent) (int32, bool) {
	if n, ok := int32FromAny(c.Value); ok {
		return n, true
	}
	if len(c.Raw) > 0 {
		r := java.NewReader(c.Raw)
		n := r.Int32()
		if r.Err() == nil {
			return n, true
		}
	}
	return 0, false
}

func decodePotionIDComponent(c v777.DataComponent) (int32, bool) {
	if pc, ok := c.Value.(v777.PotionContents); ok && pc.Potion.Set {
		return pc.Potion.Val, true
	}
	if len(c.Raw) > 0 {
		r := java.NewReader(c.Raw)
		opt := java.ReadOptional(r, (*java.Reader).VarInt)
		if r.Err() == nil && opt.Set {
			return opt.Val, true
		}
	}
	return 0, false
}

func applyDecodedDyedColor(s item.Stack, c color.RGBA) item.Stack {
	switch v := s.Item().(type) {
	case item.Helmet:
		if t, ok := v.Tier.(item.ArmourTierLeather); ok {
			t.Colour = c
			v.Tier = t
			return s.WithItem(v)
		}
	case item.Chestplate:
		if t, ok := v.Tier.(item.ArmourTierLeather); ok {
			t.Colour = c
			v.Tier = t
			return s.WithItem(v)
		}
	case item.Leggings:
		if t, ok := v.Tier.(item.ArmourTierLeather); ok {
			t.Colour = c
			v.Tier = t
			return s.WithItem(v)
		}
	case item.Boots:
		if t, ok := v.Tier.(item.ArmourTierLeather); ok {
			t.Colour = c
			v.Tier = t
			return s.WithItem(v)
		}
	case item.WolfArmor:
		v.Colour = c
		return s.WithItem(v)
	case item.LeatherHorseArmour:
		v.Colour = c
		return s.WithItem(v)
	}
	return s
}

func applyDecodedPotion(s item.Stack, p potion.Potion) item.Stack {
	switch v := s.Item().(type) {
	case item.Potion:
		v.Type = p
		return s.WithItem(v)
	case item.SplashPotion:
		v.Type = p
		return s.WithItem(v)
	case item.LingeringPotion:
		v.Type = p
		return s.WithItem(v)
	case item.Arrow:
		v.Tip = p
		return s.WithItem(v)
	}
	return s
}

func decodeArmorTrimRaw(data *javadata.Table, raw []byte) (item.ArmourTrim, bool) {
	r := java.NewReader(raw)
	matRef := r.VarInt()
	patRef := r.VarInt()
	if r.Err() != nil || matRef <= 0 || patRef <= 0 {
		return item.ArmourTrim{}, false
	}
	matName, ok := data.RegistryName("minecraft:trim_material", matRef-1)
	if !ok {
		return item.ArmourTrim{}, false
	}
	patName, ok := data.RegistryName("minecraft:trim_pattern", patRef-1)
	if !ok {
		return item.ArmourTrim{}, false
	}
	mat, ok := trimMaterialsByName[matName]
	if !ok {
		return item.ArmourTrim{}, false
	}
	pat, ok := trimPatternsByName[patName]
	if !ok {
		return item.ArmourTrim{}, false
	}
	return item.ArmourTrim{Material: mat, Template: pat}, true
}

func int32FromAny(v any) (int32, bool) {
	switch n := v.(type) {
	case int32:
		return n, true
	case int:
		return int32(n), true
	case int64:
		return int32(n), true
	case uint32:
		return int32(n), true
	}
	return 0, false
}

var legacyColorCodes = map[string]string{
	"black":        "§0",
	"dark_blue":    "§1",
	"dark_green":   "§2",
	"dark_aqua":    "§3",
	"dark_red":     "§4",
	"dark_purple":  "§5",
	"gold":         "§6",
	"gray":         "§7",
	"dark_gray":    "§8",
	"blue":         "§9",
	"green":        "§a",
	"aqua":         "§b",
	"red":          "§c",
	"light_purple": "§d",
	"yellow":       "§e",
	"white":        "§f",
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	s = s[:maxBytes]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

func nbtComponentToLegacy(v any) string {
	var b strings.Builder
	writeNBTComponentLegacy(&b, v, 0, maxLegacyNBTOutBytes)
	return truncateUTF8Bytes(b.String(), maxLegacyNBTOutBytes)
}

func writeBounded(b *strings.Builder, s string, maxBytes int) bool {
	if b.Len() >= maxBytes {
		return false
	}
	rem := maxBytes - b.Len()
	if len(s) > rem {
		b.WriteString(truncateUTF8Bytes(s, rem))
		return false
	}
	b.WriteString(s)
	return true
}

func writeNBTComponentLegacy(b *strings.Builder, v any, depth, maxBytes int) {
	if depth > maxLegacyNBTDepth || b.Len() >= maxBytes {
		return
	}
	switch val := v.(type) {
	case string:
		writeBounded(b, val, maxBytes)
	case map[string]any:
		if colorName, ok := val["color"].(string); ok {
			if code, exists := legacyColorCodes[colorName]; exists {
				if !writeBounded(b, code, maxBytes) {
					return
				}
			}
		}
		if nbtBool(val["bold"]) && !writeBounded(b, "§l", maxBytes) {
			return
		}
		if nbtBool(val["italic"]) && !writeBounded(b, "§o", maxBytes) {
			return
		}
		if nbtBool(val["underlined"]) && !writeBounded(b, "§n", maxBytes) {
			return
		}
		if nbtBool(val["strikethrough"]) && !writeBounded(b, "§m", maxBytes) {
			return
		}
		if nbtBool(val["obfuscated"]) && !writeBounded(b, "§k", maxBytes) {
			return
		}
		if t, ok := val["text"].(string); ok {
			if !writeBounded(b, t, maxBytes) {
				return
			}
		} else if tr, ok := val["translate"].(string); ok {
			if !writeBounded(b, tr, maxBytes) {
				return
			}
		}
		appendExtraLegacy(b, val["extra"], depth+1, maxBytes)
	}
}

func nbtBool(v any) bool {
	switch b := v.(type) {
	case bool:
		return b
	case uint8:
		return b != 0
	case int8:
		return b != 0
	case int16:
		return b != 0
	case int32:
		return b != 0
	case int64:
		return b != 0
	case int:
		return b != 0
	default:
		return false
	}
}

func appendExtraLegacy(b *strings.Builder, raw any, depth, maxBytes int) {
	if depth > maxLegacyNBTDepth || b.Len() >= maxBytes {
		return
	}
	switch list := raw.(type) {
	case []any:
		for _, elem := range list {
			if b.Len() >= maxBytes {
				return
			}
			writeNBTComponentLegacy(b, elem, depth, maxBytes)
		}
	case []map[string]any:
		for _, elem := range list {
			if b.Len() >= maxBytes {
				return
			}
			writeNBTComponentLegacy(b, elem, depth, maxBytes)
		}
	}
}
