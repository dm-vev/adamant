package world

import "slices"

// Match the existing dense grid limit. On 64-bit systems this retains at
// most 1 MiB per columnRef buffer and 512 KiB for the eligible pointer grid.
// Map hints and entry counts use the same limit, not a byte budget.
const maxRetainedTickColumns = blockAreaSetMaxGridCells

// takeColumnRefs detaches the buffer until the pass finishes. A callback in a
// synchronous world may start another tick while the snapshot is still in use.
func takeColumnRefs(scratch *[]columnRef, n int) []columnRef {
	refs := *scratch
	*scratch = nil
	if cap(refs) < n {
		return make([]columnRef, 0, n)
	}
	return refs[:0]
}

func releaseColumnRefs(scratch *[]columnRef, refs []columnRef) {
	if cap(refs) > maxRetainedTickColumns {
		// The buffer was detached on entry. Leave any smaller buffer
		// returned by a nested tick in place.
		return
	}
	clear(refs) // Do not keep unloaded columns alive between ticks.
	*scratch = refs[:0]
}

// collectSynchronousColumns snapshots all loaded columns in tick order.
// Synchronous worlds skip the forced-column pass, so its buffer is free
// until the caller releases the snapshot.
func (w *World) collectSynchronousColumns() []columnRef {
	columns := takeColumnRefs(&w.scratchForcedColumns, len(w.chunks))
	for pos, col := range w.chunks {
		columns = append(columns, columnRef{pos: pos, col: col})
	}
	sortColumnRefs(columns)
	return columns
}

// finishBlockTickPass receives the pending count from before callbacks start
// deleting entries. Clearing a map alone does not shrink its backing store.
func (w *World) finishBlockTickPass(pending int) {
	w.blockTickingPass = false
	if pending > maxRetainedTickColumns {
		w.pendingBlockTickChunks = nil
	}
	if len(w.scratchSeenChunks) > maxRetainedTickColumns {
		w.scratchSeenChunks = nil
	}
	if len(w.scratchVisitedAreas) > maxRetainedTickColumns {
		w.scratchVisitedAreas = nil
	}
}

// trimTickAreas runs once after the scheduled and random block passes share
// the area index. The scheduled pass can expand it even with no active columns.
func (w *World) trimTickAreas() {
	areas := &w.scratchBlockAreaSet
	if len(areas.chunks) > maxRetainedTickColumns {
		areas.chunks = nil
	}
	if max(cap(w.scratchLoaderAreas), cap(areas.unique), cap(areas.large)) > maxRetainedTickColumns {
		w.scratchLoaderAreas = nil
		*areas = blockAreaSet{}
	}
}

// blockAreaSet.expand selects the sparse map for bounding boxes larger
// than blockAreaSetMaxGridCells, so this grid already has a fixed bound.
func (w *World) prepareAsyncBlockTickGrid(areaSet *blockAreaSet) []*Column {
	size := int(areaSet.width) * int(areaSet.height)
	grid := w.scratchEligibleGrid
	if cap(grid) < size {
		grid = make([]*Column, size)
		w.scratchEligibleGrid = grid
	} else {
		grid = grid[:size]
		clear(grid)
	}
	areaSet.forEachGrid(func(idx int, pos ChunkPos) {
		col := w.activeOrForcedColumn(pos)
		if col == nil {
			return
		}
		grid[idx] = col
		if w.blockTickingReady(pos, col) {
			w.pendingBlockTickChunks[pos] = struct{}{}
		}
	})
	return grid
}

func (w *World) resetVisitedAreas(n int) map[blockAreaKey]struct{} {
	if w.scratchVisitedAreas == nil {
		w.scratchVisitedAreas = make(map[blockAreaKey]struct{}, min(n, maxRetainedTickColumns))
	} else {
		clear(w.scratchVisitedAreas)
	}
	return w.scratchVisitedAreas
}

