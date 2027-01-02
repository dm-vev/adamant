package world

import (
	"fmt"
	"slices"

	"github.com/dm-vev/adamant/server/world/chunk"
)

// stagedColumn is a column unloaded since the world was last captured: the
// column handed over by the unload until the saver encoded it, then its
// encoding. seq orders the staged columns, saved is the savedIn of the
// column.
type stagedColumn struct {
	pos         ChunkPos
	seq         uint64
	saved       uint64
	blocksSaved uint64
	col         *chunk.Column
	enc         *encodedColumn
	actors      *chunk.Column // later actor-only save retained across a failed write
	queued      bool
}

// restore stages again the save p of a column unloaded, which failed to
// write, for the next capture to write, unless the column was staged again
// since.
//
// A save of actors alone is not staged: its column was saved whole as it
// unloaded, after it.
func (s *chunkSaver) restore(p pendingColumn) {
	if !p.hasBlocks() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.staged[p.pos]; s.closing || ok {
		return
	}
	s.stagedSeq++
	sc := &stagedColumn{pos: p.pos, seq: s.stagedSeq, saved: p.saved, blocksSaved: p.blocksSaved, col: p.col, enc: p.enc, actors: p.actors}
	if sc.enc != nil {
		s.stagedBytes += sc.enc.size
	}
	s.staged[p.pos] = sc
	if sc.enc == nil {
		sc.queued = true
		s.queue = append(s.queue, &pendingColumn{pos: p.pos, stage: sc})
		s.cond.Broadcast()
	}
}

// stage stages col, the column at pos as it unloaded, the save numbered
// saved, until the world is next captured. The saver owns col from then.
func (s *chunkSaver) stage(pos ChunkPos, col *chunk.Column, saved uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return
	}
	if old, ok := s.staged[pos]; ok {
		if old.enc != nil {
			s.stagedBytes -= old.enc.size
		} else if s.encoding != old {
			s.stagedSeq++
			old.seq, old.saved, old.blocksSaved = s.stagedSeq, saved, saved
			old.col, old.actors = col, nil
			if !old.queued {
				old.queued = true
				s.queue = append(s.queue, &pendingColumn{pos: pos, stage: old})
				s.cond.Broadcast()
			}
			return
		}
	}
	s.stagedSeq++
	sc := &stagedColumn{pos: pos, seq: s.stagedSeq, saved: saved, blocksSaved: saved, col: col, queued: true}
	s.staged[pos] = sc
	s.queue = append(s.queue, &pendingColumn{pos: pos, stage: sc})
	s.cond.Broadcast()
}

// commitStaged queues the columns staged to be written, into commit if not
// nil, in the order they were staged, before any column saved after: the
// world calls it when it is captured, so that the columns unloaded since
// the last capture are written with this one. It waits for a staged column
// being encoded.
func (s *chunkSaver) commitStaged(commit Commit) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return 0
	}
	return s.commitStagedLocked(commit)
}

func (s *chunkSaver) commitStagedLocked(commit Commit) int {
	for s.encoding != nil {
		s.cond.Wait()
	}
	staged := make([]*stagedColumn, 0, len(s.staged))
	for _, sc := range s.staged {
		staged = append(staged, sc)
	}
	slices.SortFunc(staged, func(a, b *stagedColumn) int { return compareSeq(a.seq, b.seq) })
	for _, sc := range staged {
		s.storeLocked(pendingColumn{pos: sc.pos, col: sc.col, enc: sc.enc, actors: sc.actors, saved: sc.saved, blocksSaved: sc.blocksSaved, commit: commit})
	}
	clear(s.staged)
	s.stagedBytes, s.full = 0, false
	return len(staged)
}

