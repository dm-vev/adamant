package world

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/world/chunk"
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
func (c *stubCommit) StoreColumnActors(pos ChunkPos, dim Dimension, col *chunk.Column) error {
	return c.StoreColumn(pos, dim, col)
}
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

func TestFlushWaitsForWriteNowInFlight(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	commit := &stubCommit{storeFn: func(ChunkPos, *chunk.Column) error {
		close(started)
		<-release
		return nil
	}}
	w := Config{Provider: NopProvider{}, Generator: NopGenerator{}, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	s := newChunkSaver(w)
	t.Cleanup(func() { _ = s.close() })

	pos := ChunkPos{2, 3}
	s.mu.Lock()
	s.waiting[pos] = &pendingColumn{pos: pos, col: &chunk.Column{InhabitedTime: 7}, saved: 1, commit: commit}
	s.mu.Unlock()

	writeDone := make(chan struct{})
	go func() {
		_, _, _, _ = s.writeNow(pos)
		close(writeDone)
	}()
	<-started

	flushDone := make(chan struct{})
	go func() {
		s.flush()
		close(flushDone)
	}()

	select {
	case <-flushDone:
		t.Fatal("flush returned while writeNow still had an in-flight write")
	case <-time.After(25 * time.Millisecond):
	}
	close(release)
	<-writeDone
	select {
	case <-flushDone:
	case <-time.After(2 * time.Second):
		t.Fatal("flush did not return after writeNow completed")
	}
}

func TestWriteNowActorCommitFailureRestoredToFailed(t *testing.T) {
	w := Config{Provider: NopProvider{}, Generator: NopGenerator{}, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	s := newChunkSaver(w)
	t.Cleanup(func() { _ = s.close() })

	pos := ChunkPos{9, 10}
	full := &chunk.Column{Chunk: chunk.New(w.conf.Blocks, w.Range()), InhabitedTime: 99}
	for range 64 {
		committedDone := make(chan struct{})
		var commit *stubCommit
		commit = &stubCommit{storeFn: func(p ChunkPos, _ *chunk.Column) error {
			// Seed an existing entry in s.committing so a concurrent s.committed
			// failure moves the full column to s.failed while writeNow returns.
			s.mu.Lock()
			s.committing[commit] = append(s.committing[commit], pendingColumn{pos: p, col: full, saved: 1, blocksSaved: 1})
			s.mu.Unlock()
			go func() {
				defer close(committedDone)
				s.committed(commit, errors.New("aborted"))
			}()
			return nil
		}}
		s.mu.Lock()
		delete(s.inCommit, pos)
		delete(s.failed, pos)
		s.waiting[pos] = &pendingColumn{pos: pos, col: &chunk.Column{InhabitedTime: 10}, saved: 1, commit: commit}
		s.mu.Unlock()

		gotCol, fromMem, gotCommit, err := s.writeNow(pos)
		<-committedDone
		if err != nil {
			t.Fatalf("writeNow error: %v", err)
		}
		if fromMem {
			if gotCol == nil || gotCol.InhabitedTime != 99 || gotCommit != nil {
				t.Fatalf("recovered writeNow = (col=%v, commit=%v), want InhabitedTime=99, commit=nil", gotCol, gotCommit)
			}
			continue
		}
		if gotCommit != commit {
			t.Fatalf("writeNow returned (fromMem=false, commit=%v), want %v when not yet failed", gotCommit, commit)
		}
	}
}

func TestWriteNowCommitClonesPostProcessing(t *testing.T) {
	w := Config{Provider: NopProvider{}, Generator: NopGenerator{}, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	s := newChunkSaver(w)
	t.Cleanup(func() { _ = s.close() })

	pos := ChunkPos{7, 8}
	commit := &stubCommit{}
	src := &chunk.Column{
		Chunk:          chunk.New(w.conf.Blocks, w.Range()),
		PostProcessing: [][]uint16{{10, 20}},
	}
	s.mu.Lock()
	s.waiting[pos] = &pendingColumn{pos: pos, col: src, saved: 1, blocksSaved: 1, commit: commit}
	s.mu.Unlock()

	got, fromMem, gotCommit, err := s.writeNow(pos)
	if err != nil || !fromMem || gotCommit != nil || got == nil {
		t.Fatalf("writeNow = (col=%v, fromMem=%v, commit=%v, err=%v), want in-memory column", got, fromMem, gotCommit, err)
	}
	got.PostProcessing[0][0] = 999

	s.mu.Lock()
	entries := s.committing[commit]
	s.mu.Unlock()
	if len(entries) != 1 {
		t.Fatalf("committing entries = %d, want 1", len(entries))
	}
	if entries[0].col.PostProcessing[0][0] != 10 {
		t.Fatalf("committing PostProcessing mutated to %d, want 10", entries[0].col.PostProcessing[0][0])
	}
}
