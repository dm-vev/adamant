package mcdb

import (
	"bytes"
	"encoding/binary"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/df-mc/goleveldb/leveldb"
	"github.com/df-mc/goleveldb/leveldb/iterator"
	"github.com/df-mc/goleveldb/leveldb/opt"
	"github.com/df-mc/goleveldb/leveldb/storage"
	"github.com/df-mc/goleveldb/leveldb/util"
	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
	"github.com/dm-vev/adamant/server/world/mcdb/leveldat"
	"github.com/google/uuid"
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

func TestLoadPlayerSpawnPositionRejectsBadTypes(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	id := uuid.New()
	serverKey := "player_server_" + id.String()
	pd, err := nbt.MarshalEncoding(playerData{UUID: id.String(), ServerID: serverKey}, nbt.LittleEndian)
	if err != nil {
		t.Fatal(err)
	}
	sd, err := nbt.MarshalEncoding(map[string]any{
		"SpawnX": "not-an-int",
		"SpawnY": int32(64),
		"SpawnZ": int32(0),
	}, nbt.LittleEndian)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ldb.Put([]byte("player_"+id.String()), pd, nil); err != nil {
		t.Fatal(err)
	}
	if err := db.ldb.Put([]byte(serverKey), sd, nil); err != nil {
		t.Fatal(err)
	}

	if _, _, err := db.LoadPlayerSpawnPosition(id); err == nil {
		t.Fatal("expected error for non-int32 SpawnX")
	}
}

func TestDBCloseClosesLevelDBOnWriteError(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Replace level.dat_new with a non-empty directory so atomic write fails.
	blocker := filepath.Join(dir, "level.dat_new")
	if err := os.Mkdir(blocker, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(blocker, "keep"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}

	if err := db.Close(); err == nil {
		t.Fatal("expected DB.Close to return write error")
	}
	// Underlying LevelDB must still have been closed.
	if _, err := db.ldb.Get([]byte("missing"), nil); err == nil {
		t.Fatal("expected leveldb to be closed after DB.Close returned error")
	}
}

type failingKeyIter struct {
	nonChunkRemaining int
	err               error
	released          bool
}

func (f *failingKeyIter) Next() bool {
	if f.nonChunkRemaining > 0 {
		f.nonChunkRemaining--
		return true
	}
	return false
}
func (f *failingKeyIter) Key() []byte                 { return []byte("non-chunk-key") }
func (f *failingKeyIter) Value() []byte               { return nil }
func (f *failingKeyIter) Error() error                { return f.err }
func (f *failingKeyIter) Release()                    { f.released = true }
func (f *failingKeyIter) First() bool                 { return false }
func (f *failingKeyIter) Last() bool                  { return false }
func (f *failingKeyIter) Seek([]byte) bool            { return false }
func (f *failingKeyIter) Prev() bool                  { return false }
func (f *failingKeyIter) Valid() bool                 { return f.nonChunkRemaining > 0 }
func (f *failingKeyIter) SetReleaser(util.Releaser)   {}
func (f *failingKeyIter) ReleaseSetter(util.Releaser) {}

var _ iterator.Iterator = (*failingKeyIter)(nil)

func TestColumnIteratorLoopAndErrorPropagation(t *testing.T) {
	wantErr := errors.New("leveldb scan failure")
	// 150000 non-chunk keys would risk stack overflow under recursion.
	mock := &failingKeyIter{nonChunkRemaining: 150000, err: wantErr}
	it := &ColumnIterator{
		dbIter: mock,
		r:      &IteratorRange{},
		seen:   make(map[dbKey]struct{}),
	}
	if it.Next() {
		t.Fatal("expected Next() to return false on EOF/error")
	}
	if !errors.Is(it.Error(), wantErr) {
		t.Fatalf("Error() = %v, want %v", it.Error(), wantErr)
	}
	it.Release()
	if !mock.released {
		t.Fatal("expected underlying iterator to be released")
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

func TestReconcileByCheckpointIDWhenTickEqual(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	c := db.BeginCommit()
	s := db.Settings().Snapshot()
	s.CurrentTick = 100
	s.Time = 111
	c.SaveSettings(s)
	if err := c.Commit(1); err != nil {
		t.Fatal(err)
	}
	if err := db.WriteSettings(); err != nil {
		t.Fatal(err)
	}
	older, err := os.ReadFile(filepath.Join(dir, "level.dat"))
	if err != nil {
		t.Fatal(err)
	}

	// Same CurrentTick, higher checkpoint ID and different Time.
	c = db.BeginCommit()
	s = db.Settings().Snapshot()
	s.CurrentTick = 100
	s.Time = 222
	c.SaveSettings(s)
	if err := c.Commit(2); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// Simulate stale level.dat from checkpoint 1.
	if err := os.WriteFile(filepath.Join(dir, "level.dat"), older, 0644); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	db, err = (Config{Log: slog.New(slog.NewTextHandler(&logs, nil))}).Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if db.Settings().Time != 222 {
		t.Fatalf("reconciled time = %d, want 222 (from checkpoint 2)", db.Settings().Time)
	}
	if !strings.Contains(logs.String(), "level=WARN") {
		t.Fatalf("expected WARN log on stale checkpoint_id, got %q", logs.String())
	}
}

func TestOpenRecoversCorruptLevelDatFromCheckpoint(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	c := db.BeginCommit()
	s := db.Settings().Snapshot()
	s.CurrentTick = 77
	s.Time = 333
	c.SaveSettings(s)
	if err := c.Commit(1); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// Corrupt level.dat and remove level.dat_old.
	if err := os.WriteFile(filepath.Join(dir, "level.dat"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(dir, "level.dat_old"))

	db, err = Config{Log: slog.New(slog.DiscardHandler)}.Open(dir)
	if err != nil {
		t.Fatalf("expected Open to recover from checkpoint when level.dat is 0 bytes: %v", err)
	}
	defer db.Close()
	if db.Settings().CurrentTick != 77 || db.Settings().Time != 333 {
		t.Fatalf("recovered settings tick=%d time=%d, want 77/333", db.Settings().CurrentTick, db.Settings().Time)
	}
}

func TestStoreColumnAtomicityOnEncodeFailure(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	c := db.BeginCommit().(*Commit)
	pos := world.ChunkPos{3, 4}
	badCol := &chunk.Column{
		Chunk:      chunk.New(world.DefaultBlockRegistry, world.Overworld.Range()),
		Components: map[string]any{"bad": make(chan int)},
	}
	if err := c.StoreColumn(pos, world.Overworld, badCol); err == nil {
		t.Fatal("expected StoreColumn to fail on unmarshalable components")
	}
	c.mu.Lock()
	nOps := len(c.ops)
	c.mu.Unlock()
	if nOps != 0 {
		t.Fatalf("failed StoreColumn left %d partial ops in Commit, want 0", nOps)
	}
	c.Discard()
}

func TestDBCloseReadOnlyAndDoubleClose(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("second Close returned error: %v", err)
	}

	ro, err := Config{LDBOptions: &opt.Options{ReadOnly: true}}.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := ro.Close(); err != nil {
		t.Fatalf("read-only Close returned error: %v", err)
	}
}

func TestSavePlayerSpawnPositionRecreatesDanglingServerData(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	id := uuid.New()
	serverKey := "player_server_" + id.String()
	pd, err := nbt.MarshalEncoding(playerData{UUID: id.String(), ServerID: serverKey}, nbt.LittleEndian)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ldb.Put([]byte("player_"+id.String()), pd, nil); err != nil {
		t.Fatal(err)
	}
	want := cube.Pos{10, 64, -20}
	if err := db.SavePlayerSpawnPosition(id, want); err != nil {
		t.Fatalf("SavePlayerSpawnPosition failed on dangling player record: %v", err)
	}
	got, ok, err := db.LoadPlayerSpawnPosition(id)
	if err != nil || !ok || got != want {
		t.Fatalf("LoadPlayerSpawnPosition = (%v, %t, %v), want (%v, true, nil)", got, ok, err, want)
	}
}

func TestSequenceFollowGuardsUnderflowAndPrevJournal(t *testing.T) {
	var rec [batchHeaderLen]byte
	// seq == 0 must not underflow to max uint64.
	binary.LittleEndian.PutUint64(rec[:8], 0)
	binary.LittleEndian.PutUint32(rec[8:12], 1)
	s := sequence{next: 5}
	err := s.follow(rec[:])
	if err == nil {
		t.Fatal("expected error for seq 0 when expecting 5")
	}
	if strings.Contains(err.Error(), "18446744073709551615") {
		t.Fatalf("uint64 underflow in error message: %v", err)
	}

	// Legacy prevJournal batch with seq <= m.seq is accepted without advancing past next.
	s = sequence{next: 10, allowPrev: true}
	binary.LittleEndian.PutUint64(rec[:8], 4)
	binary.LittleEndian.PutUint32(rec[8:12], 3)
	if err := s.follow(rec[:]); err != nil {
		t.Fatalf("prevJournal batch rejected: %v", err)
	}
	if s.next != 10 {
		t.Fatalf("s.next = %d, want 10", s.next)
	}
	// Batch spanning m.seq advances s.next to seq+n.
	binary.LittleEndian.PutUint64(rec[:8], 8)
	binary.LittleEndian.PutUint32(rec[8:12], 5)
	if err := s.follow(rec[:]); err != nil {
		t.Fatalf("spanning prevJournal batch rejected: %v", err)
	}
	if s.next != 13 {
		t.Fatalf("s.next = %d, want 13", s.next)
	}
}
