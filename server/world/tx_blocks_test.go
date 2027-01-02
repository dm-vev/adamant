package world

import (
	"sync"
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
)

func newTxBlockWorld(t testing.TB) *World {
	t.Helper()
	w := Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	w.Freeze()
	return w
}

func txBlockRID(t testing.TB, reg BlockRegistry, name string) uint32 {
	t.Helper()
	rid, ok := reg.StateToRuntimeID("minecraft:"+name, nil)
	if !ok {
		t.Fatalf("missing block %q", name)
	}
	return rid
}

func TestTxBlockBoundsAndUnloadedReads(t *testing.T) {
	w := newTxBlockWorld(t)
	reg := w.BlockRegistry()
	stone := txBlockRID(t, reg, "stone")
	water := reg.BlockByRuntimeIDOrAir(txBlockRID(t, reg, "water")).(Liquid)
	<-w.Exec(func(tx *Tx) {
		r := tx.Range()
		for _, y := range []int{r.Min() - 1, r.Max() + 1, r.Min(), r.Max()} {
			p := cube.Pos{-33, y, 48}
			if b, ok := tx.BlockLoaded(p); ok || b != reg.Air() {
				t.Errorf("BlockLoaded(%v) = %v, %v", p, b, ok)
			}
			if _, ok := tx.BlockRID(p); ok {
				t.Errorf("BlockRID(%v) succeeded", p)
			}
			if _, ok := tx.LiquidRID(p); ok {
				t.Errorf("LiquidRID(%v) succeeded", p)
			}
			if p.OutOfBounds(r) {
				tx.SetBlock(p, water, nil)
				tx.SetBlockRID(p, ^uint32(0), nil)
				tx.SetLiquid(p, water)
				if n := tx.FillRID(p, p, stone); n != 0 {
					t.Errorf("out-of-bounds fill changed %d cells", n)
				}
				if _, ok := tx.Liquid(p); ok || tx.MayContainLiquid(p, p) {
					t.Errorf("liquid outside range at %v", p)
				}
			}
			if loaded, _ := tx.ChunkState(ChunkPosition(p)); loaded {
				t.Errorf("unexpected chunk load at %v", p)
			}
		}
		q := cube.Pos{-1, r.Max(), -1}
		if _, ok := tx.Liquid(q); ok || !tx.ChunkLoaded(ChunkPosition(q)) {
			t.Error("Liquid did not load an empty column")
		}
		p := cube.Pos{-33, r.Min(), 48}
		if tx.Block(p) != reg.Air() || !tx.ChunkLoaded(ChunkPosition(p)) {
			t.Error("Block did not load an empty column")
		}
		for _, y := range []int{r.Min() - 1, r.Max() + 1} {
			if tx.Block(cube.Pos{p[0], y, p[2]}) != reg.Air() {
				t.Errorf("expected air at y=%d", y)
			}
		}
	})
}

func TestTxBlockInvalidRID(t *testing.T) {
	w := newTxBlockWorld(t)
	p := cube.Pos{48, 64, 48}
	<-w.Exec(func(tx *Tx) {
		check := func(name string, write func()) {
			defer func() {
				if recover() == nil {
					t.Errorf("%s accepted an unregistered RID", name)
				}
			}()
			write()
		}
		check("SetBlockRID", func() { tx.SetBlockRID(p, ^uint32(0), nil) })
		check("FillRID", func() { tx.FillRID(p, p, ^uint32(0)) })
		if loaded, _ := tx.ChunkState(ChunkPosition(p)); loaded {
			t.Error("invalid RID caused a chunk load")
		}
	})
}

