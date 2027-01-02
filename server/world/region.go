package world

import (
	"runtime/debug"
	"sync"
	"sync/atomic"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world/chunk"
)

// Regions let the entities of parts of a world far apart tick at the same
// time, each part on a goroutine of its own, while the world owner waits, as
// Folia ticks the regions of a level.
//
// The columns whose entities tick actively are grouped by cells of
// regionCell chunks. Cells next to each other, diagonally included, join one
// region, so that the columns of two regions lie more than regionCell chunks
// apart. A crowded region may instead tick its cells in up to four phases
// one after another, the cells of one colour of a checkerboard of two by two
// cells in each: they are never next to each other either, and each is a
// region of its own during its phase. A viewer viewing columns of several
// regions, as a player far from others with a large view distance does, may
// be shown things by them at once: viewers must allow it, as sessions do. A
// region owns the columns within regionReach chunks of its cells: the
// columns two regions own never meet, and a region only reads and writes the
// columns it owns. The entities in them are the region's: other regions do
// not find them. An entity of a region looking further than regionReach
// chunks away, which none does in vanilla, finds nothing there.
//
// During the phase the chunk map does not change. A region reads the owned
// columns that are loaded and settled and air in the others; it never
// loads, generates or completes a column. State of the world regions share,
// as the entity lookups, scheduled ticks, points of interest and redstone,
// is changed and read under one lock, held by one region at a time and only
// while a region does not wait for anything else. What a region cannot do
// at once, as moving an entity into a column not loaded yet or showing
// something to every viewer of the world, it leaves to the owner, which
// does it after the phase, region after region.
const (
	regionCellShift = 2
	regionCell      = 1 << regionCellShift
	regionReach     = 2
)

// regionCellPos is the position of a cell of regionCell by regionCell
// chunks.
type regionCellPos [2]int32

// regionCellOf returns the cell of the chunk at pos.
func regionCellOf(pos ChunkPos) regionCellPos {
	// Signed shifts round towards negative infinity, including at -1.
	return regionCellPos{pos[0] >> regionCellShift, pos[1] >> regionCellShift}
}

// regionCellRange widens the chunk coordinate before adding the reach so
// that columns at either end of the int32 grid still find their own cell.
func regionCellRange(x int32) (int32, int32) {
	return int32((int64(x) - regionReach) >> regionCellShift), int32((int64(x) + regionReach) >> regionCellShift)
}

// region is a part of a world whose entities tick on one goroutine in a
// region phase.
type region struct {
	index int
	refs  []columnRef
	tx    *Tx
	// columns caches the owned settled columns the region read.
	columns map[ChunkPos]*Column
	// void is the column of air the region reads where it has no column.
	void *Column
	// locked counts the lockShared calls of the region not unlocked yet.
	locked int
	// deferred is what the owner does for the region after the phase.
	deferred []regionWork
	// guard is the tick guard of the transaction of the region.
	guard tickGuard
	// fatal is set if an entity of the region panicked holding the shared
	// lock: the region stopped, and the world fails after the phase.
	fatal *Fault
	// javaRandom and lootSequences are the streams the region draws from in
	// place of the world's, seeded from them.
	vanillaRandom *vanilla.Random
	lootSequences map[string]*vanilla.Random
	// locals are the values Tx.Local keeps for the worker ticking the
	// region.
	locals map[any]any
	// playersElsewhere is set if players that are not spectators are in
	// other regions or in none.
	playersElsewhere bool
}

// regionWork is work a region left to the owner, and the entity it is
// blamed on if it panics, if any.
type regionWork struct {
	f  func(tx *Tx)
	by *EntityHandle
}

// deferWork leaves f to the owner after the phase, blamed on the entity of
// by if it panics.
func (r *region) deferWork(f func(tx *Tx), by *EntityHandle) {
	r.deferred = append(r.deferred, regionWork{f: f, by: by})
}

// regionState is what a world keeps for its region phases.
type regionState struct {
	// active is set while a region phase runs.
	active atomic.Bool
	// mu guards the state of the world regions share during a phase.
	mu sync.Mutex
	// cells holds the region of every cell with a column ticking actively.
	// It is set before a phase and only read during it.
	cells map[regionCellPos]*region
	// warnedReach limits the warning of a region reaching too far to one.
	warnedReach atomic.Bool
	// phases counts the region phases run.
	phases atomic.Int64
}

