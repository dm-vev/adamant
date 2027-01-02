package world

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world/chunk"
)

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
	hi := cube.Pos{pos[0] + width - 1, pos[1] + height - 1, pos[2] + length - 1}
	minY, maxY := max(pos[1], w.ra.Min()), min(hi[1], w.ra.Max())
	if minY > maxY || !validChunkArea(pos, hi) {
		return
	}
	read := func(x, y, z int) Block {
		return tx.block(cube.Pos{pos[0] + x, pos[1] + y, pos[2] + z})
	}

	// Clip the loops once per column and keep the structure's original
	// origin for both At and its relative reads.
	var touched []ChunkPos
	for chunkX := pos[0] >> 4; chunkX <= hi[0]>>4; chunkX++ {
		for chunkZ := pos[2] >> 4; chunkZ <= hi[2]>>4; chunkZ++ {
			chunkPos := ChunkPos{int32(chunkX), int32(chunkZ)}
			c := tx.chunk(chunkPos)
			baseX, baseZ := chunkX<<4, chunkZ<<4
			minX, maxX := max(pos[0], baseX), min(hi[0], baseX+15)
			minZ, maxZ := max(pos[2], baseZ), min(hi[2], baseZ+15)
			for y := minY; y <= maxY; y++ {
				i := c.SubIndex(int16(y))
				sub := c.Sub()[i]
				for dx := range maxX - minX + 1 {
					x := minX + dx
					for dz := range maxZ - minZ + 1 {
						z := minZ + dz
						b, liq := s.At(x-pos[0], y-pos[1], z-pos[2], read)
						tx.setStructureBlock(c, sub, i, cube.Pos{x, y, z}, b, liq)
					}
				}
			}
			c.finishBlockBatch(pos, hi)
			touched = append(touched, chunkPos)
		}
	}
	w.relightChunks(touched)
	for _, chunkPos := range touched {
		c := tx.chunk(chunkPos)
		for viewer := range c.viewers {
			w.view(viewer, func(v Viewer) { v.ViewChunk(chunkPos, w.Dimension(), c) })
		}
	}
}

func (tx *Tx) setStructureBlock(c *Column, sub *chunk.SubChunk, subIndex int16, pos cube.Pos, b, liq Block) {
	w := tx.World()
	x, y, z := uint8(pos[0]), uint8(pos[1]), uint8(pos[2])
	oldLight := w.cellLightAt(c, pos)
	if b != nil {
		oldRID := sub.Block(x, y, z, 0)
		oldBlock := w.conf.Blocks.BlockByRuntimeIDOrAir(oldRID)
		blockEntity, hadBlockEntity := c.BlockEntities[pos]
		if hadBlockEntity && w.conf.Blocks.NBTBlock(oldRID) {
			oldBlock = blockEntity
		}
		b = w.replacePositionTrackingBlock(tx, pos, oldBlock, b)
		if handler, ok := oldBlock.(BlockRemovalHandler); ok {
			handler.Removed(pos, tx, b)
		}
		rid := w.conf.Blocks.BlockRuntimeID(b)
		sub.SetBlock(x, y, z, 0, rid)
		c.invalidateSubChunk(subIndex)
		delete(c.missingBlockStates, pos)
		applyBlockEntityChange(c, pos, b, w.conf.Blocks.NBTBlock(rid), hadBlockEntity)
		w.forgetReplacedFaultyActor(c, pos)
		w.updatePOI(pos, b)
		w.redstone.replaceCircuit(pos, oldBlock, b, false)
	}
	liquidRID := w.conf.Blocks.AirRuntimeID()
	if liq != nil {
		liquidRID = w.conf.Blocks.BlockRuntimeID(liq)
	}
	if sub.Block(x, y, z, 1) != liquidRID {
		c.Chunk.SetBlock(x, int16(pos[1]), z, 1, liquidRID)
		if b == nil {
			c.invalidateSubChunk(subIndex)
		}
	}
	w.relightIfChanged(c, pos, oldLight)
}