func TestTxLoadAreaReadiness(t *testing.T) {
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	w := Config{Generator: gatedGenerator{gate}, GeneratorWorkers: 2, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { release(); _ = w.Close() })
	lo, hi := cube.Pos{-1, 1000, 15}, cube.Pos{0, -1000, 16}
	var done <-chan struct{}
	queued := w.Exec(func(tx *Tx) {
		select {
		case <-tx.LoadArea(hi, lo):
		default:
			t.Error("inverted area did not complete immediately")
		}
		select {
		case <-tx.LoadArea(cube.Pos{50, 0, 0}, cube.Pos{49, 0, 0}):
		default:
			t.Error("inverted area inside one chunk did not complete immediately")
		}
		done = tx.LoadArea(lo, hi)
		if _, ok := tx.BlockRID(cube.Pos{-1, 64, 15}); ok {
			t.Error("read a runtime ID while the column was generating")
		}
	})
	select {
	case <-queued:
	case <-time.After(5 * time.Second):
		release()
		<-queued
		t.Fatal("LoadArea blocked the owner")
	}
	select {
	case <-done:
		t.Error("LoadArea completed before generation")
	default:
	}
	release()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("LoadArea did not complete")
	}
	<-w.Exec(func(tx *Tx) {
		for _, pos := range []ChunkPos{{-1, 0}, {-1, 1}, {0, 0}, {0, 1}} {
			if !tx.ChunkLoaded(pos) {
				t.Errorf("chunk %v is not ready", pos)
			}
		}
		// Even an already-ready column publishes via tx.Defer.
		done = tx.LoadArea(lo, hi)
	})
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("ready area did not complete")
	}
}

type txTestStructure struct {
	size [3]int
	at   func(x, y, z int, read func(int, int, int) Block) (Block, Liquid)
}

func (s txTestStructure) Dimensions() [3]int { return s.size }
func (s txTestStructure) At(x, y, z int, read func(int, int, int) Block) (Block, Liquid) {
	return s.at(x, y, z, read)
}

func TestTxStructureClippingAndInvalidation(t *testing.T) {
	w := newTxBlockWorld(t)
	reg := w.BlockRegistry()
	stone := reg.BlockByRuntimeIDOrAir(txBlockRID(t, reg, "stone"))
	water := reg.BlockByRuntimeIDOrAir(txBlockRID(t, reg, "water")).(Liquid).WithDepth(8, false)
	<-w.Exec(func(tx *Tx) {
		y := tx.Range().Max()
		p := cube.Pos{-1, y, -1}
		c := tx.chunk(ChunkPosition(p))
		// A heightmap refresh must not rewrite an unrelated cell.
		bottom := int16(tx.Range().Min())
		c.SetStateID(0, bottom, 0, 1)
		c.viewers[NopViewer{}] = struct{}{}
		defer delete(c.viewers, NopViewer{})
		w.viewBlockUpdate(c, p, reg.Air(), 0)
		version := c.blockVersion
		visits := 0
		tx.BuildStructure(p, txTestStructure{[3]int{2, 2, 2}, func(x, y, z int, read func(int, int, int) Block) (Block, Liquid) {
			visits++
			if y != 0 || read(x, y, z) != reg.Air() {
				t.Error("unexpected structure coordinate or relative read")
			}
			return stone, nil
		}})
		if visits != 4 || tx.HighestBlock(0, 0) != y || c.blockVersion == version {
			t.Errorf("clipped structure visited %d cells or left stale column state", visits)
		}
		if len(c.pendingBlocks.updates) != 0 {
			t.Error("structure left a pending update that would overwrite its chunk packet")
		}
		if c.StateID(0, bottom, 0) != 1 {
			t.Error("structure cleared unrelated state metadata at column origin")
		}
		tx.SetBlock(p, nil, nil)
		idx := c.SubIndex(int16(y))
		c.CacheNetworkSubChunkPayload(idx, []byte{1})
		tx.BuildStructure(p, txTestStructure{[3]int{1, 1, 1}, func(int, int, int, func(int, int, int) Block) (Block, Liquid) {
			return nil, water
		}})
		if got, ok := tx.Liquid(p); !ok || got != water {
			t.Error("liquid-only structure failed to place water")
		}
		if _, ok := c.CachedNetworkSubChunkPayload(idx); ok {
			t.Error("liquid-only placement kept the dry subchunk payload")
		}
	})
}
