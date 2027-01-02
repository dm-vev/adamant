package world

import (
	"fmt"
	"sync"

	"github.com/dm-vev/adamant/server/world/chunk"
)

// chunkSaver writes saved columns through the provider on its own goroutine,
// in the order they were saved, as Java's chunk IO worker does, so a tick
// never waits for chunk encoding or the disk. A newer save of a position
// still waiting replaces the older one.
//
// The columns a world unloads are not written at once: they are staged
// until the world is next captured, so that the disk holds the column as it
// was at a capture and not as it was at an unload, which would pair it with
// players and other columns of another instant. The saver encodes a staged
// column on its goroutine, as the provider would, and keeps the bytes. The
// capture then writes the columns staged before the columns it captured
// (commitStaged), and a column loaded again takes its staged copy back
// (takeStaged). When the staged columns take more than the limit of the
// world, the saver asks for a capture at once.
type chunkSaver struct {
	w *World

	mu        sync.Mutex
	cond      sync.Cond
	queue     []*pendingColumn
	queueHead int
	// waiting holds the queued write of each position.
	waiting map[ChunkPos]*pendingColumn
	// staged holds the column of each position unloaded since the world
	// was last captured. stagedBytes is the size of those encoded, and
	// stagedSeq numbers them in the order staged. full is set once the
	// saver asked for a capture as the staged columns exceeded the limit,
	// until they are committed.
	staged      map[ChunkPos]*stagedColumn
	stagedBytes int
	stagedSeq   uint64
	full        bool
	// encoding is the staged column being encoded, if any.
	encoding *stagedColumn
	// failed holds the saves that failed to write and were not saved again
	// since, for the world goroutine to take with takeFailed.
	failed map[ChunkPos]pendingColumn
	// panicked counts, by position, the writes in a row that panicked: a
	// save whose write panicked is tried once more, then dropped.
	panicked map[ChunkPos]int
	// committing holds the writes made into each commit not yet
	// committed, and inCommit the commit holding the last write of each
	// position, read back through it until it is committed (committed).
	committing map[Commit][]pendingColumn
	inCommit   map[ChunkPos]Commit
	// writing is the position being written, valid while busy.
	writing ChunkPos
	busy    bool
	// inFlight reserves positions a synchronous load took from the queue
	// or staging. Later writes to those positions must not overtake it.
	inFlight map[ChunkPos]bool
	// closing stops admission. closed lets the worker exit once the last
	// load has finished and all remaining staged columns have been queued.
	closing bool
	closed  bool
	done    chan struct{}
}

// pendingColumn is a column waiting to be written, as a column or, if it
// was staged and encoded since, as its encoding. A column without a Chunk
// is the save of its actors alone (ActorStorer), which leaves the blocks the
// provider holds. actors, if not nil, are the actors of a later save of the
// column written with the blocks of col or enc, as a save of actors alone
// replacing a save waiting merges into it. A pendingColumn with none of
// these was taken by the world goroutine, which wrote it itself. saved is
// the savedIn of the column saved, and blocksSaved the save its blocks are
// of, 0 if it has none. commit, if not nil, is the commit of the checkpoint
// the column is written into, instead of the provider. A pendingColumn with
// stage set is no write but the encoding of that staged column.
type pendingColumn struct {
	pos         ChunkPos
	col         *chunk.Column
	enc         *encodedColumn
	actors      *chunk.Column
	saved       uint64
	blocksSaved uint64
	commit      Commit
	stage       *stagedColumn
}

// hasBlocks reports whether p writes the blocks of its column.
func (p *pendingColumn) hasBlocks() bool {
	return p.enc != nil || p.col != nil && p.col.Chunk != nil
}

// empty reports whether p holds no write: the world goroutine took it.
func (p *pendingColumn) empty() bool {
	return p.col == nil && p.enc == nil
}

func newChunkSaver(w *World) *chunkSaver {
	s := &chunkSaver{
		w:          w,
		waiting:    make(map[ChunkPos]*pendingColumn),
		staged:     make(map[ChunkPos]*stagedColumn),
		failed:     make(map[ChunkPos]pendingColumn),
		panicked:   make(map[ChunkPos]int),
		committing: make(map[Commit][]pendingColumn),
		inCommit:   make(map[ChunkPos]Commit),
		inFlight:   make(map[ChunkPos]bool),
		done:       make(chan struct{}),
	}
	s.cond.L = &s.mu
	go s.run()
	return s
}

// store queues col, the save numbered saved, to be written for pos, into
// commit if not nil. It replaces a save of pos that failed to write.
// A column without a Chunk is a save of its actors alone.
func (s *chunkSaver) store(pos ChunkPos, col *chunk.Column, saved uint64, commit Commit) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return
	}
	p := pendingColumn{pos: pos, col: col, saved: saved, commit: commit}
	if p.hasBlocks() {
		p.blocksSaved = saved
	}
	s.storeLocked(p)
}

