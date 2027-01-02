package chunk

import (
	"math/bits"
	"sync"
)

// lightQueue is a FIFO ring buffer used during light propagation.
type lightQueue struct {
	nodes []lightNode
	head  int
	tail  int
	size  int
}

const (
	// initialLightQueueCapacity is the starting size for standalone light propagation queues.
	initialLightQueueCapacity = 1024
	minPooledLightShift       = 6  // 64 entries
	maxPooledLightShift       = 17 // 131072 entries
	maxRetainedBucketCapacity = 8192
	maxRetainedQueueCapacity  = 16384
)

// lightNodeBuf wraps a pooled backing slice so sync.Pool.Put does not allocate a slice header box.
type lightNodeBuf struct {
	nodes []lightNode
}

var (
	lightNodeBufPool = sync.Pool{New: func() any { return &lightNodeBuf{} }}
	lightNodePools   [maxPooledLightShift - minPooledLightShift + 1]sync.Pool
)

// borrowLightNodes returns a power-of-two sized backing slice of at least capacity nodes from the pool when possible.
func borrowLightNodes(capacity int) []lightNode {
	n := 1 << minPooledLightShift
	for n < capacity {
		n <<= 1
	}
	shift := bits.TrailingZeros(uint(n))
	if shift <= maxPooledLightShift {
		if v := lightNodePools[shift-minPooledLightShift].Get(); v != nil {
			h := v.(*lightNodeBuf)
			nodes := h.nodes
			h.nodes = nil
			lightNodeBufPool.Put(h)
			return nodes
		}
	}
	return make([]lightNode, n)
}

// returnLightNodes returns an owned power-of-two backing slice to the size-classed pool.
func returnLightNodes(nodes []lightNode) {
	n := len(nodes)
	if n == 0 || n&(n-1) != 0 {
		return
	}
	shift := bits.TrailingZeros(uint(n))
	if shift < minPooledLightShift || shift > maxPooledLightShift {
		return
	}
	h := lightNodeBufPool.Get().(*lightNodeBuf)
	h.nodes = nodes
	lightNodePools[shift-minPooledLightShift].Put(h)
}

// newLightQueue creates an empty queue sized to the next power of two >= capacity.
func newLightQueue(capacity int) *lightQueue {
	return &lightQueue{nodes: borrowLightNodes(capacity)}
}

// push appends a node to the tail, growing storage if full.
func (q *lightQueue) push(n lightNode) {
	if q.size == len(q.nodes) {
		q.grow()
	}
	q.nodes[q.tail] = n
	q.tail = (q.tail + 1) & (len(q.nodes) - 1)
	q.size++
}

// pop removes and returns the oldest queued node.
func (q *lightQueue) pop() (lightNode, bool) {
	if q.size == 0 {
		return lightNode{}, false
	}
	n := q.nodes[q.head]
	q.head = (q.head + 1) & (len(q.nodes) - 1)
	q.size--
	return n, true
}

// empty returns true when no nodes are queued.
func (q *lightQueue) empty() bool {
	return q.size == 0
}

// grow expands the ring buffer and reorders elements to start at index 0.
func (q *lightQueue) grow() {
	old := q.nodes
	nodes := borrowLightNodes(max(len(old)<<1, 1<<minPooledLightShift))
	if q.size > 0 {
		if q.head < q.tail {
			copy(nodes, old[q.head:q.tail])
		} else {
			n := copy(nodes, old[q.head:])
			copy(nodes[n:], old[:q.tail])
		}
	}
	q.head = 0
	q.tail = q.size
	q.nodes = nodes
	returnLightNodes(old)
}

// levelQueue holds light nodes by level and hands out the brightest first,
// as LightEngine's LeveledPriorityQueue does, so that a block is lit by the
// brightest light reaching it before that light spreads on, rather than lit
// again and again by brighter light arriving later.
type levelQueue struct {
	buckets [16]*lightQueue
	top     int
	size    int
}

// newLevelQueue creates an empty levelQueue.
func newLevelQueue() *levelQueue {
	q := &levelQueue{}
	for i := range q.buckets {
		q.buckets[i] = newLightQueue(64)
	}
	return q
}

func putLightQueue(q *lightQueue) {
	q.head, q.tail, q.size = 0, 0, 0
	if len(q.nodes) > maxRetainedQueueCapacity {
		returnLightNodes(q.nodes)
		q.nodes = borrowLightNodes(initialLightQueueCapacity)
	}
	relightQueues.Put(q)
}

func putLevelQueue(q *levelQueue) {
	q.top = 0
	q.size = 0
	for _, b := range q.buckets {
		b.head, b.tail, b.size = 0, 0, 0
		if len(b.nodes) > maxRetainedBucketCapacity {
			returnLightNodes(b.nodes)
			b.nodes = borrowLightNodes(64)
		}
	}
	relightLevelQueues.Put(q)
}

// push adds a node to the bucket of its level.
func (q *levelQueue) push(n lightNode) {
	q.buckets[n.level&15].push(n)
	q.top = max(q.top, int(n.level&15))
	q.size++
}

// pop removes a node of the highest level queued.
func (q *levelQueue) pop() (lightNode, bool) {
	for q.size > 0 {
		if n, ok := q.buckets[q.top].pop(); ok {
			q.size--
			return n, true
		}
		q.top--
	}
	return lightNode{}, false
}

// empty returns true when no nodes are queued.
func (q *levelQueue) empty() bool {
	return q.size == 0
}

// relightQueues holds the queues relight empties, so that relighting after
// every block change does not allocate them anew.
var relightQueues = sync.Pool{New: func() any { return newLightQueue(initialLightQueueCapacity) }}

// relightLevelQueues holds the level queues relight empties.
var relightLevelQueues = sync.Pool{New: func() any { return newLevelQueue() }}
