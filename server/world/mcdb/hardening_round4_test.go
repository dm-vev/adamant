package mcdb_test

import (
	"testing"

	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/mcdb"
)

func TestCanonicalMapIDCounterMonotonicAcrossDeferredCommit(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	db, err := (mcdb.Config{}).Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	commit := db.BeginCommit().(*mcdb.Commit)
	data := world.MapData{
		ID:             -10,
		CanonicalID:    0,
		HasCanonicalID: true,
		ParentID:       -1,
		NativeColors:   make([]byte, 128*128*4),
	}
	if err := commit.StoreMap(data); err != nil {
		t.Fatalf("commit.StoreMap: %v", err)
	}

	// Allocate newer canonical IDs directly on db before the commit flushes.
	id1, err := db.CanonicalMapID(-11)
	if err != nil {
		t.Fatalf("CanonicalMapID(-11): %v", err)
	}
	id2, err := db.CanonicalMapID(-12)
	if err != nil {
		t.Fatalf("CanonicalMapID(-12): %v", err)
	}
	if id1 != 1 || id2 != 2 {
		t.Fatalf("got canonical IDs %d, %d; want 1, 2", id1, id2)
	}

	// Flushing the commit must not regress adamant:map_next_canonical_id.
	if err := commit.Commit(1); err != nil {
		t.Fatalf("commit.Commit: %v", err)
	}
	id3, err := db.CanonicalMapID(-13)
	if err != nil {
		t.Fatalf("CanonicalMapID(-13) after commit: %v", err)
	}
	if id3 != 3 {
		t.Fatalf("CanonicalMapID(-13) = %d, want 3 (counter regressed)", id3)
	}
}
