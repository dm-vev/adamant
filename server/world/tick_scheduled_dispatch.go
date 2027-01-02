package world

import (
	"cmp"
	"slices"
	"strings"
)

// tick collects at most one source tick budget from loaded, ticking chunks,
// then dispatches the collected batch. Fluid ticks run after the block queue.
func (queue *scheduledTickQueue) tick(tx *Tx, tick int64, loaders ...*Loader) {
	queue.tickPhase(tx, tick, false, nil, loaders...)
}

func (queue *scheduledTickQueue) tickNonCircuits(tx *Tx, tick int64, loaders ...*Loader) {
	queue.tickPhase(tx, tick, true, nil, loaders...)
}

func (queue *scheduledTickQueue) tickCircuitChunk(tx *Tx, tick int64, pos ChunkPos) {
	queue.tickPhase(tx, tick, true, &pos)
}

// tickPhase keeps the existing Java block/fluid queue separate from components
// with a Bedrock circuit implementation. The latter drain in their owning
// chunk's visit, preserving cross-chunk actor/queue ordering. Queue capacity,
// priorities and remaining non-circuit native block types are audited separately.
func (queue *scheduledTickQueue) tickPhase(tx *Tx, tick int64, circuitPhase bool, circuitChunk *ChunkPos, loaders ...*Loader) {
	queue.currentTick = tick
	queue.processedTick = tick
	if len(queue.chunks) == 0 {
		return
	}

	w := tx.World()
	areas := w.scratchLoaderAreas[:0]
	areaSet := &w.scratchBlockAreaSet
	if circuitChunk == nil && !w.conf.Synchronous {
		simulationRadius := int32(w.tickRange())
		areas = w.appendSimulationAreas(areas, simulationRadius, loaders)
		areaSet.reset(areas)
		// Expand into an O(1) lookup set when many chunks have scheduled ticks.
		if len(queue.chunks) > 8 {
			areaSet.expand()
		}
	}
	// Preserve scratch capacity when the phase finishes.
	// Collect due ticks from chunks eligible under the precomputed area set.
	const maxScheduledTickCollect = maxScheduledTicksPerTick * 4
	queue.dispatch = queue.dispatch[:0]
	if circuitChunk != nil {
		queue.collectChunk(w, tick, circuitPhase, circuitChunk, areaSet, *circuitChunk, queue.chunks[*circuitChunk])
	} else {
		for pos, list := range queue.chunks {
			queue.collectChunk(w, tick, circuitPhase, nil, areaSet, pos, list)
			if len(queue.dispatch) >= maxScheduledTickCollect {
				break
			}
		}
	}
	slices.SortFunc(queue.dispatch, compareScheduledTickDispatch)

	queue.groups = queue.groups[:0]
	queue.groupHeap = queue.groupHeap[:0]
	for start := 0; start < len(queue.dispatch); {
		pos := chunkPosFromBlockPos(queue.dispatch[start].pos)
		end := start + 1
		for end < len(queue.dispatch) && chunkPosFromBlockPos(queue.dispatch[end].pos) == pos {
			end++
		}
		group := len(queue.groups)
		queue.groups = append(queue.groups, scheduledTickGroup{end: end, next: start})
		queue.pushScheduledTickGroup(group)
		start = end
	}

	queue.run = queue.run[:0]
	for len(queue.groupHeap) != 0 && len(queue.run) < maxScheduledTicksPerTick {
		group := queue.popScheduledTickGroup()
		current := &queue.groups[group]
		queue.run = append(queue.run, queue.dispatch[current.next])
		current.next++
		if current.next < current.end {
			queue.pushScheduledTickGroup(group)
		}
	}
	queue.removeSelected()

	// LevelChunkTicks.poll removes every collected identity during collection,
	// before any callback can schedule a replacement of another collected tick.
	for _, t := range queue.run {
		delete(queue.scheduledTicks, scheduledTickIndex{pos: t.pos, typeName: t.btype})
		if col, ok := w.chunks[chunkPosFromBlockPos(t.pos)]; ok {
			col.setModified()
		}
	}

	queue.processing = true
	queue.runIndexBuilt = false
	for i := 0; i >= 0; {
		i = queue.dispatchFrom(tx, w, tick, i)
	}
	queue.processing = false
	if queue.runIndexBuilt {
		clear(queue.runIndex)
		queue.runIndexBuilt = false
	}
	for _, t := range queue.pendingTicks {
		queue.push(t)
	}
	clear(queue.pendingTicks)
	queue.pendingTicks = queue.pendingTicks[:0]
	queue.dispatch = queue.dispatch[:0]
	queue.run = queue.run[:0]
	queue.groups = queue.groups[:0]
	queue.groupHeap = queue.groupHeap[:0]
	w.scratchLoaderAreas = areas[:0]
}