// storeLocked queues the write of p, replacing a write of its position
// still waiting or that failed. A write of actors alone replacing one of
// blocks waiting merges into it, and leaves one that failed for the world
// goroutine to save again whole. A write into a commit replacing one
// waiting goes into that commit; a write into none replacing one into a
// commit goes into the commit too, which then holds a column newer than
// its checkpoint rather than none. The caller holds mu.
func (s *chunkSaver) storeLocked(p pendingColumn) {
	if f, ok := s.failed[p.pos]; ok && (p.hasBlocks() || !f.hasBlocks()) {
		delete(s.failed, p.pos)
	}
	if w, ok := s.waiting[p.pos]; ok {
		if !p.hasBlocks() && w.hasBlocks() {
			w.actors, w.saved = p.col, p.saved
		} else {
			w.col, w.enc, w.actors, w.saved, w.blocksSaved = p.col, p.enc, p.actors, p.saved, p.blocksSaved
		}
		if p.commit != nil {
			w.commit = p.commit
		}
		return
	}
	q := &pendingColumn{pos: p.pos, col: p.col, enc: p.enc, actors: p.actors, saved: p.saved, blocksSaved: p.blocksSaved, commit: p.commit}
	s.waiting[p.pos] = q
	s.queue = append(s.queue, q)
	s.cond.Broadcast()
}

// failLocked keeps p, whose write failed, for the world goroutine to save
// its column again (takeFailed), unless a write of its position waiting
// replaces it: one that writes blocks, or any if p wrote none. A failed
// write of blocks keeps the latest actors for reload and retry, even when
// the two writes failed together in one commit. The caller holds mu.
func (s *chunkSaver) failLocked(p pendingColumn) {
	if w, again := s.waiting[p.pos]; again && (w.hasBlocks() || !p.hasBlocks()) {
		return
	}
	if f, ok := s.failed[p.pos]; ok && f.hasBlocks() && !p.hasBlocks() {
		if p.saved > f.saved {
			f.actors, f.saved = p.col, p.saved
			s.failed[p.pos] = f
		}
		return
	}
	s.failed[p.pos] = p
}

// idle reports whether the saver holds nothing of the column at pos that the
// provider does not: no save of it waiting, being written or failed, no
// staged column, and no write in a commit not yet committed.
func (s *chunkSaver) idle(pos ChunkPos) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.waiting[pos]; ok {
		return false
	}
	if _, ok := s.staged[pos]; ok {
		return false
	}
	if _, ok := s.failed[pos]; ok {
		return false
	}
	if _, ok := s.inCommit[pos]; ok {
		return false
	}
	if s.inFlight[pos] || s.busy && s.writing == pos || s.encoding != nil && s.encoding.pos == pos {
		return false
	}
	return true
}

// takeFailed returns the saves that failed to write and were not saved
// again since, and forgets them.
func (s *chunkSaver) takeFailed() map[ChunkPos]pendingColumn {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing || len(s.failed) == 0 {
		return nil
	}
	failed := s.failed
	s.failed = make(map[ChunkPos]pendingColumn)
	return failed
}

// flush waits until every column saved so far was written.
func (s *chunkSaver) flush() {
	s.mu.Lock()
	for len(s.queue)-s.queueHead != 0 || s.busy || s.encoding != nil || len(s.inFlight) != 0 {
		s.cond.Wait()
	}
	s.mu.Unlock()
}

// close writes the columns still waiting or staged and stops the saver.
func (s *chunkSaver) close() error {
	s.mu.Lock()
	if !s.closing {
		s.closing = true
		// A load can put a failed column back into staging. Drain those
		// loads before transferring the final batch to the worker.
		for len(s.inFlight) != 0 {
			s.cond.Wait()
		}
		s.commitStagedLocked(nil)
		s.closed = true
		s.cond.Broadcast()
	}
	s.mu.Unlock()
	<-s.done
	s.mu.Lock()
	failed := len(s.failed)
	s.mu.Unlock()
	if failed > 0 {
		return fmt.Errorf("world: %d chunk save(s) failed", failed)
	}
	return nil
}

func (s *chunkSaver) popQueueLocked() *pendingColumn {
	p := s.queue[s.queueHead]
	s.queue[s.queueHead] = nil
	s.queueHead++
	if s.queueHead == len(s.queue) {
		s.queue = s.queue[:0]
		s.queueHead = 0
	} else if s.queueHead >= cap(s.queue)/2 {
		n := copy(s.queue, s.queue[s.queueHead:])
		clear(s.queue[n:])
		s.queue = s.queue[:n]
		s.queueHead = 0
	}
	return p
}
