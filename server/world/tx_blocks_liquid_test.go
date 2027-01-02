package world

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
)

func TestTxLiquidDisplacementAndBounds(t *testing.T) {
	w := newTxBlockWorld(t)
	reg := w.BlockRegistry()
	water := reg.BlockByRuntimeIDOrAir(txBlockRID(t, reg, "water")).(Liquid).WithDepth(8, false)
	waterRID := reg.BlockRuntimeID(water)
	bars, stone := txBlockRID(t, reg, "iron_bars"), txBlockRID(t, reg, "stone")
	<-w.Exec(func(tx *Tx) {
		p := cube.Pos{0, 16, 0}
		lo := cube.Pos{-1, tx.Range().Min() - 1, -1}
		tx.SetBlock(p, water, nil)
		tx.SetBlockRID(p, bars, nil)
		if id, ok := tx.BlockRID(p); !ok || id != bars {
			t.Errorf("foreground = (%d, %v), want iron bars", id, ok)
		}
		if id, ok := tx.LiquidRID(p); !ok || id != waterRID {
			t.Errorf("displaced liquid = (%d, %v), want source water", id, ok)
		}
		if got, ok := tx.Liquid(p); !ok || got != water {
			t.Error("Liquid disagrees with LiquidRID")
		}
		if !tx.MayContainLiquid(lo, p) {
			t.Error("missed water in layer 1 at the inclusive upper corner")
		}
		for _, end := range []cube.Pos{{-1, 16, 0}, {0, 15, 0}, {0, 16, -1}} {
			if tx.MayContainLiquid(lo, end) {
				t.Errorf("dry subchunks through %v reported liquid", end)
			}
		}
		version, _ := tx.ColumnBlockVersion(ChunkPosition(p))
		tx.SetLiquid(p, water)
		tx.SetLiquid(p, water.WithDepth(7, false))
		if now, _ := tx.ColumnBlockVersion(ChunkPosition(p)); now != version {
			t.Error("identical or rejected liquid changed the column")
		}
		tx.SetBlock(p, nil, nil)
		if id, ok := tx.BlockRID(p); !ok || id != waterRID {
			t.Error("removing the holder did not restore foreground water")
		}
		if _, ok := tx.additionalLiquid(p); ok {
			t.Error("restored water remained in both layers")
		}
		tx.SetBlockRID(p, bars, nil)
		tx.SetBlockRID(p, stone, nil)
		if _, ok := tx.Liquid(p); ok {
			t.Error("solid replacement retained water")
		}
		tx.SetBlock(p, water, nil)
		tx.SetBlockRID(p, bars, nil)
		if n := tx.FillRID(p, p, bars); n != 1 {
			t.Errorf("clearing only the background changed %d cells, want 1", n)
		}
		if _, ok := tx.LiquidRID(p); ok {
			t.Error("same foreground fill retained water")
		}
	})
}

func TestTxLiquidInvalidation(t *testing.T) {
	w := newTxBlockWorld(t)
	reg := w.BlockRegistry()
	water := reg.BlockByRuntimeIDOrAir(txBlockRID(t, reg, "water")).(Liquid).WithDepth(8, false)
	bars := txBlockRID(t, reg, "iron_bars")
	<-w.Exec(func(tx *Tx) {
		p := cube.Pos{3, 64, 3}
		c := tx.chunk(ChunkPosition(p))
		sub := c.SubIndex(64)
		tx.SetBlockRID(p, bars, nil)
		c.CacheNetworkSubChunkPayload(sub, []byte{1})
		c.CacheFullChunkPayload([]byte{2})
		version := c.blockVersion
		tx.SetLiquid(p, water)
		// The foreground palette of this subchunk has never held water.
		if tx.MayContainLiquid(cube.Pos{4, 64, 3}, p) {
			t.Error("inverted box matched a wet palette")
		}
		if !tx.MayContainLiquid(p, p) {
			t.Error("missed a liquid present only in the background palette")
		}
		if c.blockVersion == version {
			t.Error("waterlogging did not update the block version")
		}
		if _, ok := c.CachedNetworkSubChunkPayload(sub); ok {
			t.Error("waterlogging kept the dry subchunk payload")
		}
		if _, ok := c.CachedFullChunkPayload(); ok {
			t.Error("waterlogging kept the dry chunk payload")
		}
		c.modified.Store(false)
		version = c.blockVersion
		tx.SetLiquid(p, nil)
		if !c.modified.Load() || c.blockVersion == version {
			t.Error("liquid removal did not mark a clean column modified and advance its version")
		}
		if id, ok := tx.BlockRID(p); !ok || id != bars {
			t.Error("liquid removal changed the foreground")
		}
		c.modified.Store(false)
		version = c.blockVersion
		tx.SetLiquid(p, nil)
		if c.modified.Load() || c.blockVersion != version {
			t.Error("removing absent liquid dirtied the column")
		}
	})
}
