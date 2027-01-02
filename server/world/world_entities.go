package world

import (
	"iter"
	"math"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/event"
	"github.com/google/uuid"
)

// entityIndex is the entities currently loaded, the ways they are found by and
// the columns whose entities tick.
type entityIndex struct {
	// entities holds a map of entities currently loaded and metadata associated
	// with them, such as the last chunk position they were located in and a
	// cached instance of the opened entity. The cached entity instance allows us
	// to reuse the same Go object across ticks instead of re-opening it each
	// iteration, which significantly reduces pressure on the garbage collector
	// and CPU usage during the entity pipeline.
	entities map[*EntityHandle]*entityState
	// players holds the handles in entities that are players, so that
	// finding the players does not walk every entity.
	players map[*EntityHandle]struct{}
	// playerList holds the handles in players in the order they were added,
	// as Java's ServerLevel lists its players. It is replaced rather than
	// changed, so that a reader may keep it while players come and go.
	playerList []*EntityHandle
	// playerMoves counts the players coming, leaving and moving, so that
	// playerGrid is built again once they did.
	playerMoves        atomic.Uint64
	playerGrid         playerGrid
	queuedEntityTicks  []*EntityHandle
	entitiesByUUID     map[uuid.UUID]*EntityHandle
	entitiesByUniqueID map[int64]*EntityHandle
	pendingRiders      map[uuid.UUID][]*EntityHandle
	// entityCount tracks the size of entities so callers outside the world
	// goroutine can read the count without racing map mutations.
	entityCount       atomic.Int64
	entityColumns     []columnRef
	entityColumnIndex map[ChunkPos]int
	// entityTickingStamp changes every tick. The columns whose entities
	// tick this tick hold it, plus one.
	entityTickingStamp uint64
	// entityTickingSeen holds the areas whose columns were stamped this
	// tick, so that loaders standing together stamp theirs once.
	entityTickingSeen map[loaderActiveArea]struct{}
}

type entityState struct {
	// Hot per-tick fields packed into the first 64-byte cache line.
	lastProcessedTick int64
	lastTick          int64
	nextPassiveTick   int64
	pos               ChunkPos
	tickAfterBlocks   bool
	isTicker          bool
	tickerChecked     bool
	quarantined       bool
	firstTickPending  bool
	binds             bool
	isItem            bool
	isPlayer          bool
	isFirework        bool
	bound             *Tx
	ticker            TickerEntity

	// Secondary fields accessed when binding, opening, or running pre/post phases.
	ent               Entity
	binder            interface{ BindTransaction(*Tx) }
	touchedIn         uint64
	postBlockTicker   interface{ TickAfterBlockUpdates(*Tx, int64) }
	preBlockTicker    interface{ TickBeforeBlockUpdates(*Tx, int64) }
	lastPostBlockTick int64
	lastPreBlockTick  int64
	faults            faultCount
	pendingRegion     *region
	removing          bool
}

func entityTickAfterBlocks(t EntityType) bool {
	phase, ok := t.(interface{ TickAfterBlocks() bool })
	return ok && phase.TickAfterBlocks()
}

func (s *entityState) entity(tx *Tx, handle *EntityHandle) Entity {
	if s == nil {
		return nil
	}
	if !tx.closed && s.ent != nil && s.tickerChecked && s.touchedIn == tx.w.saveEpoch+1 && (!s.binds || s.bound == tx) {
		return s.ent
	}
	tx.World().touchEntity(s)
	if s.ent == nil {
		s.ent = handle.mustEntity(tx)
		s.binder, s.binds = s.ent.(interface{ BindTransaction(*Tx) })
	}
	if !s.tickerChecked {
		if ticker, ok := s.ent.(TickerEntity); ok {
			s.ticker = ticker
			s.isTicker = true
		} else {
			s.ticker = nil
			s.isTicker = false
		}
		s.tickerChecked = true
		s.postBlockTicker, _ = s.ent.(interface{ TickAfterBlockUpdates(*Tx, int64) })
		s.preBlockTicker, _ = s.ent.(interface{ TickBeforeBlockUpdates(*Tx, int64) })
	}
	if s.binds {
		s.bind(tx)
	}
	return s.ent
}

