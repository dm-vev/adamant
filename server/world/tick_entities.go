package world

import (
	"runtime/debug"
	"sync/atomic"
	"time"

	"github.com/dm-vev/adamant/internal/faultcheck"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/parallel"
	"github.com/go-gl/mathgl/mgl64"
)

const passiveMaintenanceInterval = 80

type entityChunkRef struct {
	col *Column
	pos ChunkPos
	// waiting is set while chunks within two chunks of pos are still
	// generating, so that only players in the chunk tick.
	waiting bool
}

// updateEntityTickingAreas stamps the columns whose entities tick this
// tick: those within the simulation distance of the world of one of the
// loaders passed, as Java ticks the entities of the chunks within the
// simulation distance of players, and those forced to load. The entities of
// a column loaded later tick from the next tick on.
func (w *World) updateEntityTickingAreas(loaders []*Loader) {
	w.entityTickingStamp++
	if w.entityTickingSeen == nil {
		w.entityTickingSeen = make(map[loaderActiveArea]struct{})
	}
	clear(w.entityTickingSeen)
	r := int32(w.tickRange())
	for _, loader := range loaders {
		w.stampEntityTicking(loader.activeArea(r))
	}
	w.forcedChunksMu.RLock()
	for pos := range w.forcedChunks {
		w.stampEntityTicking(loaderActiveArea{pos: pos})
	}
	w.forcedChunksMu.RUnlock()
}

// stampEntityTicking stamps the loaded columns within area.
func (w *World) stampEntityTicking(area loaderActiveArea) {
	if _, ok := w.entityTickingSeen[area]; ok {
		return
	}
	w.entityTickingSeen[area] = struct{}{}
	for dx := -area.radius; dx <= area.radius; dx++ {
		for dz := -area.radius; dz <= area.radius; dz++ {
			if int64(dx)*int64(dx)+int64(dz)*int64(dz) > area.radiusSq {
				continue
			}
			pos := ChunkPos{area.pos[0] + dx, area.pos[1] + dz}
			if c, ok := w.chunks[pos]; ok {
				if c.entityTickingStamp < w.entityTickingStamp && len(w.deferredSpreads) != 0 {
					// The column comes to tick: the light deferred around
					// it is spread before it is read.
					w.undeferSpreadsNear(pos)
				}
				c.entityTickingStamp = w.entityTickingStamp + 1
			}
		}
	}
}

// entitiesTick reports whether the entities of col tick this tick. Those
// of every column of a synchronous world do.
func (w *World) entitiesTick(col *Column) bool {
	return w.conf.Synchronous || col.entityTickingStamp == w.entityTickingStamp+1
}

// tickEntities ticks all entities in the world, making sure they are still located in the correct chunks and
// updating where necessary.
//
// The implementation purposefully separates entities into "active" (chunks within the simulation distance of a
// loader) and "sleeping" (chunks further away) cohorts. Only the active cohort is processed every tick. Sleeping
// chunks are serviced on a coarse cadence to avoid spending CPU time on areas of the world that no player can
// currently interact with. This mirrors the behaviour of the vanilla server simulation distance and greatly
// reduces per-tick iteration costs on large worlds while still keeping important counters such as entity age and
// fire timers consistent.
func (t ticker) tickEntities(tx *Tx, tick int64) {
	t.tickEntitiesInPhase(tx, tick, false)
}

func (t ticker) tickEntitiesInPhase(tx *Tx, tick int64, afterBlocks bool) {
	const sleepMaintenanceInterval = 40 // ~2 seconds between maintenance passes for sleeping chunks.

	w := tx.World()
	if !afterBlocks {
		t.prefetchEntities(tx)
	}

	lazyMaintenance := tick%sleepMaintenanceInterval == 0

	var regionsTicked bool
	if w.conf.Regions {
		// The columns ticking actively tick in regions, those sleeping on the
		// owner afterwards.
		active := takeColumnRefs(&w.scratchRegionRefs, 0)
		for _, ref := range w.entityColumns {
			if col := ref.col; col != nil && len(col.Entities) > 0 && col.Ready() && w.entitiesTick(col) {
				if afterBlocks && !col.needsAfterBlocksPhase() {
					continue
				}
				active = append(active, ref)
			}
		}
		regionsTicked = t.tickRegions(tx, tick, active, afterBlocks)
		releaseColumnRefs(&w.scratchRegionRefs, active)
		if regionsTicked && !lazyMaintenance {
			return
		}
	}

	// Callbacks can move entities and change the column list. Snapshot it
	// after any region work, reusing the now idle region buffer.
	columns := takeColumnRefs(&w.scratchRegionRefs, len(w.entityColumns))
	columns = append(columns, w.entityColumns...)
	defer releaseColumnRefs(&w.scratchRegionRefs, columns)
	for _, ref := range columns {
		col := ref.col
		if col == nil || len(col.Entities) == 0 || !col.Ready() {
			continue
		}
		active := w.entitiesTick(col)
		if active && regionsTicked {
			continue
		}
		if afterBlocks && !col.needsAfterBlocksPhase() {
			continue
		}
		if active || lazyMaintenance {
			t.tickEntityColumn(tx, tick, ref.pos, col, active, afterBlocks)
		}
	}
}

