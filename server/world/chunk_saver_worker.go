package world

import (
	"fmt"

	"github.com/dm-vev/adamant/server/block/cube"
)

// saveAttempts is how many writes of a save in a row may panic before the
// saver drops it.
const saveAttempts = 2

func (s *chunkSaver) savePanic(pos ChunkPos, operation string, r any) error {
	f := newFault(FaultSave, r)
	f.Type, f.Pos = operation, cube.Pos{int(pos[0]) << 4, 0, int(pos[1]) << 4}
	s.w.reportFault(f, quarantineKey{})
	return fmt.Errorf("save chunk: panic: %v", r)
}

// write writes the column of p through the provider, or into its commit,
// decoding it first if it is encoded. A panic of it, of decoding the column
// or of the provider, is reported as a fault of saving and returned as an
// error, so that the saver goes on with the next column and flush does not
// wait for it forever.
func (s *chunkSaver) write(p pendingColumn) (panicked bool, err error) {
	defer func() {
		if r := recover(); r != nil {
			panicked, err = true, s.savePanic(p.pos, "chunk writer", r)
		}
	}()
	if p.enc == nil && p.col.Chunk != nil {
		// Only compact blocks the saver owns.
		p.col.Chunk.Compact()
	}
	col, err := s.materializePending(p)
	if err != nil {
		s.w.saveLog.Error("save chunk: "+err.Error(), "X", p.pos[0], "Z", p.pos[1])
		return false, err
	}
	if p.commit == nil {
		return false, s.w.writeColumn(s.w.conf.Provider, p.pos, col)
	}
	err = s.w.writeColumn(p.commit, p.pos, col)
	if err == nil {
		s.mu.Lock()
		s.committing[p.commit] = append(s.committing[p.commit], pendingColumn{pos: p.pos, col: col, saved: p.saved, blocksSaved: p.blocksSaved})
		s.inCommit[p.pos] = p.commit
		s.mu.Unlock()
	}
	return false, err
}

func (s *chunkSaver) run() {
	defer close(s.done)
	for {
		s.mu.Lock()
		for len(s.queue)-s.queueHead == 0 && !s.closed {
			s.cond.Wait()
		}
		if len(s.queue)-s.queueHead == 0 {
			s.mu.Unlock()
			return
		}
		if head := s.queue[s.queueHead]; head.stage == nil && !head.empty() && s.inFlight[head.pos] {
			// A load took an older write of this position. Leave the
			// newer one in the queue so it can still coalesce.
			s.cond.Wait()
			s.mu.Unlock()
			continue
		}
		p := s.popQueueLocked()
		if sc := p.stage; sc != nil {
			sc.queued = false
			if s.staged[sc.pos] != sc || sc.enc != nil {
				// Taken back or committed already.
				s.cond.Broadcast()
				s.mu.Unlock()
				continue
			}
			s.encoding = sc
			s.mu.Unlock()
			s.encodeStaged(sc)
			continue
		}
		pending := *p
		pending.stage = nil
		if !pending.empty() {
			delete(s.waiting, p.pos)
			s.writing, s.busy = p.pos, true
		}
		s.cond.Broadcast()
		s.mu.Unlock()
		if pending.empty() {
			continue
		}
		panicked, err := s.write(pending)
		s.mu.Lock()
		dropped := false
		if panicked {
			s.panicked[p.pos]++
		} else {
			delete(s.panicked, p.pos)
		}
		if w, again := s.waiting[p.pos]; err != nil && (!again || pending.hasBlocks() && !w.hasBlocks()) {
			if dropped = s.panicked[p.pos] >= saveAttempts; dropped {
				delete(s.panicked, p.pos)
			} else {
				// Taken by the next save, which writes the column again.
				pending.commit = nil
				s.failLocked(pending)
			}
		}
		s.busy = false
		s.cond.Broadcast()
		s.mu.Unlock()
		if dropped {
			s.w.saveLog.Error("save chunk: dropped the save of the chunk, whose writes panicked twice in a row", "X", p.pos[0], "Z", p.pos[1])
		}
	}
}
