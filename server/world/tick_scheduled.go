package world

import (
	"math"
	"slices"
	"strings"
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world/chunk"
)

// scheduledTickQueue stores one Java tick registry's scheduled updates.
type scheduledTickQueue struct {
	// chunks holds the ticks of each chunk in the order they were scheduled.
	chunks            map[ChunkPos]*scheduledChunkTicks
	freeChunkTicks    []*scheduledChunkTicks
	circuitBlockTypes map[string]bool
	tickTypeReg       BlockRegistry
	tickTypeByRID     []string
	dispatch          []scheduledTick
	run               []scheduledTick
	runIndex          map[scheduledTickIndex]int
	runIndexBuilt     bool
	selected          []scheduledTick
	groups            []scheduledTickGroup
	groupHeap         []int
	scheduledTicks    map[scheduledTickIndex]int64
	pendingTicks      []scheduledTick
	deferredChunks    map[ChunkPos]int
	saveTicks         []scheduledTick
	processing        bool
	fluid             bool
	// faults, if not nil, holds the blocks of the world whose ticks
	// panicked: those quarantined get no ticks.
	faults        *blockFaults
	currentTick   int64
	processedTick int64
	nextOrder     int64
}

// scheduledChunkTicks holds the ticks of a chunk in the order they were
// scheduled, so that a tick only visits the chunks with ticks due.
type scheduledChunkTicks struct {
	ticks []scheduledTick
	// due is the earliest trigger tick of the ticks not deferred.
	due int64
}

// updateDue recomputes the earliest trigger tick of the chunk.
func (list *scheduledChunkTicks) updateDue() {
	list.due = math.MaxInt64
	for _, t := range list.ticks {
		if !t.deferred {
			list.due = min(list.due, t.t)
		}
	}
}

// push appends t to the ticks of its chunk.
func (queue *scheduledTickQueue) push(t scheduledTick) {
	pos := chunkPosFromBlockPos(t.pos)
	list := queue.chunks[pos]
	if list == nil {
		if n := len(queue.freeChunkTicks); n > 0 {
			list = queue.freeChunkTicks[n-1]
			queue.freeChunkTicks[n-1] = nil
			queue.freeChunkTicks = queue.freeChunkTicks[:n-1]
			list.due = math.MaxInt64
			list.ticks = list.ticks[:0]
		} else {
			list = &scheduledChunkTicks{due: math.MaxInt64, ticks: make([]scheduledTick, 0, 8)}
		}
		if queue.chunks == nil {
			queue.chunks = make(map[ChunkPos]*scheduledChunkTicks)
		}
		queue.chunks[pos] = list
	}
	list.ticks = append(list.ticks, t)
	if !t.deferred {
		list.due = min(list.due, t.t)
	}
}

func (queue *scheduledTickQueue) releaseChunkTicks(pos ChunkPos, list *scheduledChunkTicks) {
	delete(queue.chunks, pos)
	if list != nil && len(queue.freeChunkTicks) < 256 && cap(list.ticks) <= 16384 {
		list.ticks = list.ticks[:0]
		list.due = math.MaxInt64
		queue.freeChunkTicks = append(queue.freeChunkTicks, list)
	}
}

type scheduledTick struct {
	pos      cube.Pos
	btype    string
	t        int64
	priority int32
	order    int64
	// queueIndex is the index of the tick among the ticks of its chunk.
	queueIndex int
	deferred   bool // t is a relative saved delay until block-ticking promotion.
}

type scheduledTickGroup struct {
	end, next int
}

type scheduledTickIndex struct {
	pos      cube.Pos
	typeName string
}

type scheduledTickTypeKey struct {
	kind     chunk.ScheduledTickKind
	typeName string
}

const maxScheduledTicksPerTick = 65536

// newScheduledTickQueue creates a queue for block ticks.
func newScheduledTickQueue(tick int64) *scheduledTickQueue {
	return newScheduledTickQueueForKind(tick, false)
}

