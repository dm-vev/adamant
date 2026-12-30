package session

import (
	"testing"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
)

func TestRecipeBookPacketAndRoundTrip(t *testing.T) {
	pk := craftingRecipeBookPacket(nil)
	if !pk.Replace {
		t.Fatal("expected PlayS2CRecipeBookAddPacket.Replace = true")
	}
	w := java.NewWriter()
	pk.Encode(w)
	if w.Err() != nil {
		t.Fatalf("encode PlayS2CRecipeBookAddPacket: %v", w.Err())
	}
	var dec v777.PlayS2CRecipeBookAddPacket
	r := java.NewReader(w.B)
	dec.Decode(r)
	if r.Err() != nil || r.Len() != 0 {
		t.Fatalf("decode PlayS2CRecipeBookAddPacket err=%v rem=%d", r.Err(), r.Len())
	}
	if len(dec.Entries) != len(pk.Entries) {
		t.Fatalf("decoded %d recipe entries, want %d", len(dec.Entries), len(pk.Entries))
	}
}