// prefetchMinimum is the fewest entities the parallel phase before the
// entity ticks runs for: below it, spreading the work costs more than it
// saves.
const prefetchMinimum = 64

// prefetchEntities runs the parallel phase before the entities tick: each
// entity about to tick actively that implements Prefetcher reads part of
// what its tick will read, on all cores, while nothing writes to the world.
// The entities are opened on the owner first, as opening binds them to tx.
func (t ticker) prefetchEntities(tx *Tx) {
	w := tx.World()
	items := w.scratchPrefetch[:0]
	for _, ref := range w.entityColumns {
		col := ref.col
		if col == nil || len(col.Entities) == 0 || !col.Ready() || !w.entitiesTick(col) || !w.entityTickingReady(ref.pos) {
			continue
		}
		for _, handle := range col.Entities {
			state := handle.state
			if state == nil || state.quarantined {
				continue
			}
			if p, ok := state.entity(tx, handle).(Prefetcher); ok {
				items = append(items, prefetchItem{e: state.ent, p: p})
			}
		}
	}
	if len(items) >= prefetchMinimum {
		views := w.scratchViews[:0]
		w.growWorkerLocals()
		for worker := range parallel.Workers() {
			views = append(views, ReadView{w: w, locals: w.workerLocals[worker]})
		}
		var failed atomic.Pointer[parallel.Panic]
		parallel.ForWorkers(len(items), 16, func(worker, i int) {
			v := &views[worker]
			v.Reset()
			defer func() {
				// Prefetching only spares the tick work: an entity whose
				// prefetch fails reads everything in its tick instead.
				if r := recover(); r != nil {
					faultcheck.Report("world entity prefetch", r)
					failed.CompareAndSwap(nil, &parallel.Panic{Value: r, Stack: debug.Stack()})
				}
			}()
			items[i].p.Prefetch(items[i].e, v)
		})
		if p := failed.Load(); p != nil {
			w.log.Error("prefetch entity: panic", "panic", p.Value, "stack", string(p.Stack))
		}
		w.scratchViews = views[:0]
	}
	clear(items)
	w.scratchPrefetch = items[:0]
}

// prefetchItem is an entity prefetching in the parallel phase.
type prefetchItem struct {
	e Entity
	p Prefetcher
}

func (t ticker) tickQueuedEntities(tx *Tx, tick int64) {
	w := tx.World()
	queued := w.queuedEntityTicks
	w.queuedEntityTicks = nil
	for i := 0; i >= 0; {
		i = t.tickQueuedEntitiesFrom(tx, tick, queued, i)
	}
}

// tickQueuedEntitiesFrom ticks the entities queued from i on and returns
// -1 once done. A panic ends it early: the entity is blamed and the index
// after it returned.
func (t ticker) tickQueuedEntitiesFrom(tx *Tx, tick int64, queued []*EntityHandle, i int) (next int) {
	w := tx.World()
	defer func() {
		if r := recover(); r != nil {
			t.entityPanicked(tx, tick, nil, i, queued[i], r)
			next = i + 1
		}
	}()
	for ; i < len(queued); i++ {
		handle := queued[i]
		state := w.entities[handle]
		if state == nil || state.lastProcessedTick == tick {
			continue
		}
		col := w.chunks[state.pos]
		if col == nil || !col.Ready() {
			continue
		}
		active := w.conf.Synchronous || len(col.viewers) > 0
		t.tickEntityHandle(tx, tick, handle, entityChunkRef{col: col, pos: state.pos, waiting: active && !w.entityTickingReady(state.pos)}, active)
	}
	return -1
}

// agePassively advances the age and the fire of an entity out of the active
// area by the ticks since it last ticked. Its age grows without touching its
// column, which a capture would otherwise save again every time for its age
// alone: Java's entities do not age at all there. Its fire going out does
// touch it.
func (w *World) agePassively(handle *EntityHandle, state *entityState, tick int64) {
	delta := tick - state.lastTick
	if delta <= 0 {
		return
	}
	inc := time.Duration(delta) * (time.Second / 20)
	handle.data.Age += inc
	if handle.data.FireDuration > 0 {
		w.touchEntity(state)
		handle.data.FireDuration = max(handle.data.FireDuration-inc, 0)
	}
	state.lastTick = tick
}

