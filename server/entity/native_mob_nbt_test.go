package entity

import (
	"math"
	"reflect"
	"testing"

	"github.com/dm-vev/adamant/server/world"
)

func TestMergeNativeMobNBTPreservesUnknownActorState(t *testing.T) {
	t.Parallel()
	loaded := map[string]any{
		"identifier": "minecraft:wolf",
		"UniqueID":   int64(-4294967292),
		"OwnerNew":   int64(-1),
		"Attributes": []any{
			map[string]any{"Name": "minecraft:health", "Base": float32(8), "Current": float32(5), "DefaultMin": float32(0), "DefaultMax": float32(8), "Min": float32(0), "Max": float32(8), "NativeExtension": int32(71)},
			map[string]any{"Name": "minecraft:movement", "Base": float32(.3), "Current": float32(.3), "DefaultMin": float32(0), "DefaultMax": float32(3.4e38), "Min": float32(0), "Max": float32(3.4e38)},
			map[string]any{"Name": "minecraft:future_attribute", "Base": float32(2), "Extension": "keep"},
		},
		"Armor":            []any{map[string]any{"Slot": int8(0), "Name": "minecraft:custom_wolf_armor", "Count": byte(1), "NativeExtension": "preserve"}},
		"FutureActorField": map[string]any{"Enabled": byte(1)},
	}
	retained := cloneNativeMobNBT(loaded)
	retained["FutureActorField"].(map[string]any)["Enabled"] = byte(0)
	if loaded["FutureActorField"].(map[string]any)["Enabled"] != byte(1) {
		t.Fatal("clone shared nested actor data with source map")
	}

	attrs := readNativeMobAttributes(retained)
	encodedAttrs := encodeNativeMobAttributes(attrs, []nativeMobAttr{{Name: "minecraft:health", Base: 8, Current: 3, DefaultMin: 0, DefaultMax: 8, Min: 0, Max: 8}})
	encoded := mergeNativeMobNBT(retained, map[string]any{
		"Attributes": encodedAttrs,
		"OwnerNew":   int64(9001),
		"Armor":      []any{map[string]any{"Slot": int8(0), "Name": "minecraft:iron_horse_armor", "Count": byte(1)}},
	})
	if encoded["UniqueID"] != int64(-4294967292) || encoded["OwnerNew"] != int64(9001) {
		t.Fatalf("native scalar identity/owner lost or not overridden: %#v", encoded)
	}
	if encoded["FutureActorField"].(map[string]any)["Enabled"] != byte(0) {
		t.Fatalf("unknown actor compound lost: %#v", encoded["FutureActorField"])
	}
	gotAttrs := readNativeMobAttributes(encoded)
	if len(gotAttrs) != 3 || gotAttrs[0].Current != 3 || gotAttrs[0].Raw["NativeExtension"] != int32(71) || gotAttrs[2].Raw["Extension"] != "keep" {
		t.Fatalf("native attributes were not merged by Name: %#v", gotAttrs)
	}
	armor, ok := encoded["Armor"].([]any)
	if !ok || len(armor) != 1 || armor[0].(map[string]any)["NativeExtension"] != "preserve" || armor[0].(map[string]any)["Name"] != "minecraft:iron_horse_armor" {
		t.Fatalf("native armor slot was not updated in place: %#v", encoded["Armor"])
	}
}

func TestNativeMobExtraStateUsesSeparateNamespace(t *testing.T) {
	t.Parallel()
	native := map[string]any{"UniqueID": int64(4), "OwnerNew": int64(-1)}
	extra := mergeNativeMobExtraState(native, map[string]any{"AngerTime": int32(17), "AngryAt": "java-player-uuid"})
	if _, ok := extra["AngerTime"]; ok {
		t.Fatal("Java anger leaked into native actor fields")
	}
	state := readNativeMobExtraState(extra)
	if state["AngerTime"] != int32(17) || state["AngryAt"] != "java-player-uuid" || extra["OwnerNew"] != int64(-1) {
		t.Fatalf("Java-only state did not round-trip independently: native=%#v java=%#v", extra, state)
	}
}

