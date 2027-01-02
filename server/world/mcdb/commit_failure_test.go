package mcdb

import (
	"errors"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/df-mc/goleveldb/leveldb"
	"github.com/df-mc/goleveldb/leveldb/storage"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/mcdb/leveldat"
	"github.com/google/uuid"
)

func TestCommitRestoresPlayersOnRecordErrorAndRejectsEndedWrites(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	c := db.BeginCommit().(*Commit)
	playerKey := []byte("player_test_restore")
	playerVal := []byte("saved-player-record")
	if err := c.put(playerKey, playerVal); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	c.players[string(playerKey)] = true
	c.mu.Unlock()

	// Force c.record() to fail by putting an unmarshalable value in ExtraState.
	db.lmu.Lock()
	db.ldat.ExtraState = map[string]any{"bad": make(chan int)}
	db.lmu.Unlock()

	if err := c.Commit(1); err == nil {
		t.Fatal("expected Commit to fail when record() cannot marshal level.dat")
	}

	// Reset ExtraState so DB.Close() succeeds cleanly.
	db.lmu.Lock()
	db.ldat.ExtraState = nil
	db.lmu.Unlock()

	got, err := db.ldb.Get(playerKey, nil)
	if err != nil {
		t.Fatalf("player record was not restored after Commit record error: %v", err)
	}
	if string(got) != string(playerVal) {
		t.Fatalf("restored player record = %q, want %q", got, playerVal)
	}

	// Ended commit must reject SaveDragonFightData and SavePositionTrackingData.
	if err := c.SaveDragonFightData(world.DragonFightData{}); !errors.Is(err, errCommitEnded) {
		t.Fatalf("SaveDragonFightData on ended commit = %v, want errCommitEnded", err)
	}
	if err := c.SavePositionTrackingData(world.PositionTrackingData{}); !errors.Is(err, errCommitEnded) {
		t.Fatalf("SavePositionTrackingData on ended commit = %v, want errCommitEnded", err)
	}
}

type failingManifestStorage struct {
	storage.Storage
	failSync atomic.Bool
}

type failingManifestWriter struct {
	storage.Writer
	failSync *atomic.Bool
}

func (w failingManifestWriter) Sync() error {
	if w.failSync.Load() {
		return errors.New("injected manifest sync failure")
	}
	return w.Writer.Sync()
}

func (s *failingManifestStorage) Create(fd storage.FileDesc) (storage.Writer, error) {
	w, err := s.Storage.Create(fd)
	if err != nil || fd.Type != storage.TypeManifest {
		return w, err
	}
	return failingManifestWriter{Writer: w, failSync: &s.failSync}, nil
}

func TestCommitTransactionDiscardsOnCommitError(t *testing.T) {
	st := &failingManifestStorage{Storage: storage.NewMemStorage()}
	ldb, err := leveldb.Open(st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ldb.Close()

	db := &DB{conf: Config{Log: slog.New(slog.DiscardHandler)}, ldb: ldb, ldat: &leveldat.Data{}}
	st.failSync.Store(true)

	err = db.commitTransaction([]commitOp{{key: []byte("k"), value: []byte("v")}})
	if err == nil {
		t.Fatal("expected commitTransaction to fail on manifest sync error")
	}

	// If tr.Discard() was not called, goleveldb leaves writeLockC locked forever.
	st.failSync.Store(false)
	done := make(chan error, 1)
	go func() {
		done <- ldb.Put([]byte("after"), []byte("ok"), nil)
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("subsequent Put after failed commitTransaction: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("deadlock: writeLockC remained locked after commitTransaction failed")
	}
}

func TestSaveCheckpointPlayerNotRestoredOnCommitFailure(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	c := db.BeginCommit().(*Commit)
	id := uuid.New()
	if err := c.SaveCheckpointPlayer(id, []byte("online-snapshot")); err != nil {
		t.Fatal(err)
	}

	// Force c.record() to fail.
	db.lmu.Lock()
	db.ldat.ExtraState = map[string]any{"bad": make(chan int)}
	db.lmu.Unlock()

	if err := c.Commit(1); err == nil {
		t.Fatal("expected Commit to fail")
	}
	db.lmu.Lock()
	db.ldat.ExtraState = nil
	db.lmu.Unlock()

	if _, err := db.LoadPlayer(id); !errors.Is(err, leveldb.ErrNotFound) {
		t.Fatalf("checkpoint player was written directly on commit failure: err=%v, want ErrNotFound", err)
	}
}
