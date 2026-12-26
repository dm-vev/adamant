package mcdb

import (
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/df-mc/goleveldb/leveldb"
	"github.com/google/uuid"
)

func openTestDB(t *testing.T) *DB {
	t.Helper()
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestCommitKeysSeesCommittedState(t *testing.T) {
	db := openTestDB(t)
	pfx := []byte("r3:keys:")
	keyExisting := append(slices.Clone(pfx), "a"...)
	keyDeleted := append(slices.Clone(pfx), "b"...)
	keyAdded := append(slices.Clone(pfx), "c"...)

	if err := db.putDirect(keyExisting, []byte("1")); err != nil {
		t.Fatal(err)
	}
	if err := db.putDirect(keyDeleted, []byte("2")); err != nil {
		t.Fatal(err)
	}

	c := db.BeginCommit().(*Commit)
	if err := c.put(keyAdded, []byte("3")); err != nil {
		t.Fatal(err)
	}
	if err := c.delete(keyDeleted); err != nil {
		t.Fatal(err)
	}
	if err := c.Commit(1); err != nil {
		t.Fatal(err)
	}

	var got []string
	if err := c.keys(pfx, func(key []byte) { got = append(got, string(key)) }); err != nil {
		t.Fatalf("keys after commit error: %v", err)
	}
	want := []string{string(keyExisting), string(keyAdded)}
	if !slices.Equal(got, want) {
		t.Fatalf("keys after commit = %v, want %v", got, want)
	}

	// Also stress concurrent Commit.Commit vs c.keys under -race.
	for i := range 20 {
		kAdd := append(slices.Clone(pfx), byte('d'+i))
		cc := db.BeginCommit().(*Commit)
		if err := cc.put(kAdd, []byte("v")); err != nil {
			t.Fatal(err)
		}
		var (
			wg      sync.WaitGroup
			keysErr error
		)
		wg.Add(2)
		go func() {
			defer wg.Done()
			_ = cc.Commit(uint64(i + 2))
		}()
		go func() {
			defer wg.Done()
			var seen []string
			keysErr = cc.keys(pfx, func(key []byte) { seen = append(seen, string(key)) })
			if keysErr == nil && !slices.Contains(seen, string(kAdd)) {
				keysErr = errors.New("missing concurrently committed key")
			}
		}()
		wg.Wait()
		if keysErr != nil && !errors.Is(keysErr, errCommitEnded) {
			t.Fatalf("iteration %d: keys error = %v", i, keysErr)
		}
	}
}

func TestPlayerReadsRetryOnEndedCommit(t *testing.T) {
	db := openTestDB(t)
	id1 := uuid.New()
	id2 := uuid.New()
	if err := db.SavePlayer(id1, []byte("one")); err != nil {
		t.Fatal(err)
	}
	if err := db.SavePlayer(id2, []byte("two")); err != nil {
		t.Fatal(err)
	}

	for range 50 {
		c := db.BeginCommit()
		var wg sync.WaitGroup
		wg.Add(3)
		var loadErr, listErr error
		var seen []uuid.UUID
		go func() {
			defer wg.Done()
			c.Discard()
		}()
		go func() {
			defer wg.Done()
			data, err := db.LoadPlayer(id1)
			if err != nil {
				loadErr = err
				return
			}
			if string(data) != "one" {
				loadErr = errors.New("unexpected player data")
			}
		}()
		go func() {
			defer wg.Done()
			listErr = db.PlayerRecords(func(id uuid.UUID, _ []byte) bool {
				seen = append(seen, id)
				return true
			})
		}()
		wg.Wait()
		if loadErr != nil {
			t.Fatalf("LoadPlayer returned error during concurrent Discard: %v", loadErr)
		}
		if listErr != nil {
			t.Fatalf("PlayerRecords returned error during concurrent Discard: %v", listErr)
		}
		if len(seen) != 2 {
			t.Fatalf("PlayerRecords yielded %d entries, want 2 (no duplicates/partials)", len(seen))
		}
	}

	_, err := db.LoadPlayer(uuid.New())
	if !errors.Is(err, leveldb.ErrNotFound) {
		t.Fatalf("missing player error = %v, want leveldb.ErrNotFound", err)
	}
}
