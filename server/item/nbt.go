package item

import (
	"bytes"
	"encoding/gob"
	"maps"
	"math"
	"sort"

	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
)

const (
	maxDragonflyDataBytes      = 16 * 1024
	maxItemNameBytes           = 256
	maxItemLoreLines           = 64
	maxItemLoreBytes           = 256
	maxItemNBTDepth            = 16
	maxDecodedEnchantmentLevel = 255
	nbtDepthKey                = "\x00adamant_nbt_depth"
)

// WriteNBT encodes a Stack in the world format into a map that can be
// encoded using NBT: the name, metadata value, count and block of its item,
// with the compound of WriteTag under "tag" when it is not empty.
func WriteNBT(s Stack) map[string]any {
	if s.Empty() {
		return make(map[string]any)
	}
	data := make(map[string]any, 5)
	writeItemStack(data, writeTagIfAny(s), s)
	return data
}

// WriteTag encodes the tag compound of a Stack in the world format: the NBT
// of its item, its damage, name and lore, enchantments, lock, anvil cost,
// unbreakable tag and dragonfly data.
func WriteTag(s Stack) map[string]any {
	if tag := writeTagIfAny(s); tag != nil {
		return tag
	}
	return make(map[string]any)
}

func writeTagIfAny(s Stack) map[string]any {
	if s.Empty() {
		return nil
	}
	nbt, isNBTer := s.item.(world.NBTer)
	_, isDurable := s.item.(Durable)
	if !isNBTer && !isDurable && s.anvilCost <= 0 && s.customName == "" && len(s.lore) == 0 && len(s.data) == 0 && len(s.enchantments) == 0 && s.lockMode == NotLocked && !s.unbreakable {
		return nil
	}
	tag := make(map[string]any, 4)
	if isNBTer {
		for k, v := range nbt.EncodeNBT() {
			tag[k] = v
		}
	}
	writeAnvilCost(tag, s)
	writeDamage(tag, s)
	writeDisplay(tag, s)
	writeDragonflyData(tag, s)
	writeEnchantments(tag, s)
	writeItemLock(tag, s)
	writeUnbreakable(tag, s)
	if len(tag) == 0 {
		return nil
	}
	return tag
}

// ReadNBT decodes data of the world format, as WriteNBT encodes it, into an
// item stack, whose item's name and count it reads from data itself.
func ReadNBT(data map[string]any, registries ...world.BlockRegistry) Stack {
	return readNBT(data, NBTDepth(data), registries...)
}

// ReadNBTDepth decodes data of the world format at a known nesting depth so
// recursive container/item decoding stops cleanly at maxItemNBTDepth.
func ReadNBTDepth(data map[string]any, depth int, registries ...world.BlockRegistry) Stack {
	return readNBT(data, depth, registries...)
}

// NBTDepth returns the internal item-NBT recursion depth carried on a decoded
// tag map, or 0 if none is present.
func NBTDepth(m map[string]any) int {
	d, _ := m[nbtDepthKey].(int)
	return d
}

func readNBT(data map[string]any, depth int, registries ...world.BlockRegistry) Stack {
	if depth >= maxItemNBTDepth || data == nil {
		return Stack{}
	}
	tag, ok := data["tag"].(map[string]any)
	if !ok {
		tag = map[string]any{}
	}
	return ReadTag(tag, readItemStack(data, tag, depth, registries...))
}

// ReadTag applies a tag compound of the world format, as WriteTag encodes it,
// to the stack passed and returns the result. It does not decode the NBT of
// the item, which ReadNBT does.
func ReadTag(tag map[string]any, s Stack) Stack {
	readAnvilCost(tag, &s)
	readDamage(tag, &s)
	readDisplay(tag, &s)
	readDragonflyData(tag, &s)
	readEnchantments(tag, &s)
	readItemLock(tag, &s)
	readUnbreakable(tag, &s)
	return s
}