// tickEntityColumn ticks the entities of col. A panic of one is blamed on it
// and the column goes on with the entity after it, so that one recover
// covers the whole column.
func (t ticker) tickEntityColumn(tx *Tx, tick int64, pos ChunkPos, col *Column, active, afterBlocks bool) {
	for index := 0; index >= 0; {
		index = t.tickEntityColumnFrom(tx, tick, pos, col, active, afterBlocks, index)
	}
}

// tickEntityColumnFrom ticks the entities of col from index on and returns
// -1 once done. A panic ends it early: the entity is blamed and the index
// to go on from returned.
func (t ticker) tickEntityColumnFrom(tx *Tx, tick int64, pos ChunkPos, col *Column, active, afterBlocks bool, index int) (next int) {
	var handle *EntityHandle
	defer func() {
		if r := recover(); r != nil {
			next = t.entityPanicked(tx, tick, col, index, handle, r)
		}
	}()
	ref := entityChunkRef{col: col, pos: pos, waiting: active && !tx.World().entityTickingReady(pos)}
	for index < len(col.Entities) {
		handle = col.Entities[index]
		state := handle.state
		tab := false
		if state != nil {
			tab = state.tickAfterBlocks
		} else {
			tab = entityTickAfterBlocks(handle.Type())
		}
		if tab != afterBlocks {
			// Native normal-tick contacts can precede the block/circuit pass
			// even when the entity's ECS movement runs afterwards.
			if !afterBlocks && active && !ref.waiting {
				if state != nil && !state.quarantined && state.lastPreBlockTick != tick {
					state.entity(tx, handle)
					state.lastPreBlockTick = tick
					if state.preBlockTicker != nil {
						g := tx.guard()
						prev := g.ticking
						g.ticking = handle
						state.preBlockTicker.TickBeforeBlockUpdates(tx, tick)
						g.ticking = prev
					}
				}
			}
			// Pre-block entities can sample the completed block/circuit phase
			// without repeating their movement, ageing or normal entity tick.
			if afterBlocks && active && !ref.waiting {
				if state != nil && !state.quarantined && state.lastTick == tick && state.lastProcessedTick == tick && state.lastPostBlockTick != tick && state.postBlockTicker != nil {
					state.lastPostBlockTick = tick
					state.entity(tx, handle)
					g := tx.guard()
					prev := g.ticking
					g.ticking = handle
					state.postBlockTicker.TickAfterBlockUpdates(tx, tick)
					g.ticking = prev
				}
			}
			if index < len(col.Entities) && col.Entities[index] == handle {
				index++
			}
			continue
		}
		t.tickEntityHandle(tx, tick, handle, ref, active)
		if index < len(col.Entities) && col.Entities[index] == handle {
			index++
		}
	}
	return -1
}

// entityPanicked handles the panic r of a loop ticking entities, at index
// of col (nil for a list of its own) while it ticked handle: it blames the
// innermost entity whose behaviour ran, or else handle, whose bookkeeping
// panicked, and returns the index of col to go on from, or -1 if the loop
// cannot go on. A panic of a region holding the state regions share stops
// the region: the world fails once the phase ended.
func (t ticker) entityPanicked(tx *Tx, tick int64, col *Column, index int, handle *EntityHandle, r any) int {
	g := tx.guard()
	blamed := g.ticking
	g.ticking = nil
	if blamed == nil {
		blamed = handle
	}
	if blamed == nil {
		// Nothing of the loop ran for an entity: the loop itself panicked.
		panic(r)
	}
	f := newFault(FaultEntity, r)
	f.Type, f.Pos, f.Entity = blamed.t.EncodeEntity(), cube.PosFromVec3(blamed.data.Pos), blamed
	if rg := tx.region; rg != nil && rg.locked != 0 {
		rg.locked = 0
		tx.w.regions.mu.Unlock()
		rg.fatal = &f
		return -1
	}
	tx.w.blameEntity(tx, tick, blamed, f)
	if col != nil && index < len(col.Entities) && col.Entities[index] == handle {
		return index + 1
	}
	return index
}