func TestNativeMobEquipmentAndActorFieldCodecs(t *testing.T) {
	t.Parallel()
	raw := map[string]any{
		"UniqueID":   int64(-4294967294),
		"OwnerNew":   int64(-1),
		"IsAngry":    byte(0),
		"Variant":    int32(8),
		"Color":      byte(14),
		"Armor":      []any{map[string]any{"Name": "", "Count": byte(0), "Damage": int32(0), "WasPickedUp": byte(0), "NativeExtension": "kept"}},
		"Mainhand":   []any{map[string]any{"Name": "", "Count": byte(0), "Damage": int32(0), "WasPickedUp": byte(0)}},
		"ChestItems": []any{map[string]any{"Slot": byte(0), "Name": "", "Count": byte(0), "Damage": int32(0), "WasPickedUp": byte(0)}},
	}
	equipment := readNativeMobEquipment(raw)
	equipment.Armor[0].Name, equipment.Armor[0].Count = "minecraft:wolf_armor", 1
	equipment.Mainhand[0].Name, equipment.Mainhand[0].Count = "minecraft:bone", 1
	slot := int32(0)
	equipment.ChestItems[0].Slot = &slot
	encoded := mergeNativeMobNBT(raw, encodeNativeMobEquipment(equipment))
	armor := encoded["Armor"].([]any)[0].(map[string]any)
	if armor["Name"] != "minecraft:wolf_armor" || armor["Count"] != byte(1) || armor["NativeExtension"] != "kept" {
		t.Fatalf("native armor slot did not preserve/update fields: %#v", armor)
	}
	chestItem := encoded["ChestItems"].([]any)[0].(map[string]any)
	if chestItem["Slot"] != byte(0) {
		t.Fatalf("native ChestItems Slot must remain a byte: %#v", chestItem["Slot"])
	}
	if id, ok := nativeMobUniqueID(encoded); !ok || id != -4294967294 {
		t.Fatalf("native UniqueID=%d, ok=%t", id, ok)
	}
	if owner, ok := nativeMobOwnerID(encoded); !ok || owner != -1 {
		t.Fatalf("native owner=%d, ok=%t", owner, ok)
	}
	if angry := nativeMobAngry(encoded); angry {
		t.Fatal("zero native IsAngry decoded as true")
	}
	encoded = setNativeMobOwnerID(encoded, 1234)
	encoded = setNativeMobAngry(encoded, true)
	encoded = setNativeMobVariant(encoded, 3)
	encoded = setNativeMobColor(encoded, 5)
	if owner, ok := nativeMobOwnerID(encoded); !ok || owner != 1234 || !nativeMobAngry(encoded) {
		t.Fatalf("native owner/anger setters did not preserve native types: %#v", encoded)
	}
	if variant, ok := nativeMobVariant(encoded); !ok || variant != 3 {
		t.Fatalf("native Variant=%d, ok=%t", variant, ok)
	}
	if color, ok := nativeMobColor(encoded); !ok || color != 5 {
		t.Fatalf("native Color=%d, ok=%t", color, ok)
	}
}

