package world

import (
	"fmt"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/event"
	"github.com/dm-vev/adamant/server/world/chunk"
)

// Block reads a block from the position passed. If a chunk is not yet loaded
// at that position, the chunk is loaded, or generated if it could not be found
// in the world save, and the block returned.
func (tx *Tx) Block(pos cube.Pos) Block {
	return tx.block(pos)
}

// BlockLoaded returns the block at the position passed if the chunk containing it is already loaded. It returns false
// without loading or generating the chunk when the block is unavailable.
func (tx *Tx) BlockLoaded(pos cube.Pos) (Block, bool) {
	return tx.blockLoaded(pos)
}

// BlockRID returns the foreground block runtime ID at pos if pos is in bounds
// and its column is loaded and ready, without loading or generating chunks.
func (tx *Tx) BlockRID(pos cube.Pos) (uint32, bool) {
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
	return c.Block(uint8(pos[0]), int16(pos[1]), uint8(pos[2]), 0), true
}

// block reads a block from the position passed. If a chunk is not yet loaded
// at that position, the chunk is loaded, or generated if it could not be found
// in the world save, and the block returned.
func (tx *Tx) block(pos cube.Pos) Block {
	return tx.World().blockInChunk(tx.chunk(chunkPosFromBlockPos(pos)), pos)
}

// SetOpts holds several parameters that may be set to disable updates in the
// World of different kinds as a result of a call to SetBlock.
type SetOpts struct {
	// DisableBlockUpdates makes SetBlock not update any neighbouring blocks as
	// a result of the SetBlock call.
	DisableBlockUpdates bool
	// DisableLiquidDisplacement disables the displacement of liquid blocks to
	// the second layer (or back to the first layer, if it already was on the
	// second layer). Disabling this is not widely recommended unless
	// performance is very important, or where it is known no liquid can be
	// present anyway.
	DisableLiquidDisplacement bool
	// DisableRedstoneUpdates makes SetBlock not invalidate the redstone engine
	// around the changed block. This is used by the redstone engine while
	// applying its own block-state updates to avoid duplicate same-tick work.
	DisableRedstoneUpdates bool

	// Source mutations publish both native layers together and apply Java's
	// independent notification and block-entity side-effect flags.
	nativeState             *NativeState
	disableRemovalHandler   bool
	disablePlacementHandler bool
	disableViewUpdates      bool
	// circuitPublication marks the engine's own output, rather than an
	// external replacement that may recreate a native component.
	circuitPublication bool
}

// SetBlock writes a block to the position passed. If a chunk is not yet loaded
// at that position, the chunk is first loaded or generated if it could not be
// found in the world save. SetBlock panics if the block passed has not yet
// been registered using RegisterBlock(). Nil may be passed as the block to set
// the block to air.
//
// A SetOpts struct may be passed to additionally modify behaviour of SetBlock,
// specifically to improve performance under specific circumstances. Nil should
// be passed where performance is not essential, to make sure the world is
// updated adequately.
//
// SetBlock should be avoided in situations where performance is critical when
// needing to set a lot of blocks to the world. BuildStructure may be used
// instead.
func (tx *Tx) SetBlock(pos cube.Pos, b Block, opts *SetOpts) {
	tx.setBlock(pos, b, opts)
}

func (tx *Tx) setBlock(pos cube.Pos, b Block, opts *SetOpts) {
	w := tx.World()
	if pos.OutOfBounds(w.Range()) {
		// Fast way out.
		return
	}
	if tx.region != nil && !tx.regionWrites(pos) {
		// Capture a copy so normalising nil below does not move b to the heap.
		deferred := b
		tx.deferToOwner(func(tx *Tx) { tx.setBlock(pos, deferred, opts) })
		return
	}
	if b == nil {
		b = w.conf.Blocks.Air()
	}
	rid := w.conf.Blocks.BlockRuntimeID(b)
	tx.applyBlock(pos, rid, b, true, opts)
}

