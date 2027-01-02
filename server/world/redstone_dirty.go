package world

import "github.com/dm-vev/adamant/server/block/cube"

// redstoneDirty records why a position needs redstone evaluation.
type redstoneDirty struct {
	changed                 cube.Pos
	hasChanged              bool
	changedRedstoneRelevant bool
	source                  cube.Pos
	hasSource               bool
	sourceRedstoneRelevant  bool
	cause                   RedstoneUpdateCause
}

type redstoneDirtyEntry struct {
	pos cube.Pos
	d   redstoneDirty
}

// invalidateAround marks pos and its direct neighbours dirty for redstone evaluation.
func (e *redstoneEngine) invalidateAround(pos, changed cube.Pos, cause RedstoneUpdateCause, r cube.Range) {
	e.invalidateAroundWith(pos, redstoneDirty{changed: changed, hasChanged: true, source: changed, hasSource: true, cause: cause}, r)
}

// invalidateAroundBlockChange marks pos and its direct neighbours dirty for a block change.
func (e *redstoneEngine) invalidateAroundBlockChange(pos cube.Pos, before, after Block, cause RedstoneUpdateCause, r cube.Range) {
	d := redstoneDirty{
		changed:                 pos,
		hasChanged:              true,
		changedRedstoneRelevant: isRedstoneRelevant(before) || isRedstoneRelevant(after),
		sourceRedstoneRelevant:  isRedstoneRelevant(before) || isRedstoneRelevant(after),
		source:                  pos,
		hasSource:               true,
		cause:                   cause,
	}
	e.invalidateAroundWith(pos, d, r)
}

// invalidateAroundWith marks pos and its direct neighbours dirty using the same update context.
func (e *redstoneEngine) invalidateAroundWith(pos cube.Pos, d redstoneDirty, r cube.Range) {
	if e == nil || pos.OutOfBounds(r) {
		return
	}
	e.invalidate(pos, d, r)
	pos.Neighbours(func(neighbour cube.Pos) {
		e.invalidate(neighbour, d, r)
	}, r)
}

// invalidate marks a single in-range position dirty for redstone evaluation.
func (e *redstoneEngine) invalidate(pos cube.Pos, d redstoneDirty, r cube.Range) {
	if pos.OutOfBounds(r) {
		return
	}
	if existing, ok := e.dirty[pos]; ok {
		merged := mergeRedstoneDirty(existing, d)
		e.dirty[pos] = merged
		if merged.hasChanged {
			e.trackDirtyChanged(pos, merged.changed)
		}
		return
	}
	e.dirty[pos] = d
	e.trackPos(pos)
	if d.hasChanged {
		e.trackDirtyChanged(pos, d.changed)
	}
}

// mergeRedstoneDirty keeps the strongest cause when multiple invalidations touch the same position before evaluation.
func mergeRedstoneDirty(a, b redstoneDirty) redstoneDirty {
	if a.hasSource && b.hasSource && a.source == b.source {
		a.sourceRedstoneRelevant = a.sourceRedstoneRelevant || b.sourceRedstoneRelevant
		b.sourceRedstoneRelevant = a.sourceRedstoneRelevant
	}
	if redstoneDirtyPriority(b) >= redstoneDirtyPriority(a) {
		b.changedRedstoneRelevant = a.changedRedstoneRelevant || b.changedRedstoneRelevant
		return b
	}
	a.changedRedstoneRelevant = a.changedRedstoneRelevant || b.changedRedstoneRelevant
	return a
}

func redstoneDirtyPriority(d redstoneDirty) int {
	switch d.cause {
	case RedstoneUpdateCauseBlockUpdate:
		return 3
	case RedstoneUpdateCauseScheduledTick:
		return 2
	case RedstoneUpdateCauseCompilerRebuild:
		return 1
	default:
		return 0
	}
}

func (e *redstoneEngine) trackPos(pos cube.Pos) {
	cp := chunkPosFromBlockPos(pos)
	if e.chunkIndex == nil {
		e.chunkIndex = make(map[ChunkPos]map[cube.Pos]struct{})
	}
	m := e.chunkIndex[cp]
	if m == nil {
		m = make(map[cube.Pos]struct{})
		e.chunkIndex[cp] = m
	}
	m[pos] = struct{}{}
}

func (e *redstoneEngine) trackDirtyChanged(pos, changed cube.Pos) {
	cp := chunkPosFromBlockPos(changed)
	if e.dirtyByChanged == nil {
		e.dirtyByChanged = make(map[ChunkPos]map[cube.Pos]struct{})
	}
	m := e.dirtyByChanged[cp]
	if m == nil {
		if n := len(e.spareDirtySets); n > 0 {
			m = e.spareDirtySets[n-1]
			e.spareDirtySets[n-1] = nil
			e.spareDirtySets = e.spareDirtySets[:n-1]
		} else {
			m = make(map[cube.Pos]struct{})
		}
		e.dirtyByChanged[cp] = m
	}
	m[pos] = struct{}{}
}

