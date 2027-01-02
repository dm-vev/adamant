package mcdb

import (
	"encoding/binary"
	"errors"
	"math"
	"testing"

	"github.com/df-mc/goleveldb/leveldb"
	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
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

type fixedColumnValue []byte

func (v fixedColumnValue) get([]byte) ([]byte, error) { return v, nil }

func TestPostProcessingTruncatedSecondCount(t *testing.T) {
	// The first two markers consume all the space left for the second count.
	data := fixedColumnValue{postProcessingVersion, 2, 0, 2, 0, 0, 0, 1, 0, 2, 0}
	if _, err := new(DB).postProcessing(data, dbKey{dim: world.Overworld}); err == nil {
		t.Fatal("accepted a missing section count")
	}
}

func TestFailedCommitPreservesLevelDatRules(t *testing.T) {
	dir := t.TempDir()
	db := openChurn(t, dir)
	defer db.Close()
	s := db.Settings().Snapshot()
	s.SpawnMonsters = true
	db.SaveSettings(s)
	c := db.BeginCommit()
	s.SpawnMonsters = false
	c.SaveSettings(s)
	// Fail the record encode after PutSettings has updated the staged map.
	db.ldat.ExtraState["bad"] = make(chan int)
	err := c.Commit(1)
	delete(db.ldat.ExtraState, "bad")
	if err == nil {
		t.Fatal("checkpoint with unencodable state succeeded")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openChurn(t, dir)
	defer reopened.Close()
	if !reopened.Settings().SpawnMonsters {
		t.Fatal("Close persisted a rule from the failed checkpoint")
	}
}

func TestColumnReadFailureLeavesCommitIntact(t *testing.T) {
	for _, tc := range []struct {
		name       string
		actorsOnly bool
		failOwner  bool
	}{
		{"column/index", false, false}, {"column/owner", false, true},
		{"actors/index", true, false}, {"actors/owner", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := openChurn(t, t.TempDir())
			c := db.BeginCommit().(*Commit)
			defer c.Discard()
			pos := world.ChunkPos{-2, 3}
			if tc.failOwner {
				// The index is readable in the commit. The first record can be
				// removed, but the second ownership check must go to disk.
				ids := binary.LittleEndian.AppendUint64(nil, 1)
				ids = binary.LittleEndian.AppendUint64(ids, 2)
				if err := c.put(append([]byte(keyEntityIdentifiers), index(pos, world.Overworld)...), ids); err != nil {
					t.Fatal(err)
				}
				if err := c.put(entityIndex(1), []byte{0}); err != nil {
					t.Fatal(err)
				}
			}
			before := c.Size()
			if err := db.ldb.Close(); err != nil {
				t.Fatal(err)
			}
			store := c.StoreColumn
			if tc.actorsOnly {
				store = c.StoreColumnActors
			}
			col := markerColumn(t, block.Stone{})
			col.Entities = []chunk.Entity{{ID: 3}}
			if err := store(pos, world.Overworld, col); !errors.Is(err, leveldb.ErrClosed) {
				t.Errorf("store error = %v, want underlying read error", err)
			}
			if got := c.Size(); got != before {
				t.Fatalf("failed store changed staged bytes from %d to %d", before, got)
			}
		})
	}
}

func TestInvalidScheduledBlockDoesNotStageColumn(t *testing.T) {
	db := openChurn(t, t.TempDir())
	defer db.Close()
	c := db.BeginCommit().(*Commit)
	defer c.Discard()
	col := markerColumn(t, block.Stone{})
	col.ScheduledTicks = []chunk.SavedScheduledTick{{NativeBlock: math.MaxUint32}}
	if err := c.StoreColumn(markerA, world.Overworld, col); err == nil || c.Size() != 0 {
		t.Fatalf("invalid tick stored with error %v and %d staged bytes", err, c.Size())
	}
}

func TestColumnClearsStaleBlocksAndActors(t *testing.T) {
	db := openChurn(t, t.TempDir())
	defer db.Close()
	pos, dim := world.ChunkPos{-3, 1}, world.Overworld
	k := dbKey{pos: pos, dim: dim}
	col := markerColumn(t, block.Stone{})
	col.Entities = []chunk.Entity{{ID: 7}}
	col.BlockEntities = []chunk.BlockEntity{{Pos: cube.Pos{-48, 0, 16}}}
	col.ScheduledTicks = []chunk.SavedScheduledTick{{NativeBlock: world.BlockRuntimeID(block.Stone{})}}
	col.Components = map[string]any{"v": int32(1)}
	if err := db.StoreColumn(pos, dim, col); err != nil {
		t.Fatal(err)
	}
	if err := db.ldb.Put(k.Sum(keyEntitiesOld), []byte{1}, nil); err != nil {
		t.Fatal(err)
	}
	c := db.BeginCommit().(*Commit)
	if err := c.StoreColumnActors(pos, dim, &chunk.Column{}); err != nil {
		t.Fatal(err)
	}
	loaded, err := c.LoadColumn(pos, dim)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Chunk.Block(0, 0, 0, 0) != world.BlockRuntimeID(block.Stone{}) {
		t.Fatal("actor-only store cleared blocks")
	}
	if err := c.StoreColumn(pos, dim, &chunk.Column{Chunk: chunk.New(world.DefaultBlockRegistry, dim.Range())}); err != nil {
		t.Fatal(err)
	}
	if err := c.Commit(1); err != nil {
		t.Fatal(err)
	}
	for _, key := range [][]byte{
		append([]byte(keyEntityIdentifiers), index(pos, dim)...), entityIndex(7), k.Sum(keyEntitiesOld),
		k.Sum(keyBlockEntities), k.Sum(keyPendingScheduledTicks), k.Sum([]byte(keyAdamantChunkComponents)...),
	} {
		if _, err := db.ldb.Get(key, nil); !errors.Is(err, leveldb.ErrNotFound) {
			t.Errorf("cleared key %x lookup = %v, want not found", key, err)
		}
	}
	if got := blockAt(t, db, pos); got != (block.Air{}) {
		t.Fatalf("cleared subchunk still holds %v", got)
	}
}

func TestCommitEmptyKeyAndValue(t *testing.T) {
	db := openChurn(t, t.TempDir())
	defer db.Close()
	c := db.BeginCommit().(*Commit)
	if err := c.put(nil, []byte("first")); err != nil {
		t.Fatal(err)
	}
	if err := c.put([]byte{}, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := c.get(nil); err != nil || len(got) != 0 {
		t.Fatalf("staged empty value = %q, %v", got, err)
	}
	if err := c.Commit(1); err != nil {
		t.Fatal(err)
	}
	if got, err := db.ldb.Get(nil, nil); err != nil || len(got) != 0 {
		t.Fatalf("committed empty value = %q, %v", got, err)
	}
}

func TestScheduledTickDelayBounds(t *testing.T) {
	db := openTestDB(t)
	state := chunk.BlockPaletteEncoding{Blocks: db.conf.Blocks}.EncodeBlockState(world.BlockRuntimeID(block.Stone{}))
	for _, tc := range []struct {
		trigger int64
		valid   bool
	}{
		{math.MinInt64, false}, {math.MinInt32 - 2, false}, {math.MinInt32 - 1, true},
		{math.MaxInt32 - 1, true}, {math.MaxInt32, false}, {math.MaxInt64, false},
	} {
		data, err := nbt.MarshalEncoding(scheduledUpdatesNBT{CurrentTick: -1, TickList: []scheduledTickNBT{
			{BlockState: state, Time: tc.trigger},
		}}, nbt.LittleEndian)
		if err != nil {
			t.Fatal(err)
		}
		ticks, err := db.scheduledUpdates(fixedColumnValue(data), dbKey{dim: world.Overworld})
		if !tc.valid {
			if err == nil {
				t.Errorf("accepted out-of-range trigger %d", tc.trigger)
			}
		} else if err != nil || len(ticks) != 1 || int64(ticks[0].Delay) != tc.trigger+1 {
			t.Errorf("trigger %d decoded as %+v, %v", tc.trigger, ticks, err)
		}
	}
}

func TestMissingSubChunkClearsStoredData(t *testing.T) {
	db := openTestDB(t)
	pos := world.ChunkPos{-8, 7}
	dim := world.Nether
	key := dbKey{pos: pos, dim: dim}
	if err := db.ldb.Put(key.Sum(keySubChunkData, 0), []byte{1}, nil); err != nil {
		t.Fatal(err)
	}
	s := db.direct()
	data := chunk.SerialisedData{SubChunks: [][]byte{nil, {}}}
	writeColumnBlocks(columnWriter{direct: s}, index(pos, dim), data, dim.Range(), nil)
	if err := s.flush(); err != nil {
		t.Fatal(err)
	}
	for y := range byte(2) {
		if _, err := db.ldb.Get(key.Sum(keySubChunkData, y), nil); !errors.Is(err, leveldb.ErrNotFound) {
			t.Errorf("empty subchunk %d lookup = %v, want not found", y, err)
		}
	}
}

func TestCommitRejectsUnverifiableCheckpointIDs(t *testing.T) {
	db := openTestDB(t)
	for _, id := range []uint64{0, math.MaxInt64 + 1} {
		c := db.BeginCommit().(*Commit)
		if err := c.SaveWorldData("bad-id", []byte{1}); err != nil {
			t.Fatal(err)
		}
		if err := c.Commit(id); err == nil {
			t.Errorf("committed checkpoint %d that VerifyBackup will reject", id)
		}
		if _, err := db.LoadWorldData("bad-id"); !errors.Is(err, leveldb.ErrNotFound) {
			t.Fatalf("invalid checkpoint wrote to database: %v", err)
		}
	}
}

func TestCommitKeepsLegacyRulesWithoutSettings(t *testing.T) {
	dir := t.TempDir()
	db := openChurn(t, dir)
	defer db.Close()
	db.ldat.ExtraState = nil
	db.ldat.LegacyExtraState = map[string]any{"spawn_monsters": byte(0)}
	if err := db.BeginCommit().Commit(1); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openChurn(t, dir)
	defer reopened.Close()
	if reopened.Settings().SpawnMonsters {
		t.Fatal("checkpoint ID masked a legacy rule")
	}
}

func TestCommitRacingColumnStores(t *testing.T) {
	db := openTestDB(t)
	c := db.BeginCommit().(*Commit)
	const count = 32
	type result struct {
		pos world.ChunkPos
		err error
	}
	start := make(chan struct{})
	results := make(chan result, count)
	for i := range count {
		pos := world.ChunkPos{int32(i), -1}
		col := markerColumn(t, block.Stone{})
		col.InhabitedTime = 25
		col.Entities = []chunk.Entity{{ID: int64(i + 1)}}
		go func() {
			<-start
			results <- result{pos, c.StoreColumn(pos, world.Overworld, col)}
		}()
	}
	close(start)
	// Publish as soon as the first column finishes. Every other store
	// must either publish the entire column or leave all its keys out.
	first := <-results
	if err := c.Commit(1); err != nil {
		t.Fatal(err)
	}
	for i := range count {
		r := first
		if i != 0 {
			r = <-results
		}
		col, err := db.LoadColumn(r.pos, world.Overworld)
		switch {
		case r.err == nil:
			if err != nil || col.InhabitedTime != 25 || len(col.Entities) != 1 || col.Entities[0].ID != int64(r.pos[0]+1) ||
				col.Chunk.Block(0, 0, 0, 0) != world.BlockRuntimeID(block.Stone{}) {
				t.Fatalf("incomplete column at %v after successful store: %v", r.pos, err)
			}
		case errors.Is(r.err, errCommitEnded):
			if !errors.Is(err, leveldb.ErrNotFound) {
				t.Fatalf("rejected store left column at %v: %v", r.pos, err)
			}
		default:
			t.Fatalf("store at %v: %v", r.pos, r.err)
		}
	}
}

func TestMissingColumnRejectedBeforeStaging(t *testing.T) {
	db := openTestDB(t)
	c := db.BeginCommit().(*Commit)
	defer c.Discard()
	for _, col := range []*chunk.Column{nil, {}} {
		if err := c.StoreColumn(markerA, world.Overworld, col); err == nil || c.Size() != 0 {
			t.Fatalf("stored missing chunk with error %v and %d staged bytes", err, c.Size())
		}
	}
	if err := c.StoreColumnActors(markerA, world.Overworld, nil); err == nil || c.Size() != 0 {
		t.Fatalf("stored nil actors with error %v and %d staged bytes", err, c.Size())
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
