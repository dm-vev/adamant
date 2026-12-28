package world

import (
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/event"
	"github.com/dm-vev/adamant/server/world/chunk"
)

// block reads a block from the position passed. If a chunk is not yet loaded
// at that position, the chunk is loaded, or generated if it could not be found
// in the world save, and the block returned.
func (tx *Tx) block(pos cube.Pos) Block {
	return tx.World().blockInChunk(tx.chunk(chunkPosFromBlockPos(pos)), pos)
}

// biome reads the Biome at the position passed. If a chunk is not yet loaded
// at that position, the chunk is loaded, or generated if it could not be found
// in the world save, and the Biome returned.
func (tx *Tx) biome(pos cube.Pos) Biome {
	if pos.OutOfBounds(tx.Range()) {
		// Fast way out.
		return ocean()
	}
	id := int(tx.chunk(chunkPosFromBlockPos(pos)).Biome(uint8(pos[0]), int16(pos[1]), uint8(pos[2])))
	b, ok := BiomeByID(id)
	if !ok {
		tx.World().log.Error("biome not found by ID", "ID", id)
		return unknownBiome{id: id}
	}
	return b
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

// setBlock writes a block to the position passed. If a chunk is not yet loaded
// at that position, the chunk is first loaded or generated if it could not be
// found in the world save. setBlock panics if the block passed has not yet
// been registered using RegisterBlock(). Nil may be passed as the block to set
// the block to air.
//
// A SetOpts struct may be passed to additionally modify behaviour of setBlock,
// specifically to improve performance under specific circumstances. Nil should
// be passed where performance is not essential, to make sure the world is
// updated adequately.
//
// setBlock should be avoided in situations where performance is critical when
// needing to set a lot of blocks to the world. BuildStructure may be used
// instead.
func (tx *Tx) setBlock(pos cube.Pos, b Block, opts *SetOpts) {
	w := tx.World()
	if pos.OutOfBounds(w.Range()) {
		// Fast way out.
		return
	}
	if tx.region != nil && !tx.regionWrites(pos) {
		tx.deferToOwner(func(tx *Tx) { tx.setBlock(pos, b, opts) })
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
	if opts.nativeState == nil && w.sameBlockState(c, pos, rid) {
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

	var before uint32
	if rid != w.conf.Blocks.AirRuntimeID() && !opts.DisableLiquidDisplacement {
		before = oldRID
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
		b = w.displaceLiquidOnSet(c, pos, b, rid, before)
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

// sameBlockState reports whether setting the block of runtime ID rid at pos
// of the column c changes nothing, as LevelChunk.setBlockState returns null
// for the state the block has and Level.setBlock false: no viewer is sent the
// block and no neighbour is updated. Blocks with block entity data are never
// the same, as their data may differ, nor is a position whose state waits to
// be canonicalised.
func (w *World) sameBlockState(c *Column, pos cube.Pos, rid uint32) bool {
	x, y, z := uint8(pos[0]), int16(pos[1]), uint8(pos[2])
	if c.Block(x, y, z, 0) != rid || w.conf.Blocks.NBTBlock(rid) || c.Block(x, y, z, 1) != w.conf.Blocks.AirRuntimeID() {
		return false
	}
	_, pending := c.missingBlockStates[pos]
	return !pending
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
	b = w.replacePositionTrackingBlock(tx, pos, c.BlockEntities[pos], b)
	c.updateBlockEntity(pos, b)
	// Chunk and sub-chunk responses cache encoded block entities.
	c.invalidateBlockEntityPayloads()
	c.setModified()
}

// setBiome sets the Biome at the position passed. If a chunk is not yet loaded
// at that position, the chunk is first loaded or generated if it could not be
// found in the world save.
func (tx *Tx) setBiome(pos cube.Pos, b Biome) {
	if pos.OutOfBounds(tx.Range()) {
		// Fast way out.
		return
	}
	if tx.region != nil && !tx.regionWrites(pos) {
		tx.deferToOwner(func(tx *Tx) { tx.setBiome(pos, b) })
		return
	}
	c := tx.chunk(chunkPosFromBlockPos(pos))
	c.setModified()
	c.SetBiome(uint8(pos[0]), int16(pos[1]), uint8(pos[2]), uint32(b.EncodeBiome()))
	c.invalidateNetworkBiomePayload()
}

// buildStructure builds a Structure passed at a specific position in the
// world. Unlike setBlock, it takes a Structure implementation, which provides
// blocks to be placed at a specific location. buildStructure is specifically
// optimised to be able to process a large batch of chunks simultaneously and
// will do so within much less time than separate setBlock calls would. The
// method operates on a per-chunk basis, setting all blocks within a single
// chunk part of the Structure before moving on to the next chunk.
func (tx *Tx) buildStructure(pos cube.Pos, s Structure) {
	if tx.region != nil {
		// A structure is relit across the chunks around it at once.
		tx.deferToOwner(func(tx *Tx) { tx.buildStructure(pos, s) })
		return
	}
	w := tx.World()
	dim := s.Dimensions()
	width, height, length := dim[0], dim[1], dim[2]
	if width <= 0 || height <= 0 || length <= 0 {
		return
	}
	maxX, maxY, maxZ := pos[0]+width, pos[1]+height, pos[2]+length
	f := func(x, y, z int) Block {
		return tx.block(cube.Pos{pos[0] + x, pos[1] + y, pos[2] + z})
	}

	// We approach this on a per-chunk basis, so that we can keep only one chunk
	// in memory at a time while not needing to acquire a new chunk lock for
	// every block. This also allows us not to send block updates, but instead
	// send a single chunk update once.
	var touched []ChunkPos
	defer func() { w.relightChunks(touched) }()
	for chunkX := pos[0] >> 4; chunkX <= (maxX-1)>>4; chunkX++ {
		for chunkZ := pos[2] >> 4; chunkZ <= (maxZ-1)>>4; chunkZ++ {
			chunkPos := ChunkPos{int32(chunkX), int32(chunkZ)}
			c := tx.chunk(chunkPos)

			baseX, baseZ := chunkX<<4, chunkZ<<4
			for i, sub := range c.Sub() {
				baseY := (i + (w.Range()[0] >> 4)) << 4
				if baseY>>4 < pos[1]>>4 {
					continue
				} else if baseY >= maxY {
					break
				}

				for localY := 0; localY < 16; localY++ {
					yOffset := baseY + localY
					if yOffset > w.Range()[1] || yOffset >= maxY {
						// We've hit the height limit for blocks.
						break
					} else if yOffset < w.Range()[0] || yOffset < pos[1] {
						// We've got a block below the minimum, but other blocks might still reach above
						// it, so don't break but continue.
						continue
					}
					for localX := 0; localX < 16; localX++ {
						xOffset := baseX + localX
						if xOffset < pos[0] || xOffset >= maxX {
							continue
						}
						for localZ := 0; localZ < 16; localZ++ {
							zOffset := baseZ + localZ
							if zOffset < pos[2] || zOffset >= maxZ {
								continue
							}
							b, liq := s.At(xOffset-pos[0], yOffset-pos[1], zOffset-pos[2], f)
							tx.setStructureBlock(c, sub, i, cube.Pos{xOffset, yOffset, zOffset}, b, liq)
						}
					}
				}
			}
			minY := int16(w.Range()[0])
			c.SetBlock(0, minY, 0, 0, c.Block(0, minY, 0, 0)) // Make sure the heightmap is recalculated.
			// The structure set its blocks past SetBlock.
			c.surface = nil
			c.setModified()
			touched = append(touched, chunkPos)

			// After setting all blocks of the structure within a single chunk,
			// we show the new chunk to all viewers once.
			for viewer := range c.viewers {
				w.view(viewer, func(v Viewer) { v.ViewChunk(chunkPos, w.Dimension(), c) })
			}
		}
	}
}

func (tx *Tx) setStructureBlock(c *Column, sub *chunk.SubChunk, subIndex int, pos cube.Pos, b, liq Block) {
	w := tx.World()
	x, y, z := uint8(pos[0]), uint8(pos[1]), uint8(pos[2])
	oldLight := w.cellLightAt(c, pos)
	if b != nil {
		oldRID := sub.Block(x, y, z, 0)
		oldBlock := w.conf.Blocks.BlockByRuntimeIDOrAir(oldRID)
		if w.conf.Blocks.NBTBlock(oldRID) {
			if blockEntity, ok := c.BlockEntities[pos]; ok {
				oldBlock = blockEntity
			}
		}
		b = w.replacePositionTrackingBlock(tx, pos, oldBlock, b)
		if handler, ok := oldBlock.(BlockRemovalHandler); ok {
			handler.Removed(pos, tx, b)
		}
		rid := w.conf.Blocks.BlockRuntimeID(b)
		sub.SetBlock(x, y, z, 0, rid)
		c.invalidateRandomTickSubChunks()
		c.invalidateSubChunkHeightMaps()
		c.invalidateSubChunk(int16(subIndex))

		if w.conf.Blocks.NBTBlock(rid) {
			c.updateBlockEntity(pos, b)
			c.invalidateBlockEntityPayloads()
		} else {
			c.updateBlockEntity(pos, nil)
			c.invalidateBlockEntityPayloads()
		}
		w.updatePOI(pos, b)
		w.redstone.replaceCircuit(pos, oldBlock, b, false)
	}
	if liq != nil {
		sub.SetBlock(x, y, z, 1, w.conf.Blocks.BlockRuntimeID(liq))
		c.invalidateSubChunk(int16(subIndex))
	} else if len(sub.Layers()) > 1 {
		sub.SetBlock(x, y, z, 1, w.conf.Blocks.AirRuntimeID())
		c.invalidateSubChunk(int16(subIndex))
	}
	w.relightIfChanged(c, pos, oldLight)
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
	if minY > maxY || lo[0] > hi[0] || lo[2] > hi[2] {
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

// setLiquid sets a Liquid at a specific position in the World. Unlike
// setBlock, setLiquid will not necessarily overwrite any existing blocks. It
// will instead be in the same position as a block currently there, unless
// there already is a Liquid at that position, in which case it will be
// overwritten. If nil is passed for the Liquid, any Liquid currently present
// will be removed.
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
	chunkPos := chunkPosFromBlockPos(pos)
	c := tx.chunk(chunkPos)
	lightBefore := w.cellLightAt(c, pos)
	defer w.relightIfChanged(c, pos, lightBefore)
	if b == nil {
		w.removeLiquids(c, pos)
		tx.doBlockUpdatesAround(pos)
		w.redstone.invalidateAround(pos, pos, RedstoneUpdateCauseBlockUpdate, w.Range())
		return
	}
	x, y, z := uint8(pos[0]), int16(pos[1]), uint8(pos[2])
	if !replaceable(w, c, pos, b) {
		if displacer, ok := w.blockInChunk(c, pos).(LiquidDisplacer); !ok || !displacer.CanDisplace(b) {
			return
		}
	}
	rid := w.conf.Blocks.BlockRuntimeID(b)
	if l0, l1 := c.Block(x, y, z, 0), c.Block(x, y, z, 1); l0 == rid && l1 == w.conf.Blocks.AirRuntimeID() || l1 == rid && !w.conf.Blocks.LiquidBlock(l0) {
		// The liquid the block holds already, as Level.setBlock of the
		// state it has: nothing changes.
		return
	}
	if w.removeLiquids(c, pos) {
		c.SetBlock(x, y, z, 0, rid)
		c.invalidateRandomTickSubChunks()
		c.invalidateSubChunkHeightMaps()
		c.invalidateSubChunk(c.SubIndex(y))
		w.viewBlockUpdate(c, pos, b, 0)
	} else {
		c.SetBlock(x, y, z, 1, rid)
		c.invalidateSubChunk(c.SubIndex(y))
		w.viewBlockUpdate(c, pos, b, 1)
	}
	c.setModified()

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

// light returns the light level at the position passed. This is the highest of
// the sky and block light. The light value returned is a value in the range
// 0-15, where 0 means there is no light present, whereas 15 means the block is
// fully lit.
func (tx *Tx) light(pos cube.Pos) uint8 {
	w := tx.World()
	w.flushLight()
	if pos[1] < w.ra[0] {
		// Fast way out.
		w.flushLight()
		return 0
	}
	if !hasSkyLight(w.conf.Dim) {
		// Without a sky, only blocks light the world.
		return tx.blockLight(pos)
	}
	if pos[1] > w.ra[1] {
		// Above the rest of the world, so full skylight.
		w.flushLight()
		return 15
	}
	chunkPos := chunkPosFromBlockPos(pos)
	c, ok := tx.lightReadyColumn(chunkPos)
	w.flushLightAt(chunkPos, c)
	if !ok {
		return 0
	}
	return c.Light(uint8(pos[0]), int16(pos[1]), uint8(pos[2]))
}

// skyLight returns the skylight level at the position passed. This light level
// is not influenced by blocks that emit light, such as torches. The light
// value, similarly to light, is a value in the range 0-15, where 0 means no
// light is present.
func (tx *Tx) skyLight(pos cube.Pos) uint8 {
	w := tx.World()
	if pos[1] < w.ra[0] || !hasSkyLight(w.conf.Dim) {
		// Fast way out.
		w.flushLight()
		return 0
	}
	if pos[1] > w.ra[1] {
		// Above the rest of the world, so full skylight.
		w.flushLight()
		return 15
	}
	chunkPos := chunkPosFromBlockPos(pos)
	c := tx.chunk(chunkPos)
	w.flushLightAt(chunkPos, c)
	return c.SkyLight(uint8(pos[0]), int16(pos[1]), uint8(pos[2]))
}

// doBlockUpdatesAround schedules block updates directly around and on the
// position passed.
func (tx *Tx) doBlockUpdatesAround(pos cube.Pos) {
	w := tx.World()
	if w == nil || pos.OutOfBounds(w.Range()) {
		return
	}
	tx.lockShared()
	defer tx.unlockShared()
	changed := pos

	tx.updateNeighbour(pos, changed)
	pos.Neighbours(func(pos cube.Pos) {
		tx.updateNeighbour(pos, changed)
	}, w.Range())
}

func (tx *Tx) updateNeighbour(pos, changedNeighbour cube.Pos) {
	tx.lockShared()
	defer tx.unlockShared()
	deferred := true
	if b, loaded := tx.BlockLoaded(pos); loaded {
		if listener, ok := b.(NeighbourChangeListener); ok {
			listener.NeighbourChanged(pos, changedNeighbour, tx)
			deferred = false
		}
		if liquid, ok := tx.additionalLiquid(pos); ok {
			if listener, ok := liquid.(NeighbourChangeListener); ok {
				listener.NeighbourChanged(pos, changedNeighbour, tx)
			}
		}
	}
	if deferred {
		tx.World().updateNeighbour(pos, changedNeighbour)
	}
}

// chunk reads a chunk from the position passed. If a chunk at that position is
// not yet loaded, the chunk is loaded from the provider, or generated if it
// did not yet exist. Additionally, chunks newly loaded have the light in them
// calculated before they are returned.
func (tx *Tx) chunk(pos ChunkPos) *Column {
	if r := tx.region; r != nil {
		return r.columnOrVoid(tx.w, pos)
	}
	w := tx.World()
	if tx.cacheVersion != w.chunksVersion {
		tx.chunkCache.clear()
		tx.cacheVersion = w.chunksVersion
	}
	if c := tx.chunkCache.get(pos); c != nil {
		return c
	}
	c, ok := w.chunks[pos]
	if ok && c.settled {
		tx.chunkCache.put(pos, c)
		w.chunkCache.put(pos, c)
		return c
	}
	if ok {
		w.waitColumnReady(pos, c)
		c.ensureLight(w, pos)
		w.finishChunkRequest(tx, pos, c)
		if c.settled = c.Ready() && c.poisIndexed && c.circuitsIndexed; c.settled {
			delete(w.unsettled, pos)
			tx.chunkCache.put(pos, c)
			w.chunkCache.put(pos, c)
		}
		return c
	}
	c, err := w.loadChunk(pos)
	w.waitColumnReady(pos, c)
	c.ensureLight(w, pos)
	w.finishChunkRequest(tx, pos, c)
	if err != nil {
		w.log.Error("load chunk: "+err.Error(), "X", pos[0], "Z", pos[1])
	}
	return c
}

// LoadArea loads the chunks overlapping the horizontal block area from min to
// max, generating those that do not exist yet ahead of the chunks nothing
// waits for. It does not wait for them: the returned channel is closed once
// every chunk is ready, so a caller off the world goroutine can wait for an
// area without holding up the ticks of the world.
func (tx *Tx) LoadArea(min, max cube.Pos) <-chan struct{} {
	w := tx.World()
	done := make(chan struct{})
	if w.closed.Load() {
		close(done)
		return done
	}
	if tx.region != nil {
		// Regions load no chunks: the owner starts loading them after the
		// phase.
		tx.deferToOwner(func(tx *Tx) {
			loaded := tx.LoadArea(min, max)
			go func() {
				<-loaded
				close(done)
			}()
		})
		return done
	}
	if min[0] > max[0] || min[2] > max[2] {
		close(done)
		return done
	}
	minX, minZ, maxX, maxZ := int64(min[0]>>4), int64(min[2]>>4), int64(max[0]>>4), int64(max[2]>>4)
	pending, ok := chunkRectCount64(minX, minZ, maxX, maxZ, maxLoadAreaChunks)
	if !ok {
		close(done)
		return done
	}
	var closeOnce sync.Once
	finish := func() { closeOnce.Do(func() { close(done) }) }
	ready := func(*Tx, *Column) {
		if pending--; pending == 0 {
			finish()
		}
	}
	for x := minX; x <= maxX; x++ {
		for z := minZ; z <= maxZ; z++ {
			pos := ChunkPos{int32(x), int32(z)}
			if !w.loadChunkAsyncCancel(tx, pos, ready, finish) {
				ready(tx, nil)
				continue
			}
			if w.generatorQueue != nil {
				w.generatorQueue.prioritize(pos)
			}
		}
	}
	return done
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

// FillRID fills the inclusive box [lo, hi] with the registered block runtime ID
// rid, updating heightmaps, wire caches, dirty flags, lighting, and viewers once
// per chunk/subchunk instead of per block. It returns the number of blocks
// whose state changed.
func (tx *Tx) FillRID(lo, hi cube.Pos, rid uint32) int {
	w := tx.World()
	r := w.Range()
	lo[1], hi[1] = max(lo[1], r[0]), min(hi[1], r[1])
	if lo[0] > hi[0] || lo[1] > hi[1] || lo[2] > hi[2] {
		return 0
	}
	proto, ok := w.conf.Blocks.BlockByRuntimeID(rid)
	if !ok {
		panic(fmt.Sprintf("world.FillRID: unknown block runtime ID %d", rid))
	}
	if tx.region != nil {
		tx.deferToOwner(func(tx *Tx) { tx.FillRID(lo, hi, rid) })
		return 0
	}
	flags := w.conf.Blocks.BlockFlags(rid)
	minCX, maxCX := int64(lo[0]>>4), int64(hi[0]>>4)
	minCZ, maxCZ := int64(lo[2]>>4), int64(hi[2]>>4)
	const maxFillChunks = 1 << 16
	chunkCount, ok := chunkRectCount64(minCX, minCZ, maxCX, maxCZ, maxFillChunks)
	if !ok {
		return 0
	}
	touched := make([]ChunkPos, 0, int(chunkCount))
	total := 0
	for cx := minCX; cx <= maxCX; cx++ {
		for cz := minCZ; cz <= maxCZ; cz++ {
			chunkPos := ChunkPos{int32(cx), int32(cz)}
			c := tx.chunk(chunkPos)
			if n := tx.fillChunkRID(c, chunkPos, lo, hi, rid, proto, flags); n > 0 {
				total += n
				touched = append(touched, chunkPos)
			}
		}
	}
	if len(touched) > 0 {
		w.relightChunks(touched)
	}
	return total
}

func (tx *Tx) fillChunkRID(c *Column, chunkPos ChunkPos, lo, hi cube.Pos, rid uint32, proto Block, flags BlockFlags) int {
	w := tx.World()
	baseX, baseZ := int(chunkPos[0]<<4), int(chunkPos[1]<<4)
	x0, x1 := byte(max(0, lo[0]-baseX)), byte(min(15, hi[0]-baseX))
	z0, z1 := byte(max(0, lo[2]-baseZ)), byte(min(15, hi[2]-baseZ))

	beInvalidated, missingCleared := tx.clearFillChunkState(c, chunkPos, lo, hi, proto, flags)
	changed := 0
	minSub, maxSub := c.SubIndex(int16(lo[1])), c.SubIndex(int16(hi[1]))
	subs := c.Sub()
	for subIdx := minSub; subIdx <= maxSub; subIdx++ {
		subY := int(c.SubY(subIdx))
		y0, y1 := byte(max(0, lo[1]-subY)), byte(min(15, hi[1]-subY))
		if n := subs[subIdx].Fill(x0, y0, z0, x1, y1, z1, rid); n > 0 {
			changed += n
			c.invalidateSubChunk(subIdx)
		}
		if flags.IsNBT() {
			tx.populateFillBlockEntities(c, baseX, subY, baseZ, x0, y0, z0, x1, y1, z1, proto)
			beInvalidated = true
		}
	}
	if beInvalidated {
		c.invalidateBlockEntityPayloads()
	}
	if changed == 0 && !beInvalidated {
		if missingCleared {
			c.setModified()
		}
		return 0
	}
	c.Chunk.InvalidateHeightMap()
	c.surface = nil
	c.blockVersion = blockVersionClock.Add(1)
	c.invalidateRandomTickSubChunks()
	c.invalidateSubChunkHeightMaps()
	c.setModified()
	clearPendingBlocksInBox(c, lo, hi)
	tx.refreshFillChunkIndices(c, chunkPos, lo, hi, flags, rid)
	for viewer := range c.viewers {
		w.view(viewer, func(v Viewer) { v.ViewChunk(chunkPos, w.Dimension(), c) })
	}
	return changed
}

func (tx *Tx) clearFillChunkState(c *Column, chunkPos ChunkPos, lo, hi cube.Pos, proto Block, flags BlockFlags) (bool, bool) {
	w := tx.World()
	beInvalidated := false
	missingCleared := false
	for pos, old := range c.BlockEntities {
		if !posInBox(pos, lo, hi) {
			continue
		}
		_ = w.replacePositionTrackingBlock(tx, pos, old, proto)
		if handler, ok := old.(BlockRemovalHandler); ok {
			handler.Removed(pos, tx, proto)
		}
		c.updateBlockEntity(pos, nil)
		w.forgetReplacedFaultyActor(c, pos)
		if len(w.blockFaults.m) != 0 {
			w.blockSet(pos, proto)
		}
		beInvalidated = true
	}
	for pos := range c.missingBlockStates {
		if posInBox(pos, lo, hi) {
			delete(c.missingBlockStates, pos)
			missingCleared = true
		}
	}
	return beInvalidated, missingCleared
}

func (tx *Tx) populateFillBlockEntities(c *Column, baseX, subY, baseZ int, x0, y0, z0, x1, y1, z1 byte, proto Block) {
	w := tx.World()
	nb, ok := proto.(NBTer)
	if !ok {
		return
	}
	for x := x0; x <= x1; x++ {
		for z := z0; z <= z1; z++ {
			for y := y0; y <= y1; y++ {
				pos := cube.Pos{baseX + int(x), subY + int(y), baseZ + int(z)}
				if b, ok := DecodeNBT(nb, map[string]any{}, w.conf.Blocks).(Block); ok {
					c.updateBlockEntity(pos, b)
				}
			}
		}
	}
}

func (tx *Tx) refreshFillChunkIndices(c *Column, chunkPos ChunkPos, lo, hi cube.Pos, flags BlockFlags, rid uint32) {
	w := tx.World()
	if _, isPOI := w.poiTypeOf(rid); isPOI {
		w.indexPOIChunk(chunkPos, c)
	} else {
		for pos := range w.pois[chunkPos] {
			if posInBox(pos, lo, hi) {
				delete(w.pois[chunkPos], pos)
			}
		}
		if len(w.pois[chunkPos]) == 0 {
			delete(w.pois, chunkPos)
		}
		for pos := range w.savedPOIs[chunkPos] {
			if posInBox(pos, lo, hi) {
				delete(w.savedPOIs[chunkPos], pos)
			}
		}
		if len(w.savedPOIs[chunkPos]) == 0 {
			delete(w.savedPOIs, chunkPos)
		}
	}
	re := w.redstone
	if re != nil && (flags.IsRedstoneRelevant() || len(re.power) > 0 || len(re.output) > 0 || len(re.circuits) > 0 || len(re.producers) > 0) {
		re.removeChunk(chunkPos)
		w.indexCircuitChunk(chunkPos, c)
	}
}

func posInBox(pos, lo, hi cube.Pos) bool {
	return pos[0] >= lo[0] && pos[0] <= hi[0] && pos[1] >= lo[1] && pos[1] <= hi[1] && pos[2] >= lo[2] && pos[2] <= hi[2]
}

func clearPendingBlocksInBox(c *Column, lo, hi cube.Pos) {
	p := &c.pendingBlocks
	if len(p.updates) == 0 {
		return
	}
	kept := p.updates[:0]
	clear(p.index)
	for _, u := range p.updates {
		if posInBox(u.Pos, lo, hi) {
			continue
		}
		p.index[blockUpdateKey{pos: u.Pos, layer: uint8(u.Layer)}] = len(kept)
		kept = append(kept, u)
	}
	p.updates = kept
}

func (tx *Tx) ChunkLoaded(pos ChunkPos) bool {
	_, ready := tx.ChunkState(pos)
	return ready
}

// ChunkReadySignal returns a channel that is closed once the chunk at the given position finishes generation. The
// second return value is false if the chunk is not currently tracked by the world.
func (tx *Tx) ChunkReadySignal(pos ChunkPos) (<-chan struct{}, bool) {
	c, ok := tx.loadedColumn(pos)
	if !ok {
		return nil, false
	}
	return (<-chan struct{})(c.readyCh), true
}

// ChunkState reports whether a chunk at the given position is currently tracked by the world and whether it has
// finished generation. The second value is only meaningful if the first is true.
func (tx *Tx) ChunkState(pos ChunkPos) (loaded bool, ready bool) {
	c, ok := tx.loadedColumn(pos)
	if !ok {
		return false, false
	}
	if tx.region != nil {
		// A region reads settled columns only.
		return true, c.settled
	}
	return true, c.Ready()
}

// ChunkFailed reports whether the chunk at the given position is a stand-in
// for one that failed to load or whose generation panicked: an empty chunk,
// never saved, that the world serves so that nothing waits for the real one.
// It does not load the chunk.
func (tx *Tx) ChunkFailed(pos ChunkPos) bool {
	c, ok := tx.loadedColumn(pos)
	return ok && c.loadErr != nil
}

// ColumnBlockVersion returns the block version of the loaded column at pos,
// which changes whenever one of its blocks does, and false if the column is
// not loaded. It does not load the column.
func (tx *Tx) ColumnBlockVersion(pos ChunkPos) (uint64, bool) {
	c, ok := tx.loadedColumn(pos)
	if !ok {
		return 0, false
	}
	return c.blockVersion, true
}

// SetBlockEntity updates block entity data without notifying viewers, updating
// neighbouring blocks or invalidating redstone. The chunk is marked modified.
// It falls back to SetBlock if b has no block entity data or its state differs.
func (tx *Tx) SetBlockEntity(pos cube.Pos, b Block) {
	tx.setBlockEntity(pos, b)
}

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

// BuildStructure builds a Structure passed at a specific position in the
// world. Unlike SetBlock, it takes a Structure implementation, which provides
// blocks to be placed at a specific location. BuildStructure is specifically
// optimised to be able to process a large batch of chunks simultaneously and
// will do so within much less time than separate SetBlock calls would. The
// method operates on a per-chunk basis, setting all blocks within a single
// chunk part of the Structure before moving on to the next chunk.
func (tx *Tx) BuildStructure(pos cube.Pos, s Structure) {
	tx.buildStructure(pos, s)
}

// ScheduleBlockUpdate schedules a block or fluid update at the position passed
// after a specific delay. If the type does not handle scheduled ticks, nothing
// will happen. Liquids are stored in the separate fluid queue.
// Tick identity is type- and position-specific; the first pending tick is kept.
func (tx *Tx) ScheduleBlockUpdate(pos cube.Pos, b Block, delay time.Duration) {
	if r := tx.region; r != nil && !r.owns(tx.w, chunkPosFromBlockPos(pos)) {
		tx.deferToOwner(func(tx *Tx) { tx.ScheduleBlockUpdate(pos, b, delay) })
		return
	}
	tx.lockShared()
	defer tx.unlockShared()
	tx.World().scheduleBlockUpdate(pos, b, delay)
}

// WithBlockInteraction runs a player block activation with the last processed
// block queue clock. Native player input precedes the chunk's queue pass,
// whereas contact and lightning callbacks use the current simulation clock.
// The event clock is unchanged, and the ordinary queue clock is restored even
// if the activation panics. Nested activations share the same input clock.
func (tx *Tx) WithBlockInteraction(activate func()) {
	tx.lockShared()
	defer tx.unlockShared()
	queue := tx.World().scheduledBlockTicks
	clock := queue.currentTick
	queue.currentTick = queue.processedTick
	defer func() { queue.currentTick = clock }()
	activate()
}

// HasScheduledBlockUpdate reports whether an update of the type of b is
// pending at the position passed.
func (tx *Tx) HasScheduledBlockUpdate(pos cube.Pos, b Block) bool {
	w := tx.World()
	tx.lockShared()
	defer tx.unlockShared()
	if _, ok := b.(Liquid); ok {
		_, pending := w.scheduledFluidTicks.scheduledTicks[scheduledTickIndex{pos: pos, typeName: scheduledFluidTickType(b.(Liquid))}]
		return pending
	}
	_, pending := w.scheduledBlockTicks.scheduledTicks[scheduledTickIndex{pos: pos, typeName: scheduledTickType(w.conf.Blocks, b)}]
	return pending
}

// CancelBlockUpdate removes pending updates of b's type at pos, including an
// update collected for this tick that has not yet run. Native observer removal
// uses this to keep a replacement observer from inheriting the old pulse.
func (tx *Tx) CancelBlockUpdate(pos cube.Pos, b Block) {
	if r := tx.region; r != nil && !r.owns(tx.w, chunkPosFromBlockPos(pos)) {
		tx.deferToOwner(func(tx *Tx) { tx.CancelBlockUpdate(pos, b) })
		return
	}
	w := tx.World()
	tx.lockShared()
	defer tx.unlockShared()
	queue := w.scheduledBlockTicks
	typeName := scheduledTickType(w.conf.Blocks, b)
	if liquid, ok := b.(Liquid); ok {
		queue = w.scheduledFluidTicks
		typeName = scheduledFluidTickType(liquid)
	}
	if queue.cancel(scheduledTickIndex{pos: pos, typeName: typeName}) {
		w.markScheduledTickColumnModified(pos)
	}
}

// DoBlockUpdatesAround triggers neighbour updates around the position passed.
func (tx *Tx) DoBlockUpdatesAround(pos cube.Pos) {
	tx.doBlockUpdatesAround(pos)
}

// Light returns the light level at the position passed. This is the highest of
// the sky- and block light. The light value returned is a value in the range
// 0-15, where 0 means there is no light present, whereas 15 means the block is
// fully lit. Light does not load chunks: 0 is returned for positions in chunks
// that are not currently loaded.
func (tx *Tx) Light(pos cube.Pos) uint8 {
	return tx.light(pos)
}

// BlockLight returns the light blocks emit at pos. It does not load chunks:
// 0 is returned for positions in chunks that are not loaded.
func (tx *Tx) BlockLight(pos cube.Pos) uint8 {
	return tx.blockLight(pos)
}

// SkyLight returns the skylight level at the position passed. This light level
// is not influenced by blocks that emit light, such as torches. The light
// value, similarly to Light, is a value in the range 0-15, where 0 means no
// light is present. Unlike Light, SkyLight loads or generates the chunk at the
// position if it is not currently loaded.
func (tx *Tx) SkyLight(pos cube.Pos) uint8 {
	return tx.skyLight(pos)
}

// SetBiome sets the Biome at the position passed. If a chunk is not yet loaded
// at that position, the chunk is first loaded or generated if it could not be
// found in the world save.
func (tx *Tx) SetBiome(pos cube.Pos, b Biome) {
	tx.setBiome(pos, b)
}

// Biome reads the Biome at the position passed. If a chunk is not yet loaded
// at that position, the chunk is loaded, or generated if it could not be found
// in the world save, and the Biome returned.
func (tx *Tx) Biome(pos cube.Pos) Biome {
	return tx.biome(pos)
}