// MapNBT converts an item's name, count, damage (and properties when it is a
// block) in a map obtained by decoding NBT at key k to a Stack.
func MapNBT(x map[string]any, k string, registries ...world.BlockRegistry) Stack {
	if m, ok := x[k].(map[string]any); ok {
		if len(registries) == 0 {
			registries = []world.BlockRegistry{world.BlockRegistryFromNBT(x)}
		}
		return readNBT(m, NBTDepth(x)+1, registries...)
	}
	return Stack{}
}

// writeItemStack writes the name, metadata value, count and NBT of an item to a map ready for NBT encoding.
func writeItemStack(m, t map[string]any, s Stack) {
	m["Name"], m["Damage"] = s.Item().EncodeItem()
	if b, ok := s.Item().(world.Block); ok {
		v := make(map[string]any, 3)
		writeBlock(v, b)
		m["Block"] = v
	}
	m["Count"] = byte(min(max(s.Count(), 0), math.MaxUint8))
	if len(t) > 0 {
		m["tag"] = t
	}
}

// writeBlock writes the name, properties and version of a block to a map ready for NBT encoding.
func writeBlock(m map[string]any, b world.Block) {
	m["name"], m["states"] = b.EncodeBlock()
	m["version"] = chunk.CurrentBlockVersion
}

// writeDragonflyData writes additional data associated with a Stack to a map for NBT encoding.
func writeDragonflyData(m map[string]any, s Stack) {
	if len(s.data) == 0 {
		return
	}
	if v := s.Values(); len(v) != 0 {
		slice := mapToSlice(v)
		if len(slice) > maxDragonflyDataEntries {
			return
		}
		buf := new(bytes.Buffer)
		if err := gob.NewEncoder(buf).Encode(slice); err != nil || buf.Len() > maxDragonflyDataBytes {
			return
		}
		m["dragonflyData"] = buf.Bytes()
	}
}

// mapToSlice converts a map to a slice of the type mapValue and orders the slice by the keys in the map to ensure a
// deterministic order.
func mapToSlice(m map[string]any) []mapValue {
	values := make([]mapValue, 0, len(m))
	for k, v := range m {
		values = append(values, mapValue{K: k, V: v})
	}
	sort.Slice(values, func(i, j int) bool {
		return values[i].K < values[j].K
	})
	return values
}

// mapValue represents a value in a map. It is used to convert maps to a slice and order the slice before encoding to
// NBT to ensure a deterministic output.
//
// Its name and field names are part of the on-disk format: gob identifies the
// type by name, so worlds written before this moved package still decode.
type mapValue struct {
	K string
	V any
}

// javaOnlyEnchantmentsKey is the key of the item NBT that holds the
// Java-only enchantments of a stack (RegisterJavaOnlyEnchantment): a list of
// compounds of an id, the Java ID of an enchantment as a string, and a lvl,
// its level as a short, as the compounds of ench hold a Bedrock ID and a
// level. BDS keeps the key as it is in the items it loads, saves and sends,
// and when it enchants one, as it does not know it.
const serverOnlyEnchantmentsKey = "adamant:ench"

// writeEnchantments writes the enchantments of an item to a map for NBT
// encoding: those with an ID under ench, the Java-only ones under
// javaOnlyEnchantmentsKey. As before, ench is written for any enchantment
// that is not Java-only, empty if none of them has an ID; a stack of
// Java-only enchantments alone has none.
func writeEnchantments(m map[string]any, s Stack) {
	if len(s.enchantments) == 0 {
		return
	}
	var enchantments, serverOnly []map[string]any
	other := false
	for _, e := range s.Enchantments() {
		if eType, ok := EnchantmentID(e.Type()); ok {
			enchantments = append(enchantments, map[string]any{
				"id":  int16(eType),
				"lvl": int16(min(max(e.Level(), 0), math.MaxInt16)),
			})
		} else if IsServerOnlyEnchantment(e.Type()) {
			serverOnly = append(serverOnly, map[string]any{
				"id":  CanonicalEnchantmentID(e.Type()),
				"lvl": int16(min(max(e.Level(), 0), math.MaxInt16)),
			})
		} else {
			other = true
		}
	}
	if len(enchantments) != 0 || other {
		m["ench"] = enchantments
	}
	if len(serverOnly) != 0 {
		m[serverOnlyEnchantmentsKey] = serverOnly
	}
}

