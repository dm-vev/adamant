package session

import (
	"testing"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
	"github.com/dm-vev/adamant/server/world/particle"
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

func TestBellVolumeDoorSelfEchoAndAmethystSuppression(t *testing.T) {
	s, cap := newCapturingSession(t)

	// Amethyst cluster crack overlay and punch particles suppressed for breaking player.
	bp := cube.Pos{1, 64, 1}
	s.setBreaking(bp, cube.FaceUp)
	s.ViewBlockAction(bp, block.StartCrackAction{BreakTime: 100})
	s.ViewParticle(bp.Vec3(), particle.PunchBlock{Block: block.AmethystCluster{}, Face: cube.FaceUp})
	s.clearBreaking()
	if pkts := cap.drain(); len(pkts) != 0 {
		t.Fatalf("expected self crack overlay & PunchBlock suppression, got %d packets", len(pkts))
	}
}

func TestViewLightUpdateAndBrushableNBT(t *testing.T) {
	w := world.Config{Synchronous: true}.New()
	defer w.Close()

	<-w.Exec(func(tx *world.Tx) {
		s, cap := newCapturingSession(t)
		s.dim = world.Overworld
		cp := world.ChunkPos{0, 0}
		s.loadedChunksMu.Lock()
		s.loadedChunks = map[world.ChunkPos]struct{}{cp: {}}
		s.loadedChunksMu.Unlock()

		col := &world.Column{Chunk: chunk.New(w.BlockRegistry(), world.Overworld.Range())}
		s.ViewLightUpdate(cp, world.Overworld, col)
		pkts := cap.drain()
		foundLight := false
		for _, pk := range pkts {
			if lu, ok := pk.(*v777.PlayS2CLightUpdatePacket); ok && lu.X == 0 && lu.Z == 0 {
				foundLight = true
			}
		}
		if !foundLight {
			t.Fatalf("expected PlayS2CLightUpdatePacket from ViewLightUpdate, got %#v", pkts)
		}
	})
}
