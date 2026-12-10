package session

import (
	"image/color"
	"strings"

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
	compIDTrim          = componentIDOr("minecraft:trim", 58)
	bedrockToJavaAlias  = buildBedrockToJavaAliases()
	canonicalEnchByName = buildEnchantmentMap()
	trimMaterialsByName = buildTrimMaterialMap()
	trimPatternsByName  = buildTrimPatternMap()
)

func componentIDOr(name string, fallback int32) int32 {
	if id, ok := javadata.DataComponentTypeID(name); ok {
		return id
	}
	return fallback
}

func buildBedrockToJavaAliases() map[string]string {
	// These entries correspond 1:1 with Bedrock-named items whose Java registry ID differs.
	m := map[string]string{
		"minecraft:brick_block":             "minecraft:bricks",
		"minecraft:stone_stairs":            "minecraft:cobblestone_stairs",
		"minecraft:web":                     "minecraft:cobweb",
		"minecraft:deadbush":                "minecraft:dead_bush",
		"minecraft:grass_path":              "minecraft:dirt_path",
		"minecraft:end_bricks":              "minecraft:end_stone_bricks",
		"minecraft:end_brick_stairs":        "minecraft:end_stone_brick_stairs",
		"minecraft:azalea_leaves_flowered":  "minecraft:flowering_azalea_leaves",
		"minecraft:frog_spawn":              "minecraft:frogspawn",
		"minecraft:glow_frame":              "minecraft:glow_item_frame",
		"minecraft:frame":                   "minecraft:item_frame",
		"minecraft:lit_pumpkin":             "minecraft:jack_o_lantern",
		"adamant:knowledge_book":            "minecraft:knowledge_book",
		"minecraft:silver_glazed_terracotta": "minecraft:light_gray_glazed_terracotta",
		"minecraft:light_block_15":          "minecraft:light",
		"minecraft:waterlily":               "minecraft:lily_pad",
		"minecraft:magma":                   "minecraft:magma_block",
		"minecraft:empty_map":               "minecraft:map",
		"minecraft:melon_block":             "minecraft:melon",
		"minecraft:netherbrick":             "minecraft:nether_brick",
		"minecraft:nether_brick":            "minecraft:nether_bricks",
		"minecraft:quartz_ore":              "minecraft:nether_quartz_ore",
		"minecraft:noteblock":               "minecraft:note_block",
		"minecraft:wooden_button":           "minecraft:oak_button",
		"minecraft:wooden_door":             "minecraft:oak_door",
		"minecraft:fence_gate":              "minecraft:oak_fence_gate",
		"minecraft:wooden_pressure_plate":   "minecraft:oak_pressure_plate",
		"minecraft:trapdoor":                "minecraft:oak_trapdoor",
		"minecraft:golden_rail":             "minecraft:powered_rail",
		"minecraft:prismarine_bricks_stairs": "minecraft:prismarine_brick_stairs",
		"minecraft:red_nether_brick":        "minecraft:red_nether_bricks",
		"minecraft:dirt_with_roots":         "minecraft:rooted_dirt",
		"minecraft:undyed_shulker_box":      "minecraft:shulker_box",
		"minecraft:slime":                   "minecraft:slime_block",
		"minecraft:small_dripleaf_block":    "minecraft:small_dripleaf",
		"minecraft:snow":                    "minecraft:snow_block",
		"minecraft:mob_spawner":             "minecraft:spawner",
		"minecraft:normal_stone_slab":       "minecraft:stone_slab",
		"minecraft:hardened_clay":           "minecraft:terracotta",
		"minecraft:waxed_copper":            "minecraft:waxed_copper_block",
		"minecraft:zombie_pigman_spawn_egg": "minecraft:zombified_piglin_spawn_egg",
	}
	return m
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

// encodeItemStack converts a server item.Stack into a Java 26.3 wire ItemStack.
func encodeItemStack(it item.Stack) v777.ItemStack {
	if it.Empty() {
		return v777.ItemStack{}
	}
	name := javaItemName(it.Item())
	id, ok := javadata.ItemID(name)
	if !ok {
		return v777.ItemStack{}
	}
	return v777.ItemStack{
		Count:  int32(it.Count()),
		ItemID: id,
		Patch:  encodeItemPatch(it),
	}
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

func encodeItemPatch(it item.Stack) v777.DataComponentPatch {
	var added []v777.DataComponent
	if customName := it.CustomName(); customName != "" {
		added = append(added, v777.DataComponent{
			TypeID: componentIDOr("minecraft:custom_name", v777.ComponentCustomName),
			Value:  javatext.NBT(text.ParseLegacy(customName)),
		})
	}
	if lore := it.Lore(); len(lore) > 0 {
		lines := make([]any, len(lore))
		for i, line := range lore {
			lines[i] = javatext.NBT(text.ParseLegacy(line))
		}
		added = append(added, v777.DataComponent{
			TypeID: componentIDOr("minecraft:lore", v777.ComponentLore),
			Value:  lines,
		})
	}
	if maxDur := it.MaxDurability(); maxDur > 0 {
		if dmg := maxDur - it.Durability(); dmg > 0 {
			added = append(added, v777.DataComponent{
				TypeID: componentIDOr("minecraft:damage", v777.ComponentDamage),
				Value:  int32(dmg),
			})
		}
	}
	if it.Unbreakable() {
		added = append(added, v777.DataComponent{
			TypeID: componentIDOr("minecraft:unbreakable", v777.ComponentUnbreakable),
			Value:  struct{}{},
		})
	}
	added = appendEnchantmentComponents(added, it)
	added = appendItemSpecificComponents(added, it.Item())
	return v777.DataComponentPatch{Added: added}
}

func appendEnchantmentComponents(added []v777.DataComponent, it item.Stack) []v777.DataComponent {
	enchs := it.Enchantments()
	if len(enchs) == 0 {
		return added
	}
	entries := make([]v777.EnchantmentEntry, 0, len(enchs))
	for _, e := range enchs {
		if id, ok := javadata.EnchantmentID(item.CanonicalEnchantmentID(e.Type())); ok {
			entries = append(entries, v777.EnchantmentEntry{ID: id, Level: int32(e.Level())})
		}
	}
	if len(entries) == 0 {
		return added
	}
	typeID := componentIDOr("minecraft:enchantments", v777.ComponentEnchantments)
	if _, isBook := it.Item().(item.EnchantedBook); isBook {
		typeID = componentIDOr("minecraft:stored_enchantments", v777.ComponentStoredEnchantments)
	}
	return append(added, v777.DataComponent{TypeID: typeID, Value: entries})
}

func appendItemSpecificComponents(added []v777.DataComponent, it world.Item) []v777.DataComponent {
	if rgb, ok := itemDyedColor(it); ok {
		added = append(added, v777.DataComponent{
			TypeID: componentIDOr("minecraft:dyed_color", v777.ComponentDyedColor),
			Value:  rgb,
		})
	}
	if trim, ok := itemTrim(it); ok && !trim.Zero() {
		if raw := encodeArmorTrimRaw(trim); raw != nil {
			added = append(added, v777.DataComponent{TypeID: compIDTrim, Raw: raw})
		}
	}
	if p, ok := itemPotion(it); ok {
		if potID, found := javadata.RegistryID("minecraft:potion", p.ID()); found {
			added = append(added, v777.DataComponent{
				TypeID: componentIDOr("minecraft:potion_contents", v777.ComponentPotionContents),
				Value:  v777.PotionContents{Potion: java.Some(potID)},
			})
		}
	}
	if m, ok := it.(item.FilledMap); ok && (m.HasCanonicalID || m.HasNativeID) {
		id := m.CanonicalID
		if !m.HasCanonicalID {
			id = int32(m.NativeID)
		}
		added = append(added, v777.DataComponent{
			TypeID: componentIDOr("minecraft:map_id", v777.ComponentMapID),
			Value:  id,
		})
	}
	return added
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

func encodeArmorTrimRaw(trim item.ArmourTrim) []byte {
	if trim.Zero() {
		return nil
	}
	matID, ok := javadata.RegistryID("minecraft:trim_material", "minecraft:"+trim.Material.TrimMaterial())
	if !ok {
		return nil
	}
	patID, ok := javadata.RegistryID("minecraft:trim_pattern", "minecraft:"+trim.Template.String())
	if !ok {
		return nil
	}
	var w java.Writer
	w.VarInt(matID + 1)
	w.VarInt(patID + 1)
	return w.B
}

// decodeItemStack converts a Java 26.3 wire ItemStack into a server item.Stack.
func decodeItemStack(st v777.ItemStack) item.Stack {
	if st.Count <= 0 {
		return item.Stack{}
	}
	name, ok := javadata.ItemName(st.ItemID)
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
	s := item.NewStack(it, int(st.Count))
	maxDur := s.MaxDurability()
	var customMaxDur int
	for _, c := range st.Patch.Added {
		if c.TypeID == v777.ComponentMaxDamage {
			if n, ok := int32FromAny(c.Value); ok && n > 0 {
				customMaxDur = int(n)
			}
		}
	}
	for _, c := range st.Patch.Added {
		s = applyDecodedComponent(s, c, maxDur, customMaxDur)
	}
	return s
}

func applyDecodedComponent(s item.Stack, c v777.DataComponent, maxDur, customMaxDur int) item.Stack {
	switch c.TypeID {
	case v777.ComponentCustomName, v777.ComponentItemName:
		if name := nbtComponentToLegacy(c.Value); name != "" {
			s = s.WithCustomName(name)
		}
	case v777.ComponentLore:
		if rawLines, ok := c.Value.([]any); ok {
			lines := make([]string, 0, len(rawLines))
			for _, line := range rawLines {
				lines = append(lines, nbtComponentToLegacy(line))
			}
			s = s.WithLore(lines...)
		}
	case v777.ComponentDamage:
		if dmg, ok := int32FromAny(c.Value); ok && dmg >= 0 && maxDur > 0 {
			effectiveMax := maxDur
			if customMaxDur > 0 && customMaxDur < effectiveMax {
				effectiveMax = customMaxDur
			}
			clamped := min(int(dmg), effectiveMax-1)
			s = s.WithDurability(maxDur - clamped)
		}
	case v777.ComponentUnbreakable:
		s = s.AsUnbreakable()
	case v777.ComponentEnchantments, v777.ComponentStoredEnchantments:
		if entries, ok := c.Value.([]v777.EnchantmentEntry); ok {
			var enchs []item.Enchantment
			for _, entry := range entries {
				if name, ok := javadata.EnchantmentName(entry.ID); ok {
					if et, ok := canonicalEnchByName[name]; ok && entry.Level > 0 {
						enchs = append(enchs, item.NewEnchantment(et, int(min(entry.Level, 255))))
					}
				}
			}
			if len(enchs) > 0 {
				s = s.WithForcedEnchantments(enchs...)
			}
		}
	case v777.ComponentDyedColor:
		if rgb, ok := int32FromAny(c.Value); ok {
			s = applyDecodedDyedColor(s, color.RGBA{
				R: uint8((rgb >> 16) & 0xff),
				G: uint8((rgb >> 8) & 0xff),
				B: uint8(rgb & 0xff),
				A: 0xff,
			})
		}
	case v777.ComponentPotionContents:
		if pc, ok := c.Value.(v777.PotionContents); ok && pc.Potion.Set {
			if name, ok := javadata.RegistryName("minecraft:potion", pc.Potion.Val); ok {
				if p, ok := potion.FromID(name); ok {
					s = applyDecodedPotion(s, p)
				}
			}
		}
	case v777.ComponentMapID:
		if id, ok := int32FromAny(c.Value); ok && id >= 0 {
			if m, ok := s.Item().(item.FilledMap); ok {
				m.CanonicalID, m.HasCanonicalID = id, true
				s = s.WithItem(m)
			}
		}
	default:
		if c.TypeID == compIDTrim && len(c.Raw) > 0 {
			if trim, ok := decodeArmorTrimRaw(c.Raw); ok {
				if trimmable, ok := s.Item().(item.Trimmable); ok {
					s = s.WithItem(trimmable.WithTrim(trim))
				}
			}
		}
	}
	return s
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

func decodeArmorTrimRaw(raw []byte) (item.ArmourTrim, bool) {
	r := java.NewReader(raw)
	matRef := r.VarInt()
	patRef := r.VarInt()
	if r.Err() != nil || matRef <= 0 || patRef <= 0 {
		return item.ArmourTrim{}, false
	}
	matName, ok := javadata.RegistryName("minecraft:trim_material", matRef-1)
	if !ok {
		return item.ArmourTrim{}, false
	}
	patName, ok := javadata.RegistryName("minecraft:trim_pattern", patRef-1)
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

func nbtComponentToLegacy(v any) string {
	switch val := v.(type) {
	case string:
		return val
	case map[string]any:
		var b strings.Builder
		if colorName, ok := val["color"].(string); ok {
			if code, exists := legacyColorCodes[colorName]; exists {
				b.WriteString(code)
			}
		}
		if bold, _ := val["bold"].(bool); bold {
			b.WriteString("§l")
		}
		if italic, _ := val["italic"].(bool); italic {
			b.WriteString("§o")
		}
		if underlined, _ := val["underlined"].(bool); underlined {
			b.WriteString("§n")
		}
		if strikethrough, _ := val["strikethrough"].(bool); strikethrough {
			b.WriteString("§m")
		}
		if obfuscated, _ := val["obfuscated"].(bool); obfuscated {
			b.WriteString("§k")
		}
		if t, ok := val["text"].(string); ok {
			b.WriteString(t)
		} else if tr, ok := val["translate"].(string); ok {
			b.WriteString(tr)
		}
		appendExtraLegacy(&b, val["extra"])
		return b.String()
	}
	return ""
}

func appendExtraLegacy(b *strings.Builder, raw any) {
	switch list := raw.(type) {
	case []any:
		for _, elem := range list {
			b.WriteString(nbtComponentToLegacy(elem))
		}
	case []map[string]any:
		for _, elem := range list {
			b.WriteString(nbtComponentToLegacy(elem))
		}
	}
}
