package entity

import (
	"sync"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
)

// pathNodeKey packs the position of a node.
func pathNodeKey(x, y, z int) int64 {
	return int64(x&0x3ffffff)<<38 | int64(z&0x3ffffff)<<12 | int64(y&0xfff)
}

// pathNodeHash mixes a packed node key for open-addressed table indexing.
func pathNodeHash(key int64) uint64 {
	h := uint64(key) * 0x9e3779b97f4a7c15
	return h ^ (h >> 32)
}

// pathNodeSlabSize is the number of pathNodeData slots per slab in pathNodeArena.
const pathNodeSlabSize = 64

// pathNodeArena allocates pathNodeData values from reusable slabs so node
// pointers remain stable for the duration of a search without per-node heap
// allocations.
type pathNodeArena struct {
	slabs   []*[pathNodeSlabSize]pathNodeData
	slabIdx int
	slotIdx int
}

func (a *pathNodeArena) reset() {
	a.slabIdx, a.slotIdx = 0, 0
}

func (a *pathNodeArena) alloc(x, y, z int) *pathNodeData {
	if a.slotIdx == pathNodeSlabSize {
		a.slabIdx++
		a.slotIdx = 0
	}
	if a.slabIdx >= len(a.slabs) {
		a.slabs = append(a.slabs, new([pathNodeSlabSize]pathNodeData))
	}
	n := &a.slabs[a.slabIdx][a.slotIdx]
	a.slotIdx++
	*n = pathNodeData{x: x, y: y, z: z, heapIdx: -1}
	return n
}

// pathNodeTable is a generation-stamped open-addressed table mapping packed
// node keys to arena-allocated pathNodeData pointers. Resetting between
// searches is O(1).
type pathNodeTable struct {
	entries []pathNodeTableEntry
	mask    uint64
	count   int
	gen     uint32
}

type pathNodeTableEntry struct {
	key  int64
	node *pathNodeData
	gen  uint32
}

func (t *pathNodeTable) reset() {
	if len(t.entries) == 0 {
		t.entries = make([]pathNodeTableEntry, 256)
		t.mask = 255
	}
	t.count = 0
	t.gen++
	if t.gen == 0 {
		clear(t.entries)
		t.gen = 1
	}
}

func (t *pathNodeTable) grow() {
	old := t.entries
	newCap := len(old) * 2
	t.entries = make([]pathNodeTableEntry, newCap)
	t.mask = uint64(newCap - 1)
	gen := t.gen
	for i := range old {
		if old[i].gen != gen {
			continue
		}
		idx := pathNodeHash(old[i].key) & t.mask
		for t.entries[idx].gen == gen {
			idx = (idx + 1) & t.mask
		}
		t.entries[idx] = old[i]
	}
}

func (t *pathNodeTable) get(key int64) *pathNodeData {
	idx := pathNodeHash(key) & t.mask
	gen := t.gen
	for {
		e := &t.entries[idx]
		if e.gen != gen {
			return nil
		}
		if e.key == key {
			return e.node
		}
		idx = (idx + 1) & t.mask
	}
}

func (t *pathNodeTable) getOrAlloc(x, y, z int, arena *pathNodeArena) *pathNodeData {
	if (t.count+1)*2 >= len(t.entries) {
		t.grow()
	}
	key := pathNodeKey(x, y, z)
	idx := pathNodeHash(key) & t.mask
	gen := t.gen
	for {
		e := &t.entries[idx]
		if e.gen != gen {
			n := arena.alloc(x, y, z)
			e.key, e.node, e.gen = key, n, gen
			t.count++
			return n
		}
		if e.key == key {
			return e.node
		}
		idx = (idx + 1) & t.mask
	}
}

// pathTypeTable is a generation-stamped open-addressed table caching PathType
// values by packed position key for one search.
type pathTypeTable struct {
	entries []pathTypeTableEntry
	mask    uint64
	count   int
	gen     uint32
}

type pathTypeTableEntry struct {
	key int64
	gen uint32
	typ PathType
}

func (t *pathTypeTable) reset() {
	if len(t.entries) == 0 {
		t.entries = make([]pathTypeTableEntry, 512)
		t.mask = 511
	}
	t.count = 0
	t.gen++
	if t.gen == 0 {
		clear(t.entries)
		t.gen = 1
	}
}

func (t *pathTypeTable) grow() {
	old := t.entries
	newCap := len(old) * 2
	t.entries = make([]pathTypeTableEntry, newCap)
	t.mask = uint64(newCap - 1)
	gen := t.gen
	for i := range old {
		if old[i].gen != gen {
			continue
		}
		idx := pathNodeHash(old[i].key) & t.mask
		for t.entries[idx].gen == gen {
			idx = (idx + 1) & t.mask
		}
		t.entries[idx] = old[i]
	}
}

func (t *pathTypeTable) get(key int64) (PathType, bool) {
	idx := pathNodeHash(key) & t.mask
	gen := t.gen
	for {
		e := &t.entries[idx]
		if e.gen != gen {
			return 0, false
		}
		if e.key == key {
			return e.typ, true
		}
		idx = (idx + 1) & t.mask
	}
}