// SetBlockRID sets the block at pos directly from a registered runtime ID rid,
// avoiding BlockHash and runtime-ID map lookup overhead.
func (tx *Tx) SetBlockRID(pos cube.Pos, rid uint32, opts *SetOpts) {
	w := tx.World()
	if pos.OutOfBounds(w.Range()) {
		return
	}
	b, ok := w.conf.Blocks.BlockByRuntimeID(rid)
	if !ok {
		panic(fmt.Sprintf("world.SetBlockRID: unknown block runtime ID %d", rid))
	}
	if tx.region != nil && !tx.regionWrites(pos) {
		tx.deferToOwner(func(tx *Tx) { tx.SetBlockRID(pos, rid, opts) })
		return
	}
	tx.applyBlock(pos, rid, b, false, opts)
}

func (tx *Tx) applyBlock(pos cube.Pos, rid uint32, b Block, customBlock bool, opts *SetOpts) {
	w := tx.World()
	if tx.region != nil {
		tx.lockShared()
		defer tx.unlockShared()
	}
	var defaultOpts SetOpts
	if opts == nil {
		opts = &defaultOpts
	}

	x, y, z := uint8(pos[0]), int16(pos[1]), uint8(pos[2])
	c := tx.chunk(chunkPosFromBlockPos(pos))

	oldRID := c.Block(x, y, z, 0)
	if opts.nativeState == nil && oldRID == rid && w.canSkipSameRID(c, pos, rid) {
		return
	}
	afterFlags := w.conf.Blocks.BlockFlags(rid)
	oldFlags := w.conf.Blocks.BlockFlags(oldRID)
	newIsNBT := afterFlags.IsNBT()
	if !customBlock && newIsNBT {
		if nb, ok := b.(NBTer); ok {
			if decoded, ok := DecodeNBT(nb, map[string]any{}, w.conf.Blocks).(Block); ok {
				b = decoded
			}
		}
	}

	oldBlock := w.conf.Blocks.BlockByRuntimeIDOrAir(oldRID)
	var hadBlockEntity bool
	if len(c.BlockEntities) != 0 {
		if oldEntity, ok := c.BlockEntities[pos]; ok {
			oldBlock = oldEntity
			hadBlockEntity = true
		}
	}
	if event.HasListeners[BlockChangeEvent](w.events) {
		ev := BlockChangeEvent{
			Tx:     tx,
			Pos:    pos,
			Old:    oldBlock,
			New:    b,
			OldRID: oldRID,
			NewRID: rid,
		}
		if !event.Emit(w.events, &ev) {
			return
		}
	}

	b = w.replacePositionTrackingBlock(tx, pos, oldBlock, b)
	if handler, ok := oldBlock.(BlockRemovalHandler); ok && !opts.disableRemovalHandler {
		handler.Removed(pos, tx, b)
	}

	oldLight := w.cellLightAt(c, pos)

	c.setModified()
	if opts.nativeState == nil {
		c.SetBlock(x, y, z, 0, rid)
	} else {
		SetNativeState(c.Chunk, x, y, z, *opts.nativeState)
		c.surfaceBlockSet(x, y, z, opts.nativeState.Block)
	}
	if _, pending := c.missingBlockStates[pos]; pending && c.CanonicalizeMissingBlockState(pos, 0) {
		delete(c.missingBlockStates, pos)
	}
	c.blockVersion = blockVersionClock.Add(1)
	c.invalidateRandomTickSubChunks()
	c.invalidateSubChunkHeightMaps()
	c.invalidateSubChunk(c.SubIndex(y))
	applyBlockEntityChange(c, pos, b, newIsNBT, hadBlockEntity)
	w.forgetReplacedFaultyActor(c, pos)
	if len(w.blockFaults.m) != 0 {
		w.blockSet(pos, b)
	}

	if !opts.DisableLiquidDisplacement {
		b = w.displaceLiquidOnSet(c, pos, b, rid, oldRID)
	}
	tx.postApplyBlock(c, pos, oldLight, oldBlock, b, oldFlags, afterFlags, opts)
}