// bind binds the entity of s to tx. A synchronous World runs a transaction
// started in another at once, as EntityHandle.Do, World.Exec and Call do
// from a transaction: if tx is such a transaction and the entity was bound
// to the one it runs in, tx binds it back to that one as it closes, so that
// the transaction it ran in goes on using the entity. It would otherwise be
// left bound to tx, which ended.
func (s *entityState) bind(tx *Tx) {
	if prev := s.bound; prev != tx {
		if prev != nil && prev.nests(tx) {
			tx.rebound = append(tx.rebound, rebinding{s: s, prev: prev})
		}
		s.bound = tx
		s.binder.BindTransaction(tx)
	}
}

// EntityCount returns the number of entities tracked by the world.
func (w *World) EntityCount() int {
	if w == nil {
		return 0
	}
	return int(w.entityCount.Load())
}

// addEntity adds an EntityHandle to a World. The Entity will be visible to all
// viewers of the World that have the chunk at the EntityHandle's position. If
// the chunk that the EntityHandle is in is not yet loaded, it will first be
// loaded. addEntity panics if the EntityHandle is already in a world.
// addEntity returns the Entity created by the EntityHandle.
func (w *World) addEntity(tx *Tx, handle *EntityHandle) Entity {
	tx.lockShared()
	defer tx.unlockShared()
	handle.setAndUnlockWorld(w)
	// An entity transferred is in a world again.
	handle.endTransfer()
	pos := chunkPosFromVec3(handle.data.Pos)
	currentTick := w.CurrentTick()
	state := &entityState{
		pos:               pos,
		lastTick:          currentTick,
		lastProcessedTick: currentTick,
		firstTickPending:  true,
		isItem:            handle.typeID == "minecraft:item",
		isPlayer:          handle.typeID == "minecraft:player",
		isFirework:        handle.typeID == "minecraft:fireworks_rocket",
		tickAfterBlocks:   entityTickAfterBlocks(handle.t),
	}
	if _, ok := w.entities[handle]; !ok {
		w.entityCount.Add(1)
	}
	w.entities[handle] = state
	w.trackPlayer(handle)
	w.entitiesByUUID[handle.id] = handle
	w.entitiesByUniqueID[handle.UniqueID()] = handle
	handle.state = state
	if tx.region == nil {
		w.resolveEntityRiding(handle)
	} else if handle.pendingVehicle != uuid.Nil || len(w.pendingRiders[handle.id]) > 0 {
		// Riders waiting for the entity may be in other regions.
		tx.deferToOwner(func(*Tx) {
			if handle.state == state {
				w.resolveEntityRiding(handle)
			}
		})
	}

	if r := tx.region; r != nil {
		if _, ok := r.loaded(w, pos); !ok {
			state.pendingRegion = r
			// The column is not loaded or another region's: the owner puts the
			// entity in it after the phase. Until then no column lists it.
			e := state.entity(tx, handle)
			handle.finalizeSpawn(e)
			w.Handler().HandleEntitySpawn(tx, e)
			if event.HasListeners[EntitySpawnEvent](w.events) {
				ev := EntitySpawnEvent{Tx: tx, Entity: e}
				event.Emit(w.events, &ev)
			}
			handle.markWorldReady(w)
			r.deferWork(func(tx *Tx) {
				if handle.state != state || handle.w != w {
					return
				}
				c := w.placeEntity(tx, handle, state)
				e := state.entity(tx, handle)
				for v := range c.viewers {
					showEntity(e, v)
				}
			}, handle)
			return e
		}
	}
	c := w.placeEntity(tx, handle, state)
	e := state.entity(tx, handle)
	handle.finalizeSpawn(e)
	for v := range c.viewers {
		// Show the entity to all viewers in the chunk of the entity.
		showEntity(e, v)
	}
	w.Handler().HandleEntitySpawn(tx, e)
	if event.HasListeners[EntitySpawnEvent](w.events) {
		ev := EntitySpawnEvent{Tx: tx, Entity: e}
		event.Emit(w.events, &ev)
	}
	handle.markWorldReady(w)
	return e
}

