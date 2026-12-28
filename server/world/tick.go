package world

import (
	"cmp"
	"math"
	"math/rand/v2"
	"runtime/debug"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/dm-vev/adamant/internal/faultcheck"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/event"
	"github.com/dm-vev/adamant/server/internal/parallel"
	"github.com/dm-vev/adamant/server/world/chunk"
	"github.com/go-gl/mathgl/mgl64"
)

// ticker implements World ticking methods.
type ticker struct {
	interval time.Duration
}

type entityChunkRef struct {
	col *Column
	pos ChunkPos
	// waiting is set while chunks within two chunks of pos are still
	// generating, so that only players in the chunk tick.
	waiting bool
}

const (
	tpsSampleSize              = 20
	tpsWarningThreshold        = 19.0
	passiveMaintenanceInterval = 80
	maxNeighbourUpdatesPerTick = 16384
	// overloadedThreshold and overloadWarningInterval are Java's
	// MinecraftServer OVERLOADED_THRESHOLD_NANOS and
	// OVERLOADED_WARNING_INTERVAL_NANOS.
	overloadedThreshold     = time.Second
	overloadWarningInterval = 10 * time.Second
)

// tickLoop starts ticking the World 20 times every second, updating all
// entities, blocks and other features such as the time and weather of the
// world, as required. Like Java's MinecraftServer.runServer, ticks keep a
// fixed schedule: each is due one interval after the one before, however
// long ticking took, and ticks that fell behind run back to back until the
// world caught up.
func (t ticker) tickLoop(w *World) {
	next := time.Now().Add(t.interval)
	tc := time.NewTimer(t.interval)
	defer tc.Stop()
	lastTick := time.Now()
	var (
		durationSum         time.Duration
		ticksCount          int
		warned              bool
		lastOverloadWarning time.Time
	)
	for {
		select {
		case <-tc.C:
			tickStart := time.Now()
			duration := tickStart.Sub(lastTick)
			lastTick = tickStart
			if duration > 0 {
				durationSum += duration
				ticksCount++
				if ticksCount >= tpsSampleSize {
					avg := durationSum / time.Duration(ticksCount)
					if avg > 0 {
						tps := 1.0 / avg.Seconds()
						w.tps.Store(math.Float64bits(tps))
						if tps < tpsWarningThreshold {
							if !warned {
								w.log.Warn("TPS dropped below threshold.", "tps", tps)
								warned = true
							}
						} else if warned {
							warned = false
						}
					} else {
						w.tps.Store(math.Float64bits(0))
					}
					durationSum = 0
					ticksCount = 0
				}
			}
			// next is when this tick was due. Like Java, a world more than a
			// second and twenty ticks behind skips the ticks it missed, at
			// most once per overload warning, then schedules the next tick.
			sprinting := w.sprintTicks.Load() > 0
			interval := t.interval
			if rate := w.TickRate(); rate > 0 {
				interval = time.Duration(float64(time.Second) / rate)
			}
			if sprinting {
				next, lastOverloadWarning = tickStart, tickStart
				interval = time.Millisecond
			} else if behind := tickStart.Sub(next); behind > overloadedThreshold+20*interval && next.Sub(lastOverloadWarning) >= overloadWarningInterval+100*interval {
				ticks := behind / interval
				w.log.Warn("Can't keep up! Is the server overloaded?", "behind", behind.Round(time.Millisecond), "ticks", int64(ticks))
				w.stats.TicksSkipped.Add(uint64(ticks))
				next = next.Add(ticks * interval)
				lastOverloadWarning = next
			}
			next = next.Add(interval)
			// The tick runs once the transactions before it ran: the
			// watchdog counts from now, so that an owner stuck in one of
			// them is reported as well.
			w.tickStarted.Store(time.Now().UnixNano())
			<-w.execTick(t.tick)
			w.tickStarted.Store(0)
			w.tickEnded.Store(time.Now().UnixNano())
			tc.Reset(time.Until(next))
		case <-w.closing:
			// World is being closed: Stop ticking and get rid of a task.
			w.running.Done()
			return
		}
	}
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
	w.step(tx, tick, "raids", func(tx *Tx) { tx.Raids().Tick() })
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

// tickClock is what a tick reads of the settings of its world once
// advanceClock advanced them.
type tickClock struct {
	tick          int64
	time          int
	rain, thunder bool
	timeCycle     bool
	tryAdvanceDay bool
}

// advanceClock advances the tick, the time, the weather, the border and the
// sleep of w, under the lock of its settings, and returns what the rest of
// the tick reads of them. It returns false, changing nothing, for an idle
// tick of a world that has ticked before. A panic releases the lock, so that
// the world failing for it can still be closed and saved.
func (ticker) advanceClock(w *World, idle, runStep bool) (c tickClock, ok bool) {
	w.set.Lock()
	defer w.set.Unlock()
	if idle && w.set.CurrentTick != 0 {
		return c, false
	}
	if h := w.testClockHook; h != nil {
		h()
	}
	if w.advance {
		w.set.CurrentTick++
		if w.set.TimeCycle {
			w.set.Time++
		}
		if w.set.WeatherCycle {
			w.advanceWeather()
		}
	} else {
		w.tick++
	}
	w.currentTick.Store(w.currentTickLocked())
	if runStep {
		w.stepTicks.Add(-1)
	}
	w.border.tick()
	c = tickClock{tick: w.currentTickLocked(), time: int(w.set.Time), rain: w.set.Raining, thunder: w.set.Thundering && w.set.Raining, timeCycle: w.set.TimeCycle}
	if w.set.RequiredSleepTicks > 0 {
		w.set.RequiredSleepTicks--
		c.tryAdvanceDay = w.set.RequiredSleepTicks <= 0
	}
	return c, true
}

// beginBatch and endBatch begin and end the batch of a BatchViewer.
func beginBatch(v Viewer) { v.(BatchViewer).BeginBatch() }
func endBatch(v Viewer)   { v.(BatchViewer).EndBatch() }

// controlPlayers has the controllers of the players in the world act. A
// controller may take its player out of the world, or others in.
func (w *World) controlPlayers(tx *Tx) {
	list := w.playerList
	for i := 0; i >= 0; {
		i = w.controlPlayersFrom(tx, list, i)
	}
}

// controlPlayersFrom has the controllers of the players of list from i on
// act and returns -1 once done. A panic ends it early: it is blamed on the
// player, and the index after it returned.
func (w *World) controlPlayersFrom(tx *Tx, list []*EntityHandle, i int) (next int) {
	defer func() {
		if r := recover(); r != nil {
			if i < 0 || i >= len(list) || list[i] == nil {
				f := newFault(FaultPlayer, r)
				f.Type = panicSite()
				w.reportFault(f, quarantineKey{})
				next = i + 1
				return
			}
			h := list[i]
			f := newFault(FaultPlayer, r)
			if h.t != nil {
				f.Type = h.t.EncodeEntity()
			}
			f.Pos, f.Entity = cube.PosFromVec3(h.data.Pos), h
			w.blameEntity(tx, tx.CurrentTick(), h, f)
			next = i + 1
		}
	}()
	for ; i < len(list); i++ {
		h := list[i]
		if h == nil {
			continue
		}
		c := h.controller.Load()
		if c == nil {
			continue
		}
		if s := h.state; s != nil && s.quarantined {
			continue
		}
		if e, ok := h.Entity(tx); ok {
			(*c).Control(tx, e)
		}
	}
	return -1
}

// tickFrozenPlayers preserves player-side processing while suppressing world simulation.
func (t ticker) tickFrozenPlayers(tx *Tx, tick int64) {
	w := tx.World()
	for _, ref := range w.entityColumns {
		col := ref.col
		if col == nil || !col.Ready() {
			continue
		}
		for index := 0; index >= 0; {
			index = t.tickFrozenPlayersFrom(tx, tick, ref.pos, col, index)
		}
	}
}

// tickFrozenPlayersFrom ticks the players of col from index on, as
// tickEntityColumnFrom ticks entities.
func (t ticker) tickFrozenPlayersFrom(tx *Tx, tick int64, pos ChunkPos, col *Column, index int) (next int) {
	var handle *EntityHandle
	defer func() {
		if r := recover(); r != nil {
			next = t.entityPanicked(tx, tick, col, index, handle, r)
		}
	}()
	for index < len(col.Entities) {
		handle = col.Entities[index]
		if handle.Type().EncodeEntity() == "minecraft:player" {
			t.tickEntityHandle(tx, tick, handle, entityChunkRef{col: col, pos: pos}, true)
		}
		if index < len(col.Entities) && col.Entities[index] == handle {
			index++
		}
	}
	return -1
}

type inhabitedTimePlayer struct {
	pos  mgl64.Vec3
	area loaderActiveArea
}

// tickInhabitedTime follows the server's player-based chunk ticking rules:
// only real, non-spectator player viewers can age a nearby chunk, and chunks
// outside a loader's simulation area or the 128-block player radius do not age.
func (t ticker) tickInhabitedTime(w *World, loaders []*Loader) {
	if len(w.activeColumns) == 0 {
		return
	}
	simRadius := int32(w.tickRange())
	w.inhabitedStamp++
	stamp := w.inhabitedStamp
	for _, loader := range loaders {
		player, ok := loader.viewer.(interface {
			GameMode() GameMode
			Position() mgl64.Vec3
			H() *EntityHandle
		})
		if !ok || player.H() == nil || player.GameMode() == GameModeSpectator {
			continue
		}
		area := loader.activeArea(simRadius)
		if area.radius == 0 {
			continue
		}
		ppos := player.Position()
		pc := chunkPosFromVec3(ppos)
		minCX, maxCX := max(pc[0]-8, area.pos[0]-area.radius), min(pc[0]+8, area.pos[0]+area.radius)
		minCZ, maxCZ := max(pc[1]-8, area.pos[1]-area.radius), min(pc[1]+8, area.pos[1]+area.radius)
		for cx := minCX; cx <= maxCX; cx++ {
			dx := int64(cx) - int64(area.pos[0])
			dxSq := dx * dx
			if dxSq > area.radiusSq {
				continue
			}
			chunkX := float64(cx)*16 + 8
			px := ppos[0] - chunkX
			pxSq := px * px
			if pxSq >= 128*128 {
				continue
			}
			for cz := minCZ; cz <= maxCZ; cz++ {
				dz := int64(cz) - int64(area.pos[1])
				if dxSq+dz*dz > area.radiusSq {
					continue
				}
				idx, ok := w.activeColumnIndex[ChunkPos{cx, cz}]
				if !ok {
					continue
				}
				col := w.activeColumns[idx].col
				if col.inhabitedStamp == stamp {
					continue
				}
				chunkZ := float64(cz)*16 + 8
				pz := ppos[2] - chunkZ
				if pxSq+pz*pz < 128*128 {
					col.inhabitedStamp = stamp
					col.InhabitedTime++
					col.touch()
				}
			}
		}
	}
}

// performNeighbourUpdates performs all block updates that came as a result of a neighbouring block being changed.
func (t ticker) performNeighbourUpdates(tx *Tx, tick int64) {
	w := tx.World()
	// Charge deferred entries to the same work budget: a generating chunk must
	// not turn a bounded batch into a scan of the entire backlog.
	deferred := w.deferredNeighbours[:0]
	for examined := 0; examined >= 0; {
		examined = neighbourUpdatesFrom(tx, tick, examined, &deferred)
	}
	// Leave unexamined and newly produced work ahead of generating entries.
	for _, update := range deferred {
		w.neighbourUpdates.push(update)
	}
	w.deferredNeighbours = deferred[:0]
}

// neighbourUpdatesFrom performs the neighbour updates of the queue, examined
// of the batch done already, and returns -1 once the batch is done. A panic
// ends it early: the update, already out of the queue, is skipped and blamed
// on its block, and the count with it returned, so that one recover covers
// the batch.
func neighbourUpdatesFrom(tx *Tx, tick int64, examined int, deferred *[]neighbourUpdate) (next int) {
	w := tx.w
	// pos is the position of the update, ticking the block, or the liquid
	// in it, whose update runs, nil before one does.
	var (
		pos     cube.Pos
		ticking Block
	)
	defer func() {
		if r := recover(); r != nil {
			w.blockPanicked(FaultNeighbourUpdate, tick, pos, w.blockFaultType(ticking), r)
			next = examined + 1
		}
	}()
	for ; examined < maxNeighbourUpdatesPerTick && w.neighbourUpdates.count != 0; examined++ {
		update := w.neighbourUpdates.pop()
		changedNeighbour := update.neighbour
		pos, ticking = update.pos, nil
		b, ready := tx.BlockLoaded(pos)
		if !ready {
			if loaded, ready := tx.ChunkState(chunkPosFromBlockPos(pos)); loaded && !ready {
				*deferred = append(*deferred, update)
			}
			continue
		}
		if ticker, ok := b.(NeighbourUpdateTicker); ok {
			ticking = b
			if len(w.blockFaults.m) == 0 || !w.blockQuarantined(pos, b) {
				ticker.NeighbourUpdateTick(pos, changedNeighbour, tx)
			}
		}
		if liquid, ok := tx.additionalLiquid(pos); ok {
			if ticker, ok := liquid.(NeighbourUpdateTicker); ok {
				ticking = liquid
				if len(w.blockFaults.m) == 0 || !w.blockQuarantined(pos, liquid) {
					ticker.NeighbourUpdateTick(pos, changedNeighbour, tx)
				}
			}
		}
	}
	return -1
}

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
		columns = make([]columnRef, 0, len(w.chunks))
		for pos, col := range w.chunks {
			columns = append(columns, columnRef{pos: pos, col: col})
		}
		sortColumnRefs(columns)
		if len(columns) == 0 {
			return
		}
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
	eligible := w.scratchEligibleColumns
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
			eligible, columns = w.prepareAsyncBlockTickEligible(areaSet)
			defer clear(eligible)
		}
	}
	w.blockTickingPass = true
	defer func() { w.blockTickingPass = false }()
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
		w.visitAsyncColumnsMap(tick, areas[:len(loaders)], columns, eligible, areaSet, visit)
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