func (w *World) visitAsyncColumnsGrid(tick int64, loaderAreas []loaderActiveArea, areaSet *blockAreaSet, eligibleGrid []*Column, visit func(columnRef)) {
	visitedAreas := w.resetVisitedAreas(len(loaderAreas))
	minX, minZ := areaSet.minX, areaSet.minZ
	width, height := areaSet.width, areaSet.height
	wInt := int(width)
	for index, area := range loaderAreas {
		key := blockAreaKey{pos: area.pos, radius: area.radius, square: area.square}
		shuffled := randomizeChunkArea(tick, uint64(index))
		if _, done := visitedAreas[key]; done {
			if shuffled {
				w.randomIntN(255)
				w.randomIntN(255)
			}
			continue
		}
		minimum, maximum := ChunkPos{area.pos[0] - area.radius, area.pos[1] - area.radius}, ChunkPos{area.pos[0] + area.radius, area.pos[1] + area.radius}
		if visitChunkRectangle(minimum, maximum, shuffled, w.randomIntN, func(pos ChunkPos) {
			if !blockColumnWithinArea(pos, area) {
				return
			}
			dx, dz := pos[0]-minX, pos[1]-minZ
			if uint32(dx) >= uint32(width) || uint32(dz) >= uint32(height) {
				return
			}
			idx := int(dz)*wInt + int(dx)
			col := eligibleGrid[idx]
			if col == nil {
				return
			}
			eligibleGrid[idx] = nil
			visit(columnRef{pos: pos, col: col})
		}) {
			visitedAreas[key] = struct{}{}
		}
	}
	if len(w.forcedChunks) == 0 {
		return
	}
	forced := takeColumnRefs(&w.scratchForcedColumns, 0)
	for pos := range w.forcedChunks {
		dx, dz := pos[0]-minX, pos[1]-minZ
		if uint32(dx) >= uint32(width) || uint32(dz) >= uint32(height) {
			continue
		}
		idx := int(dz)*wInt + int(dx)
		if col := eligibleGrid[idx]; col != nil {
			eligibleGrid[idx] = nil
			forced = append(forced, columnRef{pos: pos, col: col})
		}
	}
	w.visitForcedColumns(forced, visit)
}

func (w *World) visitAsyncColumnsMap(tick int64, loaderAreas []loaderActiveArea, columns asyncBlockColumns, areaSet *blockAreaSet, visit func(columnRef)) {
	if w.scratchSeenChunks == nil {
		w.scratchSeenChunks = make(map[ChunkPos]struct{}, min(len(columns.eligible), maxRetainedTickColumns))
	}
	seen := w.scratchSeenChunks
	clear(seen)
	visitedAreas := w.resetVisitedAreas(len(loaderAreas))
	anyLargeUnvisited := false
	for index, area := range loaderAreas {
		key := blockAreaKey{pos: area.pos, radius: area.radius, square: area.square}
		shuffled := randomizeChunkArea(tick, uint64(index))
		if _, done := visitedAreas[key]; done {
			if shuffled {
				w.randomIntN(255)
				w.randomIntN(255)
			}
			continue
		}
		minimum, maximum := ChunkPos{area.pos[0] - area.radius, area.pos[1] - area.radius}, ChunkPos{area.pos[0] + area.radius, area.pos[1] + area.radius}
		if visitChunkRectangle(minimum, maximum, shuffled, w.randomIntN, func(pos ChunkPos) {
			if !blockColumnWithinArea(pos, area) {
				return
			}
			if _, done := seen[pos]; done {
				return
			}
			col := columns.eligible[pos]
			if col == nil {
				return
			}
			seen[pos] = struct{}{}
			visit(columnRef{pos: pos, col: col})
		}) {
			visitedAreas[key] = struct{}{}
		} else if area.radius >= 0 {
			anyLargeUnvisited = true
		}
	}
	w.visitAsyncBlockAreaFallback(anyLargeUnvisited, columns.refs, columns.eligible, seen, areaSet, visit)
}

// asyncBlockColumns keeps the ownership decision made before any actor
// callbacks. The set of forced chunks may change during a visit.
type asyncBlockColumns struct {
	eligible map[ChunkPos]*Column
	refs     []columnRef
	ownsRefs bool
}

func (c asyncBlockColumns) release(w *World) {
	if c.ownsRefs {
		releaseColumnRefs(&w.scratchRegionRefs, c.refs)
	}
	if c.eligible != nil && len(c.eligible) <= maxRetainedTickColumns {
		clear(c.eligible)
		w.scratchEligibleColumns = c.eligible
	}
}

