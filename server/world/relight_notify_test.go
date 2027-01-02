package world

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world/chunk"
)

type mockLightViewer struct {
	NopViewer
	calls []ChunkPos
}

func (v *mockLightViewer) ViewLightUpdate(pos ChunkPos, _ Dimension, _ *Column) {
	v.calls = append(v.calls, pos)
}

func (v *mockLightViewer) saw(pos ChunkPos) bool {
	for _, p := range v.calls {
		if p == pos {
			return true
		}
	}
	return false
}

func primeChunkKeyedCache(col *Column, key *SlotKey, subIndices ...int16) {
	cache := col.Cache(key)
	cache.CacheFullChunkPayload([]byte("stale-full"))
	for _, idx := range subIndices {
		cache.CacheNetworkSubChunkPayload(idx, []byte("stale-sub"))
	}
}

func assertChunkKeyedCacheCleared(t *testing.T, label string, col *Column, key *SlotKey, subIndices ...int16) {
	t.Helper()
	cache := col.Cache(key)
	if _, ok := cache.CachedFullChunkPayload(); ok {
		t.Fatalf("%s: full chunk payload was not invalidated", label)
	}
	for _, idx := range subIndices {
		if _, ok := cache.CachedNetworkSubChunkPayload(idx); ok {
			t.Fatalf("%s: subchunk %d payload was not invalidated", label, idx)
		}
	}
}

func subChunkIndexForY(w *World, y int) int16 {
	return int16((y - w.Range()[0]) >> 4)
}

func TestRelightShaftAcrossSubChunksAndChunkBorder(t *testing.T) {
	t.Parallel()
	key := NewSlotKey("java:v777")
	w := Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	stoneRID, ok := chunk.StateToRuntimeID("minecraft:stone", nil)
	if !ok {
		t.Fatal("missing stone runtime ID")
	}
	airRID := w.conf.Blocks.AirRuntimeID()

	<-w.Exec(func(tx *Tx) {
		for cx := int32(-2); cx <= 3; cx++ {
			for cz := int32(-2); cz <= 2; cz++ {
				tx.chunk(ChunkPos{cx, cz}).ensureLight(w, ChunkPos{cx, cz})
			}
		}
		w.flushLight()

		// Fill a stone volume spanning 3 subchunks (Y=16..64) across chunk {0,0} and {1,0}.
		for x := 4; x <= 20; x++ {
			for z := 4; z <= 12; z++ {
				for y := 16; y <= 64; y++ {
					p := cube.Pos{x, y, z}
					col := tx.chunk(chunkPosFromBlockPos(p))
					before := w.cellLightAt(col, p)
					col.SetBlock(uint8(x), int16(y), uint8(z), 0, stoneRID)
					w.relightIfChanged(col, p, before)
				}
			}
		}
		w.flushLight()

		if got := tx.SkyLight(cube.Pos{8, 20, 8}); got != 0 {
			t.Fatalf("buried interior sky light = %d, want 0", got)
		}
		if got := tx.SkyLight(cube.Pos{15, 20, 8}); got != 0 {
			t.Fatalf("buried border sky light = %d, want 0", got)
		}

		subIndices := []int16{subChunkIndexForY(w, 20), subChunkIndexForY(w, 36), subChunkIndexForY(w, 52)}
		col0 := tx.chunk(ChunkPos{0, 0})
		col1 := tx.chunk(ChunkPos{1, 0})
		lv := &mockLightViewer{}
		col0.viewers[lv] = struct{}{}
		col1.viewers[lv] = struct{}{}

		// 1. Interior 1x1 shaft at (8, 64..20, 8).
		primeChunkKeyedCache(col0, key, subIndices...)
		for y := 64; y >= 20; y-- {
			p := cube.Pos{8, y, 8}
			before := w.cellLightAt(col0, p)
			col0.SetBlock(8, int16(y), 8, 0, airRID)
			w.relightIfChanged(col0, p, before)
		}
		w.flushLight()

		for y := 64; y >= 20; y-- {
			if got := tx.SkyLight(cube.Pos{8, y, 8}); got != 15 {
				t.Fatalf("interior shaft sky light at y=%d = %d, want 15", y, got)
			}
		}
		assertChunkKeyedCacheCleared(t, "interior shaft col0", col0, key, subIndices...)
		if !lv.saw(ChunkPos{0, 0}) {
			t.Fatal("lightViewer did not receive ViewChunkLight for interior shaft chunk {0,0}")
		}

		// 2. Chunk border 1x1 shaft at (15, 64..20, 8), adjacent to x=16 in chunk {1,0}.
		lv.calls = nil
		primeChunkKeyedCache(col0, key, subIndices...)
		primeChunkKeyedCache(col1, key, subIndices...)
		for y := 64; y >= 20; y-- {
			p := cube.Pos{15, y, 8}
			before := w.cellLightAt(col0, p)
			col0.SetBlock(15, int16(y), 8, 0, airRID)
			w.relightIfChanged(col0, p, before)
		}
		// Open a pocket at (16, 20, 8) inside neighbour chunk {1,0} so light crosses the border.
		pNext := cube.Pos{16, 20, 8}
		beforeNext := w.cellLightAt(col1, pNext)
		col1.SetBlock(0, 20, 8, 0, airRID)
		w.relightIfChanged(col1, pNext, beforeNext)
		w.flushLight()

		for y := 64; y >= 20; y-- {
			if got := tx.SkyLight(cube.Pos{15, y, 8}); got != 15 {
				t.Fatalf("border shaft sky light at y=%d = %d, want 15", y, got)
			}
		}
		if got := tx.SkyLight(pNext); got != 14 {
			t.Fatalf("neighbour chunk sky light across border = %d, want 14", got)
		}
		assertChunkKeyedCacheCleared(t, "border shaft col0", col0, key, subIndices...)
		assertChunkKeyedCacheCleared(t, "border shaft col1", col1, key, subIndices...)
		if !lv.saw(ChunkPos{0, 0}) || !lv.saw(ChunkPos{1, 0}) {
			t.Fatalf("lightViewer calls = %v, want both {0,0} and {1,0}", lv.calls)
		}
	})
}

