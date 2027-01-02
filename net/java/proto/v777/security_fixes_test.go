package v777

import (
	"strings"
	"testing"

	"github.com/dm-vev/adamant/net/java"
)

func TestDecodeDelimitedKnownComponentFailsInsteadOfRawFallback(t *testing.T) {
	t.Run("malformed_known_component", func(t *testing.T) {
		w := java.NewWriter()
		w.VarInt(1)               // Count
		w.VarInt(1)               // ItemID
		w.VarInt(1)               // addedCount
		w.VarInt(0)               // removedCount
		w.VarInt(ComponentDamage) // known component (expects VarInt)
		w.ByteArray([]byte{0x80}) // truncated VarInt

		r := java.NewReader(w.B)
		_ = DecodeItemStackWith(r, true, nil)
		if r.Err() == nil {
			t.Fatal("expected error when known delimited component fails to decode")
		}
	})

	t.Run("trailing_bytes_in_known_component", func(t *testing.T) {
		w := java.NewWriter()
		w.VarInt(1)
		w.VarInt(1)
		w.VarInt(1)
		w.VarInt(0)
		w.VarInt(ComponentDamage)
		w.ByteArray([]byte{0x05, 0x99}) // valid VarInt(5) + trailing byte

		r := java.NewReader(w.B)
		_ = DecodeItemStackWith(r, true, nil)
		if r.Err() == nil {
			t.Fatal("expected error when known delimited component has trailing bytes")
		}
	})

	t.Run("unknown_delimited_component_keeps_raw", func(t *testing.T) {
		w := java.NewWriter()
		w.VarInt(1)
		w.VarInt(1)
		w.VarInt(1)
		w.VarInt(0)
		w.VarInt(9999)
		w.ByteArray([]byte{0xde, 0xad})

		r := java.NewReader(w.B)
		st := DecodeItemStackWith(r, true, nil)
		if r.Err() != nil {
			t.Fatalf("unexpected error for unknown delimited component: %v", r.Err())
		}
		if len(st.Patch.Added) != 1 || len(st.Patch.Added[0].Raw) != 2 {
			t.Fatalf("unexpected patch: %+v", st.Patch)
		}
	})
}

func TestPlayC2SRenameItemBounded(t *testing.T) {
	w := java.NewWriter()
	w.String(strings.Repeat("a", 300))

	r := java.NewReader(w.B)
	var pk PlayC2SRenameItemPacket
	pk.Decode(r)
	if r.Err() == nil {
		t.Fatal("expected error for oversized PlayC2SRenameItemPacket name")
	}
}