func (w *World) visitAsyncColumnsGrid(tick int64, loaderAreas []loaderActiveArea, areaSet *blockAreaSet, eligibleGrid []*Column, visit func(columnRef)) {
	if w.scratchVisitedAreas == nil {
		w.scratchVisitedAreas = make(map[blockAreaKey]struct{}, len(loaderAreas))
	}
	visitedAreas := w.scratchVisitedAreas
	clear(visitedAreas)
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
	forced := w.scratchForcedColumns[:0]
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
	sortColumnRefs(forced)
	for _, ref := range forced {
		visit(ref)
	}
	clear(forced)
	w.scratchForcedColumns = forced[:0]
}

func (w *World) visitAsyncColumnsMap(tick int64, loaderAreas []loaderActiveArea, columns []columnRef, eligible map[ChunkPos]*Column, areaSet *blockAreaSet, visit func(columnRef)) {
	if w.scratchSeenChunks == nil {
		w.scratchSeenChunks = make(map[ChunkPos]struct{}, len(eligible))
	}
	seen := w.scratchSeenChunks
	clear(seen)
	if w.scratchVisitedAreas == nil {
		w.scratchVisitedAreas = make(map[blockAreaKey]struct{}, len(loaderAreas))
	}
	visitedAreas := w.scratchVisitedAreas
	clear(visitedAreas)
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
			col := eligible[pos]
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
	w.visitAsyncBlockAreaFallback(anyLargeUnvisited, columns, eligible, seen, areaSet, visit)
}

