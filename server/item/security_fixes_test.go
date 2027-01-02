package item

import (
	"bytes"
	"encoding/gob"
	"runtime"
	"testing"
)

func TestCrossItemNBTRecursionAndCrossbowWhitelist(t *testing.T) {
	// Crossbow -> Crossbow chain must not recurse or load non-projectile items.
	cur := map[string]any{"Name": "minecraft:crossbow", "Count": uint8(1), "Damage": int16(0)}
	for range 64 {
		cur = map[string]any{
			"Name":   "minecraft:crossbow",
			"Count":  uint8(1),
			"Damage": int16(0),
			"tag":    map[string]any{"chargedItem": cur},
		}
	}
	st := ReadNBT(cur)
	cb, ok := st.Item().(Crossbow)
	if !ok {
		t.Fatalf("expected Crossbow, got %T", st.Item())
	}
	if !cb.Item.Empty() {
		t.Fatalf("crossbow decoded non-projectile chargedItem: %#v", cb.Item)
	}

	// Crossbow with Name=minecraft:arrow but smuggled Block must be rejected.
	smuggled := map[string]any{
		"Name":   "minecraft:crossbow",
		"Count":  uint8(1),
		"Damage": int16(0),
		"tag": map[string]any{
			"chargedItem": map[string]any{
				"Name":  "minecraft:arrow",
				"Count": uint8(1),
				"Block": map[string]any{"name": "minecraft:stone"},
			},
		},
	}
	if got := ReadNBT(smuggled).Item().(Crossbow); !got.Item.Empty() {
		t.Fatalf("crossbow accepted smuggled Block item: %#v", got.Item)
	}

	// Valid arrow chargedItem still decodes.
	validArrow := map[string]any{
		"Name":   "minecraft:crossbow",
		"Count":  uint8(1),
		"Damage": int16(0),
		"tag": map[string]any{
			"chargedItem": map[string]any{
				"Name":   "minecraft:arrow",
				"Count":  uint8(1),
				"Damage": int16(0),
			},
		},
	}
	if got := ReadNBT(validArrow).Item().(Crossbow); got.Item.Empty() {
		t.Fatal("crossbow failed to decode valid arrow chargedItem")
	}

	// Bundle -> Crossbow -> Bundle deep nesting terminates cleanly.
	b := map[string]any{"Name": "minecraft:bundle", "Count": uint8(1), "tag": map[string]any{"Items": []any{}}}
	for range 40 {
		b = map[string]any{
			"Name":  "minecraft:bundle",
			"Count": uint8(1),
			"tag": map[string]any{
				"Items": []any{b},
			},
		}
	}
	_ = ReadNBT(b)
}