func (t *pathTypeTable) put(key int64, typ PathType) {
	if (t.count+1)*2 >= len(t.entries) {
		t.grow()
	}
	idx := pathNodeHash(key) & t.mask
	gen := t.gen
	for {
		e := &t.entries[idx]
		if e.gen != gen {
			e.key, e.typ, e.gen = key, typ, gen
			t.count++
			return
		}
		if e.key == key {
			e.typ = typ
			return
		}
		idx = (idx + 1) & t.mask
	}
}

// pathFloorTable is a generation-stamped open-addressed table caching
// floorLevel results for one walk search.
type pathFloorTable struct {
	entries []pathFloorTableEntry
	mask    uint64
	count   int
	gen     uint32
}

type pathFloorTableEntry struct {
	key   int64
	floor float64
	gen   uint32
}

func (t *pathFloorTable) reset() {
	if len(t.entries) == 0 {
		t.entries = make([]pathFloorTableEntry, 256)
		t.mask = 255
	}
	t.count = 0
	t.gen++
	if t.gen == 0 {
		clear(t.entries)
		t.gen = 1
	}
}

func (t *pathFloorTable) grow() {
	old := t.entries
	newCap := len(old) * 2
	t.entries = make([]pathFloorTableEntry, newCap)
	t.mask = uint64(newCap - 1)
	gen := t.gen
	for i := range old {
		if old[i].gen != gen {
			continue
		}
		idx := pathNodeHash(old[i].key) & t.mask
		for t.entries[idx].gen == gen {
			idx = (idx + 1) & t.mask
		}
		t.entries[idx] = old[i]
	}
}

func (t *pathFloorTable) get(key int64) (float64, bool) {
	idx := pathNodeHash(key) & t.mask
	gen := t.gen
	for {
		e := &t.entries[idx]
		if e.gen != gen {
			return 0, false
		}
		if e.key == key {
			return e.floor, true
		}
		idx = (idx + 1) & t.mask
	}
}

func (t *pathFloorTable) put(key int64, floor float64) {
	if (t.count+1)*2 >= len(t.entries) {
		t.grow()
	}
	idx := pathNodeHash(key) & t.mask
	gen := t.gen
	for {
		e := &t.entries[idx]
		if e.gen != gen {
			e.key, e.floor, e.gen = key, floor, gen
			t.count++
			return
		}
		if e.key == key {
			e.floor = floor
			return
		}
		idx = (idx + 1) & t.mask
	}
}

// pathSearchScratch holds all reusable working memory for a single A* search,
// kept per world-owner / prefetch-worker goroutine via pathWorldLocal.
type pathSearchScratch struct {
	inUse    bool
	fromPool bool

	open       pathHeapQueue
	arena      pathNodeArena
	nodes      pathNodeTable
	types      pathTypeTable
	blockTypes pathTypeTable
	floors     pathFloorTable
	collisions map[cube.BBox]bool

	neighbours [32]*pathNodeData
	malus      [pathTypeCount]float64
	reader     pathStateReader
}

type livingEntityDist struct {
	h    *world.EntityHandle
	dist float64
}

// pathWorldLocal bundles per-goroutine pathfinding caches stored in Tx.Local
// and ReadView.Local so both the world owner and each parallel prefetch worker
// get lock-free, L1-warm reuse.
type pathWorldLocal struct {
	typeCache   pathTypeCache
	scratch     pathSearchScratch
	livingFound []livingEntityDist
}

type pathWorldLocalKey struct{}

func newPathWorldLocal() any { return &pathWorldLocal{} }

var pathSearchScratchPool = sync.Pool{
	New: func() any { return &pathSearchScratch{} },
}

func worldLocalFor(pw pathWorld) *pathWorldLocal {
	switch w := pw.(type) {
	case *world.Tx:
		return w.Local(pathWorldLocalKey{}, newPathWorldLocal).(*pathWorldLocal)
	case *world.ReadView:
		return w.Local(pathWorldLocalKey{}, newPathWorldLocal).(*pathWorldLocal)
	default:
		return nil
	}
}

func acquirePathScratch(pw pathWorld) (*pathSearchScratch, *pathTypeCache) {
	if local := worldLocalFor(pw); local != nil {
		if !local.scratch.inUse {
			local.scratch.inUse = true
			return &local.scratch, &local.typeCache
		}
		s := pathSearchScratchPool.Get().(*pathSearchScratch)
		s.inUse, s.fromPool = true, true
		return s, &local.typeCache
	}
	s := pathSearchScratchPool.Get().(*pathSearchScratch)
	s.inUse, s.fromPool = true, true
	return s, nil
}

func releasePathScratch(s *pathSearchScratch) {
	s.open.reset()
	s.arena.reset()
	clear(s.neighbours[:])
	if len(s.collisions) > 0 {
		clear(s.collisions)
	}
	s.reader.pw, s.reader.tx, s.reader.rv, s.reader.cache = nil, nil, nil, nil
	s.reader.tracking = false
	s.inUse = false
	if s.fromPool {
		s.fromPool = false
		pathSearchScratchPool.Put(s)
	}
}