func (w *World) prepareAsyncBlockTickEligible(areaSet *blockAreaSet) asyncBlockColumns {
	eligible := w.scratchEligibleColumns
	w.scratchEligibleColumns = nil
	if eligible == nil {
		hint := min(len(areaSet.chunks), len(w.activeColumns)+len(w.forcedChunks), maxRetainedTickColumns)
		eligible = make(map[ChunkPos]*Column, hint)
	}
	if len(areaSet.large) == 0 {
		// Every active area was expanded into areaSet.chunks, so only those
		// coordinates can be eligible; skip scanning all active columns.
		for pos := range areaSet.chunks {
			col := w.activeOrForcedColumn(pos)
			if col == nil {
				continue
			}
			eligible[pos] = col
			if w.blockTickingReady(pos, col) {
				w.pendingBlockTickChunks[pos] = struct{}{}
			}
		}
		return asyncBlockColumns{eligible: eligible}
	}
	columns := w.collectAsyncColumns()
	columns.eligible = eligible
	for _, ref := range columns.refs {
		eligible[ref.pos] = ref.col
		if areaSet.contains(ref.pos) && w.blockTickingReady(ref.pos, ref.col) {
			w.pendingBlockTickChunks[ref.pos] = struct{}{}
		}
	}
	return columns
}

func (w *World) visitAsyncBlockAreaFallback(anyLargeUnvisited bool, columns []columnRef, eligible map[ChunkPos]*Column, seen map[ChunkPos]struct{}, areaSet *blockAreaSet, visit func(columnRef)) {
	if anyLargeUnvisited {
		if columns == nil {
			snapshot := w.collectAsyncColumns()
			defer snapshot.release(w)
			columns = snapshot.refs
		}
		for _, ref := range columns {
			if _, done := seen[ref.pos]; !done && areaSet.contains(ref.pos) {
				visit(ref)
			}
		}
		return
	}
	if len(w.forcedChunks) == 0 {
		return
	}
	forced := takeColumnRefs(&w.scratchForcedColumns, 0)
	for pos := range w.forcedChunks {
		if _, done := seen[pos]; done {
			continue
		}
		if col := eligible[pos]; col != nil {
			forced = append(forced, columnRef{pos: pos, col: col})
		}
	}
	w.visitForcedColumns(forced, visit)
}

func (w *World) visitForcedColumns(forced []columnRef, visit func(columnRef)) {
	defer releaseColumnRefs(&w.scratchForcedColumns, forced)
	sortColumnRefs(forced)
	for _, ref := range forced {
		visit(ref)
	}
}

func sortColumnRefs(columns []columnRef) {
	slices.SortFunc(columns, func(a, b columnRef) int {
		if a.pos[0] < b.pos[0] || a.pos[0] == b.pos[0] && a.pos[1] < b.pos[1] {
			return -1
		}
		if a.pos != b.pos {
			return 1
		}
		return 0
	})
}

func (w *World) activeOrForcedColumn(pos ChunkPos) *Column {
	if idx, ok := w.activeColumnIndex[pos]; ok {
		return w.activeColumns[idx].col
	}
	if _, forced := w.forcedChunks[pos]; forced {
		return w.chunks[pos]
	}
	return nil
}

// collectAsyncColumns borrows the live active list unless a sorted union
// is needed. Region workers have joined before block ticking starts. Their
// scratch buffer is idle here, even when the forced-only pass needs its own.
func (w *World) collectAsyncColumns() asyncBlockColumns {
	if len(w.forcedChunks) == 0 {
		return asyncBlockColumns{refs: w.activeColumns}
	}
	columns := takeColumnRefs(&w.scratchRegionRefs, len(w.activeColumns)+len(w.forcedChunks))
	for pos := range w.forcedChunks {
		if col, ok := w.chunks[pos]; ok {
			columns = append(columns, columnRef{pos: pos, col: col})
		}
	}
	for _, ref := range w.activeColumns {
		if _, forced := w.forcedChunks[ref.pos]; !forced {
			columns = append(columns, ref)
		}
	}
	sortColumnRefs(columns)
	return asyncBlockColumns{refs: columns, ownsRefs: true}
}

func columnWithinAreas(pos ChunkPos, areas []loaderActiveArea) bool {
	for _, area := range areas {
		dx := pos[0] - area.pos[0]
		if dx > area.radius || dx < -area.radius {
			continue
		}
		dz := pos[1] - area.pos[1]
		if dz > area.radius || dz < -area.radius {
			continue
		}
		dist := int64(dx)*int64(dx) + int64(dz)*int64(dz)
		if dist <= area.radiusSq {
			return true
		}
	}
	return false
}