// newScheduledFluidTickQueue creates a queue for fluid ticks.
func newScheduledFluidTickQueue(tick int64) *scheduledTickQueue {
	return newScheduledTickQueueForKind(tick, true)
}

func newScheduledTickQueueForKind(tick int64, fluid bool) *scheduledTickQueue {
	return &scheduledTickQueue{
		scheduledTicks: make(map[scheduledTickIndex]int64),
		currentTick:    tick,
		processedTick:  tick,
		fluid:          fluid,
	}
}

// cancel removes one type/position identity without disturbing other queued
// types or newly scheduled ticks at that position.
func (queue *scheduledTickQueue) cancel(index scheduledTickIndex) bool {
	_, removed := queue.scheduledTicks[index]
	delete(queue.scheduledTicks, index)
	chunkPos := chunkPosFromBlockPos(index.pos)
	match := func(t scheduledTick) bool { return t.pos == index.pos && t.btype == index.typeName }
	drop := func(t scheduledTick) bool {
		if !match(t) {
			return false
		}
		removed = true
		if t.deferred {
			if queue.deferredChunks[chunkPos] <= 1 {
				delete(queue.deferredChunks, chunkPos)
			} else {
				queue.deferredChunks[chunkPos]--
			}
		}
		return true
	}
	if list := queue.chunks[chunkPos]; list != nil {
		list.ticks = slices.DeleteFunc(list.ticks, drop)
		if len(list.ticks) == 0 {
			queue.releaseChunkTicks(chunkPos, list)
		} else {
			list.updateDue()
		}
	}
	queue.pendingTicks = slices.DeleteFunc(queue.pendingTicks, drop)
	if queue.processing {
		if !queue.runIndexBuilt {
			if queue.runIndex == nil {
				queue.runIndex = make(map[scheduledTickIndex]int, len(queue.run))
			} else {
				clear(queue.runIndex)
			}
			for i, t := range queue.run {
				if t.btype != "" {
					queue.runIndex[scheduledTickIndex{pos: t.pos, typeName: t.btype}] = i
				}
			}
			queue.runIndexBuilt = true
		}
		if i, ok := queue.runIndex[index]; ok {
			queue.run[i] = scheduledTick{}
			delete(queue.runIndex, index)
			removed = true
		}
	}
	return removed
}

// schedule schedules a live update after the requested delay in ticks. Only
// the first pending update for a type at a position is kept.
func (queue *scheduledTickQueue) schedule(br BlockRegistry, pos cube.Pos, b Block, delay time.Duration) bool {
	due := queue.currentTick + int64(max(delay/(time.Second/20), 0))
	return queue.scheduleAt(br, pos, b, due, 0)
}

// scheduleAt inserts a live tick at its absolute trigger tick.
func (queue *scheduledTickQueue) scheduleAt(br BlockRegistry, pos cube.Pos, b Block, due int64, priority int32) bool {
	return queue.insertTick(br, pos, b, due, priority, false)
}

func (queue *scheduledTickQueue) insertTick(br BlockRegistry, pos cube.Pos, b Block, due int64, priority int32, deferred bool) bool {
	var typeName string
	if queue.fluid {
		liquid, ok := b.(Liquid)
		if !ok {
			panic("scheduled fluid tick: type is not a liquid")
		}
		typeName = scheduledFluidTickType(liquid)
	} else {
		rid := br.BlockRuntimeID(b)
		if br != queue.tickTypeReg {
			queue.tickTypeReg = br
			clear(queue.tickTypeByRID)
		}
		if int(rid) < len(queue.tickTypeByRID) && queue.tickTypeByRID[rid] != "" {
			typeName = queue.tickTypeByRID[rid]
		} else {
			typeName = scheduledTickType(br, b)
			if int(rid) < 65536 {
				if int(rid) >= len(queue.tickTypeByRID) {
					grown := make([]string, int(rid)+256)
					copy(grown, queue.tickTypeByRID)
					queue.tickTypeByRID = grown
				}
				queue.tickTypeByRID[rid] = typeName
			}
		}
	}
	return queue.insertTypeTick(pos, typeName, due, priority, deferred)
}

