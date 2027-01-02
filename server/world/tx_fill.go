package world

import (
	"fmt"

	"github.com/dm-vev/adamant/server/block/cube"
)

// FillRID fills the inclusive box [lo, hi] with the registered block runtime ID
// rid, updating heightmaps, wire caches, dirty flags, lighting, and viewers once
// per chunk/subchunk instead of per block. It returns the number of blocks
// whose state changed.
func (tx *Tx) FillRID(lo, hi cube.Pos, rid uint32) int {
	w := tx.World()
	r := w.Range()
	lo[1], hi[1] = max(lo[1], r[0]), min(hi[1], r[1])
	if lo[1] > hi[1] || !validChunkArea(lo, hi) {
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
	minCX, maxCX := lo[0]>>4, hi[0]>>4
	minCZ, maxCZ := lo[2]>>4, hi[2]>>4
	const maxFillChunks = 1 << 16
	width, length := maxCX-minCX+1, maxCZ-minCZ+1
	// Bound both dimensions before multiplying, even for extreme inputs.
	if width > maxFillChunks || length > maxFillChunks || int64(width)*int64(length) > maxFillChunks {
		return 0
	}
	touched := make([]ChunkPos, 0, width*length)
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
	baseX, baseZ := int(chunkPos[0])<<4, int(chunkPos[1])<<4
	x0, x1 := byte(max(0, lo[0]-baseX)), byte(min(15, hi[0]-baseX))
	z0, z1 := byte(max(0, lo[2]-baseZ)), byte(min(15, hi[2]-baseZ))

	var beInvalidated, missingCleared bool
	if len(c.BlockEntities) != 0 || len(c.missingBlockStates) != 0 {
		beInvalidated, missingCleared = tx.clearFillChunkState(c, lo, hi, proto)
	}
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
	c.finishBlockBatch(lo, hi)
	tx.refreshFillChunkIndices(c, chunkPos, lo, hi, flags, rid)
	for viewer := range c.viewers {
		w.view(viewer, func(v Viewer) { v.ViewChunk(chunkPos, w.Dimension(), c) })
	}
	return changed
}

func (tx *Tx) clearFillChunkState(c *Column, lo, hi cube.Pos, proto Block) (bool, bool) {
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