// placeEntity lists the entity of handle, just added to the world, in the
// column at its chunk, state.pos, loading the column if needed, and returns
// the column.
func (w *World) placeEntity(tx *Tx, handle *EntityHandle, state *entityState) *Column {
	// Entity membership is owner-only even while the terrain worker fills the
	// column. Like Java's entity sections, attaching an entity must not await
	// terrain generation; block reads retain their normal readiness checks.
	state.pendingRegion = nil
	pos := state.pos
	c, loaded := w.chunks[pos]
	if !loaded {
		var err error
		if c, err = w.loadChunk(pos); err != nil {
			w.log.Error("load chunk: "+err.Error(), "X", pos[0], "Z", pos[1])
		}
	}
	if c.Ready() && tx.region == nil {
		c = tx.chunk(pos)
	}
	c.addEntity(handle)
	if c.Ready() {
		// The worker owns this flag before publication and dirties it itself.
		c.setModified()
	}
	w.addEntityColumn(pos, c)
	return c
}

// removeEntity removes an Entity from the World that is currently present in
// it. Any viewers of the Entity will no longer be able to see it.
// removeEntity returns the EntityHandle of the Entity. After removing an Entity
// from the World, the Entity is no longer usable.
func (w *World) removeEntity(e Entity, tx *Tx) *EntityHandle {
	if e == nil {
		return nil
	}
	tx.lockShared()
	defer tx.unlockShared()
	handle := e.H()
	state, found := w.entities[handle]
	if !found || state.removing {
		// The entity currently isn't in this world or is already being removed.
		return nil
	}
	state.removing = true
	defer func() { state.removing = false }()
	pos := state.pos
	w.Handler().HandleEntityDespawn(tx, e)
	if event.HasListeners[EntityDespawnEvent](w.events) {
		ev := EntityDespawnEvent{Tx: tx, Entity: e}
		event.Emit(w.events, &ev)
	}

	// The entity's chunk is loaded, though it may still be generating if the
	// entity was teleported there. In a region phase, an entity whose column
	// is not the region's was added in the phase and is listed in none yet.
	c, loaded := tx.loadedColumn(pos)
	if loaded {
		if c.removeEntity(handle) && c.Ready() {
			c.setModified()
		}
		if len(c.Entities) == 0 {
			w.removeEntityColumn(pos)
		}
	}

	tx.deferToOwner(func(*Tx) { w.removeEntityFromViewLayers(e) })
	if loaded {
		for v := range c.viewers {
			v.HideEntity(e)
		}
	}
	w.removePendingRider(handle)
	w.forgetEntity(handle, state)
	delete(w.entities, handle)
	w.untrackPlayer(handle)
	delete(w.entitiesByUUID, handle.id)
	delete(w.entitiesByUniqueID, handle.UniqueID())
	w.entityCount.Add(-1)
	handle.state = nil
	handle.unsetAndLockWorld()
	return handle
}

// removeEntityFromViewLayers removes stale overrides for despawned entities. Entities that own a ViewLayer,
// such as players, are skipped because they may be removed temporarily when respawning or changing worlds.
func (w *World) removeEntityFromViewLayers(e Entity) {
	if _, ok := e.(viewLayerViewer); ok {
		return
	}
	viewers, _ := w.allViewers()
	for _, viewer := range viewers {
		v, ok := viewer.(viewLayerViewer)
		if !ok || v.ViewLayer() == nil {
			continue
		}
		v.ViewLayer().remove(e)
	}
	w.releaseViewers(viewers)
}

// entitiesWithin returns an iterator that yields all entities contained within
// the cube.BBox passed.
func (w *World) entitiesWithin(tx *Tx, box cube.BBox) iter.Seq[Entity] {
	return func(yield func(Entity) bool) {
		w.forEachEntityWithin(tx, box, yield)
	}
}

