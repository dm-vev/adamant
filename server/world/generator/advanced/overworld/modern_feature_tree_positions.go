package overworld

import "sync"

type treePosNode struct {
	pos  featurePos
	next int32
}

type treePosArena struct {
	heads    []int32
	tails    []int32
	altHeads []int32
	altTails []int32
	nodes    []treePosNode
}

const (
	initialTreeBuckets   = 16
	maxPooledTreeNodes   = 16384
	maxPooledTreeBuckets = 8192
)

var treePosArenaPool = sync.Pool{
	New: func() any {
		return &treePosArena{
			heads: make([]int32, initialTreeBuckets),
			tails: make([]int32, initialTreeBuckets),
			nodes: make([]treePosNode, 0, 32),
		}
	},
}

// treePositionSet preserves Java HashSet<BlockPos> bucket iteration for the
// updateLeaves work queues; each source pop recreates an iterator at bucket 0.
type treePositionSet struct {
	arena     *treePosArena
	bucketLen int
	size      int
	threshold int
	minBucket int
}

func treePositionHash(pos featurePos) uint32 {
	hash := uint32(pos.y) + uint32(pos.z)*31
	hash = hash*31 + uint32(pos.x)
	return hash ^ hash>>16
}

func (s *treePositionSet) initArena() {
	a := treePosArenaPool.Get().(*treePosArena)
	a.reset()
	*s = treePositionSet{
		arena:     a,
		bucketLen: initialTreeBuckets,
		threshold: initialTreeBuckets * 3 / 4,
		minBucket: initialTreeBuckets,
	}
}

// Each tree starts at the Java initial capacity, regardless of the last
// tree's size. resize overwrites the alternate buckets before reading them.
func (a *treePosArena) reset() {
	if cap(a.heads) < initialTreeBuckets {
		a.heads = make([]int32, initialTreeBuckets)
		a.tails = make([]int32, initialTreeBuckets)
	} else {
		a.heads = a.heads[:initialTreeBuckets]
		a.tails = a.tails[:initialTreeBuckets]
	}
	for i := range initialTreeBuckets {
		a.heads[i], a.tails[i] = -1, -1
	}
	a.nodes = a.nodes[:0]
}

func (a *treePosArena) reusable() bool {
	return cap(a.nodes) <= maxPooledTreeNodes &&
		max(cap(a.heads), cap(a.tails), cap(a.altHeads), cap(a.altTails)) <= maxPooledTreeBuckets
}

func (s *treePositionSet) release() {
	a := s.arena
	if a == nil {
		return
	}
	*s = treePositionSet{}
	if a.reusable() {
		treePosArenaPool.Put(a)
	}
}

func (s *treePositionSet) add(pos featurePos) bool {
	if s.arena == nil {
		s.initArena()
	}
	a := s.arena
	index := int(treePositionHash(pos) & uint32(s.bucketLen-1))
	for cur := a.heads[index]; cur != -1; cur = a.nodes[cur].next {
		if a.nodes[cur].pos == pos {
			return false
		}
	}
	nodeIdx := int32(len(a.nodes))
	a.nodes = append(a.nodes, treePosNode{pos: pos, next: -1})
	if a.heads[index] == -1 {
		a.heads[index] = nodeIdx
	} else {
		a.nodes[a.tails[index]].next = nodeIdx
	}
	a.tails[index] = nodeIdx
	if index < s.minBucket {
		s.minBucket = index
	}
	s.size++
	if s.size > s.threshold {
		s.resize()
	}
	return true
}

func (s *treePositionSet) popFirst() (featurePos, bool) {
	if s.size == 0 {
		return featurePos{}, false
	}
	a := s.arena
	heads := a.heads[:s.bucketLen]
	for s.minBucket < s.bucketLen && heads[s.minBucket] == -1 {
		s.minBucket++
	}
	if s.minBucket >= s.bucketLen {
		return featurePos{}, false
	}
	nodeIdx := heads[s.minBucket]
	next := a.nodes[nodeIdx].next
	heads[s.minBucket] = next
	if next == -1 {
		a.tails[s.minBucket] = -1
	}
	s.size--
	return a.nodes[nodeIdx].pos, true
}

func (s *treePositionSet) resize() {
	a := s.arena
	oldLen := s.bucketLen
	newLen := oldLen * 2
	if cap(a.altHeads) < newLen {
		a.altHeads = make([]int32, newLen)
		a.altTails = make([]int32, newLen)
	} else {
		a.altHeads = a.altHeads[:newLen]
		a.altTails = a.altTails[:newLen]
	}
	for i := range newLen {
		a.altHeads[i] = -1
		a.altTails[i] = -1
	}
	mask := uint32(newLen - 1)
	oldHeads := a.heads[:oldLen]
	nodes := a.nodes
	for b := range oldLen {
		for cur := oldHeads[b]; cur != -1; {
			next := nodes[cur].next
			nodes[cur].next = -1
			idx := int(treePositionHash(nodes[cur].pos) & mask)
			if a.altHeads[idx] == -1 {
				a.altHeads[idx] = cur
			} else {
				nodes[a.altTails[idx]].next = cur
			}
			a.altTails[idx] = cur
			cur = next
		}
	}
	a.heads, a.altHeads = a.altHeads, a.heads
	a.tails, a.altTails = a.altTails, a.tails
	s.bucketLen = newLen
	s.threshold = newLen - newLen/4
	s.minBucket = 0
}

func (s *treePositionSet) appendOrdered(dst []featurePos) []featurePos {
	if s.size == 0 {
		return dst
	}
	a := s.arena
	heads := a.heads[:s.bucketLen]
	nodes := a.nodes
	for b := range s.bucketLen {
		for cur := heads[b]; cur != -1; cur = nodes[cur].next {
			dst = append(dst, nodes[cur].pos)
		}
	}
	return dst
}

func releaseTreePositionSets(sets *[7]treePositionSet) {
	for i := range sets {
		sets[i].release()
	}
}