// insertTypeTick retains the source registry identity even when multiple Java
// block types share one native palette representation.
func (queue *scheduledTickQueue) insertTypeTick(pos cube.Pos, typeName string, due int64, priority int32, deferred bool) bool {
	if f := queue.faults; f != nil && len(f.m) != 0 && f.quarantined(pos, typeName) {
		// The block keeps panicking: it gets no more ticks, which ends the
		// storms of a block that schedules itself.
		return false
	}
	index := scheduledTickIndex{pos: pos, typeName: typeName}
	if _, exists := queue.scheduledTicks[index]; exists {
		return false
	}
	priority = normalizeScheduledTickPriority(priority)
	t := scheduledTick{pos: pos, t: due, btype: typeName, priority: priority, order: queue.nextOrder, deferred: deferred}
	if deferred {
		queue.reserveDeferredChunk(chunkPosFromBlockPos(pos))
	} else {
		queue.nextOrder++
	}
	queue.scheduledTicks[index] = due
	if queue.processing {
		queue.pendingTicks = append(queue.pendingTicks, t)
	} else {
		queue.push(t)
	}
	return true
}

func (queue *scheduledTickQueue) reserveDeferredChunk(pos ChunkPos) {
	if queue.deferredChunks == nil {
		queue.deferredChunks = make(map[ChunkPos]int)
	}
	queue.deferredChunks[pos]++
}

func (queue *scheduledTickQueue) activateChunk(pos ChunkPos, now int64) {
	count := queue.deferredChunks[pos]
	if count == 0 {
		return
	}
	order := -int64(count)
	activate := func(ticks []scheduledTick) {
		for i := range ticks {
			tick := &ticks[i]
			if tick.deferred && chunkPosFromBlockPos(tick.pos) == pos {
				tick.deferred = false
				tick.t += now
				tick.order = order
				order++
				queue.scheduledTicks[scheduledTickIndex{pos: tick.pos, typeName: tick.btype}] = tick.t
			}
		}
	}
	if list := queue.chunks[pos]; list != nil {
		activate(list.ticks)
		list.updateDue()
	}
	activate(queue.pendingTicks)
	delete(queue.deferredChunks, pos)
}

// scheduledTickType returns the Java registry type represented by a native
// block state. Scheduled ticks identify a type, not an individual state.
func scheduledTickType(registry BlockRegistry, b Block) string {
	rid := registry.BlockRuntimeID(b)
	name, properties, ok := registry.RuntimeIDToState(rid)
	if !ok {
		panic("scheduled tick: registry cannot resolve block runtime ID")
	}
	return canonicalBlockOfNative(name, properties)
}

func scheduledFluidTickType(liquid Liquid) string {
	name := liquid.LiquidType()
	if name == "" {
		panic("scheduled fluid tick: empty liquid type")
	}
	if !strings.Contains(name, ":") {
		name = "minecraft:" + name
	}
	// Java LiquidBlock maps level zero to the source fluid. Bedrock's
	// water/flowing_water names independently encode the native Still flag.
	if liquid.LiquidDepth() != 8 || liquid.LiquidFalling() {
		switch name {
		case "minecraft:water":
			return "minecraft:flowing_water"
		case "minecraft:lava":
			return "minecraft:flowing_lava"
		}
	}
	return name
}

func scheduledFluidTickMatches(liquid Liquid, typeName string) bool {
	name := liquid.LiquidType()
	if name == "" {
		panic("scheduled fluid tick: empty liquid type")
	}
	if !strings.Contains(name, ":") {
		name = "minecraft:" + name
	}
	if name == "minecraft:water" {
		return typeName == "minecraft:water" || typeName == "minecraft:flowing_water"
	}
	if name == "minecraft:lava" {
		return typeName == "minecraft:lava" || typeName == "minecraft:flowing_lava"
	}
	return name == typeName
}