func TestDragonflyDataRoundTripAndGobBombRejection(t *testing.T) {
	orig := NewStack(Stick{}, 2).
		WithValue("owner", "steve").
		WithValue("n", int64(42)).
		WithValue("flag", true).
		WithValue("raw", []byte{1, 2, 3})
	nbtData := WriteNBT(orig)
	restored := ReadNBT(nbtData)
	if v, ok := restored.Value("owner"); !ok || v != "steve" {
		t.Fatalf("owner = %v/%v, want steve", v, ok)
	}
	if v, ok := restored.Value("n"); !ok || v != int64(42) {
		t.Fatalf("n = %v/%v, want 42", v, ok)
	}
	if v, ok := restored.Value("flag"); !ok || v != true {
		t.Fatalf("flag = %v/%v, want true", v, ok)
	}
	if v, ok := restored.Value("raw"); !ok || !bytes.Equal(v.([]byte), []byte{1, 2, 3}) {
		t.Fatalf("raw = %v/%v, want [1 2 3]", v, ok)
	}

	// Legacy gob payload round-trips cleanly.
	var legacyBuf bytes.Buffer
	if err := gob.NewEncoder(&legacyBuf).Encode([]mapValue{{K: "k", V: "legacy"}}); err != nil {
		t.Fatal(err)
	}
	legacyStack := ReadNBT(map[string]any{
		"Name":  "minecraft:stick",
		"Count": uint8(1),
		"tag":   map[string]any{"dragonflyData": legacyBuf.Bytes()},
	})
	if v, ok := legacyStack.Value("k"); !ok || v != "legacy" {
		t.Fatalf("legacy gob value = %v/%v, want legacy", v, ok)
	}

	// Crafted gob payload claiming 10,000,000 outer []mapValue elements (valid
	// type definitions prefix + 8-byte value message) must be rejected before gob allocates.
	raw := legacyBuf.Bytes()
	// Locate the final value message (after the two type-def messages).
	typePrefix := raw
	for len(typePrefix) > 0 {
		msgLen, rest, ok := gobReadUint(typePrefix)
		if !ok || msgLen > uint64(len(rest)) {
			t.Fatal("unexpected legacy gob framing")
		}
		tid, _, ok := gobReadInt(rest[:msgLen])
		if !ok {
			t.Fatal("unexpected legacy gob typeID")
		}
		if tid > 0 {
			typePrefix = raw[:len(raw)-len(typePrefix)]
			break
		}
		typePrefix = rest[msgLen:]
	}
	// Value message: len=8, typeID=+65 (ff 82), singleton 00, count=10_000_000 (fc 00 98 96 80).
	outerBomb := append(append([]byte(nil), typePrefix...), 0x08, 0xff, 0x82, 0x00, 0xfc, 0x00, 0x98, 0x96, 0x80)
	// Inner []uint8 bomb: 1 mapValue with V=[]uint8 claiming 10,000,000 bytes.
	innerVal := []byte{
		0x00, 0x01, // singleton, count=1
		0x01, 0x01, 'b', // K="b"
		0x01, 0x07, '[', ']', 'u', 'i', 'n', 't', '8', // V typeName
		0x0a,                               // concrete typeID=+5 ([]uint8)
		0x06,                               // valLen=6
		0x00, 0xfc, 0x00, 0x98, 0x96, 0x80, // singleton + count=10_000_000
		0x00, // end of struct
	}
	innerBomb := append(append([]byte(nil), typePrefix...), byte(len(innerVal)+2), 0xff, 0x82)
	innerBomb = append(innerBomb, innerVal...)

	var mBefore, mAfter runtime.MemStats
	runtime.ReadMemStats(&mBefore)
	for range 32 {
		for _, payload := range [][]byte{outerBomb, innerBomb} {
			st := ReadNBT(map[string]any{
				"Name":  "minecraft:stick",
				"Count": uint8(1),
				"tag":   map[string]any{"dragonflyData": payload},
			})
			if len(st.Values()) != 0 {
				t.Fatalf("crafted gob bomb unexpectedly decoded values: %v", st.Values())
			}
		}
	}
	runtime.ReadMemStats(&mAfter)
	if mAfter.TotalAlloc-mBefore.TotalAlloc > 4<<20 {
		t.Fatalf("crafted gob payload allocated %d bytes (possible OOM)", mAfter.TotalAlloc-mBefore.TotalAlloc)
	}
}

type testGobCustomInner struct {
	S string
}

type testGobCustomStruct struct {
	Label string
	Count int
	Items []testGobCustomInner
	Raw   []byte
	Tags  []string
}

