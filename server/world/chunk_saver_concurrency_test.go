package world

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/dm-vev/adamant/internal/faultcheck"
	"github.com/dm-vev/adamant/server/world/chunk"
)

func TestSaverCloseWaitsForSynchronousFailure(t *testing.T) {
	w := faultTestWorld(t, newFaultRecorder(), nil, Config{})
	synctest.Test(t, func(t *testing.T) {
		s := newChunkSaver(w)
		pos := ChunkPos{2, 3}
		release := make(chan struct{})
		boom := errors.New("commit ended")
		commit := &stubCommit{storeFn: func(ChunkPos, *chunk.Column) error {
			<-release
			return boom
		}}
		s.mu.Lock()
		s.waiting[pos] = &pendingColumn{pos: pos, col: &chunk.Column{}, saved: 1, commit: commit}
		s.mu.Unlock()
		go func() {
			if _, _, _, err := s.writeNow(pos); !errors.Is(err, boom) {
				t.Errorf("writeNow error = %v, want %v", err, boom)
			}
		}()
		synctest.Wait()
		if s.idle(pos) {
			t.Error("position became available for prefetch during a synchronous write")
		}
		done := make(chan error, 2)
		for range 2 {
			go func() { done <- s.close() }()
		}
		synctest.Wait()
		if len(done) != 0 {
			t.Error("close returned before the write completed")
		}
		close(release)
		for range 2 {
			if <-done == nil {
				t.Error("close missed the synchronous write failure")
			}
		}
	})
}

func TestSaverClosedDoesNotQueueMoreWork(t *testing.T) {
	w := faultTestWorld(t, newFaultRecorder(), nil, Config{})
	s := newChunkSaver(w)
	pos := ChunkPos{3, 4}
	col := &chunk.Column{Chunk: chunk.New(w.conf.Blocks, w.Range())}
	s.stage(pos, col, 1)
	if err := s.close(); err != nil {
		t.Fatal(err)
	}
	s.store(pos, col, 2, nil)
	s.stage(pos, col, 3)
	s.restore(pendingColumn{pos: ChunkPos{}, col: col, saved: 1})
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.queue) != 0 || len(s.waiting) != 0 || len(s.staged) != 0 {
		t.Fatalf("work stranded after close: queue=%d waiting=%d staged=%d", len(s.queue), len(s.waiting), len(s.staged))
	}
}

type blockedEncodeRegistry struct {
	chunk.BlockRegistry
	release chan struct{}
}

func (b *blockedEncodeRegistry) BlockCount() int {
	<-b.release
	return b.BlockRegistry.BlockCount()
}

func TestSaverFlushWaitsForEncodingAndCountsOnlyLatestStage(t *testing.T) {
	w := faultTestWorld(t, newFaultRecorder(), nil, Config{})
	synctest.Test(t, func(t *testing.T) {
		s := newChunkSaver(w)
		defer s.close()
		br := &blockedEncodeRegistry{w.conf.Blocks, make(chan struct{})}
		pos := ChunkPos{2, 3}
		s.stage(pos, &chunk.Column{Chunk: chunk.New(br, w.Range())}, 1)
		synctest.Wait()
		flushed := make(chan struct{})
		go func() {
			s.flush()
			close(flushed)
		}()
		synctest.Wait()
		select {
		case <-flushed:
			t.Error("flush returned with an encoding still in progress")
		default:
		}
		s.stage(pos, &chunk.Column{Chunk: chunk.New(w.conf.Blocks, w.Range()), InhabitedTime: 42}, 2)
		close(br.release)
		<-flushed
		synctest.Wait()
		got, ok, _, err := s.takeStaged(pos)
		if err != nil || !ok || got == nil || got.InhabitedTime != 42 {
			t.Fatalf("latest stage = %v, found=%v, err=%v", got, ok, err)
		}
		if s.stagedBytes != 0 {
			t.Errorf("replaced stage left %d bytes charged to the staging limit", s.stagedBytes)
		}
	})
}

func TestSaverCoalescesQueuedColumnsInOrder(t *testing.T) {
	w := faultTestWorld(t, newFaultRecorder(), nil, Config{})
	synctest.Test(t, func(t *testing.T) {
		s := newChunkSaver(w)
		release := make(chan struct{})
		first, second := ChunkPos{1, 2}, ChunkPos{3, 4}
		var writes []uint64
		commit := &stubCommit{storeFn: func(pos ChunkPos, col *chunk.Column) error {
			if pos == (ChunkPos{}) {
				<-release
			}
			if col.Chunk == nil {
				t.Error("actor update lost the queued blocks")
			}
			writes = append(writes, col.InhabitedTime)
			return nil
		}}
		full := func(n uint64) *chunk.Column {
			return &chunk.Column{Chunk: chunk.New(w.conf.Blocks, w.Range()), InhabitedTime: n}
		}
		s.store(ChunkPos{}, full(1), 1, commit)
		synctest.Wait()
		s.store(first, full(2), 2, commit)
		s.store(second, full(3), 3, commit)
		s.store(first, &chunk.Column{InhabitedTime: 4}, 4, nil)
		s.store(second, &chunk.Column{InhabitedTime: 5}, 5, nil)
		s.store(second, full(6), 6, nil)
		close(release)
		if err := s.close(); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(writes, []uint64{1, 4, 6}) {
			t.Fatalf("commit received %v, want [1 4 6]", writes)
		}
	})
}