func normalizeScheduledTickPriority(priority int32) int32 {
	if priority < -3 {
		return -3
	}
	if priority > 3 {
		return 3
	}
	return priority
}

// fromChunk returns the ticks owned by the chunk containing each scheduled
// position, retaining insertion order for native saved-tick list order.
func (queue *scheduledTickQueue) fromChunk(pos ChunkPos) []chunk.SavedScheduledTick {
	return queue.appendFromChunk(nil, pos)
}

// appendFromChunk appends the ticks owned by the chunk containing each
// scheduled position to dst, retaining insertion order for native saved-tick
// list order.
func (queue *scheduledTickQueue) appendFromChunk(dst []chunk.SavedScheduledTick, pos ChunkPos) []chunk.SavedScheduledTick {
	var listed []scheduledTick
	if list := queue.chunks[pos]; list != nil {
		listed = list.ticks
	}
	if len(listed) == 0 && len(queue.pendingTicks) == 0 {
		return dst
	}
	ordered := queue.saveTicks[:0]
	for _, t := range listed {
		if pos == chunkPosFromBlockPos(t.pos) {
			ordered = append(ordered, t)
		}
	}
	for _, t := range queue.pendingTicks {
		if pos == chunkPosFromBlockPos(t.pos) {
			ordered = append(ordered, t)
		}
	}
	if len(ordered) == 0 {
		return dst
	}
	if len(ordered) > 1 {
		slices.SortStableFunc(ordered, func(a, b scheduledTick) int {
			if a.deferred != b.deferred {
				if a.deferred {
					return -1
				}
				return 1
			}
			if a.deferred {
				return 0
			}
			if a.order < b.order {
				return -1
			}
			if a.order > b.order {
				return 1
			}
			return 0
		})
	}
	kind := chunk.BlockTick
	if queue.fluid {
		kind = chunk.FluidTick
	}
	dst = slices.Grow(dst, len(ordered))
	for _, t := range ordered {
		delay := t.t
		if !t.deferred {
			delay -= queue.currentTick
		}
		clampedDelay := int32(max(math.MinInt32, min(math.MaxInt32, delay)))
		dst = append(dst, chunk.SavedScheduledTick{
			ScheduledTick: chunk.ScheduledTick{Pos: t.pos, Kind: kind, Type: t.btype, Priority: t.priority},
			Delay:         clampedDelay,
		})
	}
	clear(ordered)
	queue.saveTicks = ordered[:0]
	return dst
}

// removeChunk removes all scheduled ticks positioned within a ChunkPos.
func (queue *scheduledTickQueue) removeChunk(pos ChunkPos) {
	delete(queue.deferredChunks, pos)
	if list := queue.chunks[pos]; list != nil {
		for _, tick := range list.ticks {
			delete(queue.scheduledTicks, scheduledTickIndex{pos: tick.pos, typeName: tick.btype})
		}
		queue.releaseChunkTicks(pos, list)
	}
	queue.pendingTicks = slices.DeleteFunc(queue.pendingTicks, func(tick scheduledTick) bool {
		if chunkPosFromBlockPos(tick.pos) != pos {
			return false
		}
		delete(queue.scheduledTicks, scheduledTickIndex{pos: tick.pos, typeName: tick.btype})
		return true
	})
}

func (queue *scheduledTickQueue) add(ticks []scheduledTick) {
	count := int64(len(ticks))
	for i, t := range ticks {
		index := scheduledTickIndex{pos: t.pos, typeName: t.btype}
		if _, exists := queue.scheduledTicks[index]; exists {
			continue
		}
		t.priority = normalizeScheduledTickPriority(t.priority)
		t.order = int64(i) - count
		if t.deferred {
			queue.reserveDeferredChunk(chunkPosFromBlockPos(t.pos))
		}
		queue.scheduledTicks[index] = t.t
		queue.push(t)
	}
}