func compareSeq(a, b uint64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// takeStaged takes the staged column of pos out of staging, decoded as the
// provider would read it back, for the world goroutine loading pos again.
// It reports false if pos has no column staged: a write of pos still
// waiting, or the last that failed, is then written first, for the world
// to read the column back from the Provider returned: the commit that holds
// it, if a commit not yet committed does, or nil for the world's provider.
func (s *chunkSaver) takeStaged(pos ChunkPos) (*chunk.Column, bool, Provider, error) {
	s.mu.Lock()
	// The saver encodes a staged column it owns: it lands first.
	for s.inFlight[pos] || s.encoding != nil && s.encoding.pos == pos {
		s.cond.Wait()
	}
	if s.closing {
		s.mu.Unlock()
		return nil, false, nil, ErrWorldClosed
	}
	sc, ok := s.staged[pos]
	if ok {
		s.inFlight[pos] = true
		delete(s.staged, pos)
		if sc.enc != nil {
			s.stagedBytes -= sc.enc.size
		}
	}
	s.mu.Unlock()
	if !ok {
		col, fromMemory, c, err := s.writeNow(pos)
		if fromMemory || err != nil {
			return col, fromMemory, nil, err
		}
		var from Provider
		if c != nil {
			from = c
		}
		return nil, false, from, nil
	}
	defer s.finishLoad(pos)
	col, err := s.loadStaged(sc)
	if err != nil {
		s.restoreStaged(pos, sc)
		return nil, true, nil, fmt.Errorf("load staged column: %w", err)
	}
	return col, true, nil, nil
}

// A reload can take a staged column before the worker has encoded it.
// Return codec panics as errors so takeStaged can restore the original.
func (s *chunkSaver) loadStaged(sc *stagedColumn) (col *chunk.Column, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = s.savePanic(sc.pos, "staged chunk loader", r)
		}
	}()
	enc := sc.enc
	if enc == nil {
		if enc, err = encodeColumn(sc.col); err != nil {
			return nil, err
		}
	}
	return s.materializePending(pendingColumn{enc: enc, actors: sc.actors})
}

func (s *chunkSaver) restoreStaged(pos ChunkPos, sc *stagedColumn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, replaced := s.staged[pos]; !replaced {
		s.staged[pos] = sc
		if sc.enc != nil {
			s.stagedBytes += sc.enc.size
		}
		s.cond.Broadcast()
	}
}

// encodeStaged encodes sc, the column s.encoding names. A column that
// fails to encode or panics stays staged as it is, to be written as it is.
func (s *chunkSaver) encodeStaged(sc *stagedColumn) {
	var enc *encodedColumn
	func() {
		defer func() {
			if r := recover(); r != nil {
				_ = s.savePanic(sc.pos, "chunk encoder", r)
			}
		}()
		if sc.col != nil && sc.col.Chunk != nil {
			sc.col.Chunk.Compact()
		}
		var err error
		if enc, err = encodeColumn(sc.col); err != nil {
			s.w.saveLog.Error("stage chunk: "+err.Error(), "X", sc.pos[0], "Z", sc.pos[1])
		}
	}()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.encoding = nil
	s.cond.Broadcast()
	if enc == nil || s.staged[sc.pos] != sc {
		return
	}
	sc.enc, sc.col = enc, nil
	s.stagedBytes += enc.size
	if limit := s.w.conf.StagingLimit; limit > 0 && s.stagedBytes > limit && !s.full {
		s.full = true
		go s.w.stagingFull(s.stagedBytes)
	}
}

// DefaultStagingLimit is the StagingLimit of a Config that sets none: 256
// MiB of encoded columns, some 16,000 terrain columns.
const DefaultStagingLimit = 256 << 20

// stagingFull handles the columns staged exceeding the StagingLimit, with
// the bytes they take: Config.StagingFull is called, or else the world
// saves itself. It runs on a goroutine of its own.
func (w *World) stagingFull(bytes int) {
	defer func() {
		if r := recover(); r != nil {
			f := newFault(FaultSave, r)
			f.Type = "staging full"
			w.reportFault(f, quarantineKey{})
		}
	}()
	if f := w.conf.StagingFull; f != nil {
		f(w, bytes)
		return
	}
	if w.closed.Load() {
		return
	}
	w.saveLog.Warn("Saving the world early: the chunks unloaded since it was saved exceed the staging limit.", "bytes", bytes, "limit", w.conf.StagingLimit)
	w.Save()
}
