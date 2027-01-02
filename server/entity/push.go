package entity

import (
	"sync"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/parallel"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// CrammingDamageSource is dealt to an entity squeezed together with more
// than max_entity_cramming-1 other pushable entities. It bypasses armour.
type CrammingDamageSource struct{}

func (CrammingDamageSource) ReducedByArmour() bool     { return false }
func (CrammingDamageSource) ReducedByResistance() bool { return true }
func (CrammingDamageSource) Fire() bool                { return false }
func (CrammingDamageSource) IgnoreTotem() bool         { return false }

const (
	pushScratchMaxEntities = 16384
	pushScratchMaxCells    = 16384
	pushParallelThreshold  = 256
)

const (
	pushFlagPlayer uint8 = 1 << iota
	pushFlagIsVehicle
	pushFlagIsPassenger
)

// pushSpatial holds the read-only spatial snapshot for one pushable entity.
// It contains no pointers so the garbage collector does not scan it.
type pushSpatial struct {
	pos     mgl64.Vec3
	box     cube.BBox
	cell    world.ChunkPos
	cellIdx int32
	next    int32
}

// pushCellSpan tracks one chunk cell's entities in collection order: either a
// linked-list range [head..tail] in pushScratch.spatial (sparse/medium) or a
// contiguous [start, end) range in pushScratch.cellBoxes when packed (dense).
type pushCellSpan struct {
	head  int32
	tail  int32
	count int32
}

// pushCellBox is the compact AABB entry scanned linearly during dense broadphase.
type pushCellBox struct {
	minX, maxX float64
	minZ, maxZ float64
	minY, maxY float64
	idx        int32
}

// pushMeta holds entity references and cached flags for one pushable entity.
type pushMeta struct {
	e          world.Entity
	l          Living
	gm         interface{ GameMode() world.GameMode }
	root       *world.EntityHandle
	vehicleGen uint32
	flags      uint8
}

// overlapSpan indexes one entity's broadphase overlaps inside a worker buffer.
type overlapSpan struct {
	worker int32
	start  int32
	count  int32
}

// pushScratch holds reusable per-tick buffers for tickEntityCollisions.
type pushScratch struct {
	spatial      []pushSpatial
	cellBoxes    []pushCellBox
	meta         []pushMeta
	cellSpans    []pushCellSpan
	cellKeys     []uint64
	cellVals     []int32
	cellMask     uint64
	others       []int32
	actOthers    []int32
	spans        []overlapSpan
	workerOthers [][]int32
	overlapFn    func(worker, i int)

	actTx          *world.Tx
	actIdx         int32
	actMaxCramming int
	actFn          func()
	mutGen         uint32
	packed         bool
}

var pushScratchPool = sync.Pool{
	New: func() any {
		s := &pushScratch{
			cellKeys: make([]uint64, 256),
			cellVals: make([]int32, 256),
			cellMask: 255,
		}
		s.actFn = func() {
			s.pushEntities(s.actTx, s.actIdx, s.actMaxCramming)
		}
		// Bind the worker callback once per scratch buffer. ForWorkers
		// waits for all workers before the buffer can return to the pool.
		s.overlapFn = s.recordOverlaps
		return s
	},
}

// tickEntityCollisions ports LivingEntity.pushEntities for every living
// entity whose chunk ticks: each pushes the pushable entities overlapping its
// bounding box apart, and takes cramming damage when too many are packed
// together. Players push mobs but are not moved server-side, as the Bedrock
// client resolves its own collisions.
//
// Pushing only changes velocities, so overlaps are determined from the boxes at
// the start of the pass and then applied one entity after another in tick order.
// Large crowds split only the overlap scan among workers.
func tickEntityCollisions(tx *world.Tx) {
	maxCramming := tx.World().GameRuleInt("max_entity_cramming")
	s := pushScratchPool.Get().(*pushScratch)
	defer s.release()

	s.mutGen = 1
	s.collect(tx)
	if len(s.spatial) < 2 {
		return
	}
	s.run(tx, maxCramming)
}

func (s *pushScratch) release() {
	oversized := cap(s.meta) > pushScratchMaxEntities || len(s.cellSpans) > pushScratchMaxCells || len(s.cellVals) > pushScratchMaxCells*2
	clear(s.meta)
	s.meta = s.meta[:0]
	s.spatial = s.spatial[:0]
	s.cellBoxes = s.cellBoxes[:0]
	if len(s.cellSpans) > 0 {
		clear(s.cellVals)
	}
	s.cellSpans = s.cellSpans[:0]
	s.others = s.others[:0]
	s.actOthers = nil
	s.spans = s.spans[:0]
	for i := range s.workerOthers {
		s.workerOthers[i] = s.workerOthers[i][:0]
	}
	s.actTx = nil
	s.actIdx = 0
	s.actMaxCramming = 0
	s.packed = false
	if !oversized {
		pushScratchPool.Put(s)
	}
}

func (s *pushScratch) collect(tx *world.Tx) {
	s.packed = false
	var (
		lastCell    world.ChunkPos
		lastCellIdx int32 = -1
	)
	for e := range tx.TickingEntities() {
		l, ok := e.(Living)
		if !ok || l.Dead() {
			continue
		}
		var gm interface{ GameMode() world.GameMode }
		if m, ok := e.(interface{ GameMode() world.GameMode }); ok {
			if m.GameMode() == world.GameModeSpectator {
				continue
			}
			gm = m
		}
		t := e.H().Type()
		id := t.EncodeEntity()
		if id == "minecraft:armor_stand" {
			continue
		}
		var flags uint8
		if id == "minecraft:player" {
			flags = pushFlagPlayer
		}
		pos := e.Position()
		box := t.BBox(e).Translate(pos)
		cell := pushCell(pos)
		index := int32(len(s.spatial))

		var cellIdx int32
		if lastCellIdx >= 0 && cell == lastCell {
			cellIdx = lastCellIdx
			span := &s.cellSpans[cellIdx]
			s.spatial[span.tail].next = index
			span.tail = index
			span.count++
		} else {
			key := pushCellKey(cell)
			if cid, exists := s.lookupCell(key); exists {
				cellIdx = cid
				span := &s.cellSpans[cellIdx]
				s.spatial[span.tail].next = index
				span.tail = index
				span.count++
			} else {
				cellIdx = int32(len(s.cellSpans))
				s.insertCell(key, cellIdx)
				s.cellSpans = append(s.cellSpans, pushCellSpan{head: index, tail: index, count: 1})
			}
			lastCell, lastCellIdx = cell, cellIdx
		}

		s.spatial = append(s.spatial, pushSpatial{
			pos:     pos,
			box:     box,
			cell:    cell,
			cellIdx: cellIdx,
			next:    -1,
		})
		s.meta = append(s.meta, pushMeta{
			e:     e,
			l:     l,
			gm:    gm,
			flags: flags,
		})
	}
	if len(s.spatial) >= 64 && len(s.spatial) >= len(s.cellSpans)*16 {
		s.packCells()
	}
}

func (s *pushScratch) run(tx *world.Tx, maxCramming int) {
	if len(s.spatial) >= pushParallelThreshold {
		s.runParallel(tx, maxCramming)
		return
	}
	s.runSerial(tx, maxCramming)
}

func (s *pushScratch) runSerial(tx *world.Tx, maxCramming int) {
	s.actTx = tx
	s.actMaxCramming = maxCramming
	for i := range len(s.spatial) {
		m := &s.meta[i]
		if !s.stillPushable(m) {
			continue
		}
		others := s.appendOverlaps(i, s.others[:0])
		if len(others) == 0 {
			continue
		}
		if s.mutGen > 1 {
			others = s.filterPushable(others)
			if len(others) == 0 {
				continue
			}
		}
		s.others = others
		s.actOthers = others
		s.actIdx = int32(i)
		// Java pushes in the tick of the entity, LivingEntity.pushEntities:
		// a panic of it is the entity's.
		if !tx.ActOn(m.e, s.actFn) {
			s.mutGen++
		}
	}
}

func (s *pushScratch) computeOverlapsParallel() {
	n := len(s.spatial)
	if cap(s.spans) < n {
		s.spans = make([]overlapSpan, n)
	} else {
		s.spans = s.spans[:n]
	}
	workers := max(1, parallel.Workers())
	if len(s.workerOthers) < workers {
		grown := make([][]int32, workers)
		copy(grown, s.workerOthers)
		s.workerOthers = grown
	}
	for w := range workers {
		s.workerOthers[w] = s.workerOthers[w][:0]
	}
	parallel.ForWorkers(n, 16, s.overlapFn)
}

func (s *pushScratch) recordOverlaps(worker, i int) {
	buf := s.workerOthers[worker]
	start := len(buf)
	buf = s.appendOverlaps(i, buf)
	s.workerOthers[worker] = buf
	s.spans[i] = overlapSpan{
		worker: int32(worker),
		start:  int32(start),
		count:  int32(len(buf) - start),
	}
}

func (s *pushScratch) runParallel(tx *world.Tx, maxCramming int) {
	s.computeOverlapsParallel()
	s.actTx = tx
	s.actMaxCramming = maxCramming
	for i := range len(s.spatial) {
		sp := s.spans[i]
		if sp.count == 0 {
			continue
		}
		m := &s.meta[i]
		if !s.stillPushable(m) {
			continue
		}
		others := s.workerOthers[sp.worker][sp.start : sp.start+sp.count]
		if s.mutGen > 1 {
			others = s.filterPushable(others)
			if len(others) == 0 {
				continue
			}
		}
		s.actOthers = others
		s.actIdx = int32(i)
		if !tx.ActOn(m.e, s.actFn) {
			s.mutGen++
		}
	}
}

// pushEntities ports the end of LivingEntity.pushEntities for the entity at
// index i overlapping s.actOthers: cramming damage beyond maxCramming, then pushes.
func (s *pushScratch) pushEntities(tx *world.Tx, i int32, maxCramming int) {
	a := &s.meta[i]
	others := s.actOthers
	if maxCramming > 0 && len(others) > maxCramming-1 && randInt(randomOf(tx, a.e), 4) == 0 {
		count := 0
		for _, j := range others {
			other := &s.meta[j]
			s.ensureVehicleInfo(tx, other)
			if other.flags&pushFlagIsPassenger == 0 {
				count++
			}
		}
		if count > maxCramming-1 {
			// Cramming damage may kill entities, change game mode, move them,
			// or dismount riders, so invalidate cached pass state first.
			s.mutGen++
			a.l.Hurt(6, CrammingDamageSource{})
		}
	}
	s.applyPushImpulses(tx, i, others)
}
