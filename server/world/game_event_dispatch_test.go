package world

import (
	"slices"
	"sync"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/go-gl/mathgl/mgl64"
)

type gameEventTestHandler struct {
	Block
	handle func(cube.Pos)
}

func (gameEventTestHandler) GameEventRadius() int { return 8 }
func (h gameEventTestHandler) HandleGameEvent(_ *Tx, pos cube.Pos, _ GameEvent, _ mgl64.Vec3, _ GameEventContext) {
	h.handle(pos)
}

func TestGameEventHandlersUseDispatchSnapshot(t *testing.T) {
	w := Config{Synchronous: true}.New()
	defer w.Close()
	<-w.Exec(func(tx *Tx) {
		col := tx.chunk(ChunkPos{-1, 0})
		near, edge, outside := cube.Pos{-1, 64, 0}, cube.Pos{-8, 64, 0}, cube.Pos{-9, 64, 0}
		var seen []cube.Pos
		h := gameEventTestHandler{Block: w.conf.Blocks.Air(), handle: func(pos cube.Pos) {
			seen = append(seen, pos)
			if pos == near {
				col.updateBlockEntity(edge, nil)
			}
		}}
		for _, pos := range []cube.Pos{edge, outside, near, near} {
			col.updateBlockEntity(pos, h)
		}
		if col.gameEventActors != 3 {
			t.Fatalf("replacing a handler left %d actors, want 3", col.gameEventActors)
		}
		for range 2 {
			tx.EmitGameEvent(GameEventStep, mgl64.Vec3{0.5, 64.5, 0.5}, GameEventContext{Spectator: true})
		}
		if !slices.Equal(seen, []cube.Pos{near, edge, near}) {
			t.Fatalf("deliveries = %v, want nearest first with removal effective next dispatch", seen)
		}
		col.updateBlockEntity(near, nil)
		col.updateBlockEntity(outside, nil)
		if col.gameEventActors != 0 {
			t.Fatal("removed handlers still counted")
		}
	})
}

func TestGameEventConcurrentRegions(t *testing.T) {
	w := Config{Synchronous: true, Regions: true}.New()
	defer w.Close()
	<-w.Exec(func(tx *Tx) {
		// Each worker has its own transaction, columns and listeners. Only
		// the block flag cache and the world-wide indexes are shared.
		var wg sync.WaitGroup
		var calls [2]int
		var workers [2]*Tx
		var origins [2]mgl64.Vec3
		for i, x := range []int{-128, 128} {
			pos := cube.Pos{x, 64, 0}
			origins[i] = pos.Vec3Centre()
			cp := chunkPosFromBlockPos(pos)
			col := tx.chunk(cp)
			col.updateBlockEntity(pos, gameEventTestHandler{Block: w.conf.Blocks.Air(), handle: func(cube.Pos) { calls[i]++ }})
			defer col.updateBlockEntity(pos, nil)
			r := &region{columns: map[ChunkPos]*Column{cp: col}}
			r.tx = &Tx{w: w, region: r}
			workers[i] = r.tx
		}
		for i, worker := range workers {
			wg.Go(func() {
				for range 32 {
					worker.EmitGameEvent(GameEventStep, origins[i], GameEventContext{AffectedState: w.conf.Blocks.Air()})
				}
			})
		}
		wg.Wait()
		if calls != [2]int{32, 32} {
			t.Fatalf("unexpected dispatch counts %v", calls)
		}
	})
}

func BenchmarkGameEventNoListeners(b *testing.B) {
	w := Config{Synchronous: true}.New()
	defer w.Close()
	<-w.Exec(func(tx *Tx) {
		tx.chunk(ChunkPos{})
		b.ReportAllocs()
		for b.Loop() {
			tx.EmitGameEvent(GameEventStep, mgl64.Vec3{8.5, 64.5, 8.5}, GameEventContext{})
		}
	})
}