func (w *World) forEachEntityColumnInRange(tx *Tx, minPos, maxPos ChunkPos, visit func(*Column) bool) {
	dx := int64(maxPos[0]) - int64(minPos[0]) + 1
	dz := int64(maxPos[1]) - int64(minPos[1]) + 1
	if dx <= 0 || dz <= 0 {
		return
	}
	var limit int64
	if r := tx.region; r != nil {
		limit = int64(len(r.refs))
	} else {
		limit = int64(len(w.entityColumns))
	}
	if dx <= limit && dz <= limit/dx {
		for x := int64(minPos[0]); x <= int64(maxPos[0]); x++ {
			for z := int64(minPos[1]); z <= int64(maxPos[1]); z++ {
				c, ok := tx.loadedColumn(ChunkPos{int32(x), int32(z)})
				if !ok || len(c.Entities) == 0 {
					continue
				}
				if !visit(c) {
					return
				}
			}
		}
		return
	}
	var stackBuf [16]columnRef
	for _, ref := range w.snapshotEntityColumnsInRange(tx, minPos, maxPos, stackBuf[:0]) {
		if !visit(ref.col) {
			return
		}
	}
}

func (w *World) snapshotEntityColumnsInRange(tx *Tx, minPos, maxPos ChunkPos, dst []columnRef) []columnRef {
	if tx.region != nil {
		tx.lockShared()
		defer tx.unlockShared()
	}
	matched := dst[:0]
	r := tx.region
	for _, ref := range w.entityColumns {
		if ref.col == nil || ref.pos[0] < minPos[0] || ref.pos[0] > maxPos[0] || ref.pos[1] < minPos[1] || ref.pos[1] > maxPos[1] {
			continue
		}
		if r != nil && !r.owns(w, ref.pos) {
			continue
		}
		if len(ref.col.Entities) == 0 {
			continue
		}
		matched = append(matched, ref)
	}
	if len(matched) > 1 {
		slices.SortFunc(matched, func(a, b columnRef) int {
			if a.pos[0] != b.pos[0] {
				if a.pos[0] < b.pos[0] {
					return -1
				}
				return 1
			}
			if a.pos[1] < b.pos[1] {
				return -1
			}
			if a.pos[1] > b.pos[1] {
				return 1
			}
			return 0
		})
	}
	return matched
}

func (w *World) forEachEntityWithin(tx *Tx, box cube.BBox, yield func(Entity) bool) {
	var iterCol *Column
	defer func() {
		if iterCol != nil {
			iterCol.entityIterators--
		}
	}()
	minV, maxV := box.Min(), box.Max()
	if math.IsNaN(minV[0]) || math.IsNaN(minV[1]) || math.IsNaN(minV[2]) ||
		math.IsNaN(maxV[0]) || math.IsNaN(maxV[1]) || math.IsNaN(maxV[2]) ||
		math.IsInf(minV[0], 0) || math.IsInf(minV[2], 0) ||
		math.IsInf(maxV[0], 0) || math.IsInf(maxV[2], 0) {
		return
	}
	minPos, maxPos := chunkPosFromVec3(minV), chunkPosFromVec3(maxV)
	minX, minY, minZ := minV[0], minV[1], minV[2]
	maxX, maxY, maxZ := maxV[0], maxV[1], maxV[2]
	w.forEachEntityColumnInRange(tx, minPos, maxPos, func(c *Column) bool {
		entities := c.Entities
		c.entityIterators++
		iterCol = c
		for _, handle := range entities {
			p := handle.data.Pos
			if !(p[0] > minX && p[0] < maxX && p[2] > minZ && p[2] < maxZ && p[1] > minY && p[1] < maxY) {
				continue
			}
			// An entity removed while the column is walked has no
			// state any more.
			state := handle.state
			if state == nil {
				continue
			}
			if !yield(state.entity(tx, handle)) {
				return false
			}
		}
		iterCol = nil
		c.entityIterators--
		return true
	})
}

// entitiesOfTypesWithin yields the entities entitiesWithin yields for box
// whose type encodes to one of types, in the same order, without opening
// the others.
func (w *World) entitiesOfTypesWithin(tx *Tx, box cube.BBox, types []string) iter.Seq[Entity] {
	return func(yield func(Entity) bool) {
		w.forEachEntityOfTypesWithin(tx, box, types, yield)
	}
}

