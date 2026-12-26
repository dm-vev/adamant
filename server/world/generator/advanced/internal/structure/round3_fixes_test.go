package structure

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/dm-vev/adamant/server/world"
)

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

func TestBlockEntityPayloadSculkSensorValidatesStateName(t *testing.T) {
	_, err := BlockEntityPayload(
		world.BlockState{Name: "minecraft:stone"},
		[3]int32{0, 64, 0},
		map[string]any{"id": "minecraft:sculk_sensor"},
	)
	if err == nil {
		t.Fatal("BlockEntityPayload accepted sculk_sensor actor with non-sensor block state")
	}
}
