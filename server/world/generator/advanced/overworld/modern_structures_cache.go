package overworld

import (
	"container/list"
	"sync"
)

// modernStructureStartCacheCap bounds the decoded structure start graphs kept
// by modernStructures. Evicting a start only drops its cached graph; mutable
// postProcess piece flags live independently in pieceStates.
const (
	modernStructureStartCacheCap    = 512
	modernStructureNegCacheCap      = 1024
	modernStructureStartCacheShards = 16
)

type modernStructureStartCacheShard struct {
	mu       sync.Mutex
	posCap   int
	negCap   int
	posCache map[modernStructureStartKey]*list.Element
	posOrder *list.List
	negCache map[modernStructureStartKey]*list.Element
	negOrder *list.List
	flights  map[modernStructureStartKey]*modernStructureStartFlight
}

type modernStructureStartKey struct {
	set string
	x   int32
	z   int32
}

type modernStructureStartCacheEntry struct {
	key    modernStructureStartKey
	result modernStructureStartResult
}

type modernStructureStartResult struct {
	start modernStructureStart
	valid bool
	err   error
}

type modernStructureStartFlight struct {
	done   chan struct{}
	result modernStructureStartResult
}

func (s *modernStructures) initStartCache() {
	posPerShard := max((modernStructureStartCacheCap+modernStructureStartCacheShards-1)/modernStructureStartCacheShards, 1)
	negPerShard := max((modernStructureNegCacheCap+modernStructureStartCacheShards-1)/modernStructureStartCacheShards, 1)
	for i := range s.startShards {
		s.startShards[i] = modernStructureStartCacheShard{
			posCap:   posPerShard,
			negCap:   negPerShard,
			posCache: make(map[modernStructureStartKey]*list.Element),
			posOrder: list.New(),
			negCache: make(map[modernStructureStartKey]*list.Element),
			negOrder: list.New(),
			flights:  make(map[modernStructureStartKey]*modernStructureStartFlight),
		}
	}
}

func (s *modernStructures) startShard(key modernStructureStartKey) *modernStructureStartCacheShard {
	h := uint32(key.x)*0x9e3779b1 ^ uint32(key.z)*0x85ebca77
	for i := 0; i < len(key.set); i++ {
		h = h*31 + uint32(key.set[i])
	}
	return &s.startShards[(h^(h>>15))%modernStructureStartCacheShards]
}

func (s *modernStructures) makeStart(set modernStructureSet, cx, cz int32) (modernStructureStart, bool) {
	key := modernStructureStartKey{set: set.name, x: cx, z: cz}
	sh := s.startShard(key)
	sh.mu.Lock()
	if elem, ok := sh.posCache[key]; ok {
		sh.posOrder.MoveToFront(elem)
		result := elem.Value.(*modernStructureStartCacheEntry).result
		sh.mu.Unlock()
		if result.err != nil {
			panic(result.err)
		}
		return result.start, result.valid
	}
	if elem, ok := sh.negCache[key]; ok {
		sh.negOrder.MoveToFront(elem)
		result := elem.Value.(*modernStructureStartCacheEntry).result
		sh.mu.Unlock()
		if result.err != nil {
			panic(result.err)
		}
		return result.start, result.valid
	}
	if flight, ok := sh.flights[key]; ok {
		sh.mu.Unlock()
		<-flight.done
		result := flight.result
		if result.err != nil {
			panic(result.err)
		}
		return result.start, result.valid
	}
	flight := &modernStructureStartFlight{done: make(chan struct{})}
	sh.flights[key] = flight
	sh.mu.Unlock()

	start, valid, err := s.buildStart(set, cx, cz)
	start.key = key
	start.mutablePieces = hasMutableStructurePieceState(start.pieces)
	result := modernStructureStartResult{start: start, valid: valid, err: err}
	sh.mu.Lock()
	sh.storeStartLocked(key, result)
	delete(sh.flights, key)
	flight.result = result
	close(flight.done)
	sh.mu.Unlock()
	if err != nil {
		panic(err)
	}
	return start, valid
}

func (sh *modernStructureStartCacheShard) storeStartLocked(key modernStructureStartKey, result modernStructureStartResult) {
	if result.valid && result.err == nil {
		if sh.posOrder == nil {
			sh.posOrder = list.New()
		}
		if sh.posCache == nil {
			sh.posCache = make(map[modernStructureStartKey]*list.Element)
		}
		if elem, ok := sh.posCache[key]; ok {
			elem.Value.(*modernStructureStartCacheEntry).result = result
			sh.posOrder.MoveToFront(elem)
			return
		}
		elem := sh.posOrder.PushFront(&modernStructureStartCacheEntry{key: key, result: result})
		sh.posCache[key] = elem
		limit := sh.posCap
		if limit <= 0 {
			limit = max((modernStructureStartCacheCap+modernStructureStartCacheShards-1)/modernStructureStartCacheShards, 1)
		}
		for sh.posOrder.Len() > limit {
			tail := sh.posOrder.Back()
			if tail == nil {
				break
			}
			sh.posOrder.Remove(tail)
			delete(sh.posCache, tail.Value.(*modernStructureStartCacheEntry).key)
		}
		return
	}
	if sh.negOrder == nil {
		sh.negOrder = list.New()
	}
	if sh.negCache == nil {
		sh.negCache = make(map[modernStructureStartKey]*list.Element)
	}
	if elem, ok := sh.negCache[key]; ok {
		elem.Value.(*modernStructureStartCacheEntry).result = result
		sh.negOrder.MoveToFront(elem)
		return
	}
	elem := sh.negOrder.PushFront(&modernStructureStartCacheEntry{key: key, result: result})
	sh.negCache[key] = elem
	limit := sh.negCap
	if limit <= 0 {
		limit = max((modernStructureNegCacheCap+modernStructureStartCacheShards-1)/modernStructureStartCacheShards, 1)
	}
	for sh.negOrder.Len() > limit {
		tail := sh.negOrder.Back()
		if tail == nil {
			break
		}
		sh.negOrder.Remove(tail)
		delete(sh.negCache, tail.Value.(*modernStructureStartCacheEntry).key)
	}
}

func (s *modernStructures) clearStartCache() {
	if s == nil {
		return
	}
	for i := range s.startShards {
		sh := &s.startShards[i]
		sh.mu.Lock()
		sh.posOrder = list.New()
		sh.posCache = make(map[modernStructureStartKey]*list.Element)
		sh.negOrder = list.New()
		sh.negCache = make(map[modernStructureStartKey]*list.Element)
		sh.mu.Unlock()
	}
}
