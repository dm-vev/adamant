package entity

import (
	"maps"
	"math"

	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

// NativeMobAttribute is one Bedrock actor Attributes entry. BDS 1.26.52.3
// stores these as named compounds with Base, Current, DefaultMin, DefaultMax,
// Min and Max numeric fields. Raw retains any additional fields.
type nativeMobAttr struct {
	Name                   string
	Base, Current          float64
	DefaultMin, DefaultMax float64
	Min, Max               float64
	Raw                    map[string]any
}

// NativeMobItem is a native Bedrock actor equipment/item record. The probed
// 1.26.52.3 item compounds use Name, Count, Damage and WasPickedUp; chest
// inventory entries additionally use Slot. Raw preserves unrecognized tags.
type nativeMobItem struct {
	Name        string
	Count       byte
	Damage      int32
	WasPickedUp byte
	Slot        *int32
	Raw         map[string]any
}

// NativeMobEquipment contains native actor inventory/equipment lists.
type nativeMobEquipment struct {
	Armor, Mainhand, Offhand, ChestItems []nativeMobItem
}

func nativeMobItemFromStack(stack item.Stack) nativeMobItem {
	raw := item.WriteNBT(stack)
	if stack.Empty() {
		return nativeMobItem{Raw: raw}
	}
	name, damage := stack.Item().EncodeItem()
	wear := int32(damage)
	if stack.MaxDurability() > 0 {
		wear = int32(stack.MaxDurability() - stack.Durability())
	}
	return nativeMobItem{Name: name, Count: byte(stack.Count()), Damage: wear, Raw: raw}
}

// cloneNativeMobNBT copies common actor compounds using the runtime's bulk
// map clone. Leave typed arrays and decoder context to the world codec.
func cloneNativeMobNBT(data map[string]any) map[string]any {
	return detachNativeMobValues(maps.Clone(data))
}

// detachNativeMobValues finishes a shallow map copy after any obsolete
// fields have been removed. Only the map itself belongs to the caller.
func detachNativeMobValues(out map[string]any) map[string]any {
	for k, v := range out {
		switch v := v.(type) {
		case byte, int8, int16, int32, int64, int, float32, float64, string, bool, nil:
		case map[string]any:
			out[k] = cloneNativeMobNBT(v)
		case []string:
			out[k] = append([]string(nil), v...)
		case []int32:
			out[k] = append([]int32(nil), v...)
		case []float32:
			out[k] = append([]float32(nil), v...)
		case []any:
			list := make([]any, len(v))
			for i, value := range v {
				switch value := value.(type) {
				case map[string]any:
					list[i] = cloneNativeMobNBT(value)
				case byte, int16, int32, int64, float32, float64, string:
					list[i] = value
				default:
					return world.CloneNativeEntityNBT(out)
				}
			}
			out[k] = list
		default:
			return world.CloneNativeEntityNBT(out)
		}
	}
	return out
}

// mergeNativeMobNBT overlays actor fields, retaining unknown tags and
// same-slot equipment and attribute extensions.
func mergeNativeMobNBT(retained, canonical map[string]any) map[string]any {
	// Most saves update a complete, ordered list. The generic list merge
	// would copy all retained entries twice and build prefixed identity keys.
	if len(canonical) != 1 {
		return world.MergeNativeEntityNBT(retained, canonical)
	}
	next, _ := canonical["Attributes"].([]any)
	old, _ := retained["Attributes"].([]any)
	if len(next) == 0 || len(old) != len(next) || !sameAttributeOrder(old, next) {
		return world.MergeNativeEntityNBT(retained, canonical)
	}
	out := maps.Clone(retained)
	delete(out, "Attributes")
	out = detachNativeMobValues(out)
	list := make([]any, len(old))
	for i, v := range old {
		list[i] = world.MergeNativeEntityNBT(v.(map[string]any), next[i].(map[string]any))
	}
	out["Attributes"] = list
	return out
}

func sameAttributeOrder(old, next []any) bool {
	seen := make(map[string]struct{}, len(old))
	for i, v := range old {
		m, _ := v.(map[string]any)
		n, _ := next[i].(map[string]any)
		name, ok := m["Name"].(string)
		if !ok || n["Name"] != name {
			return false
		}
		if _, duplicate := seen[name]; duplicate {
			return false
		}
		seen[name] = struct{}{}
	}
	return true
}

// readNativeMobAttributes returns a detached Raw compound for every named entry.
func readNativeMobAttributes(data map[string]any) []nativeMobAttr {
	list, ok := data["Attributes"].([]any)
	if !ok {
		return nil
	}
	attrs := make([]nativeMobAttr, 0, len(list))
	for _, raw := range list {
		m, _ := raw.(map[string]any)
		if name, _ := m["Name"].(string); name != "" {
			attrs = append(attrs, decodeNativeMobAttr(name, m))
		}
	}
	return attrs
}

func decodeNativeMobAttr(name string, m map[string]any) nativeMobAttr {
	// Decode while checking whether a shallow copy can safely retain Raw.
	// Numeric fields may themselves contain malformed, mutable values.
	a := nativeMobAttr{Name: name}
	scalars := true
	for key, value := range m {
		switch value.(type) {
		case string, bool, nil:
			continue
		case byte, int8, int16, int32, int64, int, float32, float64:
		default:
			scalars = false
			continue
		}
		n := nativeNBTNumber(value)
		if !isFiniteFloat(n) {
			continue
		}
		switch key {
		case "Base":
			a.Base = n
		case "Current":
			a.Current = n
		case "DefaultMin":
			a.DefaultMin = n
		case "DefaultMax":
			a.DefaultMax = n
		case "Min":
			a.Min = n
		case "Max":
			a.Max = n
		}
	}
	if scalars {
		a.Raw = maps.Clone(m)
	} else {
		a.Raw = world.CloneNativeEntityNBT(m)
	}
	return a
}

// Keep the existing boxed float when its wire representation is unchanged.
// Comparing bits preserves the sign of zero and rejects other numeric widths.
func putAttributeFloat(m map[string]any, key string, v float64) {
	if !(v >= -math.MaxFloat32 && v <= math.MaxFloat32) {
		v = 0
	}
	f := float32(v)
	if old, ok := m[key].(float32); !ok || math.Float32bits(old) != math.Float32bits(f) {
		m[key] = f
	}
}

// encodeNativeMobAttributes preserves the first position of a name and the
// last existing entry. Updates overlay its extensions in the supplied order.
func encodeNativeMobAttributes(existing, updates []nativeMobAttr) []any {
	index := make(map[string]int, max(len(existing), len(updates)))
	out := make([]any, 0, max(len(existing), len(updates)))
	for pass, attrs := range [2][]nativeMobAttr{existing, updates} {
		for i := range attrs {
			a := &attrs[i]
			if a.Name == "" {
				continue
			}
			pos, found := index[a.Name]
			if !found {
				pos = len(out)
				index[a.Name] = pos
				out = append(out, nil)
			}
			var m map[string]any
			switch {
			case found && pass == 1:
				// This compound already belongs to out. Most updates only
				// change the typed fields, so no further copy is necessary.
				m = out[pos].(map[string]any)
				if len(a.Raw) != 0 {
					m = world.MergeNativeEntityNBT(m, a.Raw)
				}
			case a.Raw != nil:
				m = cloneNativeMobNBT(a.Raw)
			default:
				m = make(map[string]any, 7)
			}
			if m["Name"] != a.Name {
				m["Name"] = a.Name
			}
			putAttributeFloat(m, "Base", a.Base)
			putAttributeFloat(m, "Current", a.Current)
			putAttributeFloat(m, "DefaultMin", a.DefaultMin)
			putAttributeFloat(m, "DefaultMax", a.DefaultMax)
			putAttributeFloat(m, "Min", a.Min)
			putAttributeFloat(m, "Max", a.Max)
			out[pos] = m
		}
	}
	return out
}

// ReadNativeMobEquipment reads the probed Bedrock actor equipment compounds.
func readNativeMobEquipment(data map[string]any) nativeMobEquipment {
	return nativeMobEquipment{Armor: readNativeMobItems(data, "Armor"), Mainhand: readNativeMobItems(data, "Mainhand"), Offhand: readNativeMobItems(data, "Offhand"), ChestItems: readNativeMobItems(data, "ChestItems")}
}

// EncodeNativeMobEquipment returns only non-nil lists so a caller can update a
// subset of equipment. Empty, non-nil slices explicitly clear their slots.
func encodeNativeMobEquipment(e nativeMobEquipment) map[string]any {
	out := make(map[string]any, 4)
	if e.Armor != nil {
		out["Armor"] = encodeNativeMobItems(e.Armor, "Armor")
	}
	if e.Mainhand != nil {
		out["Mainhand"] = encodeNativeMobItems(e.Mainhand, "Mainhand")
	}
	if e.Offhand != nil {
		out["Offhand"] = encodeNativeMobItems(e.Offhand, "Offhand")
	}
	if e.ChestItems != nil {
		out["ChestItems"] = encodeNativeMobItems(e.ChestItems, "ChestItems")
	}
	return out
}

func readNativeMobItems(data map[string]any, key string) []nativeMobItem {
	values, ok := data[key].([]any)
	if !ok {
		return nil
	}
	items := make([]nativeMobItem, 0, len(values))
	for _, value := range values {
		raw, ok := value.(map[string]any)
		if !ok {
			items = append(items, nativeMobItem{})
			continue
		}
		item := nativeMobItem{Raw: world.CloneNativeEntityNBT(raw)}
		item.Name, _ = raw["Name"].(string)
		item.Count = nativeNBTByte(raw["Count"])
		if damage, ok := nativeNBTInt(raw["Damage"]); ok {
			item.Damage = int32(damage)
		}
		item.WasPickedUp = nativeNBTByte(raw["WasPickedUp"])
		if slot, ok := nativeNBTInt(raw["Slot"]); ok && slot >= -1<<31 && slot <= 1<<31-1 {
			value := int32(slot)
			item.Slot = &value
		}
		items = append(items, item)
	}
	return items
}

func encodeNativeMobItems(items []nativeMobItem, key string) []any {
	out := make([]any, len(items))
	for i, item := range items {
		raw := world.CloneNativeEntityNBT(item.Raw)
		if raw == nil {
			raw = make(map[string]any, 5)
		}
		raw["Name"] = item.Name
		raw["Count"] = item.Count
		if item.Damage >= -1<<15 && item.Damage <= 1<<15-1 {
			raw["Damage"] = int16(item.Damage)
		} else {
			raw["Damage"] = item.Damage
		}
		raw["WasPickedUp"] = item.WasPickedUp
		if key == "ChestItems" && item.Slot != nil {
			raw["Slot"] = byte(*item.Slot)
		}
		out[i] = raw
	}
	return out
}

// nativeMobExtraState borrows the current namespace or its legacy spelling.
func nativeMobExtraState(data map[string]any) map[string]any {
	state, ok := data["adamant:state"].(map[string]any)
	if !ok {
		state, _ = data["adamant:java"].(map[string]any)
	}
	return state
}

// readNativeMobExtraState returns an independent, editable snapshot. Command
// tags from Java may still be at the root of an actor with partial state.
func readNativeMobExtraState(data map[string]any) map[string]any {
	state := nativeMobExtraState(data)
	if tags, ok := data["Tags"]; ok {
		if _, present := state["Tags"]; !present {
			out := maps.Clone(state)
			if out == nil {
				out = make(map[string]any, 1)
			}
			out["Tags"] = tags
			return detachNativeMobValues(out)
		}
	}
	return world.CloneNativeEntityNBT(state)
}

// mergeNativeMobExtraState replaces both spellings without deep-copying the
// old namespace just to discard it.
func mergeNativeMobExtraState(native, extraState map[string]any) map[string]any {
	out := maps.Clone(native)
	if out == nil {
		out = make(map[string]any)
	} else {
		delete(out, "adamant:java")
		delete(out, "adamant:state")
		out = detachNativeMobValues(out)
	}
	if extraState != nil {
		out["adamant:state"] = cloneNativeMobNBT(extraState)
	}
	return out
}

// NativeMobUniqueID reads the BDS actor identity as a scalar signed int64. It
// must not be confused with a Java UUID or its four-int array encoding.
func nativeMobUniqueID(data map[string]any) (int64, bool) { return nativeNBTInt64(data["UniqueID"]) }

// NativeMobOwnerID reads the Bedrock actor owner reference, a scalar signed
// UniqueID in OwnerNew. It is not Java's UUID int-array representation.
func nativeMobOwnerID(data map[string]any) (int64, bool) { return nativeNBTInt64(data["OwnerNew"]) }

// NativeMobAngry reads BDS's observed IsAngry byte flag; it is not a Java
// AngerTime or target UUID.
func nativeMobAngry(data map[string]any) bool { return nativeNBTByte(data["IsAngry"]) != 0 }

// NativeMobVariant reads the observed numeric Bedrock Variant field.
func nativeMobVariant(data map[string]any) (int32, bool) {
	v, ok := nativeNBTInt64(data["Variant"])
	return int32(v), ok && v >= -1<<31 && v <= 1<<31-1
}

// NativeMobColor reads the observed byte-valued Bedrock Color field.
func nativeMobColor(data map[string]any) (byte, bool) {
	v, ok := data["Color"]
	if !ok {
		return 0, false
	}
	switch n := v.(type) {
	case byte:
		return n, true
	case int8:
		return byte(n), true
	case int16:
		return byte(n), n >= 0 && n <= 255
	case int32:
		return byte(n), n >= 0 && n <= 255
	case int64:
		return byte(n), n >= 0 && n <= 255
	}
	return 0, false
}

// SetNativeMobOwnerID writes the scalar signed-int64 OwnerNew field.
func setNativeMobOwnerID(data map[string]any, ownerID int64) map[string]any {
	return mergeNativeMobNBT(data, map[string]any{"OwnerNew": ownerID})
}

// SetNativeMobAngry writes BDS's observed byte-valued IsAngry flag.
func setNativeMobAngry(data map[string]any, angry bool) map[string]any {
	value := byte(0)
	if angry {
		value = 1
	}
	return mergeNativeMobNBT(data, map[string]any{"IsAngry": value})
}

// SetNativeMobVariant writes the observed numeric int32 Variant field.
func setNativeMobVariant(data map[string]any, variant int32) map[string]any {
	return mergeNativeMobNBT(data, map[string]any{"Variant": variant})
}

// SetNativeMobColor writes the observed byte-valued Color field.
func setNativeMobColor(data map[string]any, color byte) map[string]any {
	return mergeNativeMobNBT(data, map[string]any{"Color": color})
}

func nativeNBTByte(value any) byte {
	switch v := value.(type) {
	case byte:
		return v
	case int8:
		return byte(v)
	case int16:
		return byte(v)
	case int32:
		return byte(v)
	case int64:
		return byte(v)
	case int:
		return byte(v)
	}
	return 0
}
func nativeNBTNumber(value any) float64 {
	switch v := value.(type) {
	case byte:
		return float64(v)
	case int8:
		return float64(v)
	case int16:
		return float64(v)
	case int32:
		return float64(v)
	case int64:
		return float64(v)
	case int:
		return float64(v)
	case float32:
		return float64(v)
	case float64:
		return v
	}
	return 0
}
func nativeNBTInt64(value any) (int64, bool) {
	switch v := value.(type) {
	case byte:
		return int64(v), true
	case int8:
		return int64(v), true
	case int16:
		return int64(v), true
	case int64:
		return v, true
	case int32:
		return int64(v), true
	case int:
		return int64(v), true
	}
	return 0, false
}
func nativeNBTInt(value any) (int, bool) {
	switch v := value.(type) {
	case byte:
		return int(v), true
	case int8:
		return int(v), true
	case int16:
		return int(v), true
	case int32:
		return int(v), true
	case int64:
		return int(v), int64(int(v)) == v
	case int:
		return v, true
	}
	return 0, false
}

// boolByte returns 1 if the bool passed is true, or 0 if it is false.
func boolByte(b bool) uint8 {
	if b {
		return 1
	}
	return 0
}

func oceanNumber(value any) float64 { v, _ := oceanFloat(value); return v }

func oceanFloat(value any) (float64, bool) {
	switch v := value.(type) {
	case float32:
		return float64(v), true
	case float64:
		return v, true
	case int32:
		return float64(v), true
	case int64:
		return float64(v), true
	}
	return 0, false
}

func nativeMobAttribute(data map[string]any, name string) (nativeMobAttr, bool) {
	if name != "" {
		list, _ := data["Attributes"].([]any)
		for _, raw := range list {
			m, _ := raw.(map[string]any)
			if m["Name"] == name {
				return decodeNativeMobAttr(name, m), true
			}
		}
	}
	return nativeMobAttr{}, false
}
