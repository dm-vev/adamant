package world

import (
	"runtime"
	"slices"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/parallel"
)

// tickRegions ticks the entities of the columns passed, which tick
// actively, in regions ticking at once, and reports whether it did, which
// it does only if some regions tick at once. The regions tick in phases one
// after another; the owner does what the regions of a phase left to it,
// region after region, before the next phase.
func (t ticker) tickRegions(tx *Tx, tick int64, refs []columnRef, afterBlocks bool) bool {
	phases := regionPhasesOf(refs, runtime.GOMAXPROCS(0))
	if !slices.ContainsFunc(phases, func(regions [][]columnRef) bool { return len(regions) > 1 }) {
		return false
	}
	w := tx.World()
	// Regions read settled columns only: the owner completes the columns
	// that became ready first.
	w.settleReadyColumns(tx)
	for _, groups := range phases {
		// Regions find players near them by the grid of players, which the
		// owner builds again if what it did after the last phase moved any.
		w.playersByCell(tx)
		t.tickRegionPhase(tx, tick, groups, afterBlocks)
	}
	return true
}

// tickRegionPhase ticks the entities of the regions passed at once, and
// then does what they left to the owner, region after region.
func (t ticker) tickRegionPhase(tx *Tx, tick int64, groups [][]columnRef, afterBlocks bool) {
	w := tx.World()
	regions := make([]*region, len(groups))
	cells := make(map[regionCellPos]*region, len(groups)*2)
	for i, refs := range groups {
		r := &region{index: i, refs: refs, columns: make(map[ChunkPos]*Column, len(refs)*4)}
		r.tx = &Tx{w: w, region: r}
		regions[i] = r
		for _, ref := range refs {
			cells[regionCellOf(ref.pos)] = r
		}
	}
	w.regions.cells = cells
	for _, handle := range w.playerList {
		s := handle.state
		if s == nil {
			continue
		}
		if g, ok := s.ent.(interface{ GameMode() GameMode }); ok && g.GameMode() == GameModeSpectator {
			continue
		}
		owner := w.regionOwner(s.pos)
		for _, r := range regions {
			if r != owner {
				r.playersElsewhere = true
			}
		}
	}
	w.regions.phases.Add(1)
	w.regions.active.Store(true)
	func() {
		defer func() {
			w.regions.active.Store(false)
			w.regions.cells = nil
		}()
		w.growWorkerLocals()
		tickRegion := func(worker, i int) {
			r := regions[i]
			r.locals = w.workerLocals[worker]
			for _, ref := range r.refs {
				if r.fatal != nil {
					// An entity panicked holding the shared lock: the region
					// stops.
					break
				}
				t.tickEntityColumn(r.tx, tick, ref.pos, ref.col, true, afterBlocks)
			}
			if r.locked != 0 {
				panic("region finished holding the shared lock")
			}
		}
		if w.conf.Synchronous {
			// A synchronous world runs on the goroutine driving it, which
			// transactions its entities start run on at once: its regions
			// tick one after another.
			for i := range regions {
				tickRegion(0, i)
			}
			return
		}
		parallel.ForWorkers(len(regions), 1, func(worker, i int) {
			// A worker on a goroutine of its own runs a transaction of the
			// region: waiting for an owner there fails as on the owner.
			if id, entered := enterOwner(w); entered {
				defer leaveOwner(id)
			}
			tickRegion(worker, i)
		})
	}()
	for _, r := range regions {
		r.tx.closed = true
		if r.fatal != nil {
			// What the regions share may be half changed.
			tx.w.fail(*r.fatal)
			continue
		}
		for i := 0; i >= 0; {
			i = t.runRegionWorkFrom(tx, tick, r.deferred, i)
		}
		tx.deferred = append(tx.deferred, r.tx.deferred...)
	}
}

// runRegionWorkFrom runs the work a region left to the owner from i on and
// returns -1 once done. A panic ends it early: it is blamed on the entity
// the work is of, if any, and the index after it returned.
func (t ticker) runRegionWorkFrom(tx *Tx, tick int64, work []regionWork, i int) (next int) {
	defer func() {
		if r := recover(); r != nil {
			next = i + 1
			f := newFault(FaultEntity, r)
			if by := work[i].by; by != nil {
				f.Type, f.Pos, f.Entity = by.t.EncodeEntity(), cube.PosFromVec3(by.data.Pos), by
				tx.w.blameEntity(tx, tick, by, f)
				return
			}
			f.Kind, f.Type = FaultTransaction, panicSite()
			tx.w.reportFault(f, quarantineKey{})
		}
	}()
	for ; i < len(work); i++ {
		work[i].f(tx)
	}
	return -1
}