func (w *World) forEachEntityOfTypesWithin(tx *Tx, box cube.BBox, types []string, yield func(Entity) bool) {
	if len(types) == 0 {
		return
	}
	single := len(types) == 1
	var singleType string
	var itemsOnly bool
	var queryMask uint64
	if single {
		singleType = types[0]
		itemsOnly = singleType == "minecraft:item"
		queryMask = entityTypeBit(singleType)
	} else {
		for _, t := range types {
			queryMask |= entityTypeBit(t)
		}
	}
	var iterCol *Column
	defer func() {
		if iterCol != nil {
			iterCol.entityIterators--
		}
	}()
	minV, maxV := box.Min(), box.Max()
	if math.IsNaN(minV[0]) || math.IsNaN(minV[1]) || math.IsNaN(minV[2]) ||
		math.IsNaN(maxV[0]) || math.IsNaN(maxV[1]) || math.IsNaN(maxV[2]) ||
		math.IsInf(minV[0], 0) || math.IsInf(minV[2], 0) ||
		math.IsInf(maxV[0], 0) || math.IsInf(maxV[2], 0) {
		return
	}
	minPos, maxPos := chunkPosFromVec3(minV), chunkPosFromVec3(maxV)
	minX, minY, minZ := minV[0], minV[1], minV[2]
	maxX, maxY, maxZ := maxV[0], maxV[1], maxV[2]
	w.forEachEntityColumnInRange(tx, minPos, maxPos, func(c *Column) bool {
		if (itemsOnly && c.itemCount == 0) || c.typeMask()&queryMask == 0 {
			return true
		}
		entities := c.Entities
		c.entityIterators++
		iterCol = c
		for _, handle := range entities {
			if single {
				if handle.typeID != singleType {
					continue
				}
			} else if handle.typeBit&queryMask == 0 || !slices.Contains(types, handle.typeID) {
				continue
			}
			p := handle.data.Pos
			if !(p[0] > minX && p[0] < maxX && p[2] > minZ && p[2] < maxZ && p[1] > minY && p[1] < maxY) {
				continue
			}
			state := handle.state
			if state == nil {
				continue
			}
			if !yield(state.entity(tx, handle)) {
				return false
			}
		}
		iterCol = nil
		c.entityIterators--
		return true
	})
}

// tickingEntities yields the entities of the columns tickEntities ticks
// actively, in its order.
func (w *World) tickingEntities(tx *Tx) iter.Seq[Entity] {
	return func(yield func(Entity) bool) {
		w.forEachTickingEntity(tx, yield)
	}
}

func (w *World) forEachTickingEntity(tx *Tx, yield func(Entity) bool) {
	refs := w.entityColumns
	if r := tx.region; r != nil {
		refs = r.refs
	}
	var iterCol *Column
	defer func() {
		if iterCol != nil {
			iterCol.entityIterators--
		}
	}()
	for _, ref := range refs {
		col := ref.col
		if col == nil || len(col.Entities) == 0 || !col.Ready() || !w.entitiesTick(col) || !w.entityTickingReady(ref.pos) {
			continue
		}
		entities := col.Entities
		col.entityIterators++
		iterCol = col
		for _, handle := range entities {
			state := handle.state
			if state == nil {
				continue
			}
			if !yield(state.entity(tx, handle)) {
				return
			}
		}
		iterCol = nil
		col.entityIterators--
	}
}

// allEntities returns an iterator that yields all entities in the World.
func (w *World) allEntities(tx *Tx) iter.Seq[Entity] {
	return w.entitiesOfType(tx, nil)
}

// entitiesOfType returns an iterator that yields the entities in the World
// whose type match returns true for, or all of them if match is nil.
var entityHandleSlicePool = sync.Pool{
	New: func() any {
		s := make([]*EntityHandle, 0, 64)
		return &s
	},
}

