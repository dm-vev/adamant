package world

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
)

// BenchmarkTxBlocks measures a warm transaction. Each sub-benchmark runs on
// the owner with the same populated column, outside generation and tick work.
func BenchmarkTxBlocks(b *testing.B) {
	w := newTxBlockWorld(b)
	reg := w.BlockRegistry()
	stone, cobble := txBlockRID(b, reg, "stone"), txBlockRID(b, reg, "cobblestone")
	blocks := [2]Block{reg.BlockByRuntimeIDOrAir(stone), reg.BlockByRuntimeIDOrAir(cobble)}
	rids := [2]uint32{stone, cobble}
	water := reg.BlockByRuntimeIDOrAir(txBlockRID(b, reg, "water")).(Liquid).WithDepth(8, false)
	waters := [2]Liquid{water, water.WithDepth(7, false)}
	bars := txBlockRID(b, reg, "iron_bars")
	solid, wet, logged := cube.Pos{1, 64, 1}, cube.Pos{4, 64, 4}, cube.Pos{8, 64, 8}
	lo, hi := cube.Pos{0, 16, 0}, cube.Pos{15, 31, 15}
	opts := &SetOpts{DisableBlockUpdates: true, DisableRedstoneUpdates: true}
	<-w.Exec(func(tx *Tx) {
		tx.SetBlockRID(solid, stone, opts)
		tx.SetBlock(wet, water, opts)
		tx.SetBlock(logged, water, opts)
		tx.SetBlockRID(logged, bars, opts)
		tx.FillRID(lo, hi, stone)
		if _, ok := tx.Liquid(logged); !ok {
			b.Error("expected a waterlogged block")
		}
	})

	run := func(name string, bench func(*testing.B, *Tx)) {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			<-w.Exec(func(tx *Tx) {
				defer reportCPU(b)()
				bench(b, tx)
			})
		})
	}
	run("Block/SameColumn", func(b *testing.B, tx *Tx) {
		for b.Loop() {
			tx.Block(solid)
		}
	})
	run("Block/AlternateColumns", func(b *testing.B, tx *Tx) {
		other := cube.Pos{-1, 64, 1}
		tx.SetBlockRID(other, stone, opts)
		positions := [2]cube.Pos{solid, other}
		i := 0
		for b.Loop() {
			i ^= 1
			tx.Block(positions[i])
		}
	})
	run("BlockRID", func(b *testing.B, tx *Tx) {
		for b.Loop() {
			tx.BlockRID(solid)
		}
	})
	run("SetBlock/Same", func(b *testing.B, tx *Tx) {
		for b.Loop() {
			tx.SetBlock(solid, blocks[0], nil)
		}
	})
	run("SetBlockRID/Same", func(b *testing.B, tx *Tx) {
		for b.Loop() {
			tx.SetBlockRID(solid, stone, nil)
		}
	})
	run("SetBlock/Change", func(b *testing.B, tx *Tx) {
		i := 0
		for b.Loop() {
			i ^= 1
			tx.SetBlock(solid, blocks[i], opts)
		}
	})
	run("SetBlockRID/Change", func(b *testing.B, tx *Tx) {
		tx.SetBlockRID(solid, stone, opts)
		i := 0
		for b.Loop() {
			i ^= 1
			tx.SetBlockRID(solid, rids[i], opts)
		}
	})
	run("FillRID/Same", func(b *testing.B, tx *Tx) {
		for b.Loop() {
			tx.FillRID(lo, hi, stone)
		}
	})
	run("FillRID/Change", func(b *testing.B, tx *Tx) {
		i := 0
		for b.Loop() {
			i ^= 1
			tx.FillRID(lo, hi, rids[i])
		}
	})
	run("Liquid", func(b *testing.B, tx *Tx) {
		for b.Loop() {
			tx.Liquid(logged)
		}
	})
	run("LiquidRID", func(b *testing.B, tx *Tx) {
		for b.Loop() {
			tx.LiquidRID(logged)
		}
	})
	run("MayContainLiquid/Dry", func(b *testing.B, tx *Tx) {
		for b.Loop() {
			tx.MayContainLiquid(lo, hi)
		}
	})
	run("MayContainLiquid/Wet", func(b *testing.B, tx *Tx) {
		for b.Loop() {
			tx.MayContainLiquid(solid, logged)
		}
	})
	run("SetLiquid/Same", func(b *testing.B, tx *Tx) {
		for b.Loop() {
			tx.SetLiquid(wet, water)
		}
	})
	run("SetLiquid/Waterlogged", func(b *testing.B, tx *Tx) {
		for b.Loop() {
			tx.SetLiquid(logged, water)
		}
	})
	run("SetLiquid/Blocked", func(b *testing.B, tx *Tx) {
		for b.Loop() {
			tx.SetLiquid(solid, water)
		}
	})
	run("SetLiquid/Change", func(b *testing.B, tx *Tx) {
		i := 0
		for b.Loop() {
			i ^= 1
			tx.SetLiquid(wet, waters[i])
			// No tick drains the queue during this transaction.
			w.neighbourUpdates.count = 0
		}
	})
}
