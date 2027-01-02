package world

import (
	"context"
	"slices"

	"github.com/dm-vev/adamant/server/block/cube"
)

// blockState is the block changes yet to be shown to viewers and what the world
// caches by block state.
type blockState struct {
	// blockUpdates holds the columns whose viewers are yet to be shown
	// changes of their blocks.
	blockUpdates blockUpdateQueue
	// gameEventBlocks caches the game event flags of block runtime IDs.
	gameEventBlocks ridCache[uint8]
	heightmapTags   [2]ridCache[bool]
}

// blockLoaded reads a block from a position only if its chunk is already loaded.
func (w *World) blockLoaded(pos cube.Pos) (Block, bool) {
	if pos.OutOfBounds(w.ra) {
		return w.conf.Blocks.Air(), false
	}
	c, ok := w.chunks[chunkPosFromBlockPos(pos)]
	if !ok || !c.Ready() {
		return w.conf.Blocks.Air(), false
	}
	return w.loadedBlockIn(c, pos), true
}

// loadedBlockIn reads the block at pos from the ready column c holding it
// without storing anything in c.
func (w *World) loadedBlockIn(c *Column, pos cube.Pos) Block {
	rid := c.Block(uint8(pos[0]), int16(pos[1]), uint8(pos[2]), 0)
	if w.conf.Blocks.NBTBlock(rid) {
		if b, ok := c.BlockEntities[pos]; ok {
			// Whoever reads a block entity may change it, as a container
			// handed out is filled, without setting it again.
			c.touch()
			return b
		}
	}
	return w.conf.Blocks.BlockByRuntimeIDOrAir(rid)
}

// reconcileMissingBlockStates applies only opted-in missing-state reconstruction. It runs on the world owner after a
// chunk becomes ready, and revisits pending states in the chunk and its surrounding chunks.
func (w *World) reconcileMissingBlockStates(pos ChunkPos) {
	type candidate struct {
		column     *Column
		pos        cube.Pos
		properties []string
		order      int
	}
	candidates := make([]candidate, 0)
	for _, offset := range [...]ChunkPos{{}, {-1, 0}, {1, 0}, {0, -1}, {0, 1}, {-1, -1}, {-1, 1}, {1, -1}, {1, 1}} {
		candidatePos := ChunkPos{pos[0] + offset[0], pos[1] + offset[1]}
		col, ok := w.chunks[candidatePos]
		if !ok || !col.Ready() || len(col.missingBlockStates) == 0 {
			continue
		}
		for blockPos, state := range col.missingBlockStates {
			current, loaded := w.blockLoaded(blockPos)
			if !loaded {
				continue
			}
			reconstructor, ok := current.(MissingStateReconstructor)
			if !ok {
				if col.CanonicalizeMissingBlockState(blockPos, 0) {
					col.setModified()
					col.blockVersion = blockVersionClock.Add(1)
					delete(col.missingBlockStates, blockPos)
				}
				continue
			}
			candidates = append(candidates, candidate{
				column: col, pos: blockPos, properties: state.properties,
				order: reconstructor.ReconstructionOrder(),
			})
		}
	}
	if len(candidates) == 0 {
		return
	}
	slices.SortFunc(candidates, func(a, b candidate) int {
		if a.order < b.order {
			return -1
		}
		if a.order > b.order {
			return 1
		}
		for _, axis := range [...]int{1, 0, 2} {
			if a.pos[axis] < b.pos[axis] {
				return -1
			}
			if a.pos[axis] > b.pos[axis] {
				return 1
			}
		}
		return 0
	})
	for _, candidate := range candidates {
		current, loaded := w.blockLoaded(candidate.pos)
		if !loaded {
			continue
		}
		reconstructor, ok := current.(MissingStateReconstructor)
		if !ok {
			continue
		}
		source := &loadedWorldSource{w: w, complete: true, order: candidate.order}
		updated, retained := w.retainedCanonicalBlock(candidate.column, candidate.pos, current)
		if !retained {
			updated = reconstructor.ReconstructMissingState(candidate.pos, candidate.properties, source)
		}
		if updated == nil || !source.complete {
			continue
		}
		rid := w.conf.Blocks.BlockRuntimeID(updated)
		oldRID := candidate.column.Block(uint8(candidate.pos[0]), int16(candidate.pos[1]), uint8(candidate.pos[2]), 0)
		if oldRID != rid {
			oldLight := w.cellLightAt(candidate.column, candidate.pos)
			candidate.column.SetBlock(uint8(candidate.pos[0]), int16(candidate.pos[1]), uint8(candidate.pos[2]), 0, rid)
			w.relightIfChanged(candidate.column, candidate.pos, oldLight)
			candidate.column.invalidateRandomTickSubChunks()
			candidate.column.invalidateSubChunkHeightMaps()
			candidate.column.invalidateSubChunk(candidate.column.SubIndex(int16(candidate.pos[1])))
			candidate.column.setModified()
			w.viewBlockUpdate(candidate.column, candidate.pos, updated, 0)
		}
		if candidate.column.CanonicalizeMissingBlockState(candidate.pos, 0) {
			candidate.column.setModified()
			candidate.column.blockVersion = blockVersionClock.Add(1)
			delete(candidate.column.missingBlockStates, candidate.pos)
		}
	}
}

