package world

import (
	"math"

	"github.com/dm-vev/adamant/server/block/cube"
)

// Liquid attempts to return a Liquid block at the position passed. This
// Liquid may be in the foreground or in any other layer. If found, the Liquid
// is returned. If not, the bool returned is false.
func (tx *Tx) Liquid(pos cube.Pos) (Liquid, bool) {
	return tx.liquid(pos)
}

// LiquidRID returns the runtime ID of a liquid in layer 0 or layer 1 at pos if
// pos is in bounds, its column is loaded and ready, and a liquid is present,
// without loading or generating chunks.
func (tx *Tx) LiquidRID(pos cube.Pos) (uint32, bool) {
	if tx.closed {
		panic("world.Tx: use of transaction after transaction finishes is not permitted")
	}
	w := tx.w
	if pos[1] > w.ra[1] || pos[1] < w.ra[0] {
		return 0, false
	}
	cp := ChunkPos{int32(pos[0] >> 4), int32(pos[2] >> 4)}
	var c *Column
	if tx.region == nil && tx.cacheVersion == w.chunksVersion && tx.chunkCache.last.col != nil && tx.chunkCache.last.pos == cp {
		c = tx.chunkCache.last.col
	} else {
		var ok bool
		c, ok = tx.readyColumn(cp)
		if !ok {
			return 0, false
		}
	}
	return w.liquidRIDInColumn(c, pos)
}

// MayContainLiquid reports whether any block from lo to hi, inclusive, may
// hold a liquid. It is false only if none can, so a false result spares
// asking Liquid of every block. Like Liquid, it loads the chunks.
func (tx *Tx) MayContainLiquid(lo, hi cube.Pos) bool {
	return tx.mayContainLiquid(lo, hi)
}

// SetLiquid sets a Liquid at a specific position in the World. Unlike
// SetBlock, SetLiquid will not necessarily overwrite any existing blocks. It
// will instead be in the same position as a block currently there, unless
// there already is a Liquid at that position, in which case it will be
// overwritten. If nil is passed for the Liquid, any Liquid currently present
// will be removed.
func (tx *Tx) SetLiquid(pos cube.Pos, b Liquid) {
	tx.setLiquid(pos, b)
}

// liquid attempts to return a Liquid block at the position passed. This
// Liquid may be in the foreground or in any other layer. If found, the Liquid
// is returned. If not, the bool returned is false.
func (tx *Tx) liquid(pos cube.Pos) (Liquid, bool) {
	w := tx.World()
	if pos.OutOfBounds(w.Range()) {
		// Fast way out.
		return nil, false
	}
	return w.liquidInColumn(tx.chunk(chunkPosFromBlockPos(pos)), pos)
}

const (
	maxLoadAreaChunks    = 1 << 14
	maxLiquidQueryChunks = 1024
)

func chunkRectCount64(minX, minZ, maxX, maxZ, limit int64) (int64, bool) {
	if minX > maxX || minZ > maxZ || minX < math.MinInt32 || maxX > math.MaxInt32 || minZ < math.MinInt32 || maxZ > math.MaxInt32 {
		return 0, false
	}
	dx := maxX - minX + 1
	dz := maxZ - minZ + 1
	if dx <= 0 || dz <= 0 || dx > limit || dz > limit/dx {
		return 0, false
	}
	return dx * dz, true
}

// mayContainLiquid reports whether a block from lo to hi, inclusive, may
// hold a liquid: it is false only if none of the sub chunks the range
// touches has a liquid in the palette of any of its layers.
func (tx *Tx) mayContainLiquid(lo, hi cube.Pos) bool {
	w := tx.World()
	r := w.Range()
	minY, maxY := max(lo[1], r[0]), min(hi[1], r[1])
	if minY > maxY || !validChunkArea(lo, hi) {
		return false
	}
	minX, minZ, maxX, maxZ := int64(lo[0]>>4), int64(lo[2]>>4), int64(hi[0]>>4), int64(hi[2]>>4)
	if _, ok := chunkRectCount64(minX, minZ, maxX, maxZ, maxLiquidQueryChunks); !ok {
		return true
	}
	for cx := minX; cx <= maxX; cx++ {
		for cz := minZ; cz <= maxZ; cz++ {
			if w.subChunksMayContainLiquid(tx.chunk(ChunkPos{int32(cx), int32(cz)}), minY, maxY) {
				return true
			}
		}
	}
	return false
}