func (tx *Tx) postApplyBlock(c *Column, pos cube.Pos, oldLight chunk.LightProperties, oldBlock, b Block, oldFlags, afterFlags BlockFlags, opts *SetOpts) {
	w := tx.World()
	w.relightIfChanged(c, pos, oldLight)
	if afterFlags.IsRedstoneRelevant() || oldFlags.IsRedstoneRelevant() {
		w.redstone.forget(pos)
	}
	w.redstone.replaceCircuit(pos, oldBlock, b, opts.circuitPublication)

	if !opts.disableViewUpdates {
		w.viewBlockUpdate(c, pos, b, 0)
		if opts.nativeState != nil {
			w.viewBlockUpdate(c, pos, w.conf.Blocks.BlockByRuntimeIDOrAir(opts.nativeState.Liquid), 1)
		}
	}
	if !opts.DisableBlockUpdates {
		tx.updateAroundSetBlock(pos, oldBlock, b)
	}
	if !opts.DisableRedstoneUpdates {
		w.redstone.invalidateAroundBlockChange(pos, oldBlock, b, RedstoneUpdateCauseBlockUpdate, w.Range())
	}
	w.updatePOI(pos, b)
	if handler, ok := b.(PlacementHandler); ok && !opts.disablePlacementHandler {
		handler.Placed(pos, tx, oldBlock)
	}
}

func applyBlockEntityChange(c *Column, pos cube.Pos, b Block, newIsNBT, hadBlockEntity bool) {
	if newIsNBT {
		c.updateBlockEntity(pos, b)
	} else if hadBlockEntity {
		c.updateBlockEntity(pos, nil)
	}
	if hadBlockEntity || newIsNBT {
		c.invalidateBlockEntityPayloads()
	}
}

// forgetReplacedFaultyActor forgets the block entity of the column c at pos
// that panicked if it was removed or replaced.
func (w *World) forgetReplacedFaultyActor(c *Column, pos cube.Pos) {
	if len(c.faultyActors) == 0 {
		return
	}
	if a, ok := c.faultyActors[pos]; ok && c.tickerBlockEntityVersions[pos] != a.version {
		w.forgetActor(c, pos)
	}
}

// canSkipSameRID checks a matching foreground RID. Block entity data,
// a second layer or a pending state may still require a write.
func (w *World) canSkipSameRID(c *Column, pos cube.Pos, rid uint32) bool {
	x, y, z := uint8(pos[0]), int16(pos[1]), uint8(pos[2])
	if w.conf.Blocks.NBTBlock(rid) || c.Block(x, y, z, 1) != w.conf.Blocks.AirRuntimeID() {
		return false
	}
	_, pending := c.missingBlockStates[pos]
	return !pending
}

// SetBlockEntity updates block entity data without notifying viewers, updating
// neighbouring blocks or invalidating redstone. The chunk is marked modified.
// It falls back to SetBlock if b has no block entity data or its state differs.
func (tx *Tx) SetBlockEntity(pos cube.Pos, b Block) {
	tx.setBlockEntity(pos, b)
}

// setBlockEntity updates block entity data without triggering block updates.
func (tx *Tx) setBlockEntity(pos cube.Pos, b Block) {
	w := tx.World()
	if pos.OutOfBounds(w.Range()) {
		// Fast way out.
		return
	}
	if tx.region != nil {
		if !tx.regionWrites(pos) {
			tx.deferToOwner(func(tx *Tx) { tx.setBlockEntity(pos, b) })
			return
		}
		tx.lockShared()
		defer tx.unlockShared()
	}
	c := tx.chunk(chunkPosFromBlockPos(pos))

	rid := w.conf.Blocks.BlockRuntimeID(b)
	if !w.conf.Blocks.NBTBlock(rid) || c.Block(uint8(pos[0]), int16(pos[1]), uint8(pos[2]), 0) != rid {
		tx.setBlock(pos, b, nil)
		return
	}
	replacement := w.replacePositionTrackingBlock(tx, pos, c.BlockEntities[pos], b)
	c.updateBlockEntity(pos, replacement)
	// Chunk and sub-chunk responses cache encoded block entities.
	c.invalidateBlockEntityPayloads()
	c.setModified()
}
