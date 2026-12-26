package world

import (
	"errors"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world/chunk"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

func (c *stubCommit) StoreColumnActors(pos ChunkPos, _ Dimension, col *chunk.Column) error {
	c.mu.Lock()
	c.stored = append(c.stored, pos)
	fn := c.storeFn
	c.mu.Unlock()
	if fn != nil {
		return fn(pos, col)
	}
	return nil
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

func TestTakePrefetchedStateRejectsCommitSourceWhenFromNil(t *testing.T) {
	w := Config{Provider: NopProvider{}, Generator: NopGenerator{}, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	pos := ChunkPos{4, 5}
	commit := &stubCommit{}
	ch := make(chan struct{})
	close(ch)
	w.prefetched[pos] = &columnRead{
		done: ch,
		col:  &chunk.Column{InhabitedTime: 123},
		at:   time.Now(),
		from: commit,
	}

	col, staged, taken, err := w.takePrefetchedState(pos, nil)
	if taken || staged || col != nil || err != nil {
		t.Fatalf("takePrefetchedState(pos, nil) = (col=%v, staged=%v, taken=%v, err=%v), want rejected", col, staged, taken, err)
	}
}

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

	// When the commit has been aborted and restored into s.failed before the
	// retry checks takeStaged, readColumn recovers the column from memory.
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

func TestGenerationTaskSkipsReplacedColumn(t *testing.T) {
	w := Config{Provider: NopProvider{}, Generator: NopGenerator{}, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	pos := ChunkPos{15, 16}
	staleCol := newQueuedColumn()
	liveCol := newColumn(chunk.New(w.conf.Blocks, w.Range()))
	liveCol.markReady()

	<-w.Exec(func(tx *Tx) {
		w.chunks[pos] = liveCol
		w.chunkCount.Add(1)
	})
	w.runGenerationTask(generationTask{pos: pos, col: staleCol})

	<-w.Exec(func(tx *Tx) {
		if got := w.chunks[pos]; got != liveCol {
			t.Fatalf("live column was replaced by stale generation task")
		}
	})
}

type noopVibrationUser struct {
	sent bool
}

type noopParticle struct{}

func (noopParticle) Spawn(*World, mgl64.Vec3) {}

type vibrationTestViewer struct {
	NopViewer
	handle *EntityHandle
	pos    mgl64.Vec3
	seen   []mgl64.Vec3
}

func (v *vibrationTestViewer) ViewerEntity() *EntityHandle { return v.handle }
func (v *vibrationTestViewer) ViewParticle(pos mgl64.Vec3, _ Particle) {
	v.seen = append(v.seen, pos)
}

func (u *noopVibrationUser) VibrationRadius() int { return 8 }
func (u *noopVibrationUser) CanReceiveVibration(*Tx, cube.Pos, cube.Pos, GameEvent, GameEventContext) bool {
	return true
}
func (u *noopVibrationUser) ReceiveVibration(*Tx, cube.Pos, cube.Pos, VibrationInfo, float32) {}
func (u *noopVibrationUser) VibrationParticle(mgl64.Vec3, int) Particle {
	u.sent = true
	return noopParticle{}
}

func TestTickVibrationReloadParticleZeroDistance(t *testing.T) {
	w := Config{Provider: NopProvider{}, Generator: NopGenerator{}, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	pos := cube.Pos{4, 64, 4}
	user := &noopVibrationUser{}
	data := &VibrationData{
		HasCurrent:     true,
		ReloadParticle: true,
		TravelTime:     0,
		Current: VibrationInfo{
			Event:    GameEventStep,
			Distance: 0,
			Position: pos.Vec3Centre(),
		},
	}
	var seen []mgl64.Vec3
	<-w.Exec(func(tx *Tx) {
		e := tx.AddEntity(EntitySpawnOpts{Position: pos.Vec3Centre()}.New(testEntityType{}, testEntityConfig{}))
		viewer := &vibrationTestViewer{handle: e.H(), pos: pos.Vec3Centre()}
		cp := chunkPosFromBlockPos(pos)
		col := tx.chunk(cp)
		col.viewers[viewer] = struct{}{}
		w.viewerMu.Lock()
		w.viewers[&Loader{}] = viewer
		w.viewerMu.Unlock()
		w.TickVibrationSystem(tx, pos, user, data)
		seen = viewer.seen
	})
	if data.ReloadParticle {
		t.Fatalf("expected ReloadParticle to be cleared for zero-distance vibration")
	}
	if len(seen) != 1 {
		t.Fatalf("viewer saw %d particles, want 1", len(seen))
	}
	p := seen[0]
	if math.IsNaN(p[0]) || math.IsNaN(p[1]) || math.IsNaN(p[2]) || math.IsInf(p[0], 0) || math.IsInf(p[1], 0) || math.IsInf(p[2], 0) {
		t.Fatalf("vibration particle origin contains NaN/Inf: %v", p)
	}
}

func TestVillageQueriesOverflowSafe(t *testing.T) {
	w := Config{Provider: NopProvider{}, Generator: NopGenerator{}, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	target := cube.Pos{16, 64, 16}
	owner := uuid.New()
	w.pois = map[ChunkPos]map[cube.Pos]POI{
		{1, 1}: {target: {Kind: Home, Type: "minecraft:bed", Owners: []uuid.UUID{owner}, Owner: owner, HasOwner: true, Capacity: 1}},
	}
	<-w.Exec(func(tx *Tx) {
		pois := tx.POIs()
		countSquare := 0
		for range pois.InSquare(cube.Pos{}, math.MaxInt, "minecraft:bed") {
			countSquare++
		}
		if countSquare != 1 {
			t.Fatalf("InSquare(MaxInt) yielded %d POIs, want 1", countSquare)
		}
		countRange := 0
		for range pois.InRange(cube.Pos{}, math.MaxInt) {
			countRange++
		}
		if countRange != 1 {
			t.Fatalf("InRange(MaxInt) yielded %d POIs, want 1", countRange)
		}
		gotPos, _, ok := pois.Nearest(cube.Pos{}, Home, math.MaxInt32, nil)
		if !ok || gotPos != target {
			t.Fatalf("Nearest(MaxInt32) = (%v, %v), want (%v, true)", gotPos, ok, target)
		}
		sections := pois.VillageSections(cube.Pos{}, math.MaxInt)
		if len(sections) != 1 || sections[0] != (cube.Pos{16, 64, 16}) {
			t.Fatalf("VillageSections(MaxInt) = %v, want [{16 64 16}]", sections)
		}
		if dist := pois.VillageDistance(target); dist != 0 {
			t.Fatalf("VillageDistance(target) = %d, want 0", dist)
		}
	})
}

func TestRedstoneTransactionConcurrentRegionSafety(t *testing.T) {
	w := Config{Provider: NopProvider{}, Generator: NopGenerator{}, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	pos := cube.Pos{0, 64, 0}
	w.redstone.producers = map[cube.Pos]redstoneProducer{
		pos: {power: 5},
	}

	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := &region{}
			tx := &Tx{w: w, region: r}
			r.tx = tx
			red := tx.Redstone()
			for i := range 20 {
				red.SetProducerStrength(pos, i%16)
				_, _ = red.ProducerStrength(pos)
				_, _ = red.ConsumerPower(pos)
				red.SampleAnalogInput(pos)
			}
			// Non-owning region defers SetProducerBlock safely without mutating live map.
			red.SetProducerBlock(pos, nil)
			if len(r.deferred) != 1 {
				t.Errorf("SetProducerBlock on non-owning region deferred %d callbacks, want 1", len(r.deferred))
			}
		}()
	}
	wg.Wait()
}