func TestCoreNativeBinaryAttributes(t *testing.T) {
	input := binaryNBT(t, map[string]any{
		"UniqueID": int64(1<<54 + 1), "OwnerNew": int16(-1), "Variant": byte(9), "Color": int16(255),
		"Attributes": []any{
			map[string]any{"Name": ""},
			map[string]any{"Name": "speed", "Base": byte(2), "Current": int16(3), "DefaultMin": int32(-4),
				"DefaultMax": int64(5), "Min": float32(-6.5), "Max": float64(7.25),
				"Future": []any{map[string]any{"Level": int64(1 << 42)}}},
			map[string]any{"Name": "speed", "Current": float32(8)},
		},
	})
	if id, ok := nativeMobUniqueID(input); !ok || id != 1<<54+1 {
		t.Errorf("UniqueID=%d, ok=%t", id, ok)
	}
	if id, ok := nativeMobOwnerID(input); !ok || id != -1 {
		t.Errorf("OwnerNew=%d, ok=%t", id, ok)
	}
	if v, ok := nativeMobVariant(input); !ok || v != 9 {
		t.Errorf("Variant=%d, ok=%t", v, ok)
	}
	if c, ok := nativeMobColor(input); !ok || c != 255 {
		t.Errorf("Color=%d, ok=%t", c, ok)
	}
	if _, ok := nativeMobColor(map[string]any{"Color": int16(256)}); ok {
		t.Error("accepted an overflowing colour")
	}
	if _, ok := nativeMobVariant(map[string]any{"Variant": int64(1 << 32)}); ok {
		t.Error("accepted an overflowing variant")
	}
	before := world.CloneNativeEntityNBT(input)
	attrs := readNativeMobAttributes(input)
	first, ok := nativeMobAttribute(input, "speed")
	if len(attrs) != 2 || !ok || !reflect.DeepEqual(first, attrs[0]) || first.Base != 2 || first.Current != 3 || first.DefaultMin != -4 || first.DefaultMax != 5 || first.Min != -6.5 || first.Max != 7.25 {
		t.Fatalf("unexpected numeric projection or duplicate lookup: %+v", first)
	}
	first.Raw["Future"].([]any)[0].(map[string]any)["Level"] = int64(1)
	encoded := encodeNativeMobAttributes(attrs[:1], []nativeMobAttr{{Name: "speed", Current: 4}})
	got := binaryNBT(t, map[string]any{"Attributes": encoded})["Attributes"].([]any)[0].(map[string]any)
	if got["Current"] != float32(4) || got["Future"].([]any)[0].(map[string]any)["Level"] != int64(1<<42) {
		t.Errorf("lost extension or numeric type: %#v", got)
	}
	encoded[0].(map[string]any)["Future"].([]any)[0].(map[string]any)["Level"] = int64(2)
	if !reflect.DeepEqual(input, before) || !reflect.DeepEqual(attrs, readNativeMobAttributes(before)) {
		t.Error("lookup, read or encode shared a mutable attribute")
	}
}

func TestCoreNativeNonFiniteAttributes(t *testing.T) {
	bad := map[string]any{"Name": "speed", "Base": math.NaN(), "Current": float32(math.Inf(1)), "Min": math.Inf(-1), "Max": float64(100)}
	wire := binaryNBT(t, map[string]any{"Attributes": []any{bad}})
	a, ok := nativeMobAttribute(wire, "speed")
	if !ok || a.Base != 0 || a.Current != 0 || a.Min != 0 || a.Max != 100 {
		t.Errorf("non-finite attribute entered live values: %+v", a)
	}
	out := encodeNativeMobAttributes(nil, []nativeMobAttr{{
		Name: "speed", Base: math.NaN(), Current: math.MaxFloat64, Min: math.Inf(-1), Max: 100,
	}})
	m := binaryNBT(t, map[string]any{"Attributes": out})["Attributes"].([]any)[0].(map[string]any)
	if m["Base"] != float32(0) || m["Current"] != float32(0) || m["Min"] != float32(0) || m["Max"] != float32(100) {
		t.Errorf("invalid float32 projection: %#v", m)
	}
}

func TestCoreNativeAttributeFloatBits(t *testing.T) {
	attr := nativeMobAttr{
		Name: "speed", Base: math.Copysign(0, -1), Current: 1,
		Raw: map[string]any{"Base": float32(0), "Current": int16(1)},
	}
	raw := encodeNativeMobAttributes([]nativeMobAttr{attr}, nil)
	wire := binaryNBT(t, map[string]any{"Attributes": raw})
	m := wire["Attributes"].([]any)[0].(map[string]any)
	if math.Float32bits(m["Base"].(float32)) != 1<<31 || m["Current"] != float32(1) {
		t.Errorf("changed sign or width: %#v", m)
	}
}

func TestCoreNativeAttributeOrderAndOverlays(t *testing.T) {
	existing := []nativeMobAttr{
		{Name: "a", Raw: map[string]any{"stale": byte(1)}},
		{Name: "b"}, {},
		{Name: "a", Raw: map[string]any{"x": map[string]any{"old": byte(1)}}},
	}
	updates := []nativeMobAttr{
		{Name: "c"},
		{Name: "a", Raw: map[string]any{"x": map[string]any{"new": byte(1)}}},
		{Name: "a", Base: 2},
	}
	raw := encodeNativeMobAttributes(existing, updates)
	if len(raw) != 3 || raw[0].(map[string]any)["Name"] != "a" || raw[1].(map[string]any)["Name"] != "b" || raw[2].(map[string]any)["Name"] != "c" {
		t.Fatalf("unexpected order: %#v", raw)
	}
	a := raw[0].(map[string]any)
	if a["stale"] != nil || a["Base"] != float32(2) || !reflect.DeepEqual(a["x"], map[string]any{"old": byte(1), "new": byte(1)}) {
		t.Errorf("unexpected overlay: %#v", a)
	}
}

