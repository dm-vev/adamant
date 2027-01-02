package session

import (
	"maps"
	"math"
	"slices"
	"strconv"

	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

// networkItemNBT returns the item NBT ItemStack sends for a stack: the tag
// compound of the world format (item.WriteTag), with the damage of a durable
// item as an int32 where the world format writes an int16, and the Java-only
// enchantments shown as showJavaOnlyEnchantments shows them.
func networkItemNBT(s item.Stack) map[string]any {
	tag := item.WriteTag(s)
	showJavaOnlyEnchantments(tag, s)
	if _, ok := s.Item().(item.Durable); !ok {
		return tag
	}
	damage := s.MaxDurability() - s.Durability()
	tagDamage, ok := tag["Damage"].(int16)
	if !ok || tagDamage != int16(damage) {
		// The NBT of the item holds a damage of its own, which WriteTag
		// kept.
		return tag
	}
	if damage != 0 {
		if nbter, ok := s.Item().(world.NBTer); ok {
			if own, ok := nbter.EncodeNBT()["Damage"].(int16); ok && own == tagDamage {
				// The NBT of the item holds the same damage, as an int16,
				// which WriteTag kept.
				return tag
			}
		}
	}
	tag["Damage"] = int32(damage)
	return tag
}

// readNetworkItemNBT applies item NBT a client sent in an ItemStack to s, a
// new stack of the item it names, and returns the result: the tag compound
// of the world format (item.ReadTag), with the damage an int32 where the world
// format has an int16, less the lore lines of showJavaOnlyEnchantments. A
// damage of any other type is no damage.
func readNetworkItemNBT(tag map[string]any, s item.Stack) item.Stack {
	return withoutJavaOnlyLore(readNetworkTag(tag, s))
}

const (
	maxClientItemNBTDepth      = 8
	maxClientItemNestedEntries = 64
	maxClientItemNBTNodes      = 2048
)

type nbtBudget struct {
	nested int
	nodes  int
}

// sanitizeClientItemNBT returns a bounded copy of untrusted client item NBT
// with every "dragonflyData" entry stripped recursively (so untrusted wire
// bytes never reach encoding/gob) and nested container depth, item counts,
// and total NBT nodes capped.
func sanitizeClientItemNBT(tag map[string]any) map[string]any {
	if len(tag) == 0 {
		return nil
	}
	budget := nbtBudget{
		nested: maxClientItemNestedEntries,
		nodes:  maxClientItemNBTNodes,
	}
	return sanitizeNBTMap(tag, 0, &budget)
}

func isNestedItemKey(k string) bool {
	return k == "Items" || k == "items" || k == "chargedItem" || k == "ChargedItem"
}

func sanitizeNBTMap(m map[string]any, depth int, budget *nbtBudget) map[string]any {
	if len(m) == 0 || depth > maxClientItemNBTDepth || budget.nodes <= 0 {
		return nil
	}
	out := make(map[string]any, min(len(m), budget.nodes))
	for k, v := range m {
		if budget.nodes <= 0 {
			break
		}
		if k == "dragonflyData" {
			continue
		}
		budget.nodes--
		if isNestedItemKey(k) {
			if sv, ok := sanitizeNestedItemValue(v, depth+1, budget); ok {
				out[k] = sv
			}
			continue
		}
		if sv, ok := sanitizeNBTValue(v, depth+1, budget); ok {
			out[k] = sv
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func sanitizeNestedItemValue(v any, depth int, budget *nbtBudget) (any, bool) {
	if depth > maxClientItemNBTDepth || budget.nested <= 0 || budget.nodes <= 0 {
		return nil, false
	}
	switch x := v.(type) {
	case map[string]any:
		budget.nested--
		m := sanitizeNBTMap(x, depth, budget)
		return m, m != nil
	case []any:
		return sanitizeNestedItemAnySlice(x, depth, budget)
	case []map[string]any:
		return sanitizeNestedItemMapSlice(x, depth, budget)
	default:
		return sanitizeNBTValue(v, depth, budget)
	}
}

func sanitizeNestedItemAnySlice(s []any, depth int, budget *nbtBudget) ([]any, bool) {
	if len(s) == 0 || budget.nested <= 0 || budget.nodes <= 0 {
		return nil, false
	}
	n := min(len(s), budget.nested)
	out := make([]any, 0, n)
	for _, elem := range s {
		if budget.nested <= 0 || budget.nodes <= 0 {
			break
		}
		if m, ok := elem.(map[string]any); ok {
			budget.nested--
			budget.nodes--
			if sm := sanitizeNBTMap(m, depth, budget); sm != nil {
				out = append(out, sm)
			}
		}
	}
	return out, len(out) > 0
}

func sanitizeNestedItemMapSlice(s []map[string]any, depth int, budget *nbtBudget) ([]map[string]any, bool) {
	if len(s) == 0 || budget.nested <= 0 || budget.nodes <= 0 {
		return nil, false
	}
	n := min(len(s), budget.nested)
	out := make([]map[string]any, 0, n)
	for _, elem := range s {
		if budget.nested <= 0 || budget.nodes <= 0 {
			break
		}
		budget.nested--
		budget.nodes--
		if sm := sanitizeNBTMap(elem, depth, budget); sm != nil {
			out = append(out, sm)
		}
	}
	return out, len(out) > 0
}

func sanitizeNBTValue(v any, depth int, budget *nbtBudget) (any, bool) {
	switch x := v.(type) {
	case map[string]any:
		if depth > maxClientItemNBTDepth || budget.nodes <= 0 {
			return nil, false
		}
		m := sanitizeNBTMap(x, depth, budget)
		return m, m != nil
	case []any:
		if depth > maxClientItemNBTDepth || budget.nodes <= 0 {
			return nil, false
		}
		out := make([]any, 0, min(len(x), budget.nodes))
		for _, elem := range x {
			if budget.nodes <= 0 {
				break
			}
			budget.nodes--
			if sv, ok := sanitizeNBTValue(elem, depth+1, budget); ok {
				out = append(out, sv)
			}
		}
		return out, len(x) == 0 || len(out) > 0
	case []map[string]any:
		if depth > maxClientItemNBTDepth || budget.nodes <= 0 {
			return nil, false
		}
		out := make([]map[string]any, 0, min(len(x), budget.nodes))
		for _, elem := range x {
			if budget.nodes <= 0 {
				break
			}
			budget.nodes--
			if sm := sanitizeNBTMap(elem, depth+1, budget); sm != nil {
				out = append(out, sm)
			}
		}
		return out, len(x) == 0 || len(out) > 0
	default:
		return v, true
	}
}

// readNetworkTag applies item NBT a client sent to s as readNetworkItemNBT
// does, lore lines and all.
func readNetworkTag(tag map[string]any, s item.Stack) item.Stack {
	if len(tag) == 0 {
		return item.ReadTag(nil, s)
	}
	rawDamage, hasDamage := tag["Damage"]
	if !hasDamage {
		return item.ReadTag(tag, s)
	}
	damage, _ := rawDamage.(int32)
	tag = maps.Clone(tag)
	switch {
	case damage >= math.MinInt16 && damage <= math.MaxInt16:
		tag["Damage"] = int16(damage)
	case damage < 0 || s.MaxDurability() <= math.MaxInt16:
		// Damaging a new stack by any negative damage leaves it whole, and
		// by any damage of its durability or more breaks it, so the bound
		// of an int16 damages it alike.
		tag["Damage"] = int16(max(min(damage, math.MaxInt16), math.MinInt16))
	default:
		// A damage the world format cannot hold, of an item more durable
		// than an int16 counts. ReadTag reads the anvil cost before the
		// damage, which does not change it, so the damage may come first.
		delete(tag, "Damage")
		return item.ReadTag(tag, s.Damage(int(damage)))
	}
	return item.ReadTag(tag, s)
}

// tradeItemNBT returns the NBT of a stack of a trade offer: that of the world
// format (item.WriteNBT), with the Java-only enchantments shown as
// showJavaOnlyEnchantments shows them.
func tradeItemNBT(s item.Stack) map[string]any {
	m := item.WriteNBT(s)
	if tag, ok := m["tag"].(map[string]any); ok {
		showJavaOnlyEnchantments(tag, s)
	}
	return m
}

// showJavaOnlyEnchantments shows a client the Java-only enchantments of s
// (item.RegisterJavaOnlyEnchantment), of which it has no ID: tag, the item
// NBT of s, holds them under adamant:ench, which a client keeps but does not
// read. Each has a lore line of javaOnlyLore before the lore of s, and ench,
// if s has no other enchantment, is an empty list, for the glint a client
// gives an item that has ench (no client was at hand to see it). adamant:ench
// stays, so readNetworkItemNBT reads what a client sends back of the stack
// as s.
func showJavaOnlyEnchantments(tag map[string]any, s item.Stack) {
	if _, ok := tag["adamant:ench"]; !ok {
		return
	}
	lines := javaOnlyLore(s)
	if len(lines) == 0 {
		return
	}
	if _, ok := tag["ench"]; !ok {
		tag["ench"] = []map[string]any{}
	}
	display, _ := tag["display"].(map[string]any)
	display = maps.Clone(display)
	if display == nil {
		display = map[string]any{}
	}
	display["Lore"] = append(lines, s.Lore()...)
	tag["display"] = display
}

// withoutJavaOnlyLore returns s, read from item NBT a client sent, without
// the lore lines showJavaOnlyEnchantments put before its lore: those
// javaOnlyLore gives for the Java-only enchantments s was read with from
// adamant:ench.
func withoutJavaOnlyLore(s item.Stack) item.Stack {
	lore := s.Lore()
	if len(lore) == 0 {
		return s
	}
	lines := javaOnlyLore(s)
	if len(lines) != 0 && len(lore) >= len(lines) && slices.Equal(lore[:len(lines)], lines) {
		return s.WithLore(lore[len(lines):]...)
	}
	return s
}

// javaOnlyLore returns a lore line for each Java-only enchantment of s, in
// the order of s.Enchantments: its name, with the level unless the
// enchantment has the one level, in grey, or red for a curse, as Java's
// Enchantment.getFullname writes them.
func javaOnlyLore(s item.Stack) []string {
	var lines []string
	for _, e := range s.Enchantments() {
		t := e.Type()
		if !item.IsServerOnlyEnchantment(t) {
			continue
		}
		// The reset drops the style a client gives lore of its own.
		prefix := "§r§7"
		if c, ok := t.(interface{ Curse() bool }); ok && c.Curse() {
			prefix = "§r§c"
		}
		var line string
		if e.Level() != 1 || t.MaxLevel() != 1 {
			line = prefix + t.Name() + " " + enchantmentLevel(e.Level())
		} else {
			line = prefix + t.Name()
		}
		lines = append(lines, line)
	}
	return lines
}

var romanLevels = [10]string{"I", "II", "III", "IV", "V", "VI", "VII", "VIII", "IX", "X"}

// enchantmentLevel returns a level as the enchantment.level.N texts of Java
// name it, I to X, and as a number past X, which Java has no text for.
func enchantmentLevel(level int) string {
	if level >= 1 && level <= len(romanLevels) {
		return romanLevels[level-1]
	}
	return strconv.Itoa(level)
}