func TestSpreadAndRelightChunksNotifyLightViewer(t *testing.T) {
	t.Parallel()
	key := NewSlotKey("java:v777")
	w := Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	glowRID, ok := chunk.StateToRuntimeID("minecraft:glowstone", nil)
	if !ok {
		t.Fatal("missing glowstone runtime ID")
	}

	<-w.Exec(func(tx *Tx) {
		for cx := int32(-2); cx <= 3; cx++ {
			for cz := int32(-2); cz <= 2; cz++ {
				tx.chunk(ChunkPos{cx, cz}).ensureLight(w, ChunkPos{cx, cz})
			}
		}
		w.flushLight()

		col0 := tx.chunk(ChunkPos{0, 0})
		col1 := tx.chunk(ChunkPos{1, 0})
		subIdx := subChunkIndexForY(w, 64)
		lv := &mockLightViewer{}
		col0.viewers[lv] = struct{}{}
		col1.viewers[lv] = struct{}{}

		// Direct chunk mutation + Fill + Spread path (simulates cross-chunk generation spread).
		col0.SetBlock(15, 64, 8, 0, glowRID)
		chunk.LightArea([]*chunk.Chunk{col0.Chunk}, 0, 0).Fill()
		primeChunkKeyedCache(col1, key, subIdx)
		w.spreadLight(ChunkPos{0, 0})
		w.flushSpreads()

		if got := col1.Sub()[subIdx].BlockLight(0, 0, 8); got != 14 {
			t.Fatalf("block light spread into col1 = %d, want 14", got)
		}
		assertChunkKeyedCacheCleared(t, "flushSpreads col1", col1, key, subIdx)
		if !lv.saw(ChunkPos{1, 0}) {
			t.Fatalf("flushSpreads did not notify lightViewer for {1,0}; calls=%v", lv.calls)
		}

		// relightChunks ring path.
		lv.calls = nil
		primeChunkKeyedCache(col0, key, subIdx)
		primeChunkKeyedCache(col1, key, subIdx)
		w.relightChunks([]ChunkPos{{0, 0}})

		assertChunkKeyedCacheCleared(t, "relightChunks col0", col0, key, subIdx)
		assertChunkKeyedCacheCleared(t, "relightChunks col1", col1, key, subIdx)
		if !lv.saw(ChunkPos{0, 0}) || !lv.saw(ChunkPos{1, 0}) {
			t.Fatalf("relightChunks did not notify lightViewer for {0,0} and {1,0}; calls=%v", lv.calls)
		}
	})
}
