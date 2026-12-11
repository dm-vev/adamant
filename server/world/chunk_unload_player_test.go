package world

import (
	"testing"

	"github.com/go-gl/mathgl/mgl64"
)

type unloadGuardedPlayerType struct{ closeTrackingEntityType }

func (unloadGuardedPlayerType) EncodeEntity() string { return "minecraft:player" }

// TestPlayerOccupiedChunkSurvivesViewerDetachAndGC ensures that removing the
// last viewer/loader from a chunk or running CollectGarbage does not unload the
// chunk or close a tracked player entity still inside it before its own loader
// attaches, and that the chunk unloads once the player leaves.
func TestPlayerOccupiedChunkSurvivesViewerDetachAndGC(t *testing.T) {
	t.Parallel()
	w := Config{Synchronous: true, RandomTickSpeed: -1, Provider: NopProvider{}, Generator: NopGenerator{}}.New()
	t.Cleanup(func() { _ = w.Close() })

	l := NewLoader(0, w, NopViewer{})
	closed := false
	h := EntitySpawnOpts{Position: mgl64.Vec3{0.5, 4, 0.5}}.New(
		unloadGuardedPlayerType{closeTrackingEntityType{closed: &closed}},
		reentrantEntityConfig{},
	)
	pos := ChunkPos{0, 0}

	<-w.Exec(func(tx *Tx) {
		l.Move(tx, mgl64.Vec3{0.5, 4, 0.5})
		l.Load(tx, 1)
		tx.AddEntity(h)
	})
	<-w.Exec(func(tx *Tx) {
		l.Close(tx)
		if closed {
			t.Fatal("player entity closed when last loader detached from its chunk")
		}
		if _, ok := h.Entity(tx); !ok {
			t.Fatal("player entity removed when last loader detached from its chunk")
		}
		if _, ok := w.chunks[pos]; !ok {
			t.Fatal("player-occupied chunk unloaded when last loader detached")
		}
		if collected, _, _ := w.CollectGarbage(tx); collected != 0 {
			t.Fatalf("CollectGarbage collected player-occupied chunk: %d", collected)
		}
		if closed {
			t.Fatal("player entity closed by CollectGarbage")
		}
	})
	<-w.Exec(func(tx *Tx) {
		ent, ok := h.Entity(tx)
		if !ok {
			t.Fatal("player entity missing before explicit removal")
		}
		tx.RemoveEntity(ent)
		if collected, _, _ := w.CollectGarbage(tx); collected != 1 {
			t.Fatalf("CollectGarbage collected %d chunks after player removal, want 1", collected)
		}
	})
}
