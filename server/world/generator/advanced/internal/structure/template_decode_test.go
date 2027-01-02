package structure

import (
	"bytes"
	"encoding/binary"
	"reflect"
	"testing"

	"github.com/dm-vev/adamant/net/nbt"
)

func encodeTemplateFixture(t *testing.T, root map[string]any) []byte {
	t.Helper()
	data, err := nbt.MarshalEncoding(root, nbt.BigEndian)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestTemplateDecodeScratchAndPayloadIsolation(t *testing.T) {
	root := map[string]any{
		"size": []int32{3, 1, 1},
		"palettes": [][]map[string]any{
			{{"Name": "minecraft:chest", "Properties": map[string]any{"facing": "north", "waterlogged": "false"}}},
			{{"id": "minecraft:trapped_chest", "properties": map[string]any{"facing": "west"}}},
		},
		"blocks": []map[string]any{{
			"pos": []int32{2, 0, 0}, "state": int32(0),
			"nbt": map[string]any{"id": "minecraft:chest", "extra": []map[string]any{{"bytes": [2]byte{4, 5}}}},
		}},
		"entities": []map[string]any{{
			"pos": []float64{2.5, 0.5, 0.5}, "blockPos": []int32{2, 0, 0},
			"nbt": map[string]any{"id": "minecraft:pig", "extra": map[string]any{"values": [2]int32{6, 7}}},
		}},
	}
	data := encodeTemplateFixture(t, root)
	generic, err := decodeNBT(data)
	if err != nil {
		t.Fatal(err)
	}
	want, err := decodeTemplate(generic)
	if err != nil {
		t.Fatal(err)
	}
	scratch := &templateDecodeScratch{}
	got, err := decodeTemplateNBT(data, scratch)
	if err != nil {
		t.Fatal(err)
	}
	// The next decode reuses the raw block slot and must drop its old NBT.
	clear(data)
	root["blocks"] = []map[string]any{{"pos": []int32{0, 0, 0}, "state": int32(0)}}
	next, err := decodeTemplateNBT(encodeTemplateFixture(t, root), scratch)
	if err != nil || next.Palettes[0][0].NBT != nil {
		t.Fatalf("second decode retained stale block NBT or failed: %+v, %v", next, err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatal("multi-palette template differs from generic decode after input and scratch reuse")
	}
	if got.Palettes[0][0].State.Properties["waterlogged"] != false || got.Palettes[1][0].State.Properties["facing"] != "west" {
		t.Fatalf("unexpected palette properties: %+v", got.Palettes)
	}

	placed, err := got.Place(0, [3]int32{}, None, NoMirror, Bounds{Max: [3]int32{2, 0, 0}}, 1)
	if err != nil {
		t.Fatal(err)
	}
	adapted, err := placed.AdaptItemFrameEntities()
	if err != nil {
		t.Fatal(err)
	}
	payload := placed.BlockEntityPayloads()[0].Data
	payload["extra"].([]map[string]any)[0]["bytes"].([]byte)[0] = 10
	adapted.Blocks[0].NBT["extra"].([]map[string]any)[0]["bytes"].([]byte)[1] = 11
	adapted.Entities[0].NBT["extra"].(map[string]any)["values"].([]int32)[0] = 12
	if !reflect.DeepEqual(got, want) {
		t.Fatal("mutating adapted block or entity payloads changed the decoded template")
	}
}

func TestTemplateDecodeLongStateIndex(t *testing.T) {
	// The high bits of a TAG_Long must not be discarded even when the low
	// 32 bits would select a valid entry in the palette.
	for _, state := range []int64{0, 1, 2, -1, 1 << 31, 1 << 32, 1<<32 + 1, -1 << 32, -1<<32 + 1} {
		data := encodeTemplateFixture(t, map[string]any{
			"size":    []int32{1, 1, 1},
			"palette": []map[string]any{{"Name": "minecraft:stone"}, {"Name": "minecraft:dirt"}},
			"blocks":  []map[string]any{{"pos": []int32{0, 0, 0}, "state": state}},
		})
		got, err := decodeTemplateNBT(data, nil)
		if state < 0 || state >= 2 {
			if err == nil {
				t.Errorf("accepted out-of-range state %d", state)
			}
			continue
		}
		if err != nil {
			t.Errorf("valid state %d: %v", state, err)
			continue
		}
		want := [...]string{"minecraft:stone", "minecraft:dirt"}[state]
		if name := got.Palettes[0][0].State.Name; name != want {
			t.Errorf("state %d selected %q, want %q", state, name, want)
		}
	}
}

func TestTemplateDecodeRejectsMalformedRecords(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(block, entity map[string]any)
	}{
		{"missing state", func(b, _ map[string]any) { delete(b, "state") }},
		{"negative state", func(b, _ map[string]any) { b["state"] = int32(-1) }},
		{"state absent in second palette", func(b, _ map[string]any) { b["state"] = int32(1) }},
		{"short block position", func(b, _ map[string]any) { b["pos"] = []int32{0, 1} }},
		{"invalid block NBT", func(b, _ map[string]any) { b["nbt"] = "invalid" }},
		{"missing entity NBT", func(_, e map[string]any) { delete(e, "nbt") }},
		{"missing entity anchor", func(_, e map[string]any) { delete(e, "blockPos") }},
		{"integer entity position", func(_, e map[string]any) { e["pos"] = []int32{0, 0, 0} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			block := map[string]any{"pos": []int32{0, 0, 0}, "state": int32(0)}
			entity := map[string]any{"pos": []float64{0, 0, 0}, "blockPos": []int32{0, 0, 0}, "nbt": map[string]any{}}
			tc.change(block, entity)
			data := encodeTemplateFixture(t, map[string]any{
				"size": []int32{1, 1, 1},
				"palettes": [][]map[string]any{
					{{"Name": "minecraft:stone"}, {"Name": "minecraft:dirt"}},
					{{"Name": "minecraft:stone"}},
				},
				"blocks": []map[string]any{block}, "entities": []map[string]any{entity},
			})
			if _, err := decodeTemplateNBT(data, nil); err == nil {
				t.Error("direct decoder accepted malformed record")
			}
			root, err := decodeNBT(data)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := decodeTemplate(root); err == nil {
				t.Error("generic decoder accepted malformed record")
			}
		})
	}
}

func TestDecodeTemplateNBTRejectsOversizedListHeaders(t *testing.T) {
	for _, tc := range []struct {
		name     string
		field    string
		elemType byte
	}{
		{"palettes", "palettes", nbtTagList},
		{"palette", "palette", nbtTagCompound},
		{"blocks", "blocks", nbtTagCompound},
		{"entities", "entities", nbtTagCompound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			// Root compound header: type=compound, name=""
			buf.WriteByte(nbtTagCompound)
			_ = binary.Write(&buf, binary.BigEndian, uint16(0))
			// Field list claiming 0x7fffffff elements with zero payload bytes.
			buf.WriteByte(nbtTagList)
			_ = binary.Write(&buf, binary.BigEndian, uint16(len(tc.field)))
			buf.WriteString(tc.field)
			buf.WriteByte(tc.elemType)
			_ = binary.Write(&buf, binary.BigEndian, int32(0x7fffffff))
			buf.WriteByte(nbtTagEnd)

			if _, err := decodeTemplateNBT(buf.Bytes(), nil); err == nil {
				t.Fatalf("decodeTemplateNBT(%s) succeeded on truncated oversized list", tc.name)
			}
		})
	}
}