// dispatchFrom runs the ticks of queue.run from i on and returns -1 once
// done. A panic ends it early: the tick, already out of the queue, is
// dropped and blamed on its block, and the index after it returned, so that
// one recover covers the batch.
func (queue *scheduledTickQueue) dispatchFrom(tx *Tx, w *World, tick int64, i int) (next int) {
	defer func() {
		if r := recover(); r != nil {
			t := queue.run[i]
			w.blockPanicked(FaultScheduledTick, tick, t.pos, t.btype, r)
			next = i + 1
		}
	}()
	for ; i < len(queue.run); i++ {
		t := queue.run[i]
		if t.btype == "" {
			continue
		} // cancelled by an earlier callback in this batch
		if len(w.blockFaults.m) != 0 && w.blockFaults.quarantined(t.pos, t.btype) {
			continue
		}
		if queue.fluid {
			liquid, ok := tx.Liquid(t.pos)
			if !ok || !scheduledFluidTickMatches(liquid, t.btype) {
				continue
			}
			if ticker, ok := liquid.(ScheduledFluidTicker); ok {
				ticker.ScheduledFluidTick(t.pos, tx, w.r)
				continue
			}
			switch t.btype {
			case "minecraft:water", "minecraft:flowing_water", "minecraft:lava", "minecraft:flowing_lava":
				context := shapeContext{tx: tx, pos: t.pos}
				state, fluid := fluidStateAt(&context, t.pos)
				tickFluid(&context, state, fluid)
				continue
			}
			if ticker, ok := liquid.(ScheduledTicker); ok {
				ticker.ScheduledTick(t.pos, tx, w.r)
			}
			continue
		}
		switch t.btype {
		case "minecraft:water", "minecraft:lava", "minecraft:bubble_column":
			context := shapeContext{tx: tx, pos: t.pos}
			state := tx.canonicalBlockStateID(t.pos)
			if state != 0 && stateName(state) == t.btype[len("minecraft:"):] {
				if stateName(state) == "bubble_column" {
					tickBubbleColumn(&context, state)
				} else {
					tickLiquidBlock(&context, state)
				}
			}
			continue
		}
		b := tx.Block(t.pos)
		if state := tx.canonicalBlockStateID(t.pos); state != 0 {
			if stateName(state) != strings.TrimPrefix(t.btype, "minecraft:") {
				continue
			}
		} else if scheduledTickType(w.conf.Blocks, b) != t.btype {
			continue
		}
		if ticker, ok := b.(ScheduledTicker); ok {
			ticker.ScheduledTick(t.pos, tx, w.r)
		}
	}
	return -1
}

// removeSelected removes the ticks collected to run from their chunks,
// keeping the order of the others.
func (queue *scheduledTickQueue) removeSelected() {
	queue.selected = append(queue.selected[:0], queue.run...)
	slices.SortFunc(queue.selected, compareScheduledTickSelected)
	for start := 0; start < len(queue.selected); {
		pos := chunkPosFromBlockPos(queue.selected[start].pos)
		list := queue.chunks[pos]
		dst, next := 0, start
		for i, t := range list.ticks {
			if next < len(queue.selected) && queue.selected[next].queueIndex == i && chunkPosFromBlockPos(queue.selected[next].pos) == pos {
				next++
				continue
			}
			list.ticks[dst] = t
			dst++
		}
		clear(list.ticks[dst:])
		list.ticks = list.ticks[:dst]
		if dst == 0 {
			queue.releaseChunkTicks(pos, list)
		} else {
			list.updateDue()
		}
		start = next
	}
	clear(queue.selected)
	queue.selected = queue.selected[:0]
}

func (queue *scheduledTickQueue) isCircuitBlockType(w *World, btype string) bool {
	if circuit, ok := queue.circuitBlockTypes[btype]; ok {
		return circuit
	}
	// StateToRuntimeID supplies native default properties; a bare
	// BlockByName lookup would miss stateful blocks such as crafters.
	rid, found := w.conf.Blocks.StateToRuntimeID(btype, nil)
	var b Block
	if found {
		b, _ = w.conf.Blocks.BlockByRuntimeID(rid)
	}
	_, circuit := b.(RedstoneCircuitComponent)
	if queue.circuitBlockTypes == nil {
		queue.circuitBlockTypes = make(map[string]bool, 16)
	}
	queue.circuitBlockTypes[btype] = circuit
	return circuit
}

func (queue *scheduledTickQueue) collectChunk(w *World, tick int64, circuitPhase bool, circuitChunk *ChunkPos, areaSet *blockAreaSet, pos ChunkPos, list *scheduledChunkTicks) {
	if list == nil || list.due > tick || (circuitChunk == nil && !w.scheduledTickChunkEligibleInSet(pos, areaSet)) {
		return
	}
	for i, t := range list.ticks {
		if len(queue.dispatch) >= maxScheduledTicksPerTick*4 {
			return
		}
		if t.deferred || t.t > tick {
			continue
		}
		if circuitPhase && queue.isCircuitBlockType(w, t.btype) != (circuitChunk != nil) {
			continue
		}
		t.queueIndex = i
		queue.dispatch = append(queue.dispatch, t)
	}
}

