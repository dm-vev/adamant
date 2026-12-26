package world

import (
	"errors"
	"math"
	"sync"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world/chunk"
	"github.com/google/uuid"
)

type stubCommit struct {
	NopProvider
	mu      sync.Mutex
	stored  []ChunkPos
	storeFn func(pos ChunkPos, col *chunk.Column) error
}

func (c *stubCommit) SaveTick(Dimension, int64) {}
func (c *stubCommit) Commit(uint64) error       { return nil }
func (c *stubCommit) Discard()                  {}
func (c *stubCommit) StoreColumn(pos ChunkPos, _ Dimension, col *chunk.Column) error {
	c.mu.Lock()
	c.stored = append(c.stored, pos)
	fn := c.storeFn
	c.mu.Unlock()
	if fn != nil {
		return fn(pos, col)
	}
	return nil
}

func TestWriteNowWithActiveCommit(t *testing.T) {
	w := Config{Provider: NopProvider{}, Generator: NopGenerator{}, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	s := newChunkSaver(w)
	t.Cleanup(func() { _ = s.close() })

	pos := ChunkPos{3, 4}
	col := &chunk.Column{Chunk: chunk.New(w.conf.Blocks, w.Range())}
	commit := &stubCommit{}

	s.mu.Lock()
	s.waiting[pos] = &pendingColumn{pos: pos, col: col, saved: 2, blocksSaved: 2, commit: commit}
	s.mu.Unlock()

	gotCol, fromMem, gotCommit, err := s.writeNow(pos)
	if err != nil {
		t.Fatalf("writeNow error: %v", err)
	}
	if !fromMem || gotCol == nil || gotCol.Chunk == nil {
		t.Fatalf("expected full column materialized from memory, got col=%v fromMem=%v", gotCol, fromMem)
	}
	if gotCommit != nil {
		t.Fatalf("gotCommit = %v, want nil", gotCommit)
	}
	if gotCol.Chunk == col.Chunk {
		t.Fatalf("writeNow returned aliased chunk pointer retained by committing")
	}
	commit.mu.Lock()
	stored := len(commit.stored)
	commit.mu.Unlock()
	if stored != 1 {
		t.Fatalf("commit received %d StoreColumn calls, want 1", stored)
	}
}

func TestWriteNowWithActiveCommitMergesFailedBefore(t *testing.T) {
	w := Config{Provider: NopProvider{}, Generator: NopGenerator{}, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	s := newChunkSaver(w)
	t.Cleanup(func() { _ = s.close() })

	pos := ChunkPos{5, 6}
	full := &chunk.Column{Chunk: chunk.New(w.conf.Blocks, w.Range())}
	actorsOnly := &chunk.Column{InhabitedTime: 42}
	var gotInhabited uint64
	commit := &stubCommit{storeFn: func(_ ChunkPos, col *chunk.Column) error {
		gotInhabited = col.InhabitedTime
		return nil
	}}

	s.mu.Lock()
	s.failed[pos] = pendingColumn{pos: pos, col: full, saved: 1, blocksSaved: 1}
	s.waiting[pos] = &pendingColumn{pos: pos, col: actorsOnly, saved: 2, commit: commit}
	s.mu.Unlock()

	gotCol, fromMem, gotCommit, err := s.writeNow(pos)
	if err != nil || !fromMem || gotCol == nil || gotCommit != nil {
		t.Fatalf("writeNow = (col=%v, fromMem=%v, commit=%v, err=%v), want (non-nil, true, nil, nil)", gotCol, fromMem, gotCommit, err)
	}
	if gotCol.InhabitedTime != 42 {
		t.Fatalf("returned column InhabitedTime = %d, want 42", gotCol.InhabitedTime)
	}
	if gotInhabited != 42 {
		t.Fatalf("merged column InhabitedTime = %d, want 42", gotInhabited)
	}
}

func TestWriteNowWithActiveCommitErrorFailsPending(t *testing.T) {
	w := Config{Provider: NopProvider{}, Generator: NopGenerator{}, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	s := newChunkSaver(w)
	t.Cleanup(func() { _ = s.close() })

	pos := ChunkPos{7, 8}
	col := &chunk.Column{Chunk: chunk.New(w.conf.Blocks, w.Range())}
	boom := errors.New("commit ended")
	commit := &stubCommit{storeFn: func(ChunkPos, *chunk.Column) error { return boom }}

	s.mu.Lock()
	s.waiting[pos] = &pendingColumn{pos: pos, col: col, saved: 1, blocksSaved: 1, commit: commit}
	s.mu.Unlock()

	_, fromMem, gotCommit, err := s.writeNow(pos)
	if !errors.Is(err, boom) || fromMem || gotCommit != nil {
		t.Fatalf("writeNow = (fromMem=%v, commit=%v, err=%v), want (false, nil, %v)", fromMem, gotCommit, err, boom)
	}
	s.mu.Lock()
	f, failed := s.failed[pos]
	s.mu.Unlock()
	if !failed || f.commit != nil {
		t.Fatalf("expected failed entry with nil commit, got failed=%v commit=%v", failed, f.commit)
	}
}

func TestCheckpointCommittedFlushesSaverFirst(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	commit := &stubCommit{storeFn: func(ChunkPos, *chunk.Column) error {
		close(started)
		<-release
		return errors.New("discarded")
	}}
	w := Config{Provider: NopProvider{}, Generator: NopGenerator{}, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	pos := ChunkPos{1, 2}
	col := &chunk.Column{Chunk: chunk.New(w.conf.Blocks, w.Range())}
	w.saver.store(pos, col, 1, commit)
	<-started

	done := make(chan struct{})
	cp := &Checkpoint{w: w, commit: commit}
	go func() {
		cp.Committed(errors.New("aborted"))
		close(done)
	}()

	select {
	case <-done:
		t.Fatal("Checkpoint.Committed returned before in-flight saver write finished")
	default:
	}
	close(release)
	<-done

	w.saver.mu.Lock()
	_, stillInCommit := w.saver.inCommit[pos]
	_, isFailed := w.saver.failed[pos]
	w.saver.mu.Unlock()
	if stillInCommit || !isFailed {
		t.Fatalf("after Committed(err): inCommit=%v failed=%v, want (false, true)", stillInCommit, isFailed)
	}
}

func TestFillRIDPOIIndex(t *testing.T) {
	w := Config{Provider: NopProvider{}, Generator: NopGenerator{}, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	stoneRID, stoneOK := w.conf.Blocks.StateToRuntimeID("minecraft:stone", nil)
	if !stoneOK {
		t.Fatal("minecraft:stone not registered")
	}
	var bellRID uint32
	bellOK := false
	for rid, b := range w.conf.Blocks.Blocks() {
		name, _ := b.EncodeBlock()
		if name == "minecraft:bell" {
			bellRID, bellOK = uint32(rid), true
			break
		}
	}
	if !bellOK {
		t.Fatal("minecraft:bell not registered")
	}

	cp := ChunkPos{0, 0}
	inBox := cube.Pos{1, 10, 1}
	outBox := cube.Pos{5, 10, 5}
	owner := uuid.New()
	<-w.Exec(func(tx *Tx) {
		_ = tx.chunk(cp)
		w.pois = map[ChunkPos]map[cube.Pos]POI{
			cp: {
				inBox:  {Kind: Meeting, Type: "minecraft:bell", Owners: []uuid.UUID{owner}, Owner: owner, HasOwner: true, Capacity: 32},
				outBox: {Kind: Meeting, Type: "minecraft:bell", Owners: []uuid.UUID{owner}, Owner: owner, HasOwner: true, Capacity: 32},
			},
		}
		w.savedPOIs = map[ChunkPos]map[cube.Pos]POI{
			cp: {
				inBox:  {Kind: Meeting, Type: "minecraft:bell"},
				outBox: {Kind: Meeting, Type: "minecraft:bell"},
			},
		}
		// 1. Filling with stone (non-POI) deletes only inBox entries in w.pois and w.savedPOIs.
		tx.FillRID(inBox, inBox, stoneRID)
		if _, ok := w.pois[cp][inBox]; ok {
			t.Errorf("inBox POI was not removed by FillRID(stone)")
		}
		if _, ok := w.savedPOIs[cp][inBox]; ok {
			t.Errorf("inBox savedPOI was not removed by FillRID(stone)")
		}
		if _, ok := w.pois[cp][outBox]; !ok {
			t.Errorf("outBox POI was wrongly removed by FillRID(stone)")
		}
		if _, ok := w.savedPOIs[cp][outBox]; !ok {
			t.Errorf("outBox savedPOI was wrongly removed by FillRID(stone)")
		}
		// 2. Filling with a POI block indexes the chunk and preserves owners of matching POIs.
		tx.FillRID(inBox, inBox, bellRID)
		gotPOI, ok := w.pois[cp][inBox]
		if !ok || gotPOI.Type != "minecraft:bell" {
			t.Errorf("inBox POI after FillRID(bell) = (%+v, %v), want minecraft:bell", gotPOI, ok)
		}
		// Re-seed owner and fill a neighboring block with bell; owner at inBox must be preserved.
		gotPOI.Owners = []uuid.UUID{owner}
		gotPOI.Owner = owner
		gotPOI.HasOwner = true
		w.pois[cp][inBox] = gotPOI
		tx.FillRID(cube.Pos{2, 10, 1}, cube.Pos{2, 10, 1}, bellRID)
		if preserved, ok := w.pois[cp][inBox]; !ok || preserved.Owner != owner {
			t.Errorf("inBox POI owner after FillRID(bell) = (%+v, %v), want owner %v", preserved, ok, owner)
		}
	})
}

func TestForPOIsInChunksLargeRangeAndClamp(t *testing.T) {
	minCX, maxCX := chunkRange(0, math.MaxInt)
	if minCX != math.MinInt32 || maxCX != math.MaxInt32 {
		t.Fatalf("chunkRange(0, MaxInt) = (%d, %d), want (%d, %d)", minCX, maxCX, math.MinInt32, math.MaxInt32)
	}
	minCX, maxCX = chunkRange(100, math.MaxInt32)
	if minCX > maxCX {
		t.Fatalf("chunkRange wraparound: minCX=%d > maxCX=%d", minCX, maxCX)
	}

	w := Config{Provider: NopProvider{}, Generator: NopGenerator{}, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	target := cube.Pos{16, 64, 16}
	outside := cube.Pos{5000, 64, 5000}
	w.pois = map[ChunkPos]map[cube.Pos]POI{
		{1, 1}:     {target: {Type: "minecraft:home"}},
		{312, 312}: {outside: {Type: "minecraft:home"}},
	}
	var seen []cube.Pos
	w.forPOIsInChunks(-100, -100, 100, 100, true, func(pos cube.Pos, _ POI) bool {
		seen = append(seen, pos)
		return true
	})
	if len(seen) != 1 || seen[0] != target {
		t.Fatalf("forPOIsInChunks saw %v, want [%v]", seen, target)
	}
}