// chunkPosOrSame returns cur when pos still lies inside cur, avoiding
// math.Floor on the common in-chunk path.
func chunkPosOrSame(pos mgl64.Vec3, cur ChunkPos) ChunkPos {
	minX, minZ := float64(cur[0]<<4), float64(cur[1]<<4)
	if pos[0] >= minX && pos[0] < minX+16 && pos[2] >= minZ && pos[2] < minZ+16 {
		return cur
	}
	return chunkPosFromVec3(pos)
}

func (w *World) maintainSleepingEntity(tx *Tx, handle *EntityHandle, state *entityState, entity Entity, tick int64) {
	if state.nextPassiveTick == 0 {
		state.nextPassiveTick = tick + passiveMaintenanceInterval
	}
	if tick < state.nextPassiveTick {
		return
	}
	w.agePassively(handle, state, tick)
	state.nextPassiveTick = tick + passiveMaintenanceInterval
	if state.isItem && handle.data.Age >= 5*time.Minute {
		if entity == nil {
			entity = state.entity(tx, handle)
		}
		if entity != nil {
			_ = entity.Close()
		}
		return
	}
	if !state.isPlayer && !state.isItem {
		if entity == nil {
			entity = state.entity(tx, handle)
		}
		if d, ok := entity.(interface{ DespawnCheck(*Tx) bool }); ok {
			d.DespawnCheck(tx)
		}
	}
}

// moveEntityChunk moves the entity from the chunk it is listed in, ref if
// that is its listed chunk, to chunkPos and shows or hides it to the viewers
// that gain or lose it. It returns the entity if it had to open it. The new
// chunk is loaded or queued for generation without waiting for it.
//
// In a region phase, an entity moving to a chunk the region does not own or
// that is not loaded is moved by the owner after the phase instead, and
// moveEntityChunk reports it did not move it.
func (w *World) moveEntityChunk(tx *Tx, handle *EntityHandle, state *entityState, chunkPos ChunkPos, ref entityChunkRef) (Entity, bool) {
	oldViewers, newViewers, moved := w.relocateEntityChunk(tx, handle, state, chunkPos, ref)
	if !moved {
		return nil, false
	}
	if len(oldViewers) == 0 && len(newViewers) == 0 {
		return nil, true
	}
	// Entity handles lazily open their backing implementation. The opened
	// entity is returned so the caller reuses the same pointer.
	ent := state.entity(tx, handle)
	for v := range oldViewers {
		if _, ok := newViewers[v]; !ok {
			w.view(v, func(v Viewer) { v.HideEntity(ent) })
		}
	}
	for v := range newViewers {
		if _, ok := oldViewers[v]; !ok {
			showEntity(ent, v)
		}
	}
	return ent, true
}

func (w *World) relocateEntityChunk(tx *Tx, handle *EntityHandle, state *entityState, chunkPos ChunkPos, ref entityChunkRef) (map[Viewer]struct{}, map[Viewer]struct{}, bool) {
	if r := tx.region; r != nil {
		tx.lockShared()
		defer tx.unlockShared()
		if _, ok := r.loaded(w, chunkPos); !ok {
			r.deferWork(func(tx *Tx) {
				if handle.state != state || handle.w != w {
					return
				}
				if now := chunkPosFromVec3(handle.data.Pos); now != state.pos {
					w.moveEntityChunk(tx, handle, state, now, entityChunkRef{pos: state.pos, col: w.chunks[state.pos]})
				}
			}, handle)
			return nil, nil, false
		}
	}
	oldPos := state.pos
	state.pos = chunkPos

	newChunk, ok := w.chunks[chunkPos]
	if !ok {
		var err error
		if newChunk, err = w.loadChunk(chunkPos); err != nil {
			w.log.Error("load chunk: "+err.Error(), "X", chunkPos[0], "Z", chunkPos[1])
		}
	}
	newChunk.addEntity(handle)
	if newChunk.Ready() {
		// The generator worker owns the flag of a chunk it is still filling and
		// marks it modified itself.
		newChunk.setModified()
	}
	w.addEntityColumn(chunkPos, newChunk)

	var viewers map[Viewer]struct{}
	if oldPos == ref.pos && ref.col != nil {
		if ref.col.removeEntity(handle) && ref.col.Ready() {
			ref.col.setModified()
		}
		if len(ref.col.Entities) == 0 {
			w.removeEntityColumn(ref.pos)
		}
		viewers = ref.col.viewers
	} else if old, ok := w.chunks[oldPos]; ok {
		if old.removeEntity(handle) && old.Ready() {
			old.setModified()
		}
		if len(old.Entities) == 0 {
			w.removeEntityColumn(oldPos)
		}
		viewers = old.viewers
	}

	return viewers, newChunk.viewers, true
}
