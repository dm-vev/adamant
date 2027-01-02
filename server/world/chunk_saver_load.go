package world

import "github.com/dm-vev/adamant/server/world/chunk"

// finishLoad releases the position only once any failed write or staged
// column has been put back. Flush, close and the next writer wait for it.
func (s *chunkSaver) finishLoad(pos ChunkPos) {
	s.mu.Lock()
	delete(s.inFlight, pos)
	s.cond.Broadcast()
	s.mu.Unlock()
}

// writeNow returns a full pending/failed column directly in memory when
// available. Writes into a commit and actor-only saves have to land first.
// It returns the uncommitted commit holding the last write of pos.
func (s *chunkSaver) writeNow(pos ChunkPos) (*chunk.Column, bool, Commit, error) {
	s.mu.Lock()
	for s.inFlight[pos] {
		s.cond.Wait()
	}
	if s.closing {
		s.mu.Unlock()
		return nil, false, nil, ErrWorldClosed
	}
	p := s.waiting[pos]
	if _, failed := s.failed[pos]; p == nil && !failed && (!s.busy || s.writing != pos) {
		commit := s.inCommit[pos]
		s.mu.Unlock()
		return nil, false, commit, nil
	}

	// Reserve the position before taking the write or waiting for the
	// worker. Otherwise flush can see an empty queue between the two.
	s.inFlight[pos] = true
	defer s.finishLoad(pos)
	var now pendingColumn
	if p != nil {
		delete(s.waiting, pos)
		now = *p
		p.col, p.enc, p.actors = nil, nil, nil
	}
	for s.busy && s.writing == pos {
		s.cond.Wait()
	}
	if f, failed := s.failed[pos]; failed {
		delete(s.failed, pos)
		switch {
		case now.empty():
			now = f
		case f.hasBlocks() && !now.hasBlocks():
			f.actors, f.saved, f.commit = now.col, now.saved, now.commit
			now = f
		}
	}
	commit := s.inCommit[pos]
	s.mu.Unlock()
	if now.empty() {
		return nil, false, commit, nil
	}
	return s.loadPending(now)
}

// loadPending runs outside mu with the position reserved by writeNow.
func (s *chunkSaver) loadPending(p pendingColumn) (*chunk.Column, bool, Commit, error) {
	if p.commit != nil || !p.hasBlocks() {
		if _, err := s.write(p); err != nil {
			s.failLoad(p)
			return nil, false, nil, err
		}
	}
	if p.hasBlocks() {
		col, err := s.materializePending(p)
		if err != nil {
			s.failLoad(p)
		} else if p.commit != nil && p.enc == nil {
			// The commit still owns the original blocks.
			col = cloneCommittedColumn(col)
		}
		return col, true, nil, err
	}

	s.mu.Lock()
	commit := s.inCommit[p.pos]
	// A commit may have failed just as its actor write finished. Take
	// back the failed column before reading through the provider.
	f, failed := s.failed[p.pos]
	if p.commit != nil && commit == nil && failed {
		delete(s.failed, p.pos)
		s.mu.Unlock()
		f.commit = nil
		return s.loadPending(f)
	}
	s.mu.Unlock()
	return nil, false, commit, nil
}

func (s *chunkSaver) failLoad(p pendingColumn) {
	s.mu.Lock()
	p.commit = nil
	s.failLocked(p)
	s.mu.Unlock()
}

func (s *chunkSaver) materializePending(p pendingColumn) (*chunk.Column, error) {
	col := p.col
	if p.enc != nil {
		var err error
		if col, err = p.enc.decode(s.w.conf.Blocks, s.w.Range()); err != nil {
			return nil, err
		}
	}
	if a := p.actors; a != nil {
		merged := *col
		merged.Entities, merged.BlockEntities, merged.ScheduledTicks, merged.InhabitedTime, merged.Components = a.Entities, a.BlockEntities, a.ScheduledTicks, a.InhabitedTime, a.Components
		col = &merged
	}
	return col, nil
}

// materializeFailed returns an independent copy of a failed full-block save
// for pos while leaving the failed entry queued for retry on the next save.
func (s *chunkSaver) materializeFailed(pos ChunkPos) (*chunk.Column, bool, error) {
	s.mu.Lock()
	f, ok := s.failed[pos]
	s.mu.Unlock()
	if !ok || !f.hasBlocks() {
		return nil, false, nil
	}
	col, err := s.materializePending(f)
	if err != nil {
		return nil, true, err
	}
	if f.enc == nil && col != nil {
		col = cloneCommittedColumn(col)
	}
	return col, true, nil
}
