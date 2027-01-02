package world

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
)

// BenchmarkTickSteadyState keeps the world and transaction alive across
// iterations. Warm the column caches and scratch buffers before timing.
func BenchmarkTickSteadyState(b *testing.B) {
	const columns, perColumn = 64, 8
	for _, phase := range []string{"World", "EntityPhases", "Blocks"} {
		b.Run(phase, func(b *testing.B) {
			w := setupTickerBenchmarkWorld(b, columns*perColumn, perColumn)
			w.StopWeatherCycle()
			w.SetTickRange(4)
			b.ReportAllocs()
			<-w.execTick(func(tx *Tx) {
				var tk ticker
				for range 4 {
					tk.tick(tx)
				}
				if len(w.entityColumns) != columns || len(w.chunks) != columns {
					b.Fatalf("got %d entity columns and %d chunks, want %d each", len(w.entityColumns), len(w.chunks), columns)
				}
				start := w.CurrentTick()
				switch phase {
				case "World":
					for b.Loop() {
						tk.tick(tx)
					}
					if got := w.CurrentTick() - start; got != int64(b.N) {
						b.Fatalf("advanced %d ticks, want %d", got, b.N)
					}
				case "EntityPhases":
					for tick := start + 1; b.Loop(); tick++ {
						tk.tickEntities(tx, tick)
						tk.tickEntitiesInPhase(tx, tick, true)
					}
				case "Blocks":
					for tick := start + 1; b.Loop(); tick++ {
						tk.tickBlocksRandomly(tx, nil, tick)
					}
				}
				if w.Failed() {
					b.Fatal("world failed during benchmark")
				}
			})
		})
	}
	b.Run("AsyncForced", benchmarkTickAsyncForced)
}

// benchmarkTickAsyncForced runs the async block pass on the owner without a
// background ticker. A 257-wide area requires the sorted fallback. Eight of
// the 16 forced columns overlap the 64 active ones.
func benchmarkTickAsyncForced(b *testing.B) {
	w := Config{Synchronous: true, ReadOnly: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	b.ReportAllocs()
	<-w.execTick(func(tx *Tx) {
		// Load a one-column border for the async readiness checks.
		for x := int32(-1); x <= 9; x++ {
			for z := int32(-1); z <= 8; z++ {
				pos := ChunkPos{x, z}
				col := tx.chunk(pos)
				if x >= 0 && x < 8 && z >= 0 && z < 8 {
					w.addActiveColumn(pos, col)
				}
			}
		}
		w.forcedChunks = make(map[ChunkPos]struct{})
		for z := range int32(8) {
			w.forcedChunks[ChunkPos{7, z}] = struct{}{}
			w.forcedChunks[ChunkPos{8, z}] = struct{}{}
		}
		overlap, forced := &actorIdentityTicker{}, &actorIdentityTicker{}
		tx.chunk(ChunkPos{7, 0}).updateBlockEntity(cube.Pos{112, 4, 0}, overlap)
		tx.chunk(ChunkPos{8, 0}).updateBlockEntity(cube.Pos{128, 4, 0}, forced)
		loaders := []*Loader{{r: 128, forceActive: true, square: true}}
		w.conf.Synchronous = false
		defer func() { w.conf.Synchronous = true }()
		var tk ticker
		for tick := range int64(4) {
			tk.tickBlocksRandomly(tx, loaders, tick)
		}
		for tick := int64(4); b.Loop(); tick++ {
			tk.tickBlocksRandomly(tx, loaders, tick)
		}
		if overlap.ticks != b.N+4 || forced.ticks != b.N+4 {
			b.Fatalf("overlap and forced actor ticks = %d, %d, want %d each", overlap.ticks, forced.ticks, b.N+4)
		}
	})
}
