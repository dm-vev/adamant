package codec

import (
	"errors"
	"strings"
	"testing"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/net/nbt"
)

func TestCanonicalC2SIDAndEncodedDataComponentSize(t *testing.T) {
	if got := V775.CanonicalC2SID(StatePlay, 0x38); got != v777.PlayC2SSetCreativeModeSlot {
		t.Fatalf("V775 canonical(0x38) = %#x, want %#x", got, v777.PlayC2SSetCreativeModeSlot)
	}
	if got := V776.CanonicalC2SID(StatePlay, 0x38); got != v777.PlayC2SSetCreativeModeSlot {
		t.Fatalf("V776 canonical(0x38) = %#x, want %#x", got, v777.PlayC2SSetCreativeModeSlot)
	}
	if got := V777.CanonicalC2SID(StatePlay, 0x39); got != v777.PlayC2SSetCreativeModeSlot {
		t.Fatalf("V777 canonical(0x39) = %#x, want %#x", got, v777.PlayC2SSetCreativeModeSlot)
	}
	if got := V778.CanonicalC2SID(StatePlay, 0x39); got != v777.PlayC2SSetCreativeModeSlot {
		t.Fatalf("V778 canonical(0x39) = %#x, want %#x", got, v777.PlayC2SSetCreativeModeSlot)
	}

	szVal, err := V777.EncodedDataComponentSize(v777.DataComponent{
		TypeID: v777.ComponentCustomName,
		Value:  strings.Repeat("x", 1024),
	})
	if err != nil || szVal < 1024 {
		t.Fatalf("EncodedDataComponentSize(Value) = (%d, %v), want >= 1024", szVal, err)
	}
	szRaw, err := V777.EncodedDataComponentSize(v777.DataComponent{
		TypeID: 999,
		Raw:    make([]byte, 512),
	})
	if err != nil || szRaw != 512 {
		t.Fatalf("EncodedDataComponentSize(Raw) = (%d, %v), want 512", szRaw, err)
	}
}

func TestC2SDecodeEnforcesTighterNBTBudget(t *testing.T) {
	items := make([]map[string]any, 3000)
	for i := range items {
		items[i] = map[string]any{}
	}
	w := java.NewWriter()
	pk := &v777.PlayC2SSetCreativeModeSlotPacket{
		SlotNum: 36,
		Item: v777.ItemStack{
			Count:  1,
			ItemID: 1,
			Patch: v777.DataComponentPatch{
				Added: []v777.DataComponent{
					{TypeID: v777.ComponentCustomName, Value: map[string]any{"items": items}},
				},
			},
		},
	}
	pk.Encode(w)
	if w.Err() != nil {
		t.Fatalf("encode bomb: %v", w.Err())
	}
	if _, err := V777.DecodePacket(StatePlay, v777.PlayC2SSetCreativeModeSlot, w.B); !errors.Is(err, nbt.ErrMaxElements) {
		t.Fatalf("DecodePacket err = %v, want nbt.ErrMaxElements", err)
	}
}
