package world

import (
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/event"
)

// ticker implements World ticking methods.
type ticker struct {
	interval time.Duration
}

// AdvanceTick advances the World by a single tick. It is generally only useful
// for Worlds created with Config.Synchronous set: other Worlds tick
// automatically 20 times per second. Synchronous Worlds tick loaded chunks
// even when no viewers are present.
func (w *World) AdvanceTick() {
	<-w.execTick(ticker{}.tick)
}

// tick performs a tick on the World and updates the time, weather, blocks and
// entities that require updates. A panic the tick could not blame on part of
// the game, as one of its own bookkeeping, fails the World (World.fail): it
// no longer simulates, and its next ticks only have the controllers of its
// players act.
func (t ticker) tick(tx *Tx) {
	w := tx.World()
	defer func() {
		if r := recover(); r != nil {
			f := newFault(FaultFatal, r)
			f.Type = panicSite()
			w.fail(f)
		}
	}()
	t.tickWorld(tx)
}

// tickWorld is the tick of tick, which recovers its panics.
func (t ticker) tickWorld(tx *Tx) {
	start := time.Now()
	defer func() {
		took := time.Since(start)
		tx.World().tickTimes.record(took)
		tx.World().stats.Ticks.Observe(took.Seconds())
	}()
	viewers, loaders := tx.World().allViewers()
	w := tx.World()
	defer w.flushLight()
	defer w.releaseViewers(viewers)
	for _, v := range viewers {
		if _, ok := v.(BatchViewer); ok {
			w.view(v, beginBatch)
		}
	}
	defer func() {
		for _, v := range viewers {
			if _, ok := v.(BatchViewer); ok {
				w.view(v, endBatch)
			}
		}
	}()
	// The blocks the tick changed go out with the rest of what it shows.
	defer w.flushBlockUpdates()
	if w.faults.failed.Load() {
		// A failed world simulates nothing: the controllers of its players
		// act, so that their clients can leave it and be saved.
		w.controlPlayers(tx)
		return
	}
	if h := w.testTickHook; h != nil {
		h(tx)
	}
	w.focusGeneration(loaders)
	w.updateEntityTickingAreas(loaders)
	w.loadForcedChunks()
	for pos := range w.forcedChunks {
		w.loadForcedChunk(pos)
		if c := w.chunks[pos]; c != nil && c.Ready() {
			tx.chunk(pos)
		}
	}
	// Input comes first: the controllers of players, their clients, act on
	// what they sent since the last tick, frozen or not.
	w.controlPlayers(tx)
	runStep := w.tickFrozen.Load() && w.stepTicks.Load() > 0
	if w.tickFrozen.Load() && !runStep {
		t.tickFrozenPlayers(tx, w.CurrentTick())
		return
	}

	t.resolveSpawnY(tx)
	idle := len(viewers) == 0 && !w.conf.Synchronous && len(w.forcedChunks) == 0 && w.sprintTicks.Load() == 0 && !runStep
	clock, ok := t.advanceClock(w, idle, runStep)
	if !ok {
		// Don't continue ticking if no viewers or forced chunks are in the world.
		return
	}
	tick := clock.tick
	// Contact and other simulation callbacks use this tick's queue clock.
	// Player block interactions retain the last processed queue clock through
	// Tx.WithBlockInteraction, before the next scheduled block pass.
	w.scheduledBlockTicks.currentTick = tick
	w.scheduledFluidTicks.currentTick = tick
	t.tickInhabitedTime(w, loaders)
	w.step(tx, tick, "generation promotion", func(tx *Tx) { t.promoteGeneration(tx, loaders) })

	if clock.tryAdvanceDay {
		w.step(tx, tick, "sleeping", func(tx *Tx) { t.tryAdvanceDay(tx, clock.timeCycle) })
	}

	if tick%20 == 0 {
		showTime, showWeather := w.Dimension().TimeCycle() && clock.timeCycle, w.Dimension().WeatherCycle()
		for _, viewer := range viewers {
			w.view(viewer, func(v Viewer) {
				if showTime {
					v.ViewTime(clock.time)
				}
				if showWeather {
					v.ViewWeather(clock.rain, clock.thunder)
				}
			})
		}
	}
	if !w.tickFrozen.Load() || runStep {
		t.tickSimulation(tx, tick, clock, loaders)
	}
	if w.sprintTicks.Load() > 0 {
		w.sprintTicks.Add(-1)
	}
}

