package mcdb

import (
	"testing"

	_ "github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
)

func entityAt(id int64, x, z float32) chunk.Entity {
	return chunk.Entity{ID: id, Data: map[string]any{
		"identifier": "minecraft:pig",
		"Pos":        []any{x, float32(64), z},
	}}
}

func loadEntityIDs(t *testing.T, db *DB, pos world.ChunkPos) []int64 {
	t.Helper()
	col, err := db.LoadColumn(pos, world.Overworld)
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]int64, 0, len(col.Entities))
	for _, e := range col.Entities {
		ids = append(ids, e.ID)
	}
	return ids
}

// TestEntityMovedBetweenChunksSurvivesSaveOrder saves an entity that walked
// from chunk A into chunk B with B saved before A. A must not delete the
// record B now holds, and an entity removed from the world is still deleted.
func TestEntityMovedBetweenChunksSurvivesSaveOrder(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a, b := world.ChunkPos{0, 0}, world.ChunkPos{1, 0}
	column := func(entities ...chunk.Entity) *chunk.Column {
		return &chunk.Column{Chunk: chunk.New(world.DefaultBlockRegistry, world.Overworld.Range()), Entities: entities}
	}
	const walker, neighbour, killed = 1, 2, 3

	if err := db.StoreColumn(a, world.Overworld, column(entityAt(walker, 8, 8), entityAt(killed, 4, 4))); err != nil {
		t.Fatal(err)
	}
	if err := db.StoreColumn(b, world.Overworld, column(entityAt(walker, 20, 8), entityAt(neighbour, 24, 8))); err != nil {
		t.Fatal(err)
	}
	if err := db.StoreColumn(a, world.Overworld, column()); err != nil {
		t.Fatal(err)
	}

	if got := loadEntityIDs(t, db, b); len(got) != 2 || got[0] != walker || got[1] != neighbour {
		t.Fatalf("chunk B entities = %v, want [%d %d]", got, walker, neighbour)
	}
	if got := loadEntityIDs(t, db, a); len(got) != 0 {
		t.Fatalf("chunk A entities = %v, want none", got)
	}
	if _, err := db.ldb.Get(entityIndex(killed), nil); err == nil {
		t.Fatal("record of the entity removed from chunk A was kept")
	}
}

// TestDanglingEntityReferenceKeepsChunkEntities loads a chunk whose entity
// list names a record that no longer exists, as worlds saved before the
// ownership check hold: the other entities of the chunk still load.
func TestDanglingEntityReferenceKeepsChunkEntities(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	pos := world.ChunkPos{0, 0}
	col := &chunk.Column{Chunk: chunk.New(world.DefaultBlockRegistry, world.Overworld.Range()), Entities: []chunk.Entity{entityAt(1, 8, 8), entityAt(2, 9, 9)}}
	if err := db.StoreColumn(pos, world.Overworld, col); err != nil {
		t.Fatal(err)
	}
	if err := db.ldb.Delete(entityIndex(1), nil); err != nil {
		t.Fatal(err)
	}
	if got := loadEntityIDs(t, db, pos); len(got) != 1 || got[0] != 2 {
		t.Fatalf("entities = %v, want [2]", got)
	}
}

func TestMalformedEntityIDListAndCorruptEntityNBT(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	pos := world.ChunkPos{0, 0}
	col := &chunk.Column{Chunk: chunk.New(world.DefaultBlockRegistry, world.Overworld.Range()), Entities: []chunk.Entity{entityAt(1, 8, 8), entityAt(2, 9, 9)}}
	if err := db.StoreColumn(pos, world.Overworld, col); err != nil {
		t.Fatal(err)
	}
	// Corrupt entity 1's NBT and append trailing bytes to the digp ID list.
	if err := db.ldb.Put(entityIndex(1), []byte{0x0a, 0xff}, nil); err != nil {
		t.Fatal(err)
	}
	idsKey := append([]byte(keyEntityIdentifiers), index(pos, world.Overworld)...)
	rawIDs, err := db.ldb.Get(idsKey, nil)
	if err != nil {
		t.Fatal(err)
	}
	rawIDs = append(rawIDs, 0xde, 0xad, 0xbe)
	if err := db.ldb.Put(idsKey, rawIDs, nil); err != nil {
		t.Fatal(err)
	}

	got := loadEntityIDs(t, db, pos)
	if len(got) != 1 || got[0] != 2 {
		t.Fatalf("entities = %v, want [2] (corrupt entity skipped, trailing bytes ignored)", got)
	}

	// Store with empty entities while digp still has trailing bytes; storeEntities must not panic.
	emptyCol := &chunk.Column{Chunk: chunk.New(world.DefaultBlockRegistry, world.Overworld.Range())}
	if err := db.StoreColumn(pos, world.Overworld, emptyCol); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ldb.Get(entityIndex(2), nil); err == nil {
		t.Fatal("entity 2 record was not deleted")
	}
}
