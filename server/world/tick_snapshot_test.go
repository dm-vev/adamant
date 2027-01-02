package world

import (
	"slices"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/go-gl/mathgl/mgl64"
)

// Removing an entity can reorder the world's live list of columns. Each
// phase must still visit the original columns once, in their original order.
func TestTickEntityColumnSnapshot(t *testing.T) {
	t.Parallel()
	w := Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	var visited []int
	remove := false
	<-w.Exec(func(tx *Tx) {
		for i := range 3 {
			opts := EntitySpawnOpts{Position: mgl64.Vec3{float64(i * 16), 4, 0}}
			tx.AddEntity(opts.New(testEntityType{}, regionProbeConfig{tick: func(tx *Tx, e *testEntity) {
				visited = append(visited, i)
				if remove && i == 0 {
					tx.RemoveEntity(e)
				}
			}}))
		}
	})
	w.AdvanceTick()
	want := slices.Clone(visited)
	if len(want) != 3 {
		t.Fatalf("warm-up visited %v, want three entities", want)
	}
	visited = visited[:0]
	remove = true
	w.AdvanceTick()
	if !slices.Equal(visited, want) {
		t.Fatalf("visited %v during removal, want %v", visited, want)
	}
}

// A nested synchronous tick must not clear the outer tick's remaining columns.
func TestTickBlockColumnSnapshot(t *testing.T) {
	t.Parallel()
	w := Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	first, last := &actorIdentityTicker{}, &actorIdentityTicker{}
	<-w.Exec(func(tx *Tx) {
		tx.chunk(ChunkPos{0, 0}).updateBlockEntity(cube.Pos{0, 4, 0}, first)
		tx.chunk(ChunkPos{1, 0}).updateBlockEntity(cube.Pos{16, 4, 0}, last)
	})
	w.AdvanceTick()
	first.callback = func(*Tx) {
		first.callback = nil
		w.AdvanceTick()
	}
	w.AdvanceTick()
	if first.ticks != 3 || last.ticks != 3 || w.Failed() {
		t.Fatalf("actor ticks = (%d, %d), want (3, 3), world failed = %v", first.ticks, last.ticks, w.Failed())
	}
}