// lockShared locks the state of the world regions share if tx belongs to a
// region, until the matching unlockShared. Calls may nest. A region holding
// the lock must not wait for anything another region might hold.
func (tx *Tx) lockShared() {
	if r := tx.region; r != nil {
		if r.locked == 0 {
			tx.w.regions.mu.Lock()
		}
		r.locked++
	}
}

// unlockShared undoes the last lockShared.
func (tx *Tx) unlockShared() {
	if r := tx.region; r != nil {
		if r.locked--; r.locked == 0 {
			tx.w.regions.mu.Unlock()
		}
	}
}

// PlayersElsewhere reports whether players that are not spectators are in
// the world of tx without Players yielding them: in a region phase, those of
// other regions, further than the region reach from the entities of the
// region. It is always false for a transaction of the world owner. Checks
// for the nearest player at any distance, as a mob despawning far from
// players, use it.
func (tx *Tx) PlayersElsewhere() bool {
	return tx.region != nil && tx.region.playersElsewhere
}

// WholeWorld runs f with a transaction whose Players and Entities yield
// every entity of the world: at once if tx is a transaction of the world
// owner, or once the region phase ends if tx is one of a region. Telling
// every player of the world something, as a death message, uses it.
func (tx *Tx) WholeWorld(f func(tx *Tx)) {
	tx.deferToOwner(f)
}

// deferToOwner runs f with a transaction of the world owner: at once if tx
// is one, or after the region phase otherwise.
func (tx *Tx) deferToOwner(f func(tx *Tx)) {
	if r := tx.region; r != nil {
		r.deferWork(f, r.guard.ticking)
		return
	}
	f(tx)
}

// regionOwner returns the region owning the column at pos during a region
// phase, or nil if no region does.
func (w *World) regionOwner(pos ChunkPos) *region {
	cells := w.regions.cells
	x0, x1 := regionCellRange(pos[0])
	z0, z1 := regionCellRange(pos[1])
	for x := x0; x <= x1; x++ {
		for z := z0; z <= z1; z++ {
			if r, ok := cells[regionCellPos{x, z}]; ok {
				return r
			}
		}
	}
	return nil
}

// owns reports whether the region owns the column at pos.
func (r *region) owns(w *World, pos ChunkPos) bool {
	if _, ok := r.columns[pos]; ok {
		return true
	}
	return w.regionOwner(pos) == r
}

// loaded returns the owned column at pos if it is loaded, ready or not.
func (r *region) loaded(w *World, pos ChunkPos) (*Column, bool) {
	if c, ok := r.columns[pos]; ok {
		return c, true
	}
	c, ok := w.chunks[pos]
	if !ok {
		return nil, false
	}
	if w.regionOwner(pos) != r {
		r.reach(w)
		return nil, false
	}
	if c.settled {
		r.columns[pos] = c
	}
	return c, true
}

// column returns the owned column at pos if it is loaded and settled, or
// nil.
func (r *region) column(w *World, pos ChunkPos) *Column {
	if c := r.tx.chunkCache.get(pos); c != nil {
		return c
	}
	c, ok := r.columns[pos]
	if !ok {
		if c, ok = r.loaded(w, pos); !ok || !c.settled {
			return nil
		}
	}
	r.tx.chunkCache.put(pos, c)
	return c
}

// columnOrVoid returns the owned column at pos if it is loaded and settled,
// or a column of air of the region's own otherwise.
func (r *region) columnOrVoid(w *World, pos ChunkPos) *Column {
	if c := r.column(w, pos); c != nil {
		return c
	}
	if r.void == nil {
		r.void = newColumn(chunk.New(w.conf.Blocks, w.Range()))
		r.void.fillLight(pos)
		r.void.markReady()
		r.void.poisIndexed, r.void.circuitsIndexed, r.void.settled = true, true, true
	}
	return r.void
}

// reach records that the region read a loaded column it does not own.
func (r *region) reach(w *World) {
	if !w.regions.warnedReach.Swap(true) {
		w.log.Debug("an entity of a region reached a column the region does not own", "region", r.index, "stack", string(debug.Stack()))
	}
}

