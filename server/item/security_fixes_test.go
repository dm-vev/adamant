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