// writeDisplay writes the display name and lore of an item to a map for NBT encoding.
func writeDisplay(m map[string]any, s Stack) {
	if s.customName == "" && len(s.lore) == 0 {
		return
	}
	name, lore := s.CustomName(), s.Lore()
	if name == "" && len(lore) == 0 {
		return
	}
	v := make(map[string]any, 2)
	if name != "" {
		v["Name"] = name
	}
	if len(lore) != 0 {
		v["Lore"] = lore
	}
	m["display"] = v
}

// writeDamage writes the damage of a durable Stack as an int16 to a map for NBT
// encoding, unless the NBT of its item holds a damage other than zero.
func writeDamage(m map[string]any, s Stack) {
	if v, ok := m["Damage"]; ok {
		if known, zero := isZeroNumber(v); !known || !zero {
			return
		}
	}
	if _, ok := s.Item().(Durable); !ok {
		return
	}
	dmg := max(s.MaxDurability()-s.Durability(), 0)
	if dmg > math.MaxInt16 {
		m["Damage"] = int32(min(dmg, math.MaxInt32))
	} else {
		m["Damage"] = int16(dmg)
	}
}

// writeAnvilCost ...
func writeAnvilCost(m map[string]any, s Stack) {
	if cost := s.AnvilCost(); cost > 0 {
		m["RepairCost"] = int32(min(cost, math.MaxInt32))
	}
}

// writeUnbreakable writes the unbreakable tag to an item stack if it is unbreakable.
func writeUnbreakable(m map[string]any, s Stack) {
	if s.Unbreakable() {
		m["Unbreakable"] = byte(1)
	}
}

func writeItemLock(m map[string]any, s Stack) {
	if s.Locked() {
		m["minecraft:item_lock"] = s.LockMode().LegacyValue()
	}
}

// readItemStack reads a Stack from the NBT in the map passed.
func readItemStack(m, t map[string]any, depth int, registries ...world.BlockRegistry) Stack {
	var it world.Item
	if blockItem, ok := nbtBlock(m, "Block", registries...).(world.Item); ok {
		it = blockItem
	}
	if it == nil {
		if v, ok := world.ItemByName(nbtString(m, "Name"), nbtInt16(m, "Damage")); ok {
			it = v
		}
	}
	if it == nil {
		return Stack{}
	}
	if n, ok := it.(world.NBTer); ok {
		if depth+1 < maxItemNBTDepth {
			childTag := maps.Clone(t)
			if childTag == nil {
				childTag = map[string]any{}
			}
			childTag[nbtDepthKey] = depth + 1
			if decoded, ok := world.DecodeNBT(n, childTag, registries...).(world.Item); ok {
				it = decoded
			}
		}
	}
	return NewStack(it, int(nbtUint8(m, "Count")))
}

// readDamage reads the damage value stored in the NBT with the Damage tag and saves it to the Stack passed.
func readDamage(m map[string]any, s *Stack) {
	var dmg int
	switch v := m["Damage"].(type) {
	case int16:
		dmg = int(v)
	case int32:
		dmg = int(v)
	case uint8:
		dmg = int(v)
	case int8:
		dmg = int(v)
	default:
		return
	}
	if dmg > 0 {
		if nbtBool(m, "Unbreakable") && s.MaxDurability() != -1 {
			*s = s.WithDurability(max(1, s.MaxDurability()-dmg))
			return
		}
		*s = s.Damage(dmg)
	}
}

// readAnvilCost ...
func readAnvilCost(m map[string]any, s *Stack) {
	if cost := nbtInt32(m, "RepairCost"); cost > 0 {
		*s = s.WithAnvilCost(int(cost))
	}
}