func (t ticker) tickSimulation(tx *Tx, tick int64, clock tickClock, loaders []*Loader) {
	w := tx.World()
	defer w.trimTickAreas()
	if event.HasListeners[WorldTickEvent](w.events) {
		w.step(tx, tick, "world tick event", func(tx *Tx) {
			ev := WorldTickEvent{Tx: tx, Tick: tick}
			event.Emit(w.events, &ev)
		})
	}
	if clock.thunder {
		w.step(tx, tick, "lightning", w.tickLightning)
	}
	if w.dragonFight != nil {
		w.step(tx, tick, "dragon fight", w.dragonFight.Tick)
	}
	w.runSystems(tx, PhasePreEntities, tick)
	t.tickEntities(tx, tick)
	w.runSystems(tx, PhasePostEntities, tick)
	if collide := w.EntityRegistry().Config().EntityCollisions; collide != nil {
		w.step(tx, tick, "entity collisions", collide)
	}
	if spawnTick := w.EntityRegistry().Config().NaturalSpawnTick; spawnTick != nil {
		w.step(tx, tick, "natural spawning", spawnTick)
	}
	w.step(tx, tick, "raids", func(tx *Tx) {
		// Avoid building and sorting a list of raid IDs in an empty world.
		if len(w.raids) != 0 {
			tx.Raids().Tick()
		}
	})
	w.scheduledBlockTicks.tickNonCircuits(tx, tick, loaders...)
	w.scheduledFluidTicks.tick(tx, tick, loaders...)
	t.tickBlocksRandomly(tx, loaders, tick)
	t.performNeighbourUpdates(tx, tick)
	if !w.step(tx, tick, "redstone", func(tx *Tx) { w.redstone.tick(tx, tick) }) {
		// The same input would panic again.
		w.redstone.dropDirty()
	}
	t.tickQueuedEntities(tx, tick)
	t.tickEntitiesInPhase(tx, tick, true)
	w.runSystems(tx, PhasePostTick, tick)
}

// resolveSpawnY sets the height of a spawn of the Overworld at the top of
// the world, as vanilla marks one to be found, to the highest block at it.
func (ticker) resolveSpawnY(tx *Tx) {
	w := tx.World()
	if w.Dimension() != Overworld {
		return
	}
	w.set.Lock()
	s := w.set.Spawn
	w.set.Unlock()
	if s[1] <= tx.Range()[1] {
		return
	}
	y := tx.highestObstructingBlock(s[0], s[2]) + 1
	w.set.Lock()
	defer w.set.Unlock()
	if now := w.set.Spawn; now[0] == s[0] && now[2] == s[2] && now[1] > tx.Range()[1] {
		w.set.Spawn[1] = y
	}
}

// beginBatch and endBatch begin and end the batch of a BatchViewer.
func beginBatch(v Viewer) { v.(BatchViewer).BeginBatch() }
func endBatch(v Viewer)   { v.(BatchViewer).EndBatch() }

