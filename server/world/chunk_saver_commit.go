package world

import (
	"github.com/dm-vev/adamant/server/world/chunk"
)

func cloneCommittedColumn(col *chunk.Column) *chunk.Column {
	if col == nil {
		return nil
	}
	cloned := *col
	if col.Chunk != nil {
		cloned.Chunk = col.Chunk.Clone()
	}
	cloned.PostProcessing = clonePostProcessing(col.PostProcessing)
	return &cloned
}

// committingColumn returns a cloned copy of the latest full column recorded
// in s.committing[commit] for pos (with any later actor-only save overlaid),
// or a cloned actor-only column when only actor saves exist in the commit.
// It closes the window between a commit ending and committed() running.
func (s *chunkSaver) committingColumn(commit Commit, pos ChunkPos) (col *chunk.Column, actorsOnly *chunk.Column, found bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries := s.committing[commit]
	var (
		full   pendingColumn
		actors *chunk.Column
	)
	for i := len(entries) - 1; i >= 0; i-- {
		p := entries[i]
		if p.pos != pos {
			continue
		}
		if p.hasBlocks() {
			full = p
			found = true
			break
		}
		if actors == nil && p.col != nil {
			actors = p.col
		}
	}
	if !found {
		if actors != nil {
			return nil, cloneCommittedColumn(actors), false, nil
		}
		return nil, nil, false, nil
	}
	if actors != nil && full.actors == nil {
		full.actors = actors
	}
	col, err = s.materializePending(full)
	if err != nil {
		return nil, nil, true, err
	}
	return cloneCommittedColumn(col), nil, true, nil
}

// committed tells the saver that commit was committed, or failed to, with
// err: the columns written into it are then read back from the provider,
// and, if it failed, are failed saves, written again by the next capture.
func (s *chunkSaver) committed(commit Commit, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.committing[commit] {
		if s.inCommit[p.pos] == commit {
			delete(s.inCommit, p.pos)
		}
		if err != nil {
			s.failLocked(p)
		}
	}
	delete(s.committing, commit)
	s.cond.Broadcast()
}