// readEnchantments reads the enchantments stored in the ench tag of the NBT
// passed, and the Java-only ones under javaOnlyEnchantmentsKey, and stores
// them into a Stack. Entries of an unknown ID are left out.
func readEnchantments(m map[string]any, s *Stack) {
	for _, ench := range nbtCompounds(m, "ench") {
		if t, ok := EnchantmentByID(int(nbtInt16(ench, "id"))); ok {
			// NewEnchantment panics below level 1, and this NBT is read from client packets
			// and player saves, so it cannot be trusted to hold a sensible level.
			lvl := int(min(max(nbtInt16(ench, "lvl"), 1), maxDecodedEnchantmentLevel))
			*s = s.WithForcedEnchantments(NewEnchantment(t, lvl))
		}
	}
	for _, ench := range nbtCompounds(m, serverOnlyEnchantmentsKey) {
		// The Java ID of the enchantment names it even once Bedrock gives
		// it an ID and it is registered with that.
		if t, ok := enchantmentByCanonicalID(nbtString(ench, "id")); ok {
			lvl := int(min(max(nbtInt16(ench, "lvl"), 1), maxDecodedEnchantmentLevel))
			*s = s.WithForcedEnchantments(NewEnchantment(t, lvl))
		}
	}
}

// nbtCompounds returns the compounds of the list at key k of m.
func nbtCompounds(m map[string]any, k string) []map[string]any {
	compounds, ok := m[k].([]map[string]any)
	if !ok {
		for _, e := range nbtSlice(m, k) {
			if v, ok := e.(map[string]any); ok {
				compounds = append(compounds, v)
			}
		}
	}
	return compounds
}

// readDisplay reads the display data present in the display field in the NBT. It includes a custom name of the item
// and the lore.
func readDisplay(m map[string]any, s *Stack) {
	if display, ok := m["display"].(map[string]any); ok {
		if name, ok := display["Name"].(string); ok {
			// Only add the custom name if actually set.
			*s = s.WithCustomName(truncateUTF8(name, maxItemNameBytes))
		}
		if lore, ok := display["Lore"].([]string); ok {
			n := min(len(lore), maxItemLoreLines)
			loreLines := make([]string, n)
			for i := range n {
				loreLines[i] = truncateUTF8(lore[i], maxItemLoreBytes)
			}
			if len(loreLines) != 0 {
				*s = s.WithLore(loreLines...)
			}
		} else if lore, ok := display["Lore"].([]any); ok {
			n := min(len(lore), maxItemLoreLines)
			loreLines := make([]string, 0, n)
			for _, l := range lore[:n] {
				if line, ok := l.(string); ok {
					loreLines = append(loreLines, truncateUTF8(line, maxItemLoreBytes))
				}
			}
			if len(loreLines) != 0 {
				*s = s.WithLore(loreLines...)
			}
		}
	}
}

// readDragonflyData reads data written to the dragonflyData field in the NBT of an item and adds it to the Stack
// passed.
func readDragonflyData(m map[string]any, s *Stack) {
	if customData, ok := m["dragonflyData"]; ok {
		d, ok := customData.([]byte)
		if !ok {
			if itf, ok := customData.([]int8); ok {
				if len(itf) > maxDragonflyDataBytes {
					return
				}
				d = make([]byte, 0, len(itf))
				for _, v := range itf {
					d = append(d, byte(v))
				}
			}
			if itf, ok := customData.([]any); ok {
				if len(itf) > maxDragonflyDataBytes {
					return
				}
				d = make([]byte, 0, len(itf))
				for _, v := range itf {
					switch b := v.(type) {
					case byte:
						d = append(d, b)
					case int8:
						d = append(d, byte(b))
					}
				}
			}
		}
		if len(d) == 0 || len(d) > maxDragonflyDataBytes {
			return
		}
		var (
			values  []mapValue
			decoded bool
		)
		if bytes.HasPrefix(d, dragonflyDataMagic) {
			values, decoded = decodeSafeDragonflyData(d)
		} else {
			values, decoded = decodeLegacyGobDragonflyData(d)
		}
		if !decoded {
			return
		}
		for _, val := range values {
			*s = s.WithValue(val.K, val.V)
		}
	}
}