func (w *World) prepareAsyncBlockTickEligible(areaSet *blockAreaSet) (map[ChunkPos]*Column, []columnRef) {
	eligible := w.scratchEligibleColumns
	if eligible == nil {
		eligible = make(map[ChunkPos]*Column, len(areaSet.chunks))
		w.scratchEligibleColumns = eligible
	} else {
		clear(eligible)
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
		return eligible, nil
	}
	columns := w.collectAsyncColumns()
	for _, ref := range columns {
		eligible[ref.pos] = ref.col
		if areaSet.contains(ref.pos) && w.blockTickingReady(ref.pos, ref.col) {
			w.pendingBlockTickChunks[ref.pos] = struct{}{}
		}
	}
	return eligible, columns
}

func (w *World) visitAsyncBlockAreaFallback(anyLargeUnvisited bool, columns []columnRef, eligible map[ChunkPos]*Column, seen map[ChunkPos]struct{}, areaSet *blockAreaSet, visit func(columnRef)) {
	if anyLargeUnvisited {
		if columns == nil {
			columns = w.collectAsyncColumns()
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
	forced := w.scratchForcedColumns[:0]
	for pos := range w.forcedChunks {
		if _, done := seen[pos]; done {
			continue
		}
		if col := eligible[pos]; col != nil {
			forced = append(forced, columnRef{pos: pos, col: col})
		}
	}
	sortColumnRefs(forced)
	for _, ref := range forced {
		visit(ref)
	}
	clear(forced)
	w.scratchForcedColumns = forced[:0]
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

func (w *World) collectAsyncColumns() []columnRef {
	if len(w.forcedChunks) == 0 {
		return w.activeColumns
	}
	columns := make([]columnRef, 0, len(w.activeColumns)+len(w.forcedChunks))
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
	return columns
}

// randomTicksFrom runs the random ticks of the blocks at positions from i on
// and returns -1 once done. A panic ends it early: the tick is skipped and
// blamed on its block, and the index after it returned, so that one recover
// covers the random ticks of a column.
func randomTicksFrom(tx *Tx, tick int64, positions []cube.Pos, i int) (next int) {
	w := tx.w
	// ticking is the block whose random tick runs, nil before it does.
	var ticking Block
	defer func() {
		if r := recover(); r != nil {
			w.blockPanicked(FaultRandomTick, tick, positions[i], w.blockFaultType(ticking), r)
			next = i + 1
		}
	}()
	for ; i < len(positions); i++ {
		pos := positions[i]
		ticking = nil
		b := tx.Block(pos)
		rb, ok := b.(RandomTicker)
		if !ok {
			continue
		}
		ticking = b
		if len(w.blockFaults.m) != 0 && w.blockQuarantined(pos, b) {
			continue
		}
		rb.RandomTick(pos, tx, w.r)
	}
	return -1
}

// randomTickScan is a column whose blocks tick randomly this tick: its sub
// chunks and the indices of those that may hold blocks that do.
type randomTickScan struct {
	pos     ChunkPos
	sub     []*chunk.SubChunk
	indices []int
}

// randomTickBatch is how many columns a worker scans for blocks that tick
// randomly at once.
const randomTickBatch = 16

// findRandomTicks appends to positions those of the blocks of the columns
// passed that tick randomly this tick, in the order of the columns. As
// Java's ServerLevel.tickChunk, each column picks speed positions in each of
// its sub chunks that may hold such blocks, here from a random stream of its
// own seeded by seed and its position, so that the columns are scanned on
// all cores. Like Java, it keeps a position for the sub chunks above until
// it finds a block that ticks.
func (w *World) findRandomTicks(positions []cube.Pos, scan []randomTickScan, speed int, seed uint64) []cube.Pos {
	batches := (len(scan) + randomTickBatch - 1) / randomTickBatch
	found := w.scratchRandomFound
	for len(found) < batches {
		found = append(found, nil)
	}
	blocks, minSubY := w.conf.Blocks, w.Range().Min()>>4
	parallel.For(batches, 1, func(b int) {
		batch := found[b][:0]
		for _, s := range scan[b*randomTickBatch : min((b+1)*randomTickBatch, len(scan))] {
			g := randomTickStream{state: seed ^ uint64(uint32(s.pos[0]))<<32 ^ uint64(uint32(s.pos[1]))}
			cx, cz := int(s.pos[0])<<4, int(s.pos[1])<<4
			for range speed {
				x, y, z := g.uint4(), g.uint4(), g.uint4()
				for _, subIndex := range s.indices {
					// Blocks with block entities tick through them, so
					// random tickers are read without theirs.
					if rid := s.sub[subIndex].Layers()[0].At(x, y, z); blocks.RandomTickBlock(rid) {
						batch = append(batch, cube.Pos{cx + int(x), (subIndex+minSubY)<<4 + int(y), cz + int(z)})
						x, y, z = g.uint4(), g.uint4(), g.uint4()
					}
				}
			}
		}
		found[b] = batch
	})
	for b := range batches {
		positions = append(positions, found[b]...)
	}
	w.scratchRandomFound = found
	return positions
}

// randomTickStream is a SplitMix64 stream of the random positions a column
// picks for random ticks.
type randomTickStream struct {
	state, bits uint64
	n           uint8
}

// uint4 returns a random number below 16.
func (g *randomTickStream) uint4() uint8 {
	if g.n == 0 {
		g.state += 0x9e3779b97f4a7c15
		z := g.state
		z = (z ^ z>>30) * 0xbf58476d1ce4e5b9
		z = (z ^ z>>27) * 0x94d049bb133111eb
		g.bits, g.n = z^z>>31, 16
	}
	v := uint8(g.bits & 15)
	g.bits >>= 4
	g.n--
	return v
}

// LevelChunk::tickBlockEntities (client 0x32cb7a3..0x32cb839) makes a copy of
// the actor vector, then performs a forward Fisher-Yates shuffle using a raw
// unsigned 32-bit random value modulo i+1. Each chunk is shuffled separately.
func appendShuffledBlockEntities[T any](dst, positions []T, r interface{ Uint32() uint32 }) []T {
	start := len(dst)
	dst = append(dst, positions...)
	for i := 1; i < len(positions); i++ {
		j := int(r.Uint32() % uint32(i+1))
		dst[start+i], dst[start+j] = dst[start+j], dst[start+i]
	}
	return dst
}

// tickBlockEntityRefs ticks the block entities of refs. A panic of one is
// blamed on it and the pass goes on with the next, so that one recover
// covers the pass of a column.
func tickBlockEntityRefs(tx *Tx, tick int64, refs []blockEntityTickRef) {
	for i := 0; i >= 0; {
		i = tickBlockEntityRefsFrom(tx, tick, refs, i)
	}
}

// tickBlockEntityRefsFrom ticks the block entities of refs from i on and
// returns -1 once done. A panic ends it early: the block entity is blamed
// and the index after it returned.
func tickBlockEntityRefsFrom(tx *Tx, tick int64, refs []blockEntityTickRef, i int) (next int) {
	defer func() {
		if r := recover(); r != nil {
			tx.w.blockEntityPanicked(tick, refs[i], r)
			next = i + 1
		}
	}()
	for ; i < len(refs); i++ {
		ref := refs[i]
		c := tx.chunk(chunkPosFromBlockPos(ref.pos))
		// Native storage rechecks the saved actor component pointer after the
		// shuffle. An actor replaced during an earlier callback waits a tick.
		if c.tickerBlockEntityVersions[ref.pos] != ref.version {
			continue
		}
		if len(c.faultyActors) != 0 && tx.w.actorQuarantined(c, ref) {
			continue
		}
		if tb, ok := c.BlockEntities[ref.pos].(TickerBlock); ok {
			c.touch()
			tb.Tick(tick, ref.pos, tx)
		}
	}
	return -1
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

	if w.conf.Regions {
		// The columns ticking actively tick in regions, those sleeping on the
		// owner afterwards.
		active := w.scratchRegionRefs[:0]
		for _, ref := range w.entityColumns {
			if col := ref.col; col != nil && len(col.Entities) > 0 && col.Ready() && w.entitiesTick(col) {
				if afterBlocks && !col.needsAfterBlocksPhase() {
					continue
				}
				active = append(active, ref)
			}
		}
		ticked := t.tickRegions(tx, tick, active, afterBlocks)
		clear(active)
		w.scratchRegionRefs = active[:0]
		if ticked {
			if lazyMaintenance {
				for _, ref := range slices.Clone(w.entityColumns) {
					if col := ref.col; col != nil && len(col.Entities) > 0 && col.Ready() && !w.entitiesTick(col) {
						if afterBlocks && !col.needsAfterBlocksPhase() {
							continue
						}
						t.tickEntityColumn(tx, tick, ref.pos, col, false, afterBlocks)
					}
				}
			}
			return
		}
	}

	// We iterate over the cached entity column list to partition entity handles. The references keep track of the
	// originating column so that we can update viewer lists or perform removals without having to search for the
	// owning chunk again later in the tick.
	for _, ref := range slices.Clone(w.entityColumns) {
		col := ref.col
		if col == nil || len(col.Entities) == 0 || !col.Ready() {
			continue
		}
		if afterBlocks && !col.needsAfterBlocksPhase() {
			continue
		}
		if w.entitiesTick(col) {
			t.tickEntityColumn(tx, tick, ref.pos, col, true, afterBlocks)
			continue
		}
		if !lazyMaintenance {
			continue
		}
		t.tickEntityColumn(tx, tick, ref.pos, col, false, afterBlocks)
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
	if waiting && !state.isPlayer {
		// Java ticks the entities of a chunk only once the chunks within two
		// chunks of it are generated: until then they keep still and do not
		// age, and never stall the tick reading a chunk still generating.
		state.lastTick = tick
		return
	}

	if !active {
		// Sleeping entities are only maintained intermittently. Rather than ticking behavioural logic
		// every frame we only advance bookkeeping values (age, fire) and run clean-up such as despawning
		// expired items. This keeps dormant areas cheap to maintain while ensuring that, once a viewer
		// arrives, the entity state can immediately catch up from the persisted counters.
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
				ent := entity
				_ = ent.Close()
			}
		}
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
			w.view(v, func(v Viewer) { showEntity(ent, v) })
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

type randUint4 struct {
	x uint64
	n uint8
}

// uint4 returns a random uint4.
func (g *randUint4) uint4(r *rand.Rand) uint8 {
	if g.n == 0 {
		g.x = r.Uint64()
		g.n = 16
	}
	val := g.x & 0b1111

	g.x >>= 4
	g.n--
	return uint8(val)
}
