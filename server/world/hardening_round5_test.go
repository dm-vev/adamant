package world

import (
	"errors"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world/chunk"
)

func TestWeakExecSyncPanicReleasesSyncLockAndCond(t *testing.T) {
	w := Config{Provider: NopProvider{}, Generator: NopGenerator{}, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	var mu sync.Mutex
	cond := sync.NewCond(&mu)
	panicked := false
	mu.Lock()
	func() {
		defer func() {
			if recover() != nil {
				panicked = true
			}
			mu.Unlock()
		}()
		ch := w.weakExec(func() bool {
			panic("boom in valid")
		}, cond, func(*Tx) {}, false)
		<-ch
	}()
	if !panicked {
		t.Fatal("expected valid() panic to propagate")
	}

	// If unlockSync failed, another goroutine calling Exec would deadlock.
	done := make(chan struct{})
	go func() {
		<-w.Exec(func(*Tx) {})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("world sync lock leaked after weakExec valid() panic")
	}
}

func TestReadColumnRecoversFailedCommitBlocks(t *testing.T) {
	w := Config{Provider: NopProvider{}, Generator: NopGenerator{}, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	pos := ChunkPos{11, 12}
	col := &chunk.Column{Chunk: chunk.New(w.conf.Blocks, w.Range()), InhabitedTime: 77}
	commit := &stubCommit{storeFn: func(ChunkPos, *chunk.Column) error {
		return errors.New("commit aborted")
	}}

	w.saver.mu.Lock()
	w.saver.waiting[pos] = &pendingColumn{pos: pos, col: col, saved: 1, blocksSaved: 1, commit: commit}
	w.saver.mu.Unlock()

	gotCol, staged, err := w.readColumn(pos)
	if err != nil || !staged || gotCol == nil || gotCol.Chunk == nil {
		t.Fatalf("readColumn = (col=%v, staged=%v, err=%v), want (non-nil, true, nil)", gotCol, staged, err)
	}
	if gotCol.InhabitedTime != 77 {
		t.Fatalf("recovered InhabitedTime = %d, want 77", gotCol.InhabitedTime)
	}
	if gotCol.Chunk == col.Chunk {
		t.Fatal("readColumn returned aliased chunk pointer from failed save")
	}
	w.saver.mu.Lock()
	_, stillFailed := w.saver.failed[pos]
	w.saver.mu.Unlock()
	if !stillFailed {
		t.Fatal("expected failed entry to remain queued for retry")
	}
}

func TestRandomTickSpeedSetBeforeLazyLoadAndZero(t *testing.T) {
	w := Config{Provider: NopProvider{}, Generator: NopGenerator{}, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	if err := w.SetGameRule("random_tick_speed", 9); err != nil {
		t.Fatal(err)
	}
	if got := w.randomTickSpeed.Load(); got != 9 {
		t.Fatalf("randomTickSpeed = %d, want 9", got)
	}
	if v, ok := w.GameRule("random_tick_speed"); !ok || v != 9 {
		t.Fatalf("GameRule(random_tick_speed) = (%v, %t), want (9, true)", v, ok)
	}
	if err := w.SetGameRule("random_tick_speed", 0); err != nil {
		t.Fatal(err)
	}
	if got := w.randomTickSpeed.Load(); got != -1 {
		t.Fatalf("randomTickSpeed = %d, want -1 for gamerule 0", got)
	}
	if v, ok := w.GameRule("random_tick_speed"); !ok || v != 0 {
		t.Fatalf("GameRule(random_tick_speed) = (%v, %t), want (0, true)", v, ok)
	}
	if err := w.SetGameRule("random_tick_speed", math.NaN()); err == nil {
		t.Fatal("expected NaN random_tick_speed to be rejected")
	}
	if err := w.SetGameRule("random_tick_speed", math.Inf(1)); err == nil {
		t.Fatal("expected +Inf random_tick_speed to be rejected")
	}
}

func TestStructureAnimationZeroIntervalIterative(t *testing.T) {
	w := Config{Provider: NopProvider{}, Generator: NopGenerator{}, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	stone, ok := DefaultBlockRegistry.BlockByName("minecraft:stone", nil)
	if !ok {
		t.Fatal("missing minecraft:stone")
	}
	tmpl := NewStructureTemplate([3]int{2, 64, 2})
	for y := range 64 {
		tmpl.SetBlock(cube.Pos{0, y, 0}, stone, nil, nil)
	}
	<-w.Exec(func(tx *Tx) {
		placed := tx.PlaceStructure(tmpl, cube.Pos{0, 64, 0}, StructurePlacement{
			Integrity:         1,
			Animation:         StructureAnimationByBlock,
			AnimationDuration: time.Nanosecond,
			KnownShape:        true,
		})
		if !placed {
			t.Fatal("expected PlaceStructure to return true")
		}
		for y := range 64 {
			if tx.Block(cube.Pos{0, 64 + y, 0}) != stone {
				t.Fatalf("missing stone block at y=%d", 64+y)
			}
		}
	})
}

func TestLoaderWithinLoadRadiusExtremeCoords(t *testing.T) {
	l := &Loader{r: 4, pos: ChunkPos{math.MinInt32, 0}, square: true}
	if l.withinLoadRadius(ChunkPos{math.MaxInt32, 0}) {
		t.Fatal("square withinLoadRadius overflowed for extreme int32 coords")
	}
	l.square = false
	if l.withinLoadRadius(ChunkPos{math.MaxInt32, 0}) {
		t.Fatal("circular withinLoadRadius overflowed for extreme int32 coords")
	}
	if !l.withinLoadRadius(ChunkPos{math.MinInt32 + 2, 0}) {
		t.Fatal("expected nearby chunk to be within load radius")
	}
}

func TestRaidEncodeNilSafety(t *testing.T) {
	w := Config{Provider: NopProvider{}, Generator: NopGenerator{}, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	w.raids[1] = nil
	if _, err := w.encodeRaids(); err != nil {
		t.Fatalf("encodeRaids failed with nil entry: %v", err)
	}
}