// blockInChunk reads a block from a chunk at the position passed. The block
// is assumed to be within the chunk passed.
func (w *World) blockInChunk(c *Column, pos cube.Pos) Block {
	if pos.OutOfBounds(w.ra) {
		// Fast way out.
		return w.conf.Blocks.Air()
	}
	rid := c.Block(uint8(pos[0]), int16(pos[1]), uint8(pos[2]), 0)
	if w.conf.Blocks.NBTBlock(rid) {
		// The block was also a block entity, so we look it up in the block
		// entity map. Whoever reads it may change it without setting it
		// again, as a chest opened is filled.
		if b, ok := c.BlockEntities[pos]; ok {
			c.touch()
			return b
		}
		// Despite being a block with NBT, the block didn't actually have any
		// stored NBT yet. We add it here and update the block.
		if nb, ok := w.conf.Blocks.BlockByRuntimeIDOrAir(rid).(NBTer); ok {
			if nbtB, ok := DecodeNBT(nb, map[string]any{}, w.conf.Blocks).(Block); ok {
				nbtB = restoreCanonicalBlockActor(c.Chunk, pos, nbtB)
				c.updateBlockEntity(pos, nbtB)
				c.invalidateBlockEntityPayloads()
				w.viewBlockUpdate(c, pos, nbtB, 0)
				return nbtB
			}
		}
		return w.conf.Blocks.BlockByRuntimeIDOrAir(rid)
	}
	return w.conf.Blocks.BlockByRuntimeIDOrAir(rid)
}

// HighestLightBlocker gets the Y value of the highest fully light blocking
// block at the x and z values passed in the World. It must not be called from
// within a transaction; use Tx.HighestLightBlocker instead.
func (w *World) HighestLightBlocker(x, z int) int {
	y, _ := Call(context.Background(), w, func(tx *Tx) (int, error) {
		return tx.highestLightBlocker(x, z), nil
	})
	return y
}

func (w *World) replacePositionTrackingBlock(tx *Tx, pos cube.Pos, old, replacement Block) Block {
	oldTracked, oldOK := old.(PositionTrackingBlock)
	newTracked, newOK := replacement.(PositionTrackingBlock)
	if oldOK && oldTracked.TrackingHandle() != 0 && (!newOK || newTracked.TrackingHandle() != oldTracked.TrackingHandle()) {
		// Untracking tells every viewer of the world.
		tx.deferToOwner(func(*Tx) { w.UntrackPosition(pos) })
	}
	if newOK && newTracked.TrackingHandle() != 0 {
		return newTracked.WithTrackingHandle(w.TrackPosition(pos, newTracked.TrackingHandle()))
	}
	return replacement
}

