package world

import (
	"errors"
	"testing"

	"github.com/df-mc/goleveldb/leveldb"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world/chunk"
)

type failingCommit struct {
	stubCommit
	loadErr error
}

func (c *failingCommit) LoadColumn(ChunkPos, Dimension) (*chunk.Column, error) {
	return nil, c.loadErr
}

func TestReadColumnRetriesAfterCommitError(t *testing.T) {
	w := Config{Provider: NopProvider{}, Generator: NopGenerator{}, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	w.saver = newChunkSaver(w)
	t.Cleanup(func() { _ = w.saver.close() })

	pos := ChunkPos{11, 12}
	want := &chunk.Column{Chunk: chunk.New(w.conf.Blocks, w.Range()), InhabitedTime: 77}
	fc := &failingCommit{}
	fc.loadErr = errors.New("commit: committed or discarded already")

	// The staged column must remain readable before and after aborting the commit.
	w.saver.mu.Lock()
	w.saver.inCommit[pos] = fc
	w.saver.mu.Unlock()
	fc.loadErr = errors.New("ended")
	w.saver.mu.Lock()
	w.saver.committing[fc] = []pendingColumn{{pos: pos, col: want, saved: 1, blocksSaved: 1}}
	w.saver.mu.Unlock()

	origCol, staged, err := w.readColumn(pos)
	if err != nil || origCol == nil || !staged || origCol.InhabitedTime != 77 {
		t.Fatalf("expected recovery from s.committing while still inCommit, got col=%v staged=%v err=%v", origCol, staged, err)
	}
	w.saver.committed(fc, errors.New("aborted"))
	col, staged, err := w.readColumn(pos)
	if err != nil || !staged || col == nil || col.InhabitedTime != 77 {
		t.Fatalf("readColumn after commit abort = (col=%v, staged=%v, err=%v), want InhabitedTime=77", col, staged, err)
	}
}

func TestDropStaleBlockEntitiesOutOfBounds(t *testing.T) {
	w := Config{Provider: NopProvider{}, Generator: NopGenerator{}, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	pos := ChunkPos{2, 3}
	r := w.Range()
	raw := &chunk.Column{
		Chunk: chunk.New(w.conf.Blocks, r),
		BlockEntities: []chunk.BlockEntity{
			{Pos: cube.Pos{32, r.Min() - 1, 48}, Data: map[string]any{"id": "Chest"}},
			{Pos: cube.Pos{32, r.Max() + 1, 48}, Data: map[string]any{"id": "Chest"}},
			{Pos: cube.Pos{0, 64, 0}, Data: map[string]any{"id": "Chest"}},
		},
	}

	col := w.columnFrom(raw, pos, true)
	if !col.modified.Load() {
		t.Fatalf("expected column with out-of-bounds block entities to be marked modified")
	}
	if len(col.BlockEntities) != 0 {
		t.Fatalf("expected out-of-bounds block entities dropped, got %d", len(col.BlockEntities))
	}

	// Decoding also skips block entities outside the height range.
	w.decodeBlockEntities(col, raw.BlockEntities)
}

func TestReadColumnRecoversFromCommittingBeforeCommitted(t *testing.T) {
	w := Config{Provider: NopProvider{}, Generator: NopGenerator{}, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	w.saver = newChunkSaver(w)
	t.Cleanup(func() { _ = w.saver.close() })

	pos := ChunkPos{5, 6}
	ch := chunk.New(w.conf.Blocks, w.Range())
	want := &chunk.Column{
		Chunk:          ch,
		InhabitedTime:  42,
		PostProcessing: [][]uint16{{1, 2, 3}},
	}
	fc := &failingCommit{loadErr: errors.New("commit: committed or discarded already")}

	w.saver.mu.Lock()
	w.saver.inCommit[pos] = fc
	w.saver.committing[fc] = []pendingColumn{
		{pos: pos, col: want, saved: 1, blocksSaved: 1},
		{pos: pos, col: &chunk.Column{InhabitedTime: 84}, saved: 2},
	}
	w.saver.mu.Unlock()

	got, staged, err := w.readColumn(pos)
	if err != nil {
		t.Fatalf("readColumn error: %v", err)
	}
	if !staged || got == nil {
		t.Fatalf("readColumn = (col=%v, staged=%v), want non-nil staged column", got, staged)
	}
	if got.InhabitedTime != 84 {
		t.Fatalf("InhabitedTime = %d, want 84 from overlaid actor-only entry", got.InhabitedTime)
	}
	if len(got.PostProcessing) != 1 || got.PostProcessing[0][0] != 1 {
		t.Fatalf("PostProcessing = %v, want [[1 2 3]]", got.PostProcessing)
	}
	// Mutating the returned copy must not alias s.committing.
	got.PostProcessing[0][0] = 99
	if want.PostProcessing[0][0] != 1 {
		t.Fatalf("mutating recovered column PostProcessing aliased committing copy: got %d, want 1", want.PostProcessing[0][0])
	}
}

type actorOverlayTestProvider struct {
	NopProvider
	base *chunk.Column
	err  error
}

func (p *actorOverlayTestProvider) LoadColumn(ChunkPos, Dimension) (*chunk.Column, error) {
	if p.err != nil {
		return nil, p.err
	}
	if p.base == nil {
		return nil, leveldb.ErrNotFound
	}
	return p.base, nil
}

func TestReadColumnRecoversActorOnlyCommittingEntry(t *testing.T) {
	pos := ChunkPos{9, 10}

	t.Run("overlays_actors_onto_provider_base", func(t *testing.T) {
		prov := &actorOverlayTestProvider{}
		w := Config{Provider: prov, Generator: NopGenerator{}, Synchronous: true, RandomTickSpeed: -1}.New()
		t.Cleanup(func() { _ = w.Close() })
		w.saver = newChunkSaver(w)
		t.Cleanup(func() { _ = w.saver.close() })

		baseChunk := chunk.New(w.conf.Blocks, w.Range())
		prov.base = &chunk.Column{
			Chunk:          baseChunk,
			InhabitedTime:  10,
			PostProcessing: [][]uint16{{7}},
		}

		actorOnly := &chunk.Column{
			Entities:       []chunk.Entity{{Data: map[string]any{"identifier": "minecraft:pig"}}},
			BlockEntities:  []chunk.BlockEntity{{Pos: cube.Pos{1, 64, 1}, Data: map[string]any{"id": "Chest"}}},
			ScheduledTicks: []chunk.SavedScheduledTick{{ScheduledTick: chunk.ScheduledTick{Pos: cube.Pos{2, 64, 2}}, Delay: 5}},
			InhabitedTime:  99,
			Components:     map[string]any{"test:comp": "ok"},
		}
		fc := &failingCommit{loadErr: errors.New("commit: committed or discarded already")}

		w.saver.mu.Lock()
		w.saver.inCommit[pos] = fc
		w.saver.committing[fc] = []pendingColumn{
			{pos: pos, col: actorOnly, saved: 2},
		}
		w.saver.mu.Unlock()

		got, staged, err := w.readColumn(pos)
		if err != nil {
			t.Fatalf("readColumn error: %v", err)
		}
		if !staged || got == nil {
			t.Fatalf("readColumn = (col=%v, staged=%v), want non-nil staged column", got, staged)
		}
		if got.Chunk != baseChunk {
			t.Fatalf("expected base Chunk to be preserved")
		}
		if got.InhabitedTime != 99 {
			t.Fatalf("InhabitedTime = %d, want 99", got.InhabitedTime)
		}
		if len(got.Entities) != 1 || len(got.BlockEntities) != 1 || len(got.ScheduledTicks) != 1 {
			t.Fatalf("actors not overlaid: entities=%d be=%d ticks=%d", len(got.Entities), len(got.BlockEntities), len(got.ScheduledTicks))
		}
		if got.Components["test:comp"] != "ok" {
			t.Fatalf("Components = %v, want test:comp=ok", got.Components)
		}
	})

	t.Run("returns_non_notfound_base_load_error", func(t *testing.T) {
		baseErr := errors.New("disk read failed")
		prov := &actorOverlayTestProvider{err: baseErr}
		w := Config{Provider: prov, Generator: NopGenerator{}, Synchronous: true, RandomTickSpeed: -1}.New()
		t.Cleanup(func() { _ = w.Close() })
		w.saver = newChunkSaver(w)
		t.Cleanup(func() { _ = w.saver.close() })

		fc := &failingCommit{loadErr: errors.New("commit: committed or discarded already")}
		w.saver.mu.Lock()
		w.saver.inCommit[pos] = fc
		w.saver.committing[fc] = []pendingColumn{
			{pos: pos, col: &chunk.Column{InhabitedTime: 5}, saved: 1},
		}
		w.saver.mu.Unlock()

		got, staged, err := w.readColumn(pos)
		if !errors.Is(err, baseErr) {
			t.Fatalf("err = %v, want %v", err, baseErr)
		}
		if got != nil || staged {
			t.Fatalf("got = (%v, %v), want (nil, false)", got, staged)
		}
	})
}
