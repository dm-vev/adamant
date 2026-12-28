package world

import (
	"fmt"
	"slices"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/go-gl/mathgl/mgl64"
)

// ReadView reads the blocks of a world from any goroutine while the world's
// owner waits for a parallel phase it started, during which nothing writes
// to the world. It only reads columns that are loaded and settled: it never
// loads, generates or completes a column, and keeps its own cache, so views
// on different goroutines share no mutable state. A read it cannot answer
// that way returns air and marks the view missed, telling the caller to do
// the work on the owner instead.
//
// A ReadView must only be used within the parallel phase of the world it was
// made for.
type ReadView struct {
	w      *World
	cache  chunkCache
	missed bool
	// tracking makes the view list the columns it reads in tracked.
	tracking bool
	tracked  []ChunkPos
	// locals are the values Local keeps for the worker using the view.
	locals    map[any]any
	lastLocal lastLocal
}

// NewReadView returns a view of the world of tx for a parallel phase tx's
// owner runs. Each goroutine must use its own view.
func (tx *Tx) NewReadView() *ReadView {
	return &ReadView{w: tx.World(), locals: make(map[any]any)}
}

// Reset clears the missed state of the view and stops tracking, as before
// reading for another caller.
func (v *ReadView) Reset() {
	v.missed, v.tracking, v.tracked = false, false, v.tracked[:0]
}

// Track makes the view list the columns it reads from now on, as Tracked
// returns them, so that a result read through it can be checked against
// their block versions later.
func (v *ReadView) Track() {
	v.tracking, v.tracked = true, v.tracked[:0]
}

// Tracked returns the columns read since Track. The slice is reused by the
// view.
func (v *ReadView) Tracked() []ChunkPos {
	return v.tracked
}

// World returns the world the view reads, for its settings: its blocks and
// entities must be read through the view.
func (v *ReadView) World() *World {
	return v.w
}

// EntityVelocity returns the velocity of the entity of h if it is in the
// world of the view.
func (v *ReadView) EntityVelocity(h *EntityHandle) (mgl64.Vec3, bool) {
	if h == nil || h.state == nil || h.w != v.w {
		return mgl64.Vec3{}, false
	}
	return h.data.Vel, true
}

// EntityPosition returns the position of the entity of h if it is in the
// world of the view.
func (v *ReadView) EntityPosition(h *EntityHandle) (mgl64.Vec3, bool) {
	if h == nil || h.state == nil || h.w != v.w {
		return mgl64.Vec3{}, false
	}
	return h.data.Pos, true
}

// Missed reports whether a read since the last Reset needed a column the
// view could not read.
func (v *ReadView) Missed() bool {
	return v.missed
}

// column returns the settled column at pos, or nil if there is none.
func (v *ReadView) column(pos ChunkPos) *Column {
	for i := range v.cache.slots {
		if v.cache.slots[i].col != nil && v.cache.slots[i].pos == pos {
			if v.tracking && !slices.Contains(v.tracked, pos) {
				v.tracked = append(v.tracked, pos)
			}
			return v.cache.slots[i].col
		}
	}
	c, ok := v.w.chunks[pos]
	if !ok || !c.settled {
		v.missed = true
		return nil
	}
	v.cache.put(pos, c)
	if v.tracking && !slices.Contains(v.tracked, pos) {
		v.tracked = append(v.tracked, pos)
	}
	return c
}

// Range returns the vertical range of the world.
func (v *ReadView) Range() cube.Range {
	return v.w.ra
}

// Block returns the block at pos, as Tx.Block does for a settled column.
func (v *ReadView) Block(pos cube.Pos) Block {
	if pos.OutOfBounds(v.w.ra) {
		return v.w.conf.Blocks.Air()
	}
	c := v.column(chunkPosFromBlockPos(pos))
	if c == nil {
		return v.w.conf.Blocks.Air()
	}
	rid := c.Block(uint8(pos[0]), int16(pos[1]), uint8(pos[2]), 0)
	if v.w.conf.Blocks.NBTBlock(rid) {
		if b, ok := c.BlockEntities[pos]; ok {
			return b
		}
		// Tx.Block would store default data for the block first.
		v.missed = true
	}
	return v.w.conf.Blocks.BlockByRuntimeIDOrAir(rid)
}

