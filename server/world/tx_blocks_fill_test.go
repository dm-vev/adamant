package world

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
)

func TestTxBlockEntityReplacementAndFill(t *testing.T) {
	reg := testBlockRegistry(&testTickerBlock{})
	w := Config{Synchronous: true, RandomTickSpeed: -1, Blocks: reg}.New()
	t.Cleanup(func() { _ = w.Close() })
	w.Freeze()
	actor := reg.BlockRuntimeID(&testTickerBlock{})
	stone := txBlockRID(t, reg, "stone")
	a, b, outside := cube.Pos{-2, 15, -1}, cube.Pos{-2, 16, -1}, cube.Pos{-2, 17, -1}

	<-w.Exec(func(tx *Tx) {
		c := tx.chunk(ChunkPosition(a))
		tx.SetBlockRID(a, actor, nil)
		first := c.BlockEntities[a]
		tx.SetBlockRID(a, actor, nil)
		if first == nil || c.BlockEntities[a] == first {
			t.Error("SetBlockRID reused a block entity at the same RID")
		}
		tx.SetBlockRID(outside, actor, nil)
		kept := c.BlockEntities[outside]
		c.CacheChunkBlockEntityPayload(false, []byte{1})
		if n := tx.FillRID(a, b, actor); n != 1 {
			t.Errorf("fill changed %d cells, want 1", n)
		}
		if _, ok := c.CachedChunkBlockEntityPayload(false); ok {
			t.Error("fill kept a stale block entity payload")
		}
		left, right := c.BlockEntities[a], c.BlockEntities[b]
		if left == nil || right == nil || left == right || left == kept {
			t.Error("fill did not give each cell its own actor")
		}
		version := c.blockVersion
		if n := tx.FillRID(a, b, actor); n != 0 || c.blockVersion == version || c.BlockEntities[a] == left || c.BlockEntities[b] == right {
			t.Errorf("same-RID NBT fill failed to replace actors, changed %d cells", n)
		}
		c.CacheSubChunkBlockEntityPayload(c.SubIndex(15), []byte{1})
		tx.SetBlockRID(a, stone, nil)
		if _, ok := c.CachedSubChunkBlockEntityPayload(c.SubIndex(15)); ok {
			t.Error("SetBlockRID kept the removed actor's payload")
		}
		if n := tx.FillRID(a, b, stone); n != 1 {
			t.Errorf("solid fill changed %d cells, want 1", n)
		}
		if len(c.BlockEntities) != 1 || c.BlockEntities[outside] != kept || len(c.tickerBlockEntityVersions) != 1 {
			t.Error("actor cleanup failed or affected the cell outside the fill")
		}
		version = c.blockVersion
		tx.SetBlockRID(b, stone, nil)
		if n := tx.FillRID(a, b, stone); n != 0 || c.blockVersion != version {
			t.Error("unchanged solid writes invalidated the column")
		}
	})
}

func TestTxFillRIDClipsAndPreservesPendingUpdates(t *testing.T) {
	w := newTxBlockWorld(t)
	reg := w.BlockRegistry()
	stone, glow := txBlockRID(t, reg, "stone"), txBlockRID(t, reg, "glowstone")
	<-w.Exec(func(tx *Tx) {
		y := tx.Range().Min()
		a, b := cube.Pos{-1, y, -1}, cube.Pos{0, y, 0}
		outside := cube.Pos{-2, y, -1}
		// Load the neighbours first. Loading them reconciles missing states.
		for _, pos := range []ChunkPos{{-1, 0}, {0, -1}, {0, 0}} {
			tx.chunk(pos)
		}
		c := tx.chunk(ChunkPosition(a))
		c.viewers[NopViewer{}] = struct{}{}
		defer delete(c.viewers, NopViewer{})
		tx.SetBlockRID(a, glow, nil)
		w.viewBlockUpdate(c, a, reg.Air(), 1)
		tx.SetBlockRID(outside, stone, nil)
		c.missingBlockStates = map[cube.Pos]pendingMissingBlockState{a: {}, outside: {}}
		version := c.blockVersion
		if n := tx.FillRID(cube.Pos{-1, y - 2, -1}, b, stone); n != 4 {
			t.Errorf("clipped fill changed %d cells, want 4", n)
		}
		if c.blockVersion == version || tx.BlockLight(a) != 0 {
			t.Error("fill did not refresh the block version and remove pending glow")
		}
		if _, ok := c.missingBlockStates[outside]; !ok || len(c.missingBlockStates) != 1 {
			t.Error("fill did not clear exactly the missing states in its box")
		}
		tx.SetBlockRID(outside, glow, nil)
		p := &c.pendingBlocks
		if len(p.updates) != 1 || len(p.index) != 1 || p.updates[0].Pos != outside || p.updates[0].Block != reg.BlockByRuntimeIDOrAir(glow) {
			t.Error("fill failed to preserve and reindex the outside update")
		}
		if n := tx.FillRID(b, a, stone); n != 0 {
			t.Errorf("inverted fill changed %d cells", n)
		}
		if n := tx.FillRID(b, cube.Pos{1 << 20, y, 0}, stone); n != 0 {
			t.Errorf("oversized fill changed %d cells", n)
		}
	})
}

func TestFillChunkRIDMarksModifiedWhenOnlyMissingBlockStatesCleared(t *testing.T) {
	w := Config{Provider: NopProvider{}, Generator: NopGenerator{}, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	airRID := w.conf.Blocks.BlockRuntimeID(w.conf.Blocks.Air())
	pos := ChunkPos{0, 0}
	target := cube.Pos{2, 64, 3}

	<-w.Exec(func(tx *Tx) {
		col := tx.chunk(pos)
		col.markReady()
		col.modified.Store(false)
		col.missingBlockStates = map[cube.Pos]pendingMissingBlockState{
			target: {properties: []string{"facing"}},
		}

		changed := tx.FillRID(target, target, airRID)
		if changed != 0 {
			t.Fatalf("FillRID changed = %d, want 0", changed)
		}
		if _, stillPending := col.missingBlockStates[target]; stillPending {
			t.Fatalf("expected missingBlockStates entry at %v to be cleared", target)
		}
		if !col.modified.Load() {
			t.Fatalf("expected column to be marked modified after clearing missingBlockStates")
		}
	})
}