func TestDragonflyDataAllStandardAndCustomTypes(t *testing.T) {
	gob.Register(testGobCustomStruct{})
	gob.Register(map[string]string{})
	gob.Register([]any{})
	cases := []struct {
		name string
		val  any
	}{
		{"bool", true},
		{"bool_false", false},
		{"int", int(-7)},
		{"int_zero", int(0)},
		{"int8", int8(-8)},
		{"int16", int16(-16)},
		{"int32", int32(-32)},
		{"int64", int64(-64)},
		{"uint", uint(7)},
		{"uint8", uint8(8)},
		{"uint16", uint16(16)},
		{"uint32", uint32(32)},
		{"uint64", uint64(64)},
		{"float32", float32(1.5)},
		{"float64", float64(2.5)},
		{"string", "hello"},
		{"empty_string", ""},
		{"bytes", []byte{1, 2, 3}},
		{"empty_bytes", []byte{}},
		{"strings", []string{"a", "b"}},
		{"empty_strings", []string{}},
		{"ints", []int{1, 2, 3}},
		{"map_str_str", map[string]string{"k": "v"}},
		{"empty_map_str_str", map[string]string{}},
		{"custom_struct", testGobCustomStruct{Label: "x", Count: 3, Items: []testGobCustomInner{{S: "hi"}}, Raw: []byte{1, 2}, Tags: []string{"t"}}},
		{"custom_struct_zero", testGobCustomStruct{}},
		{"slice_any", []any{"a", 1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			orig := NewStack(Stick{}, 1).WithValue(tc.name, tc.val)
			raw := WriteNBT(orig)
			tag, ok := raw["tag"].(map[string]any)
			if !ok {
				t.Fatalf("missing tag for %s (%T)", tc.name, tc.val)
			}
			if _, ok := tag["dragonflyData"]; !ok {
				t.Fatalf("missing dragonflyData for %s (%T)", tc.name, tc.val)
			}
			got := ReadNBT(raw)
			if _, ok := got.Value(tc.name); !ok {
				t.Fatalf("ReadNBT dropped valid value for %s (%T)", tc.name, tc.val)
			}
		})
	}
	// Combined multi-type stack (tests split messages and reused inline type IDs).
	combined := NewStack(Stick{}, 1).
		WithValue("a", true).
		WithValue("b", int(1)).
		WithValue("c", int8(2)).
		WithValue("d", int16(3)).
		WithValue("e", int32(4)).
		WithValue("f", int64(5)).
		WithValue("g", uint8(6)).
		WithValue("h", float32(7.5)).
		WithValue("i", float64(8.5)).
		WithValue("j", "str").
		WithValue("k", []byte{9, 10}).
		WithValue("l", []string{"x", "y"}).
		WithValue("l2", []string{"z"}).
		WithValue("m", testGobCustomStruct{Label: "z", Count: 11, Items: []testGobCustomInner{{S: "ok"}}}).
		WithValue("n", map[string]string{"mk": "mv"})
	got := ReadNBT(WriteNBT(combined))
	for _, k := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l", "l2", "m", "n"} {
		if _, ok := got.Value(k); !ok {
			t.Errorf("combined roundtrip dropped key %q", k)
		}
	}

	// Reject ArrayType wireType bomb even if framed properly.
	var valid bytes.Buffer
	if err := gob.NewEncoder(&valid).Encode([]mapValue{{K: "k", V: "v"}}); err != nil {
		t.Fatal(err)
	}
	// Prepend a framed ArrayType message: len=11, typeID=-66 (ff 83), field 1 (ArrayT), ...
	arrayTypeMsg := []byte{0x0b, 0xff, 0x83, 0x01, 0x01, 0x01, 0x01, 'A', 0x01, 0x0a, 0x01, 0x02}
	if validLegacyGobStream(append(arrayTypeMsg, valid.Bytes()...)) {
		t.Fatal("validLegacyGobStream accepted an ArrayType definition")
	}

	// Reject oversized slice inside a registered struct's field.
	var structBuf bytes.Buffer
	if err := gob.NewEncoder(&structBuf).Encode([]mapValue{{K: "s", V: testGobCustomStruct{Label: "ok"}}}); err != nil {
		t.Fatal(err)
	}
	// Replace the trailing val message with a payload claiming Items len=10_000_000 (field 3 delta=3).
	sRaw := structBuf.Bytes()
	// Find last message (positive concrete type ID for testGobCustomStruct).
	var prefix []byte
	rem := sRaw
	for len(rem) > 0 {
		ml, rest, _ := gobReadUint(rem)
		next := rest[ml:]
		if len(next) == 0 {
			prefix = sRaw[:len(sRaw)-len(rem)]
			break
		}
		rem = next
	}
	if len(prefix) == 0 {
		t.Fatal("could not locate struct value message")
	}
	// Locate the concrete type ID in the last message.
	ml, rest, _ := gobReadUint(sRaw[len(prefix):])
	_ = ml
	tid, _, _ := gobReadInt(rest)
	var encTID []byte
	u := uint64(tid << 1)
	if u <= 0x7f {
		encTID = []byte{byte(u)}
	} else {
		encTID = []byte{0xfe, byte(u >> 8), byte(u)}
	}
	// valBytes: delta=3 (Items []testGobCustomInner), count=10_000_000 (fc 00 98 96 80), end=0, outer end=0
	val := []byte{0x03, 0xfc, 0x00, 0x98, 0x96, 0x80, 0x00}
	var badMsg []byte
	badMsg = append(badMsg, encTID...)
	badMsg = append(badMsg, byte(len(val)))
	badMsg = append(badMsg, val...)
	badMsg = append(badMsg, 0x00)
	structBomb := append(append([]byte(nil), prefix...), byte(len(badMsg)))
	structBomb = append(structBomb, badMsg...)
	if validLegacyGobStream(structBomb) {
		t.Fatal("validLegacyGobStream accepted oversized slice inside registered struct")
	}
}

func TestReadEnchantmentsClampsLevel(t *testing.T) {
	st := ReadNBT(map[string]any{
		"Name":  "minecraft:diamond_pickaxe",
		"Count": uint8(1),
		"tag": map[string]any{
			"ench": []any{
				map[string]any{"id": int16(18), "lvl": int16(32767)}, // Fortune
			},
		},
	})
	for _, e := range st.Enchantments() {
		if e.Level() > maxDecodedEnchantmentLevel || e.Level() < 1 {
			t.Fatalf("decoded enchantment level = %d, want in [1, %d]", e.Level(), maxDecodedEnchantmentLevel)
		}
	}
}