// BlockLoaded returns the block at pos, as Tx.BlockLoaded does for a settled
// column. A column that is not loaded misses rather than reading as air, as
// a result read from it would not notice the column loading later.
func (v *ReadView) BlockLoaded(pos cube.Pos) (Block, bool) {
	if pos.OutOfBounds(v.w.ra) {
		return v.w.conf.Blocks.Air(), false
	}
	if v.column(chunkPosFromBlockPos(pos)) == nil {
		return v.w.conf.Blocks.Air(), false
	}
	return v.Block(pos), true
}

// BlockRID returns the foreground block runtime ID at pos if pos is in bounds
// and its column is settled, marking the view missed if the column is absent.
func (v *ReadView) BlockRID(pos cube.Pos) (uint32, bool) {
	if pos.OutOfBounds(v.w.ra) {
		return 0, false
	}
	c := v.column(chunkPosFromBlockPos(pos))
	if c == nil {
		return 0, false
	}
	return c.Block(uint8(pos[0]), int16(pos[1]), uint8(pos[2]), 0), true
}

// BlockStateID returns the canonical source state of the block at pos, as
// Tx.BlockStateID does for a settled column.
func (v *ReadView) BlockStateID(pos cube.Pos) (uint32, error) {
	var c *Column
	if !pos.OutOfBounds(v.w.ra) {
		if c = v.column(chunkPosFromBlockPos(pos)); c == nil {
			return 0, fmt.Errorf("column of %v is not readable", pos)
		}
	}
	id := v.w.canonicalStateIDInColumn(c, pos)
	if _, ok := gamedata.BlockStateName(id); !ok {
		return 0, fmt.Errorf("Java block state at %v has no canonical source identity", pos)
	}
	return id, nil
}

// Liquid returns the liquid at pos in any layer, as Tx.Liquid does for a
// settled column.
func (v *ReadView) Liquid(pos cube.Pos) (Liquid, bool) {
	if pos.OutOfBounds(v.w.ra) {
		return nil, false
	}
	c := v.column(chunkPosFromBlockPos(pos))
	if c == nil {
		return nil, false
	}
	return v.w.liquidInColumn(c, pos)
}

// LiquidRID returns the runtime ID of the liquid at pos in layer 0 or layer 1
// for a settled column, marking the view missed if the column is absent.
func (v *ReadView) LiquidRID(pos cube.Pos) (uint32, bool) {
	if pos.OutOfBounds(v.w.ra) {
		return 0, false
	}
	c := v.column(chunkPosFromBlockPos(pos))
	if c == nil {
		return 0, false
	}
	return v.w.liquidRIDInColumn(c, pos)
}

// MayContainLiquid reports whether a block from lo to hi, inclusive, may
// hold a liquid, as Tx.MayContainLiquid does for settled columns.
func (v *ReadView) MayContainLiquid(lo, hi cube.Pos) bool {
	minY, maxY := max(lo[1], v.w.ra[0]), min(hi[1], v.w.ra[1])
	if minY > maxY || lo[0] > hi[0] || lo[2] > hi[2] {
		return false
	}
	minX, minZ, maxX, maxZ := int64(lo[0]>>4), int64(lo[2]>>4), int64(hi[0]>>4), int64(hi[2]>>4)
	if _, ok := chunkRectCount64(minX, minZ, maxX, maxZ, maxLiquidQueryChunks); !ok {
		return true
	}
	for cx := minX; cx <= maxX; cx++ {
		for cz := minZ; cz <= maxZ; cz++ {
			c := v.column(ChunkPos{int32(cx), int32(cz)})
			if c == nil {
				// Not knowing, the caller reads every block and misses.
				return true
			}
			if v.w.subChunksMayContainLiquid(c, minY, maxY) {
				return true
			}
		}
	}
	return false
}

// ColumnBlockVersion returns the block version of the settled column at pos.
func (v *ReadView) ColumnBlockVersion(pos ChunkPos) (uint64, bool) {
	c := v.column(pos)
	if c == nil {
		return 0, false
	}
	return c.blockVersion, true
}

// Prefetcher is implemented by entities that read part of what their next
// tick reads in the parallel phase before the entities of a world tick.
// Prefetch runs on any goroutine with the entity the world keeps for the
// handle and a view of its own. It must only read: the entity itself, other
// entities and the world through v, never through a transaction.
type Prefetcher interface {
	Prefetch(self Entity, v *ReadView)
}