// liquidRIDInColumn returns the runtime ID of the liquid at pos in layer 0 or
// layer 1 of column c, or (0, false) if neither layer holds a liquid.
func (w *World) liquidRIDInColumn(c *Column, pos cube.Pos) (uint32, bool) {
	sub := c.Sub()[c.SubIndex(int16(pos[1]))]
	layers := sub.Layers()
	if len(layers) == 0 {
		return 0, false
	}
	x, y, z := uint8(pos[0]), uint8(pos[1]), uint8(pos[2])
	id := layers[0].At(x, y, z)
	if w.conf.Blocks.LiquidBlock(id) {
		return id, true
	}
	if len(layers) > 1 {
		id = layers[1].At(x, y, z)
		if w.conf.Blocks.LiquidBlock(id) {
			return id, true
		}
	}
	return 0, false
}

// liquidInColumn returns the liquid at pos in any layer of the column c
// holding it.
func (w *World) liquidInColumn(c *Column, pos cube.Pos) (Liquid, bool) {
	id, ok := w.liquidRIDInColumn(c, pos)
	if !ok {
		return nil, false
	}
	b, ok := w.conf.Blocks.BlockByRuntimeID(id)
	if !ok {
		w.log.Error("Liquid: no block with runtime ID", "ID", id)
		return nil, false
	}
	liq, ok := b.(Liquid)
	return liq, ok
}

// subChunksMayContainLiquid reports whether a palette of a layer of the sub
// chunks of c from minY to maxY, both within the world's range, holds a
// liquid.
func (w *World) subChunksMayContainLiquid(c *Column, minY, maxY int) bool {
	subs := c.Sub()
	for i := c.SubIndex(int16(minY)); i <= c.SubIndex(int16(maxY)); i++ {
		for _, layer := range subs[i].Layers() {
			palette := layer.Palette()
			for j := range palette.Len() {
				if w.conf.Blocks.LiquidBlock(palette.Value(uint16(j))) {
					return true
				}
			}
		}
	}
	return false
}

// removeLiquids removes any liquid blocks that may be present at a specific
// block position in the chunk passed. The bool returned specifies if no blocks
// were left on the foreground layer.
func (w *World) removeLiquids(c *Column, pos cube.Pos) bool {
	x, y, z := uint8(pos[0]), int16(pos[1]), uint8(pos[2])
	air := w.conf.Blocks.Air()

	noneLeft := false
	if noLeft, changed := w.removeLiquidOnLayer(c, x, y, z, 0); noLeft {
		if changed {
			w.viewBlockUpdate(c, pos, air, 0)
		}
		noneLeft = true
	}
	if _, changed := w.removeLiquidOnLayer(c, x, y, z, 1); changed {
		w.viewBlockUpdate(c, pos, air, 1)
	}
	return noneLeft
}

// removeLiquidOnLayer removes a liquid block from a specific layer in the
// chunk passed, returning true if successful.
func (w *World) removeLiquidOnLayer(c *Column, x uint8, y int16, z, layer uint8) (bool, bool) {
	id := c.Block(x, y, z, layer)
	airRID := w.conf.Blocks.AirRuntimeID()

	b, ok := w.conf.Blocks.BlockByRuntimeID(id)
	if !ok {
		w.log.Error("removeLiquidOnLayer: no block with runtime ID", "ID", id)
		return false, false
	}
	if _, ok := b.(Liquid); ok {
		c.SetBlock(x, y, z, layer, airRID)
		c.invalidateRandomTickSubChunks()
		c.invalidateSubChunkHeightMaps()
		c.invalidateSubChunk(c.SubIndex(y))
		c.setModified()
		return true, true
	}
	return id == airRID, false
}

// pendingMissingBlockState retains a partial state until its horizontal neighbours are available.
type pendingMissingBlockState struct {
	properties []string
}