// removeChunk drops transient redstone state tied to an unloaded chunk in O(R_chunk).
func (e *redstoneEngine) removeChunk(chunkPos ChunkPos) {
	if e == nil {
		return
	}
	e.circuitTraversal.removeChunk(chunkPos)
	if positions := e.chunkIndex[chunkPos]; len(positions) != 0 {
		for pos := range positions {
			delete(e.dirty, pos)
			delete(e.power, pos)
			delete(e.output, pos)
			delete(e.circuits, pos)
			delete(e.circuitOutputs, pos)
			delete(e.circuitPowers, pos)
			delete(e.producers, pos)
			delete(e.pendingProducers, pos)
			delete(e.circuitPowerOutputs, pos)
			delete(e.circuitCauses, pos)
			delete(e.circuitOutputCauses, pos)
		}
		delete(e.chunkIndex, chunkPos)
	}
	if dirtyPositions := e.dirtyByChanged[chunkPos]; len(dirtyPositions) != 0 {
		for pos := range dirtyPositions {
			if d, ok := e.dirty[pos]; ok && d.hasChanged && chunkPosFromBlockPos(d.changed) == chunkPos {
				delete(e.dirty, pos)
			}
		}
		delete(e.dirtyByChanged, chunkPos)
	}
}

// forget clears cached redstone input and output power for pos.
func (e *redstoneEngine) forget(pos cube.Pos) {
	if e == nil {
		return
	}
	delete(e.power, pos)
	delete(e.output, pos)
	delete(e.evaluating, pos)
}

// dropDirty forgets the positions left to evaluate, as after a panic of
// their evaluation, which they would cause again.
func (e *redstoneEngine) dropDirty() {
	if e == nil {
		return
	}
	e.dirty = make(map[cube.Pos]redstoneDirty)
	e.dirtyScratch = nil
	e.dirtyByChanged = nil
	clear(e.pendingProducers)
	clear(e.circuitOutputs)
	clear(e.circuitOutputCauses)
	clear(e.circuitPowerOutputs)
	clear(e.circuitInputs)
	clear(e.evaluating)
	clear(e.suppressedSources)
	e.readingCircuitOutputs = false
	e.releaseScratch()
}

// swapDirty exchanges e.dirty with the reusable scratch map so each tick
// evaluates a stable snapshot while new invalidations write to e.dirty.
func (e *redstoneEngine) swapDirty() map[cube.Pos]redstoneDirty {
	dirty := e.dirty
	if e.dirtyScratch != nil {
		e.dirty = e.dirtyScratch
		e.dirtyScratch = nil
	} else {
		// A rebuild need not be followed by an equally large batch.
		hint := len(dirty)
		if hint > maxRedstoneScratch {
			hint = 0
		}
		e.dirty = make(map[cube.Pos]redstoneDirty, hint)
	}
	// Only pending invalidations need the reverse index for chunk removal.
	// Recycle small sets immediately so updates produced by this tick can
	// use them without retaining a large rebuild's entire index.
	const maxSets, maxPositions = 32, 256
	for _, positions := range e.dirtyByChanged {
		if len(e.spareDirtySets) == maxSets {
			break
		}
		if len(positions) <= maxPositions {
			clear(positions)
			e.spareDirtySets = append(e.spareDirtySets, positions)
		}
	}
	e.dirtyByChanged = resetRedstoneMap(e.dirtyByChanged)
	return dirty
}

func (e *redstoneEngine) releaseDirty(dirty map[cube.Pos]redstoneDirty) {
	e.dirtyScratch = resetRedstoneMap(dirty)
}

// redstoneDirtyContextSlice returns the direct dirty context for pos, or the
// nearest context that pulled a connected block into the graph.
func redstoneDirtyContextSlice(dirty map[cube.Pos]redstoneDirty, list []redstoneDirtyEntry, pos cube.Pos) redstoneDirty {
	if d, ok := dirty[pos]; ok {
		return d
	}
	if len(list) == 1 {
		return list[0].d
	}
	var (
		bestPos  cube.Pos
		best     redstoneDirty
		bestDist int
		ok       bool
	)
	for i := range list {
		dist := redstoneManhattanDistance(pos, list[i].pos)
		if !ok || dist < bestDist || (dist == bestDist && compareBlockPos(list[i].pos, bestPos) < 0) {
			bestPos, best, bestDist, ok = list[i].pos, list[i].d, dist, true
		}
	}
	if !ok {
		return redstoneDirty{changed: pos, hasChanged: true, source: pos, hasSource: true, cause: RedstoneUpdateCauseCompilerRebuild}
	}
	return best
}

// redstoneUpdate builds the public update payload for a dirty context.
func (d redstoneDirty) redstoneUpdate(pos cube.Pos, before Block, oldPower, newPower int, tick int64) RedstoneUpdate {
	return RedstoneUpdate{
		Pos:                     pos,
		ChangedNeighbour:        d.changed,
		HasChangedNeighbour:     d.hasChanged,
		ChangedRedstoneRelevant: d.changedRedstoneRelevant,
		Source:                  d.source,
		HasSource:               d.hasSource,
		SourceRedstoneRelevant:  d.sourceRedstoneRelevant,
		Before:                  before,
		OldPower:                oldPower,
		NewPower:                newPower,
		CurrentTick:             tick,
		Cause:                   d.cause,
	}
}

// propagatedFrom keeps the original source but records the block state that changed during propagation.
func (d redstoneDirty) propagatedFrom(pos cube.Pos) redstoneDirty {
	d.changed = pos
	d.hasChanged = true
	d.changedRedstoneRelevant = true
	return d
}

func redstoneManhattanDistance(a, b cube.Pos) int {
	return abs(a[0]-b[0]) + abs(a[1]-b[1]) + abs(a[2]-b[2])
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