// tickBlocksRandomly executes random block ticks in loaded chunks within range of loaders. Synchronous worlds tick
// every loaded chunk because they have no background loaders.
func (t ticker) tickBlocksRandomly(tx *Tx, loaders []*Loader, tick int64) {
	w := tx.World()
	var (
		r = int32(w.tickRange())
		g randUint4
	)
	if r == 0 && len(w.forcedChunks) == 0 {
		// NOP if the simulation distance is 0 and no forced chunks exist.
		return
	}
	var columns []columnRef
	if w.conf.Synchronous {
		if len(w.chunks) == 0 {
			return
		}

		// Block actors may load more chunks during the pass. Only visit
		// columns that were loaded when the pass began.
		columns = w.collectSynchronousColumns()
		defer releaseColumnRefs(&w.scratchForcedColumns, columns)
	} else if len(w.activeColumns) == 0 && len(w.forcedChunks) == 0 {
		return
	}
	randomTickSpeed := int(w.randomTickSpeed.Load())
	doRandomTicks := randomTickSpeed > 0

	areas := w.scratchLoaderAreas[:0]
	if cap(areas) < len(loaders)+len(w.forcedChunks) {
		areas = make([]loaderActiveArea, 0, len(loaders)+len(w.forcedChunks))
	}
	for _, loader := range loaders {
		areas = append(areas, loader.activeArea(r))
	}
	for pos := range w.forcedChunks {
		areas = append(areas, loaderActiveArea{pos: pos, radius: 0})
	}
	w.scratchLoaderAreas = areas
	// Native chunk activation admits newborn items only if their owner chunk
	// still participates in this pass. ItemActor::postNormalTick itself runs
	// globally after queued block actions, not inline in each chunk.
	if w.pendingBlockTickChunks == nil {
		w.pendingBlockTickChunks = make(map[ChunkPos]struct{})
	}
	clear(w.pendingBlockTickChunks)
	areaSet := &w.scratchBlockAreaSet
	var asyncColumns asyncBlockColumns
	var eligibleGrid []*Column
	if w.conf.Synchronous {
		for _, ref := range columns {
			if w.blockTickingReady(ref.pos, ref.col) {
				w.pendingBlockTickChunks[ref.pos] = struct{}{}
			}
		}
	} else {
		areaSet.reset(areas)
		areaSet.expand()
		if areaSet.usesGrid && len(areaSet.large) == 0 {
			eligibleGrid = w.prepareAsyncBlockTickGrid(areaSet)
			defer clear(eligibleGrid)
		} else {
			asyncColumns = w.prepareAsyncBlockTickEligible(areaSet)
			defer asyncColumns.release(w)
		}
	}
	w.blockTickingPass = true
	defer w.finishBlockTickPass(len(w.pendingBlockTickChunks))
	visitColumns := func(visit func(columnRef)) {
		if w.conf.Synchronous {
			// Manual worlds intentionally tick every loaded column, without
			// native player/ticking-area membership. Retain their stable order.
			for _, ref := range columns {
				visit(ref)
			}
			return
		}
		if eligibleGrid != nil {
			w.visitAsyncColumnsGrid(tick, areas[:len(loaders)], areaSet, eligibleGrid, visit)
			return
		}
		w.visitAsyncColumnsMap(tick, areas[:len(loaders)], asyncColumns, areaSet, visit)
	}

	blockEntities := w.scratchBlockEntities[:0]
	randomBlocks := w.scratchRandom[:0]
	tickActors := func(c *Column, pos ChunkPos) {
		// Native LevelChunk::tickImpl drains its pending block queue before
		// copying/shuffling actors (client 0x32ca437, 0x32cab8f). Components
		// already ported to the Bedrock circuit clock follow that chunk pass.
		w.scheduledBlockTicks.tickCircuitChunk(tx, tick, pos)
		// LevelChunk::tickImpl executes its actor pass before the next
		// chunk begins. Actor callbacks may consume the same RNG used by
		// that next chunk's shuffle or replace its not-yet-copied actors.
		blockEntities = appendShuffledBlockEntities(blockEntities[:0], c.tickerBlockEntityPositions(), worldRandomWords{w})
		tickBlockEntityRefs(tx, tick, blockEntities)
		delete(w.pendingBlockTickChunks, pos)
	}

	if !doRandomTicks {
		visitColumns(func(ref columnRef) {
			c := ref.col
			if !w.blockTickingReady(ref.pos, c) {
				return
			}
			w.tickChunkPrecipitation(tx, tick, ref.pos)
			tickActors(c, ref.pos)
		})
		w.scratchLoaderAreas = areas[:0]
		w.scratchRandom = randomBlocks[:0]
		w.scratchBlockEntities = blockEntities[:0]
		return
	}

	minSubY := tx.Range().Min() >> 4

	visitColumns(func(ref columnRef) {
		c := ref.col
		if !w.blockTickingReady(ref.pos, c) {
			return
		}
		w.tickChunkPrecipitation(tx, tick, ref.pos)

		cx, cz := int(ref.pos[0]<<4), int(ref.pos[1]<<4)
		subChunks := c.Sub()
		randomSubIndices := c.randomTickSubChunkIndices(w.conf.Blocks)
		if len(randomSubIndices) == 0 {
			tickActors(c, ref.pos)
			return
		}

		// We generate up to j random positions for every sub chunk that may contain random-tickable blocks.
		for j := 0; j < randomTickSpeed; j++ {
			x, y, z := g.uint4(w.r), g.uint4(w.r), g.uint4(w.r)

			for _, subIndex := range randomSubIndices {
				sub := subChunks[subIndex]
				if rid := sub.Layers()[0].At(x, y, z); tx.World().conf.Blocks.RandomTickBlock(rid) {
					subY := (subIndex + minSubY) << 4
					randomBlocks = append(randomBlocks, cube.Pos{cx + int(x), subY + int(y), cz + int(z)})

					// Only generate new coordinates if a tickable block was actually found. If not, we can just re-use
					// the coordinates for the next sub chunk.
					x, y, z = g.uint4(w.r), g.uint4(w.r), g.uint4(w.r)
				}
			}
		}
		for i := 0; i >= 0; {
			i = randomTicksFrom(tx, tick, randomBlocks, i)
		}
		randomBlocks = randomBlocks[:0]
		tickActors(c, ref.pos)
	})

	w.scratchLoaderAreas = areas[:0]
	w.scratchRandom = randomBlocks[:0]
	w.scratchBlockEntities = blockEntities[:0]
}

