package mcdb

import (
	"errors"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
)

func TestStoreEntitiesPreservesExistingOnMarshalError(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	pos := world.ChunkPos{0, 0}
	orig := chunk.Entity{ID: 42, Data: map[string]any{
		"identifier": "minecraft:pig",
		"Pos":        []any{float32(4), float32(64), float32(4)},
	}}
	col := &chunk.Column{
		Chunk:    chunk.New(world.DefaultBlockRegistry, world.Overworld.Range()),
		Entities: []chunk.Entity{orig},
	}
	if err := db.StoreColumn(pos, world.Overworld, col); err != nil {
		t.Fatal(err)
	}
	// Caller's map must not be mutated with UniqueID or owner metadata.
	if _, hasID := orig.Data["UniqueID"]; hasID {
		t.Fatal("storeEntities mutated caller entity Data with UniqueID")
	}
	if _, hasOwner := orig.Data[entityOwnerKey]; hasOwner {
		t.Fatal("storeEntities mutated caller entity Data with owner")
	}

	// Attempt to store the same entity with an unmarshalable value.
	bad := &chunk.Column{
		Chunk: chunk.New(world.DefaultBlockRegistry, world.Overworld.Range()),
		Entities: []chunk.Entity{
			{ID: 42, Data: map[string]any{"bad": make(chan int)}},
		},
	}
	if err := db.StoreColumn(pos, world.Overworld, bad); err == nil {
		t.Fatal("expected error when marshaling invalid entity NBT")
	}

	// Existing entity 42 must still be intact in the DB.
	got := loadEntityIDs(t, db, pos)
	if len(got) != 1 || got[0] != 42 {
		t.Fatalf("existing entity was lost on marshal error: got %v, want [42]", got)
	}
}

func TestStoreEntitiesAndBlockEntitiesHandleNilAndNoMutation(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	pos := world.ChunkPos{1, 2}
	beData := map[string]any{"id": "Chest"}
	col := &chunk.Column{
		Chunk:         chunk.New(world.DefaultBlockRegistry, world.Overworld.Range()),
		Entities:      []chunk.Entity{{ID: 7, Data: nil}},
		BlockEntities: []chunk.BlockEntity{{Pos: cube.Pos{1, 64, 2}, Data: beData}},
	}
	if err := db.StoreColumn(pos, world.Overworld, col); err != nil {
		t.Fatal(err)
	}
	if _, hasX := beData["x"]; hasX {
		t.Fatal("storeBlockEntities mutated caller block entity Data")
	}

	// Invalid block entity data must return error.
	badBE := &chunk.Column{
		Chunk:         chunk.New(world.DefaultBlockRegistry, world.Overworld.Range()),
		BlockEntities: []chunk.BlockEntity{{Pos: cube.Pos{1, 64, 2}, Data: map[string]any{"bad": make(chan int)}}},
	}
	if err := db.StoreColumnActors(pos, world.Overworld, badBE); err == nil {
		t.Fatal("expected error for unmarshalable block entity NBT")
	}

	// Invalid chunk component data must return error.
	badComp := &chunk.Column{
		Chunk:      chunk.New(world.DefaultBlockRegistry, world.Overworld.Range()),
		Components: map[string]any{"bad": make(chan int)},
	}
	if err := db.StoreColumnActors(pos, world.Overworld, badComp); err == nil {
		t.Fatal("expected error for unmarshalable chunk components")
	}

	// Invalid scheduled tick kind must return error, not panic.
	badTick := &chunk.Column{
		Chunk: chunk.New(world.DefaultBlockRegistry, world.Overworld.Range()),
		ScheduledTicks: []chunk.SavedScheduledTick{
			{ScheduledTick: chunk.ScheduledTick{Kind: chunk.ScheduledTickKind(99)}},
		},
	}
	if err := db.StoreColumnActors(pos, world.Overworld, badTick); err == nil {
		t.Fatal("expected error for invalid scheduled tick kind")
	}
}

type errGetter struct {
	err error
}

func (e errGetter) get([]byte) ([]byte, error) { return nil, e.err }

func TestEntitiesDoesNotFallbackOnNonNotFoundError(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	wantErr := errors.New("disk io error")
	k := dbKey{pos: world.ChunkPos{0, 0}, dim: world.Overworld}
	_, err = db.entities(errGetter{err: wantErr}, k)
	if !errors.Is(err, wantErr) {
		t.Fatalf("entities() err = %v, want %v", err, wantErr)
	}
}