func TestSaverFailedCommitRetainsLatestActors(t *testing.T) {
	w := faultTestWorld(t, newFaultRecorder(), nil, Config{})
	s := newChunkSaver(w)
	defer s.close()
	pos := ChunkPos{2, 3}
	commit := &stubCommit{}
	s.store(pos, &chunk.Column{Chunk: chunk.New(w.conf.Blocks, w.Range()), InhabitedTime: 1}, 1, commit)
	s.flush()
	s.store(pos, &chunk.Column{InhabitedTime: 2}, 2, commit)
	s.flush()
	s.committed(commit, errors.New("discarded"))
	failed := s.takeFailed()[pos]
	if failed.saved != 2 || failed.blocksSaved != 1 {
		t.Errorf("failed save numbers = (%d, %d), want (2, 1)", failed.saved, failed.blocksSaved)
	}
	s.restore(failed)
	col, ok, _, err := s.takeStaged(pos)
	if err != nil || !ok || col == nil || col.Chunk == nil || col.InhabitedTime != 2 {
		t.Fatalf("restored column = %v, found=%v, err=%v, want blocks with latest actors", col, ok, err)
	}
}

func TestSaverPanicRetryRequiresConsecutivePanics(t *testing.T) {
	w := faultTestWorld(t, newFaultRecorder(), nil, Config{})
	s := newChunkSaver(w)
	defer s.close()
	pos := ChunkPos{2, 3}
	attempt := 0
	commit := &stubCommit{storeFn: func(ChunkPos, *chunk.Column) error {
		attempt++
		if attempt == 2 {
			return errors.New("temporary write failure")
		}
		panic(faultcheck.Expected{Why: "store"})
	}}
	for i := uint64(1); i <= 4; i++ {
		s.store(pos, &chunk.Column{}, i, commit)
		s.flush()
		if _, failed := s.takeFailed()[pos]; failed != (i < 4) {
			t.Errorf("attempt %d retained for retry = %v, want %v", i, failed, i < 4)
		}
	}
}

func TestSaverQueuedWriteCannotOvertakeSynchronousWrite(t *testing.T) {
	w := faultTestWorld(t, newFaultRecorder(), nil, Config{})
	synctest.Test(t, func(t *testing.T) {
		s := newChunkSaver(w)
		pos := ChunkPos{1, 1}
		release := make(chan struct{})
		writes := make(chan uint64, 2)
		commit := &stubCommit{storeFn: func(_ ChunkPos, col *chunk.Column) error {
			if col.InhabitedTime == 1 {
				<-release
			}
			writes <- col.InhabitedTime
			return nil
		}}
		s.mu.Lock()
		s.waiting[pos] = &pendingColumn{pos: pos, col: &chunk.Column{InhabitedTime: 1}, saved: 1, commit: commit}
		s.mu.Unlock()
		go func() {
			if _, _, _, err := s.writeNow(pos); err != nil {
				t.Error(err)
			}
		}()
		synctest.Wait()
		s.store(pos, &chunk.Column{InhabitedTime: 2}, 2, commit)
		synctest.Wait()
		if len(writes) != 0 {
			t.Error("the later write passed an active write of the same position")
		}
		close(release)
		if err := s.close(); err != nil {
			t.Fatal(err)
		}
		if a, b := <-writes, <-writes; a != 1 || b != 2 {
			t.Fatalf("writes landed in order %d, %d, want 1, 2", a, b)
		}
	})
}

type panicEncodeRegistry struct{ chunk.BlockRegistry }

func (*panicEncodeRegistry) BlockCount() int { panic(expectedPanic("encode")) }

func TestSaverEncoderPanicPreservesStackAndStage(t *testing.T) {
	var sink faultSink
	var wrote uint64
	provider := &stubCommit{storeFn: func(_ ChunkPos, c *chunk.Column) error {
		wrote = c.InhabitedTime
		return nil
	}}
	w := faultTestWorld(t, newFaultRecorder(), nil, Config{Provider: provider, Fault: sink.fault})
	s := newChunkSaver(w)
	defer s.close()
	pos := ChunkPos{1, 2}
	s.stage(pos, &chunk.Column{Chunk: chunk.New(&panicEncodeRegistry{w.conf.Blocks}, w.Range()), InhabitedTime: 17}, 1)
	s.flush()
	if _, ok, _, err := s.takeStaged(pos); !ok || err == nil {
		t.Fatalf("reload of panicking stage: found=%v, err=%v", ok, err)
	}
	faults := sink.all(FaultSave)
	if len(faults) != 2 {
		t.Fatalf("got %d faults, want both background and synchronous codec panics", len(faults))
	}
	for _, f := range faults {
		if f.Value != expectedPanic("encode") || !strings.Contains(string(f.Stack), "panicEncodeRegistry).BlockCount") {
			t.Errorf("lost the original %s panic or its stack", f.Type)
		}
	}
	if err := s.close(); err != nil || wrote != 17 {
		t.Fatalf("close after failed reload wrote %d, err=%v, want original column", wrote, err)
	}
}