func (t ticker) tickEntityHandle(tx *Tx, tick int64, handle *EntityHandle, ref entityChunkRef, active bool) {
	w := tx.World()
	state := handle.state
	if state == nil {
		// The entity left the world earlier this tick, as an item merged
		// into another one does, while its column was being ticked.
		return
	}
	if state.lastProcessedTick == tick {
		return
	}
	state.firstTickPending = false
	state.lastProcessedTick = tick
	if state.quarantined {
		// An entity in quarantine keeps still, ageing and burning as one far
		// from players does.
		active = false
	}
	// Java ticks the vehicle before its passengers. Marking first also stops
	// malformed cyclic saved links from recursing indefinitely.
	if active && handle.data.Riding != nil {
		if vehicle := handle.data.Riding; tx.entityInWorld(vehicle) {
			vehicleState := vehicle.state
			vehicleRef := entityChunkRef{pos: vehicleState.pos, col: w.chunks[vehicleState.pos], waiting: !w.entityTickingReady(vehicleState.pos)}
			t.tickEntityHandle(tx, tick, vehicle, vehicleRef, true)
		}
	}

	chunkPos := chunkPosOrSame(handle.data.Pos, state.pos)
	var entity Entity

	if state.lastTick == 0 {
		state.lastTick = tick
	}
	if active && state.pos == chunkPos {
		state.nextPassiveTick = tick + passiveMaintenanceInterval
		delta := tick - state.lastTick
		if delta <= 1 && state.tickerChecked && !state.isTicker {
			state.lastTick = tick
			return
		}
	}
	if state.pos != chunkPos {
		var moved bool
		entity, moved = w.moveEntityChunk(tx, handle, state, chunkPos, ref)
		if c := w.chunks[chunkPos]; !moved || c == nil || !c.Ready() {
			// As in Java, an entity in a chunk that is not loaded yet, like a
			// player teleported into ungenerated terrain, waits for it.
			return
		}
	}
	waiting := ref.waiting
	if chunkPos != ref.pos {
		waiting = active && !w.entityTickingReady(chunkPos)
	}
	if waiting && !state.isPlayer && !state.isFirework {
		// Java ticks the entities of a chunk only once the chunks within two
		// chunks of it are generated: until then they keep still and do not
		// age, and never stall the tick reading a chunk still generating.
		state.lastTick = tick
		return
	}

	if !active {
		w.maintainSleepingEntity(tx, handle, state, entity, tick)
		return
	}

	if delta := tick - state.lastTick; delta > 1 {
		// We collapsed multiple ticks: apply the same accounting vanilla would have done each frame so
		// behaviours that rely on entity age or fire duration stay in sync even if an entity temporarily left
		// the active area.
		inc := time.Duration(delta-1) * (time.Second / 20)
		w.touchEntity(state)
		handle.data.Age += inc
		if handle.data.FireDuration > 0 {
			if inc >= handle.data.FireDuration {
				handle.data.FireDuration = 0
			} else {
				handle.data.FireDuration -= inc
			}
		}
	}
	state.lastTick = tick
	state.nextPassiveTick = tick + passiveMaintenanceInterval
	if !state.tickerChecked || state.isTicker {
		// We must rebind the entity to the current transaction whenever it is about to tick. The bound
		// Tx expires at the end of each frame, so behaviours that capture the Tx (fire, name tags, etc.) rely
		// on bindTx being invoked every time we service the entity. The previous implementation called
		// state.entity each tick; keep that contract so that helpers never observe a stale, closed Tx.
		if entity == nil {
			state.entity(tx, handle)
		}
	}
	if state.isTicker && state.ticker != nil {
		g := tx.guard()
		prev := g.ticking
		g.ticking = handle
		state.ticker.Tick(tx, tick)
		g.ticking = prev
	}
}