func TestCoreNativeMergeParity(t *testing.T) {
	old := binaryNBT(t, map[string]any{
		"UniqueID": int64(-75),
		"Attributes": []any{
			map[string]any{"Name": "a", "Future": map[string]any{"keep": byte(1)}},
			map[string]any{"Name": "b", "Current": float32(3)},
		},
		"Mainhand": []any{map[string]any{"Name": "old", "Count": byte(1), "tag": map[string]any{"stale": byte(1)}}},
	})
	a := map[string]any{"Name": "a", "Future": map[string]any{"add": byte(1)}}
	b := map[string]any{"Name": "b", "Current": float32(6)}
	for _, list := range [][]any{{a, b}, {b, a}, {a, a}, {b}, {}, {a, map[string]any{"Name": "c"}}, {a, 1}, {a, map[string]any{}}} {
		patch := map[string]any{"Attributes": list}
		for range 2 {
			before, changes := world.CloneNativeEntityNBT(old), world.CloneNativeEntityNBT(patch)
			want := world.MergeNativeEntityNBT(old, patch)
			got := mergeNativeMobNBT(old, patch)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("different from world merge for %#v: %#v", patch, got)
			}
			got["Attributes"].([]any)[0].(map[string]any)["Future"].(map[string]any)["keep"] = byte(0)
			got["Mainhand"].([]any)[0].(map[string]any)["Count"] = byte(0)
			if !reflect.DeepEqual(old, before) || !reflect.DeepEqual(patch, changes) {
				t.Fatal("merge mutated or aliased an input")
			}
			patch["Mainhand"] = []any{map[string]any{"Name": "new", "Count": byte(1)}}
		}
	}
}

func TestCoreNativeExtraStateRootTags(t *testing.T) {
	data := binaryNBT(t, map[string]any{
		"Tags":          []string{"root"},
		"adamant:state": map[string]any{"Age": int32(7)},
	})
	before := world.CloneNativeEntityNBT(data)
	state := readNativeMobExtraState(data)
	if state["Age"] != int32(7) || !reflect.DeepEqual(state["Tags"], data["Tags"]) {
		t.Fatalf("partial state lost root tags or age: %#v", state)
	}
	state["Tags"].([]any)[0] = "changed"
	if !reflect.DeepEqual(data, before) {
		t.Fatal("partial state shares tags with its source")
	}
	data["adamant:state"].(map[string]any)["Tags"] = []string{}
	if tags := readNativeMobExtraState(data)["Tags"].([]string); len(tags) != 0 {
		t.Fatalf("explicit empty tags replaced with root tags: %v", tags)
	}
}

func TestCoreNativeExtraStateOwnership(t *testing.T) {
	state := map[string]any{
		"Tags": []string{"one"}, "Passengers": []any{map[string]any{"id": "minecraft:pig"}},
		"UUID": []int32{1, 2, 3, 4}, "Motion": []float32{1, 2, 3},
	}
	old := binaryNBT(t, map[string]any{"adamant:java": state, "Unknown": []int32{1, 2}})
	before := world.CloneNativeEntityNBT(old)
	extra := readNativeMobExtraState(old)
	next := mergeNativeMobExtraState(old, extra)
	extra["Passengers"].([]any)[0].(map[string]any)["id"] = "changed"
	extra["UUID"].([]int32)[0] = 10
	extra["Motion"].([]any)[0] = float32(10)
	typed := readNativeMobExtraState(map[string]any{"adamant:state": state})
	typed["Motion"].([]float32)[0] = 10
	if state["Motion"].([]float32)[0] != 1 {
		t.Fatal("snapshot shared a typed motion list")
	}
	if !reflect.DeepEqual(readNativeMobExtraState(next), before["adamant:java"]) || next["adamant:java"] != nil || !reflect.DeepEqual(old, before) {
		t.Fatal("legacy migration mutated or shared extra state")
	}
	if readNativeMobExtraState(mergeNativeMobExtraState(next, nil)) != nil {
		t.Error("clearing state resurrected an old namespace")
	}
}
