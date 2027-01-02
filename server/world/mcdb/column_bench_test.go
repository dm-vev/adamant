package mcdb

import (
	"testing"

	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
)

// BenchmarkColumnPersistence isolates column key handling from generation,
// loader tick waits, checkpoint sorting and disk syncs.
func BenchmarkColumnPersistence(b *testing.B) {
	db, err := Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	pos := world.ChunkPos{-7, 12}
	col := &chunk.Column{Chunk: chunk.New(world.DefaultBlockRegistry, world.Overworld.Range())}
	if err := db.StoreColumn(pos, world.Overworld, col); err != nil {
		b.Fatal(err)
	}
	b.Run("load", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := db.LoadColumn(pos, world.Overworld); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("restage", func(b *testing.B) {
		c := db.BeginCommit()
		defer c.Discard()
		b.ReportAllocs()
		for b.Loop() {
			if err := c.StoreColumn(pos, world.Overworld, col); err != nil {
				b.Fatal(err)
			}
		}
	})
}