func (tx *Tx) setLiquid(pos cube.Pos, b Liquid) {
	w := tx.World()
	if pos.OutOfBounds(w.Range()) {
		// Fast way out.
		return
	}
	if tx.region != nil {
		if !tx.regionWrites(pos) {
			tx.deferToOwner(func(tx *Tx) { tx.setLiquid(pos, b) })
			return
		}
		tx.lockShared()
		defer tx.unlockShared()
	}
	c := tx.chunk(chunkPosFromBlockPos(pos))
	x, y, z := uint8(pos[0]), int16(pos[1]), uint8(pos[2])
	var rid uint32
	if b != nil {
		if !replaceable(w, c, pos, b) {
			if displacer, ok := w.blockInChunk(c, pos).(LiquidDisplacer); !ok || !displacer.CanDisplace(b) {
				return
			}
		}
		rid = w.conf.Blocks.BlockRuntimeID(b)
		l0, l1 := c.Block(x, y, z, 0), c.Block(x, y, z, 1)
		if (l0 == rid && l1 == w.conf.Blocks.AirRuntimeID()) || (l1 == rid && !w.conf.Blocks.LiquidBlock(l0)) {
			return
		}
	}

	// Rejected and unchanged placements need neither light lookup.
	defer w.relightIfChanged(c, pos, w.cellLightAt(c, pos))
	if b == nil {
		// A dry removal still sends neighbour notifications without
		// dirtying the column. Only an actual removal advances the version.
		version := c.blockVersion
		w.removeLiquids(c, pos)
		if c.blockVersion != version {
			c.setModified()
		}
	} else {
		layer := uint8(0)
		if !w.removeLiquids(c, pos) {
			layer = 1
		}
		c.SetBlock(x, y, z, layer, rid)
		c.invalidateRandomTickSubChunks()
		c.invalidateSubChunkHeightMaps()
		c.invalidateSubChunk(c.SubIndex(y))
		w.viewBlockUpdate(c, pos, b, int(layer))
		c.setModified()
	}

	tx.doBlockUpdatesAround(pos)
	w.redstone.invalidateAround(pos, pos, RedstoneUpdateCauseBlockUpdate, w.Range())
	if handler, ok := b.(LiquidPlacementHandler); ok {
		handler.LiquidPlaced(pos, tx)
	}
}

// additionalLiquid checks if the block at a position has additional liquid on
// another layer and returns the liquid if so.
func (tx *Tx) additionalLiquid(pos cube.Pos) (Liquid, bool) {
	w := tx.World()
	if pos.OutOfBounds(w.Range()) {
		// Fast way out.
		return nil, false
	}
	c := tx.chunk(chunkPosFromBlockPos(pos))
	id := c.Block(uint8(pos[0]), int16(pos[1]), uint8(pos[2]), 1)

	b, ok := w.conf.Blocks.BlockByRuntimeID(id)
	if !ok {
		w.log.Error("additionalLiquid: no block with runtime ID", "ID", id)
		return nil, false
	}
	liq, ok := b.(Liquid)
	return liq, ok
}

func (w *World) displaceLiquidOnSet(c *Column, pos cube.Pos, b Block, rid, before uint32) Block {
	x, y, z := uint8(pos[0]), int16(pos[1]), uint8(pos[2])
	var secondLayer Block
	airRID := w.conf.Blocks.AirRuntimeID()
	if rid == airRID {
		if li := c.Block(x, y, z, 1); li != airRID {
			c.SetBlock(x, y, z, 0, li)
			c.SetBlock(x, y, z, 1, airRID)
			secondLayer = w.conf.Blocks.Air()
			b = w.conf.Blocks.BlockByRuntimeIDOrAir(li)
		}
	} else if w.conf.Blocks.LiquidDisplacingBlock(rid) {
		if w.conf.Blocks.LiquidBlock(before) {
			l := w.conf.Blocks.BlockByRuntimeIDOrAir(before)
			if displacer, ok := b.(LiquidDisplacer); ok {
				if liq, ok := l.(Liquid); ok && displacer.CanDisplace(liq) {
					c.SetBlock(x, y, z, 1, before)
					secondLayer = l
				}
			}
		}
	} else if li := c.Block(x, y, z, 1); li != airRID {
		c.SetBlock(x, y, z, 1, airRID)
		secondLayer = w.conf.Blocks.Air()
	}
	if secondLayer != nil {
		w.viewBlockUpdate(c, pos, secondLayer, 1)
	}
	return b
}