func readItemLock(m map[string]any, s *Stack) {
	if mode, ok := lockModeFromValue(m["minecraft:item_lock"]); ok {
		*s = s.WithLockMode(mode)
		return
	}
	if mode, ok := lockModeFromValue(m["item_lock"]); ok {
		*s = s.WithLockMode(mode)
	}
}

func lockModeFromValue(v any) (LockMode, bool) {
	switch v := v.(type) {
	case map[string]any:
		mode, _ := v["mode"].(string)
		return ParseLockMode(mode)
	case uint8:
		return LockModeFromLegacyValue(v)
	case int8:
		if v >= 0 {
			return LockModeFromLegacyValue(uint8(v))
		}
	case int16:
		if v >= 0 && v <= 255 {
			return LockModeFromLegacyValue(uint8(v))
		}
	case int32:
		if v >= 0 && v <= 255 {
			return LockModeFromLegacyValue(uint8(v))
		}
	case int64:
		if v >= 0 && v <= 255 {
			return LockModeFromLegacyValue(uint8(v))
		}
	case string:
		return ParseLockMode(v)
	}
	return NotLocked, false
}

func isZeroNumber(v any) (bool, bool) {
	switch n := v.(type) {
	case int:
		return true, n == 0
	case int8:
		return true, n == 0
	case int16:
		return true, n == 0
	case int32:
		return true, n == 0
	case int64:
		return true, n == 0
	case uint:
		return true, n == 0
	case uint8:
		return true, n == 0
	case uint16:
		return true, n == 0
	case uint32:
		return true, n == 0
	case uint64:
		return true, n == 0
	case float32:
		return true, n == 0
	case float64:
		return true, n == 0
	default:
		return false, false
	}
}

// readUnbreakable reads the unbreakable value stored in the NBT with the Unbreakable tag and saves it to the Stack
// passed.
func readUnbreakable(m map[string]any, s *Stack) {
	if nbtBool(m, "Unbreakable") {
		*s = s.AsUnbreakable()
	}
}

// The readers below mirror the exported helpers in server/internal/nbtconv.
// They are duplicated rather than imported because nbtconv depends on this
// package: the item codec has to live here for the dependency to point the
// right way, and these are the only helpers it needs.

// nbtBool reads a uint8 value from a map at key k and returns true if it equals 1.
func nbtBool(m map[string]any, k string) bool { return nbtUint8(m, k) == 1 }

// nbtUint8 reads a uint8 value from a map at key k.
func nbtUint8(m map[string]any, k string) uint8 {
	v, _ := m[k].(uint8)
	return v
}

// nbtString reads a string value from a map at key k.
func nbtString(m map[string]any, k string) string {
	v, _ := m[k].(string)
	return v
}

// nbtInt16 reads an int16 value from a map at key k, accepting integer types
// produced by NBT decoders across Bedrock and Java formats.
func nbtInt16(m map[string]any, k string) int16 {
	switch v := m[k].(type) {
	case int16:
		return v
	case int32:
		return int16(v)
	case int8:
		return int16(v)
	case uint8:
		return int16(v)
	default:
		return 0
	}
}

// nbtInt32 reads an int32 value from a map at key k.
func nbtInt32(m map[string]any, k string) int32 {
	v, _ := m[k].(int32)
	return v
}

// nbtSlice reads a []any value from a map at key k.
func nbtSlice(m map[string]any, k string) []any {
	v, _ := m[k].([]any)
	return v
}

// nbtBlock decodes the data of a block in a map at key k into a world.Block.
func nbtBlock(m map[string]any, k string, registries ...world.BlockRegistry) world.Block {
	if mk, ok := m[k].(map[string]any); ok {
		name, _ := mk["name"].(string)
		properties, _ := mk["states"].(map[string]any)
		var registry world.BlockRegistry = world.DefaultBlockRegistry
		if len(registries) != 0 && registries[0] != nil {
			registry = registries[0]
		}
		b, _ := registry.BlockByName(name, properties)
		return b
	}
	return nil
}