func compareScheduledTickDispatch(a, b scheduledTick) int {
	aPos, bPos := chunkPosFromBlockPos(a.pos), chunkPosFromBlockPos(b.pos)
	if aPos[0] != bPos[0] {
		return cmp.Compare(aPos[0], bPos[0])
	}
	if aPos[1] != bPos[1] {
		return cmp.Compare(aPos[1], bPos[1])
	}
	return compareScheduledTickDrainOrder(a, b)
}

func compareScheduledTickSelected(a, b scheduledTick) int {
	aPos, bPos := chunkPosFromBlockPos(a.pos), chunkPosFromBlockPos(b.pos)
	return cmp.Or(cmp.Compare(aPos[0], bPos[0]), cmp.Compare(aPos[1], bPos[1]), cmp.Compare(a.queueIndex, b.queueIndex))
}

func (w *World) appendSimulationAreas(areas []loaderActiveArea, simulationRadius int32, loaders []*Loader) []loaderActiveArea {
	if len(loaders) != 0 {
		for _, loader := range loaders {
			areas = append(areas, loader.activeArea(simulationRadius))
		}
		return areas
	}
	for loader := range w.viewers {
		areas = append(areas, loader.activeArea(simulationRadius))
	}
	return areas
}

func (w *World) scheduledTickChunkEligible(pos ChunkPos, areas []loaderActiveArea) bool {
	if !w.chunkLoaded(pos) {
		return false
	}
	col := w.chunks[pos]
	if !w.blockTickingReady(pos, col) {
		return false
	}
	return w.conf.Synchronous || blockColumnWithinAreas(pos, areas) || w.IsChunkForced(pos)
}

func (w *World) scheduledTickChunkEligibleInSet(pos ChunkPos, areas *blockAreaSet) bool {
	if !w.chunkLoaded(pos) {
		return false
	}
	col := w.chunks[pos]
	if !w.blockTickingReady(pos, col) {
		return false
	}
	return w.conf.Synchronous || areas.contains(pos) || w.IsChunkForced(pos)
}

func compareScheduledTickDrainOrder(a, b scheduledTick) int {
	if a.t < b.t {
		return -1
	}
	if a.t > b.t {
		return 1
	}
	if a.priority < b.priority {
		return -1
	}
	if a.priority > b.priority {
		return 1
	}
	if a.order < b.order {
		return -1
	}
	if a.order > b.order {
		return 1
	}
	return 0
}

func (queue *scheduledTickQueue) scheduledTickGroupLess(a, b int) bool {
	aTick := queue.dispatch[queue.groups[a].next]
	bTick := queue.dispatch[queue.groups[b].next]
	if aTick.priority != bTick.priority {
		return aTick.priority < bTick.priority
	}
	if aTick.order != bTick.order {
		return aTick.order < bTick.order
	}
	aPos, bPos := chunkPosFromBlockPos(aTick.pos), chunkPosFromBlockPos(bTick.pos)
	if aPos[0] != bPos[0] {
		return aPos[0] < bPos[0]
	}
	return aPos[1] < bPos[1]
}

func (queue *scheduledTickQueue) pushScheduledTickGroup(group int) {
	queue.groupHeap = append(queue.groupHeap, group)
	index := len(queue.groupHeap) - 1
	for index > 0 {
		parent := (index - 1) / 2
		if !queue.scheduledTickGroupLess(queue.groupHeap[index], queue.groupHeap[parent]) {
			break
		}
		queue.groupHeap[index], queue.groupHeap[parent] = queue.groupHeap[parent], queue.groupHeap[index]
		index = parent
	}
}

func (queue *scheduledTickQueue) popScheduledTickGroup() int {
	root := queue.groupHeap[0]
	last := len(queue.groupHeap) - 1
	queue.groupHeap[0] = queue.groupHeap[last]
	queue.groupHeap = queue.groupHeap[:last]
	for index := 0; ; {
		left := index*2 + 1
		if left >= len(queue.groupHeap) {
			break
		}
		best := left
		right := left + 1
		if right < len(queue.groupHeap) && queue.scheduledTickGroupLess(queue.groupHeap[right], queue.groupHeap[left]) {
			best = right
		}
		if !queue.scheduledTickGroupLess(queue.groupHeap[best], queue.groupHeap[index]) {
			break
		}
		queue.groupHeap[index], queue.groupHeap[best] = queue.groupHeap[best], queue.groupHeap[index]
		index = best
	}
	return root
}