// ownsEntity reports whether the entity of handle is in a column the region
// owns. The region must hold the shared lock.
func (r *region) ownsEntity(w *World, handle *EntityHandle) bool {
	s := handle.state
	if s == nil {
		return false
	}
	if s.pendingRegion != nil {
		return s.pendingRegion == r
	}
	return r.owns(w, s.pos)
}

// settleReadyColumns completes the columns that became ready since they
// were last settled.
func (w *World) settleReadyColumns(tx *Tx) {
	for pos, c := range w.unsettled {
		if cur, ok := w.chunks[pos]; !ok || cur != c || c.settled {
			delete(w.unsettled, pos)
			continue
		}
		if c.Ready() {
			tx.chunk(pos)
		}
	}
}

// markUnsettled records a column just put in the chunk map at pos that is
// not settled yet.
func (w *World) markUnsettled(pos ChunkPos, c *Column) {
	if w.conf.Regions && !c.settled {
		w.unsettled[pos] = c
	}
}

// loadedColumn returns the column at pos if it is loaded, ready or not,
// without loading it. In a region phase it only returns a column the region
// owns.
func (tx *Tx) loadedColumn(pos ChunkPos) (*Column, bool) {
	if r := tx.region; r != nil {
		return r.loaded(tx.w, pos)
	}
	c, ok := tx.w.chunks[pos]
	return c, ok
}

// readyColumn returns the column at pos if it is loaded and ready, without
// loading it. In a region phase it only returns a settled column the region
// owns.
func (tx *Tx) readyColumn(pos ChunkPos) (*Column, bool) {
	if r := tx.region; r != nil {
		c := r.column(tx.w, pos)
		return c, c != nil
	}
	w := tx.w
	if tx.cacheVersion != w.chunksVersion {
		tx.chunkCache.clear()
		tx.cacheVersion = w.chunksVersion
	}
	if c := tx.chunkCache.get(pos); c != nil {
		return c, true
	}
	c, ok := w.chunks[pos]
	if ok && c.settled {
		tx.chunkCache.put(pos, c)
		w.chunkCache.put(pos, c)
	}
	return c, ok && c.Ready()
}

// blockLoaded returns the block at pos if its column is loaded and ready,
// as World.blockLoaded does, reading only owned columns in a region phase.
func (tx *Tx) blockLoaded(pos cube.Pos) (Block, bool) {
	if tx.region == nil {
		return tx.w.blockLoaded(pos)
	}
	w := tx.w
	if pos.OutOfBounds(w.ra) {
		return w.conf.Blocks.Air(), false
	}
	c, ok := tx.readyColumn(chunkPosFromBlockPos(pos))
	if !ok {
		return w.conf.Blocks.Air(), false
	}
	return w.loadedBlockIn(c, pos), true
}

// entityInWorld reports whether the entity of handle is in the world of tx
// and, in a region phase, in a column the region owns.
func (tx *Tx) entityInWorld(handle *EntityHandle) bool {
	if handle == nil {
		return false
	}
	if r := tx.region; r != nil {
		tx.lockShared()
		defer tx.unlockShared()
		return handle.w == tx.w && r.ownsEntity(tx.w, handle)
	}
	return handle.w == tx.w && handle.state != nil
}

// inRegionPhase reports whether a region phase of the world runs.
func (w *World) inRegionPhase() bool {
	return w.regions.active.Load()
}

// regionWrites reports whether the region of tx may change the block at pos
// at once: its column is the region's and settled.
func (tx *Tx) regionWrites(pos cube.Pos) bool {
	return tx.region.column(tx.w, chunkPosFromBlockPos(pos)) != nil
}

// lightReadyColumn returns the column at pos if it is loaded, ready and lit,
// as World.loadedChunk does, in a region phase only if the region owns it.
func (tx *Tx) lightReadyColumn(pos ChunkPos) (*Column, bool) {
	if r := tx.region; r != nil {
		c := r.column(tx.w, pos)
		return c, c != nil && c.lightReady.Load()
	}
	return tx.w.loadedChunk(pos)
}