func (w *World) snapshotEntitiesOfType(tx *Tx, handles []*EntityHandle, match func(EntityType) bool) []*EntityHandle {
	tx.lockShared()
	defer tx.unlockShared()
	if cap(handles) < len(w.entities) {
		handles = make([]*EntityHandle, 0, len(w.entities))
	}
	for handle := range w.entities {
		if match != nil && !match(handle.t) {
			continue
		}
		if r := tx.region; r == nil || r.ownsEntity(w, handle) {
			handles = append(handles, handle)
		}
	}
	return handles
}

func (w *World) entitiesOfType(tx *Tx, match func(EntityType) bool) iter.Seq[Entity] {
	return func(yield func(Entity) bool) {
		// The handles are listed first, so entities may join or leave the
		// world while they are walked.
		bufPtr := entityHandleSlicePool.Get().(*[]*EntityHandle)
		handles := (*bufPtr)[:0]
		defer func() {
			clear(handles)
			if cap(handles) <= 16384 {
				*bufPtr = handles[:0]
				entityHandleSlicePool.Put(bufPtr)
			}
		}()
		handles = w.snapshotEntitiesOfType(tx, handles, match)
		for _, handle := range handles {
			state := handle.state
			if state == nil || handle.w != w {
				continue
			}
			if ent := state.entity(tx, handle); ent != nil {
				if !yield(ent) {
					return
				}
			}
		}
	}
}

func (w *World) snapshotPlayers(tx *Tx) []*EntityHandle {
	tx.lockShared()
	defer tx.unlockShared()
	handles := w.playerList
	if r := tx.region; r != nil {
		handles = make([]*EntityHandle, 0, len(w.playerList))
		for _, handle := range w.playerList {
			if r.ownsEntity(w, handle) {
				handles = append(handles, handle)
			}
		}
	}
	return handles
}

// allPlayers returns an iterator that yields all player entities in the World.
func (w *World) allPlayers(tx *Tx) iter.Seq[Entity] {
	return func(yield func(Entity) bool) {
		// A snapshot of the players, as yielding may add or remove some.
		handles := w.snapshotPlayers(tx)
		for _, handle := range handles {
			state := handle.state
			if state == nil || handle.w != w {
				continue
			}
			if ent := state.entity(tx, handle); ent != nil {
				if !yield(ent) {
					return
				}
			}
		}
	}
}

// trackPlayer records a handle just put in entities if it is a player.
func (w *World) trackPlayer(handle *EntityHandle) {
	if _, ok := w.players[handle]; ok || handle.typeID != "minecraft:player" {
		return
	}
	w.players[handle] = struct{}{}
	w.playerList = append(slices.Clip(w.playerList), handle)
	w.playerMoves.Add(1)
}

// untrackPlayer forgets a handle leaving entities if it is a player.
func (w *World) untrackPlayer(handle *EntityHandle) {
	if _, ok := w.players[handle]; !ok {
		return
	}
	delete(w.players, handle)
	if i := slices.Index(w.playerList, handle); i >= 0 {
		w.playerList = slices.Concat(w.playerList[:i], w.playerList[i+1:])
	}
	w.playerMoves.Add(1)
}

func (w *World) addEntityColumn(pos ChunkPos, col *Column) {
	if col == nil || len(col.Entities) == 0 {
		w.removeEntityColumn(pos)
		return
	}
	if w.entityColumnIndex == nil {
		w.entityColumnIndex = make(map[ChunkPos]int)
	}
	if idx, ok := w.entityColumnIndex[pos]; ok {
		w.entityColumns[idx].col = col
		return
	}
	w.entityColumns = append(w.entityColumns, columnRef{pos: pos, col: col})
	w.entityColumnIndex[pos] = len(w.entityColumns) - 1
}

func (w *World) removeEntityColumn(pos ChunkPos) {
	if len(w.entityColumns) == 0 {
		return
	}
	idx, ok := w.entityColumnIndex[pos]
	if !ok {
		return
	}
	last := len(w.entityColumns) - 1
	if idx != last {
		w.entityColumns[idx] = w.entityColumns[last]
		w.entityColumnIndex[w.entityColumns[idx].pos] = idx
	}
	w.entityColumns[last] = columnRef{}
	w.entityColumns = w.entityColumns[:last]
	delete(w.entityColumnIndex, pos)
}
