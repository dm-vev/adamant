package world

import (
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
)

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

// finishBlockBatch publishes the column changes made directly to subchunks
// by FillRID and BuildStructure. A full chunk update supersedes queued
// individual updates inside the box.
func (c *Column) finishBlockBatch(lo, hi cube.Pos) {
	c.Chunk.InvalidateHeightMap()
	c.surface = nil
	c.blockVersion = blockVersionClock.Add(1)
	c.invalidateRandomTickSubChunks()
	c.invalidateSubChunkHeightMaps()
	c.setModified()
	clearPendingBlocksInBox(c, lo, hi)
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
	clear(p.updates[len(kept):])
	p.updates = kept
}
