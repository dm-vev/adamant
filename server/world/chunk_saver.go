package world

import (
	"fmt"
	"slices"
	"sync"

	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/block/cube"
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
	// inFlight counts synchronous writes running in writeNow outside mu.
	inFlight int
	closed   bool
	done     chan struct{}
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

// stagedColumn is a column unloaded since the world was last captured: the
// column handed over by the unload until the saver encoded it, then its
// encoding. seq orders the staged columns, saved is the savedIn of the
// column.
type stagedColumn struct {
	pos    ChunkPos
	seq    uint64
	saved  uint64
	col    *chunk.Column
	enc    *encodedColumn
	queued bool
}

// encodedColumn is a column encoded as a provider stores it: its blocks and
// biomes with chunk.DiskEncoding, its entities and block entities as little
// endian NBT.
type encodedColumn struct {
	blocks         chunk.SerialisedData
	entities       []encodedEntity
	blockEntities  []encodedBlockEntity
	ticks          []chunk.SavedScheduledTick
	postProcessing [][]uint16
	inhabitedTime  uint64
	components     []byte
	size           int
}

type encodedEntity struct {
	id   int64
	data []byte
}

type encodedBlockEntity struct {
	pos  cube.Pos
	data []byte
}

// encodeColumn encodes col. It only reads col.
func encodeColumn(col *chunk.Column) (*encodedColumn, error) {
	enc := &encodedColumn{
		blocks:         chunk.Encode(col.Chunk, chunk.DiskEncoding),
		ticks:          slices.Clone(col.ScheduledTicks),
		postProcessing: clonePostProcessing(col.PostProcessing),
		inhabitedTime:  col.InhabitedTime,
	}
	for _, sub := range enc.blocks.SubChunks {
		enc.size += len(sub)
	}
	enc.size += len(enc.blocks.Biomes) + 64*len(enc.ticks)
	for _, e := range col.Entities {
		b, err := nbt.MarshalEncoding(e.Data, nbt.LittleEndian)
		if err != nil {
			return nil, fmt.Errorf("encode entity %d: %w", e.ID, err)
		}
		enc.entities = append(enc.entities, encodedEntity{id: e.ID, data: b})
		enc.size += len(b)
	}
	for _, be := range col.BlockEntities {
		b, err := nbt.MarshalEncoding(be.Data, nbt.LittleEndian)
		if err != nil {
			return nil, fmt.Errorf("encode block entity at %v: %w", be.Pos, err)
		}
		enc.blockEntities = append(enc.blockEntities, encodedBlockEntity{pos: be.Pos, data: b})
		enc.size += len(b)
	}
	if len(col.Components) > 0 {
		b, err := nbt.MarshalEncoding(col.Components, nbt.LittleEndian)
		if err != nil {
			return nil, fmt.Errorf("encode chunk ECS components: %w", err)
		}
		enc.components = b
		enc.size += len(b)
	}
	return enc, nil
}

// decode decodes the column encoded, as a provider reads back the column
// it stored.
func (enc *encodedColumn) decode(br BlockRegistry, r cube.Range) (*chunk.Column, error) {
	c, err := chunk.DiskDecode(br, enc.blocks, r)
	if err != nil {
		return nil, fmt.Errorf("decode chunk data: %w", err)
	}
	col := &chunk.Column{
		Chunk:          c,
		Entities:       make([]chunk.Entity, 0, len(enc.entities)),
		BlockEntities:  make([]chunk.BlockEntity, 0, len(enc.blockEntities)),
		ScheduledTicks: slices.Clone(enc.ticks),
		PostProcessing: clonePostProcessing(enc.postProcessing),
		InhabitedTime:  enc.inhabitedTime,
	}
	for _, e := range enc.entities {
		ent := chunk.Entity{ID: e.id, Data: make(map[string]any)}
		if err := nbt.UnmarshalEncoding(e.data, &ent.Data, nbt.LittleEndian); err != nil {
			return nil, fmt.Errorf("decode entity %d: %w", e.id, err)
		}
		col.Entities = append(col.Entities, ent)
	}
	for _, be := range enc.blockEntities {
		b := chunk.BlockEntity{Pos: be.pos, Data: make(map[string]any)}
		if err := nbt.UnmarshalEncoding(be.data, &b.Data, nbt.LittleEndian); err != nil {
			return nil, fmt.Errorf("decode block entity at %v: %w", be.pos, err)
		}
		col.BlockEntities = append(col.BlockEntities, b)
	}
	if len(enc.components) > 0 {
		comps := make(map[string]any)
		if err := nbt.UnmarshalEncoding(enc.components, &comps, nbt.LittleEndian); err != nil {
			return nil, fmt.Errorf("decode chunk ECS components: %w", err)
		}
		col.Components = comps
	}
	return col, nil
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
// write of blocks is kept rather than a later one of actors alone, so that
// the world goroutine saves the column whole. The caller holds mu.
func (s *chunkSaver) failLocked(p pendingColumn) {
	if w, again := s.waiting[p.pos]; again && (w.hasBlocks() || !p.hasBlocks()) {
		return
	}
	if f, ok := s.failed[p.pos]; ok && f.hasBlocks() && !p.hasBlocks() {
		return
	}
	s.failed[p.pos] = p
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
	if _, ok := s.staged[p.pos]; ok {
		return
	}
	s.stagedSeq++
	sc := &stagedColumn{pos: p.pos, seq: s.stagedSeq, saved: p.saved, col: p.col, enc: p.enc}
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
	if old, ok := s.staged[pos]; ok {
		if old.enc != nil {
			s.stagedBytes -= old.enc.size
		} else if s.encoding != old {
			s.stagedSeq++
			old.seq, old.saved, old.col = s.stagedSeq, saved, col
			if !old.queued {
				old.queued = true
				s.queue = append(s.queue, &pendingColumn{pos: pos, stage: old})
				s.cond.Broadcast()
			}
			return
		}
	}
	s.stagedSeq++
	sc := &stagedColumn{pos: pos, seq: s.stagedSeq, saved: saved, col: col, queued: true}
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
	for s.encoding != nil {
		s.cond.Wait()
	}
	staged := make([]*stagedColumn, 0, len(s.staged))
	for _, sc := range s.staged {
		staged = append(staged, sc)
	}
	slices.SortFunc(staged, func(a, b *stagedColumn) int { return compareSeq(a.seq, b.seq) })
	for _, sc := range staged {
		s.storeLocked(pendingColumn{pos: sc.pos, col: sc.col, enc: sc.enc, saved: sc.saved, blocksSaved: sc.saved, commit: commit})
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
	for s.encoding != nil && s.encoding.pos == pos {
		s.cond.Wait()
	}
	sc, ok := s.staged[pos]
	if ok {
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
	enc := sc.enc
	if enc == nil {
		var err error
		if enc, err = encodeColumn(sc.col); err != nil {
			s.restoreStaged(pos, sc)
			return nil, true, nil, fmt.Errorf("load staged column: %w", err)
		}
	}
	col, err := enc.decode(s.w.conf.Blocks, s.w.Range())
	if err != nil {
		s.restoreStaged(pos, sc)
		return nil, true, nil, fmt.Errorf("load staged column: %w", err)
	}
	return col, true, nil, nil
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

func (s *chunkSaver) writeNowCommit(pos ChunkPos, now, before pendingColumn) (*chunk.Column, bool, Commit, error) {
	target := now
	if !before.empty() {
		target = before
		target.actors = now.col
		target.saved = now.saved
		target.commit = now.commit
	}
	s.inFlight++
	s.mu.Unlock()
	_, err := s.write(target)
	s.mu.Lock()
	if err != nil {
		target.commit = nil
		s.failLocked(target)
		s.inFlight--
		s.cond.Broadcast()
		s.mu.Unlock()
		return nil, false, nil, err
	}
	if target.hasBlocks() {
		col, err := s.materializePending(target)
		if err == nil && target.enc == nil && col != nil {
			// Return an independent copy so the world cannot mutate the
			// column retained in s.committing while the commit is in flight.
			col = cloneCommittedColumn(col)
		}
		if err != nil {
			target.commit = nil
			s.failLocked(target)
		}
		s.inFlight--
		s.cond.Broadcast()
		s.mu.Unlock()
		return col, true, nil, err
	}
	commit := s.inCommit[pos]
	if commit == nil {
		if f, failed := s.failed[pos]; failed {
			delete(s.failed, pos)
			if f.hasBlocks() {
				col, err := s.materializePending(f)
				if err != nil {
					f.commit = nil
					s.failLocked(f)
				}
				s.inFlight--
				s.cond.Broadcast()
				s.mu.Unlock()
				return col, true, nil, err
			}
			f.commit = nil
			s.mu.Unlock()
			_, err := s.write(f)
			s.mu.Lock()
			if err != nil {
				s.failLocked(f)
			}
			commit = s.inCommit[pos]
			s.inFlight--
			s.cond.Broadcast()
			s.mu.Unlock()
			if err != nil {
				return nil, false, nil, err
			}
			return nil, false, commit, nil
		}
	}
	s.inFlight--
	s.cond.Broadcast()
	s.mu.Unlock()
	return nil, false, commit, nil
}

// writeNow returns a full pending/failed column directly in memory when
// available, avoiding data loss if the provider write fails. Otherwise it
// writes pending/failed actor-only saves, re-inserting them into failed on
// error. It returns the uncommitted commit holding the last write of pos.
func (s *chunkSaver) writeNow(pos ChunkPos) (*chunk.Column, bool, Commit, error) {
	s.mu.Lock()
	p, ok := s.waiting[pos]
	var now, before pendingColumn
	if ok {
		delete(s.waiting, pos)
		now = *p
		p.col, p.enc, p.actors = nil, nil, nil
	}
	// An older save of pos being written must land before this one.
	for s.busy && s.writing == pos {
		s.cond.Wait()
	}
	if f, failed := s.failed[pos]; failed {
		delete(s.failed, pos)
		switch {
		case !ok:
			now, ok = f, true
		case f.hasBlocks() && !now.hasBlocks():
			before = f
		}
	}
	if ok && now.commit != nil {
		return s.writeNowCommit(pos, now, before)
	}
	if ok && now.hasBlocks() {
		s.mu.Unlock()
		col, err := s.materializePending(now)
		if err != nil {
			s.mu.Lock()
			now.commit = nil
			s.failLocked(now)
			s.mu.Unlock()
			return nil, true, nil, err
		}
		return col, true, nil, nil
	}
	if !before.empty() && ok {
		s.mu.Unlock()
		merged := before
		merged.actors = now.col
		merged.saved = now.saved
		col, err := s.materializePending(merged)
		if err != nil {
			s.mu.Lock()
			merged.commit = nil
			s.failLocked(merged)
			s.mu.Unlock()
			return nil, true, nil, err
		}
		return col, true, nil, nil
	}
	if ok {
		s.inFlight++
		s.mu.Unlock()
		_, err := s.write(now)
		s.mu.Lock()
		if err != nil {
			now.commit = nil
			s.failLocked(now)
			s.inFlight--
			s.cond.Broadcast()
			s.mu.Unlock()
			return nil, false, nil, err
		}
		commit := s.inCommit[pos]
		s.inFlight--
		s.cond.Broadcast()
		s.mu.Unlock()
		return nil, false, commit, nil
	}
	commit := s.inCommit[pos]
	s.mu.Unlock()
	return nil, false, commit, nil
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
	if s.busy && s.writing == pos || s.encoding != nil && s.encoding.pos == pos {
		return false
	}
	return true
}

// saveAttempts is how many writes of a save in a row may panic before the
// saver drops it.
const saveAttempts = 2

// write writes the column of p through the provider, or into its commit,
// decoding it first if it is encoded. A panic of it, of decoding the column
// or of the provider, is reported as a fault of saving and returned as an
// error, so that the saver goes on with the next column and flush does not
// wait for it forever.
func (s *chunkSaver) write(p pendingColumn) (panicked bool, err error) {
	defer func() {
		if r := recover(); r != nil {
			f := newFault(FaultSave, r)
			f.Type, f.Pos = "chunk writer", cube.Pos{int(p.pos[0]) << 4, 0, int(p.pos[1]) << 4}
			s.w.reportFault(f, quarantineKey{})
			panicked, err = true, fmt.Errorf("save chunk: panic: %v", r)
		}
	}()
	col := p.col
	if p.enc == nil && col.Chunk != nil {
		// The saver owns the blocks it writes: a copy of the blocks of a
		// column loaded, or those of a column unloaded.
		col.Chunk.Compact()
	}
	if p.enc != nil {
		var decodeErr error
		if col, decodeErr = p.enc.decode(s.w.conf.Blocks, s.w.Range()); decodeErr != nil {
			s.w.saveLog.Error("save chunk: "+decodeErr.Error(), "X", p.pos[0], "Z", p.pos[1])
			return false, decodeErr
		}
	}
	if a := p.actors; a != nil {
		merged := *col
		merged.Entities, merged.BlockEntities, merged.ScheduledTicks, merged.InhabitedTime, merged.Components = a.Entities, a.BlockEntities, a.ScheduledTicks, a.InhabitedTime, a.Components
		col = &merged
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

// takeFailed returns the saves that failed to write and were not saved
// again since, and forgets them.
func (s *chunkSaver) takeFailed() map[ChunkPos]pendingColumn {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.failed) == 0 {
		return nil
	}
	failed := s.failed
	s.failed = make(map[ChunkPos]pendingColumn)
	return failed
}

// flush waits until every column saved so far was written.
func (s *chunkSaver) flush() {
	s.mu.Lock()
	for len(s.queue)-s.queueHead != 0 || s.busy || s.inFlight != 0 {
		s.cond.Wait()
	}
	s.mu.Unlock()
}

// close writes the columns still waiting or staged and stops the saver.
func (s *chunkSaver) close() error {
	s.commitStaged(nil)
	s.mu.Lock()
	s.closed = true
	s.cond.Broadcast()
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
		} else if err == nil {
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

// encodeStaged encodes sc, the column s.encoding names. A column that
// fails to encode or panics stays staged as it is, to be written as it is.
func (s *chunkSaver) encodeStaged(sc *stagedColumn) {
	var (
		enc      *encodedColumn
		err      error
		panicked any
	)
	func() {
		defer func() {
			if r := recover(); r != nil {
				panicked = r
			}
		}()
		if sc.col != nil && sc.col.Chunk != nil {
			sc.col.Chunk.Compact()
		}
		enc, err = encodeColumn(sc.col)
	}()
	if panicked != nil {
		f := newFault(FaultSave, panicked)
		f.Type, f.Pos = "chunk encoder", cube.Pos{int(sc.pos[0]) << 4, 0, int(sc.pos[1]) << 4}
		s.w.reportFault(f, quarantineKey{})
	} else if err != nil {
		s.w.saveLog.Error("stage chunk: "+err.Error(), "X", sc.pos[0], "Z", sc.pos[1])
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.encoding = nil
	s.cond.Broadcast()
	if panicked != nil || err != nil {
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
