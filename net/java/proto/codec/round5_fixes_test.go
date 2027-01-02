package codec

import (
	"testing"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
)

func TestCanonicalC2SIDAllVersions(t *testing.T) {
	for _, c := range []*Codec{V775, V776} {
		if got := c.CanonicalC2SID(StatePlay, 0x38); got != v777.PlayC2SSetCreativeModeSlot {
			t.Errorf("v%d CanonicalC2SID(0x38) = %#x, want %#x", c.Number, got, v777.PlayC2SSetCreativeModeSlot)
		}
		if got := c.CanonicalC2SID(StatePlay, 0x39); got != v777.PlayC2SSetGameRule {
			t.Errorf("v%d CanonicalC2SID(0x39) = %#x, want %#x", c.Number, got, v777.PlayC2SSetGameRule)
		}
		if got := c.CanonicalC2SID(StatePlay, 0x3E); got != v777.PlayC2SSpectatorAction {
			t.Errorf("v%d CanonicalC2SID(0x3E) = %#x, want %#x", c.Number, got, v777.PlayC2SSpectatorAction)
		}
		if got := c.CanonicalC2SID(StatePlay, 0x3F); got != v777.PlayC2SPunch {
			t.Errorf("v%d CanonicalC2SID(0x3F) = %#x, want %#x", c.Number, got, v777.PlayC2SPunch)
		}
		if got := c.CanonicalC2SID(StatePlay, 0x44); got != v777.PlayC2SCustomClickAction {
			t.Errorf("v%d CanonicalC2SID(0x44) = %#x, want %#x", c.Number, got, v777.PlayC2SCustomClickAction)
		}
		if got := c.CanonicalC2SID(StateConfig, 0x08); got != v777.ConfigC2SCustomClickAction {
			t.Errorf("v%d config CanonicalC2SID(0x08) = %#x, want %#x", c.Number, got, v777.ConfigC2SCustomClickAction)
		}
	}
	for _, c := range []*Codec{V777, V778, V779} {
		if got := c.CanonicalC2SID(StatePlay, 0x39); got != v777.PlayC2SSetCreativeModeSlot {
			t.Errorf("v%d CanonicalC2SID(0x39) = %#x, want %#x", c.Number, got, v777.PlayC2SSetCreativeModeSlot)
		}
		if got := c.CanonicalC2SID(StatePlay, 0x44); got != v777.PlayC2SCustomClickAction {
			t.Errorf("v%d CanonicalC2SID(0x44) = %#x, want %#x", c.Number, got, v777.PlayC2SCustomClickAction)
		}
		if got := c.CanonicalC2SID(StateConfig, 0x08); got != v777.ConfigC2SCustomClickAction {
			t.Errorf("v%d config CanonicalC2SID(0x08) = %#x, want %#x", c.Number, got, v777.ConfigC2SCustomClickAction)
		}
	}
}

func TestBookComponentsRoundTripAllVersions(t *testing.T) {
	versions := []struct {
		c          *Codec
		writableID int32
		writtenID  int32
	}{
		{V775, 54, 55},
		{V776, 54, 55},
		{V777, v777.ComponentWritableBookContent, v777.ComponentWrittenBookContent},
		{V778, 57, 58},
		{V779, 57, 58},
	}
	for _, tc := range versions {
		pk := &v777.PlayC2SSetCreativeModeSlotPacket{
			SlotNum: 36,
			Item: v777.ItemStack{
				Count:  1,
				ItemID: 1,
				Patch: v777.DataComponentPatch{
					Added: []v777.DataComponent{
						{
							TypeID: tc.writableID,
							Value:  v777.WritableBookContent{Pages: []v777.FilterableString{{Raw: "hello"}}},
						},
						{
							TypeID: tc.writtenID,
							Value: v777.WrittenBookContent{
								Title:      v777.FilterableString{Raw: "Guide"},
								Author:     "Alex",
								Generation: 1,
								Pages:      []v777.FilterableNBT{{Raw: "page 1"}},
								Resolved:   true,
							},
						},
					},
				},
			},
		}
		w := java.NewWriter()
		pk.Encode(w)
		// Encode via the protocol-specific mapper for non-777 versions.
		var wireBuf java.Writer
		wireBuf.Int16(pk.SlotNum)
		var mapComp func(int32) int32
		switch tc.c.Number {
		case 775, 776:
			mapComp = mapComponent775776
		case 778, 779:
			mapComp = mapComponent778779
		}
		v777.EncodeItemStackWith(&wireBuf, pk.Item, true, mapComp)
		if wireBuf.Err() != nil {
			t.Fatalf("v%d encode book components: %v", tc.c.Number, wireBuf.Err())
		}
		dec, err := tc.c.DecodePacket(StatePlay, func() int32 {
			if tc.c.Number < 777 {
				return 0x38
			}
			return v777.PlayC2SSetCreativeModeSlot
		}(), wireBuf.B)
		if err != nil {
			t.Fatalf("v%d decode book components: %v", tc.c.Number, err)
		}
		got := dec.(*v777.PlayC2SSetCreativeModeSlotPacket).Item.Patch.Added
		if len(got) != 2 {
			t.Fatalf("v%d decoded %d components, want 2", tc.c.Number, len(got))
		}
		wb, ok := got[0].Value.(v777.WritableBookContent)
		if !ok || len(wb.Pages) != 1 || wb.Pages[0].Raw != "hello" {
			t.Fatalf("v%d writable book mismatch: %#v", tc.c.Number, got[0])
		}
		wn, ok := got[1].Value.(v777.WrittenBookContent)
		if !ok || wn.Title.Raw != "Guide" || wn.Author != "Alex" || wn.Generation != 1 || len(wn.Pages) != 1 || !wn.Resolved {
			t.Fatalf("v%d written book mismatch: %#v", tc.c.Number, got[1])
		}
	}
}
