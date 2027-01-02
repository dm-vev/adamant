package chunk

import (
	"bytes"
	"math"
	"math/bits"
	"sync"

	"github.com/dm-vev/adamant/server/block/cube"
)

// lightArea represents a square area of N*N chunks. It is used for light calculation specifically.
type lightArea struct {
	br           BlockRegistry
	lr           LightRegistry
	dry          []LightProperties
	airRID       uint32
	air          LightProperties
	baseX, baseZ int
	c            []*Chunk
	w            int
	r            cube.Range
	// changed has bit i set once propagation changed light in c[i].
	changed uint16
	// touchedSub has bit s set once propagation or relight modified light in c[i].sub[s].
	touchedSub [16]uint32
	touchedAll bool
}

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

// LightArea creates a lightArea with the lower corner of the lightArea at baseX and baseZ. The length of the Chunk
// slice must be a square of a number, so 1, 4, 9 etc.
func LightArea(c []*Chunk, baseX, baseZ int) *lightArea {
	w := int(math.Sqrt(float64(len(c))))
	if len(c) == 0 || len(c) != w*w {
		panic("area must have a square chunk area")
	}
	a := &lightArea{
		br:    c[0].br,
		c:     c,
		w:     w,
		baseX: baseX << 4,
		baseZ: baseZ << 4,
		r:     c[0].r,
	}
	a.lr, _ = a.br.(LightRegistry)
	if a.lr != nil {
		a.dry = a.lr.DryLightProperties()
	}
	a.airRID = a.br.AirRuntimeID()
	a.air = a.cell(0, a.airRID, a.airRID)
	return a
}

// Fill executes the light 'filling' stage, where the lightArea is filled with light coming only from the
// individual chunks within the lightArea itself, without light crossing chunk borders.
func (a *lightArea) Fill() {
	a.initialiseLightSlices()
	queue := relightLevelQueues.Get().(*levelQueue)
	defer putLevelQueue(queue)
	a.insertBlockLightNodes(queue)
	a.insertSkyLightNodes(queue)

	for !queue.empty() {
		a.propagate(queue)
	}
	for _, c := range a.c {
		shareUniformLight(c)
	}
}

// Spread executes the light 'spreading' stage, where the lightArea has light spread from every Chunk into the
// neighbouring chunks. The neighbouring chunks must have passed the light 'filling' stage before this
// function is called for an lightArea that includes them. Spread returns the chunks whose light it changed as a
// mask: bit i is set if it changed the light of the chunk at index i of those the lightArea was made of.
func (a *lightArea) Spread() uint16 {
	a.changed = 0
	a.touchedAll = false
	clear(a.touchedSub[:])
	queue := relightLevelQueues.Get().(*levelQueue)
	defer putLevelQueue(queue)
	a.insertLightSpreadingNodes(queue, BlockLight)
	a.insertLightSpreadingNodes(queue, SkyLight)

	for !queue.empty() {
		a.propagate(queue)
	}
	a.shareTouchedLight(true, true)
	return a.changed
}

// markTouched records that chunk cIdx and its sub-chunk subIdx had light modified.
func (a *lightArea) markTouched(cIdx, subIdx int) {
	if uint(cIdx) < 16 {
		a.changed |= 1 << uint(cIdx)
		if uint(subIdx) < 32 {
			a.touchedSub[cIdx] |= 1 << uint(subIdx)
			return
		}
	}
	a.touchedAll = true
}

// shareTouchedLight deduplicates uniform light slices only on sub-chunks modified during this operation.
func (a *lightArea) shareTouchedLight(sky, block bool) {
	if a.touchedAll {
		for _, c := range a.c {
			for _, sub := range c.sub {
				if sky {
					sub.skyLight = sharedLight(sub.skyLight, true)
				}
				if block {
					sub.blockLight = sharedLight(sub.blockLight, true)
				}
			}
		}
		return
	}
	changed := a.changed
	for changed != 0 {
		i := bits.TrailingZeros16(changed)
		changed &= changed - 1
		if i >= len(a.c) {
			break
		}
		c := a.c[i]
		mask := a.touchedSub[i]
		for mask != 0 {
			s := bits.TrailingZeros32(mask)
			mask &= mask - 1
			if s >= len(c.sub) {
				break
			}
			sub := c.sub[s]
			if sky {
				sub.skyLight = sharedLight(sub.skyLight, true)
			}
			if block {
				sub.blockLight = sharedLight(sub.blockLight, true)
			}
		}
	}
}

var lightSlicePool = sync.Pool{New: func() any { return new([2048]uint8) }}

func borrowLightSliceZero() []uint8 {
	buf := lightSlicePool.Get().(*[2048]uint8)
	clear(buf[:])
	return buf[:]
}

func borrowLightSliceFull() []uint8 {
	buf := lightSlicePool.Get().(*[2048]uint8)
	copy(buf[:], fullLight)
	return buf[:]
}

func returnLightSlice(l []uint8) {
	if len(l) != 2048 || cap(l) != 2048 {
		return
	}
	p := &l[0]
	if p == noLightPtr || p == fullLightPtr {
		return
	}
	lightSlicePool.Put((*[2048]uint8)(l))
}

// shareUniformLight makes the sub chunks of c whose light is the same in
// every block, none or full light, use the light slices all such sub
// chunks share. The light stays the same, but spreading then skips the
// edges between sub chunks sharing a slice, along which nothing can spread.
func shareUniformLight(c *Chunk) {
	for _, sub := range c.sub {
		sub.skyLight = sharedLight(sub.skyLight, true)
		sub.blockLight = sharedLight(sub.blockLight, true)
	}
}

// sharedLight returns the shared slice holding the same light as l, if
// there is one, or l.
func sharedLight(l []uint8, full bool) []uint8 {
	if len(l) != len(noLight) {
		return l
	}
	switch &l[0] {
	case noLightPtr, fullLightPtr:
		return l
	}
	if bytes.Equal(l, noLight) {
		returnLightSlice(l)
		return noLight
	}
	if full && bytes.Equal(l, fullLight) {
		returnLightSlice(l)
		return fullLight
	}
	return l
}

// light returns the light at a cube.Pos with the light type l.
func (a *lightArea) light(pos cube.Pos, l light) uint8 {
	return l.light(a.sub(pos), uint8(pos[0]&0xf), uint8(pos[1]&0xf), uint8(pos[2]&0xf))
}

// light sets the light at a cube.Pos with the light type l.
func (a *lightArea) setLight(pos cube.Pos, l light, v uint8) {
	l.setLight(a.sub(pos), uint8(pos[0]&0xf), uint8(pos[1]&0xf), uint8(pos[2]&0xf), v)
}

// props returns the light properties of the blocks at pos.
func (a *lightArea) props(pos cube.Pos) LightProperties {
	return a.propsFromSub(a.sub(pos), uint8(pos[0]&0xf), uint8(pos[1]&0xf), uint8(pos[2]&0xf))
}

func (a *lightArea) propsFromSub(sub *SubChunk, x, y, z uint8) LightProperties {
	switch len(sub.storages) {
	case 0:
		return a.air
	case 1:
		return a.cell(0, sub.storages[0].At(x, y, z), a.airRID)
	default:
		return a.cell(0, sub.storages[0].At(x, y, z), sub.storages[1].At(x, y, z))
	}
}

// cell returns the light properties of a cell with the blocks passed, from
// the LightRegistry if the registry is one, or else from the light values of
// the blocks.
func (a *lightArea) cell(state, fg, bg uint32) LightProperties {
	if state == 0 && bg == a.airRID && fg < uint32(len(a.dry)) {
		return a.dry[fg]
	}
	if a.lr != nil {
		return a.lr.LightProperties(state, fg, bg)
	}
	return LightProperties{
		Emission:  max(a.br.LightBlock(fg), a.br.LightBlock(bg)),
		Dampening: max(a.br.FilteringBlock(fg), a.br.FilteringBlock(bg)),
	}
}

var (
	fullLight    = bytes.Repeat([]byte{0xff}, 2048)
	fullLightPtr = &fullLight[0]
	noLight      = make([]uint8, 2048)
	noLightPtr   = &noLight[0]
)

// initialiseLightSlices initialises all light slices in the sub chunks of all chunks either with full light if there is
// no sub chunk with any blocks above it, or with empty light if there is. The sub chunks with empty light are then
// ready to be properly calculated.
func (a *lightArea) initialiseLightSlices() {
	for _, c := range a.c {
		index := len(c.sub) - 1
		for index >= 0 {
			sub := c.sub[index]
			if !sub.Empty() {
				// We've hit the topmost empty SubChunk.
				break
			}
			sub.skyLight = fullLight
			sub.blockLight = noLight
			index--
		}
		for index >= 0 {
			// Fill up the rest of the sub chunks with empty light. We will do light calculation for these sub chunks
			// later on.
			c.sub[index].skyLight = noLight
			c.sub[index].blockLight = noLight
			index--
		}
	}
}

// sub returns the SubChunk corresponding to a cube.Pos.
func (a *lightArea) sub(pos cube.Pos) *SubChunk {
	return a.chunk(pos).SubChunk(int16(pos[1]))
}

// chunk returns the Chunk corresponding to a cube.Pos.
func (a *lightArea) chunk(pos cube.Pos) *Chunk {
	x, z := pos[0]-a.baseX, pos[2]-a.baseZ
	return a.c[a.chunkIndex(x>>4, z>>4)]
}

// chunkIndex finds the index in the chunk slice of an lightArea for a Chunk at a specific x and z.
func (a *lightArea) chunkIndex(x, z int) int {
	return x + (z * a.w)
}

type skyHeightEntry struct {
	x, z, h int
}

type skyHeightCache struct {
	small [8]skyHeightEntry
	n     int
	big   map[[2]int]int
}

func (c *skyHeightCache) get(a *lightArea, x, z int) (int, bool) {
	if c.big != nil {
		key := [2]int{x, z}
		if h, ok := c.big[key]; ok {
			return h, true
		}
		h := a.columnSkyHeight(x, z)
		c.big[key] = h
		return h, false
	}
	for i := 0; i < c.n; i++ {
		if c.small[i].x == x && c.small[i].z == z {
			return c.small[i].h, true
		}
	}
	h := a.columnSkyHeight(x, z)
	if c.n < len(c.small) {
		c.small[c.n] = skyHeightEntry{x: x, z: z, h: h}
		c.n++
		return h, false
	}
	c.big = make(map[[2]int]int, 16)
	for i := 0; i < c.n; i++ {
		c.big[[2]int{c.small[i].x, c.small[i].z}] = c.small[i].h
	}
	c.big[[2]int{x, z}] = h
	return h, false
}

func (a *lightArea) columnSkyHeight(x, z int) int {
	c := a.chunk(cube.Pos{x, 0, z})
	highestY := c.Range().Min()
	for index := len(c.sub) - 1; index >= 0; index-- {
		if !c.sub[index].Empty() {
			highestY = int(c.SubY(int16(index))) + 15
			break
		}
	}
	return a.skySourceInChunk(c, byte(x&15), byte(z&15), highestY)
}

// Relight updates the light of the lightArea after the blocks at the
// positions passed changed in the light they emit or filter. Light that no
// longer reaches is removed and light is spread to where it now reaches, so
// that the result is the light Fill and Spread would compute. The positions
// must lie in the centre chunk of the lightArea.
func (a *lightArea) Relight(changed []cube.Pos) {
	a.RelightOptions(changed, true, true)
}

// RelightOptions updates block and/or sky light for the changed positions.
// Callers that know only block emission changed may pass relightSky=false to
// skip skylight recalculation completely.
func (a *lightArea) RelightOptions(changed []cube.Pos, relightBlock, relightSky bool) {
	if len(changed) == 0 || (!relightBlock && !relightSky) {
		return
	}
	a.changed = 0
	a.touchedAll = false
	clear(a.touchedSub[:])

	// A block changed many times since the light was last brought up to
	// date is relit once.
	var uniqSmall [8]cube.Pos
	if len(changed) > 1 {
		if len(changed) <= len(uniqSmall) {
			n := 0
			for _, pos := range changed {
				dup := false
				for i := 0; i < n; i++ {
					if uniqSmall[i] == pos {
						dup = true
						break
					}
				}
				if !dup {
					uniqSmall[n] = pos
					n++
				}
			}
			changed = uniqSmall[:n]
		} else {
			seen := make(map[cube.Pos]struct{}, len(changed))
			unique := make([]cube.Pos, 0, len(changed))
			for _, pos := range changed {
				if _, ok := seen[pos]; !ok {
					seen[pos] = struct{}{}
					unique = append(unique, pos)
				}
			}
			changed = unique
		}
	}

	if relightBlock {
		a.relightBlock(changed)
	}
	if relightSky {
		var heights skyHeightCache
		skyBuf := relightPosPool.Get().(*[]cube.Pos)
		skyChanged := (*skyBuf)[:0]
		skyChanged = append(skyChanged, changed...)
		minY, maxY := a.r.Min(), a.r.Max()
		areaSpan := a.w << 4
		for _, pos := range changed {
			if pos[1] < minY || pos[1] > maxY || pos[0] < a.baseX || pos[0] >= a.baseX+areaSpan || pos[2] < a.baseZ || pos[2] >= a.baseZ+areaSpan {
				continue
			}
			c := a.chunk(pos)
			if c == nil {
				continue
			}
			h, alreadyScanned := heights.get(a, pos[0], pos[2])
			if alreadyScanned {
				continue
			}
			lx, lz := byte(pos[0]&15), byte(pos[2]&15)
			for y := max(h, minY); y <= maxY; y++ {
				if c.sub[(y-minY)>>4].SkyLight(lx, byte(y&15), lz) >= 15 {
					break
				}
				skyChanged = append(skyChanged, cube.Pos{pos[0], y, pos[2]})
			}
			for y := min(h, maxY+1) - 1; y >= minY; y-- {
				if c.sub[(y-minY)>>4].SkyLight(lx, byte(y&15), lz) != 15 {
					break
				}
				skyChanged = append(skyChanged, cube.Pos{pos[0], y, pos[2]})
			}
		}
		a.relightSky(skyChanged, &heights)
		if cap(skyChanged) <= 4096 {
			*skyBuf = skyChanged[:0]
			relightPosPool.Put(skyBuf)
		}
	}
	a.shareTouchedLight(relightSky, relightBlock)
}

func (a *lightArea) relightBlock(changed []cube.Pos) {
	removal, refill, spread := relightQueues.Get().(*lightQueue), relightQueues.Get().(*lightQueue), relightLevelQueues.Get().(*levelQueue)
	defer putLightQueue(removal)
	defer putLightQueue(refill)
	defer putLevelQueue(spread)

	minY, maxY := a.r.Min(), a.r.Max()
	ySpan := uint(maxY - minY)
	baseX, baseZ := a.baseX, a.baseZ
	areaSpan := uint(a.w << 4)
	w := a.w
	chunks := a.c

	for _, pos := range changed {
		if uint(pos[1]-minY) > ySpan || uint(pos[0]-baseX) >= areaSpan || uint(pos[2]-baseZ) >= areaSpan {
			continue
		}
		cIdx := ((pos[0] - baseX) >> 4) + ((pos[2]-baseZ)>>4)*w
		subIdx := (pos[1] - minY) >> 4
		sub := chunks[cIdx].sub[subIdx]
		lx, ly, lz := byte(pos[0]&0xf), byte(pos[1]&0xf), byte(pos[2]&0xf)
		old := sub.BlockLight(lx, ly, lz)
		removal.push(lightNode{x: int32(pos[0]), y: int32(pos[1]), z: int32(pos[2]), level: old})
		if old != 0 {
			sub.SetBlockLight(lx, ly, lz, 0)
			a.markTouched(cIdx, subIdx)
		}
	}
	for !removal.empty() {
		n, _ := removal.pop()
		nx0, ny0, nz0 := int(n.x), int(n.y), int(n.z)
		cIdx0 := ((nx0 - baseX) >> 4) + ((nz0-baseZ)>>4)*w
		subIdx0 := (ny0 - minY) >> 4
		centerSub := chunks[cIdx0].sub[subIdx0]
		lx0, ly0, lz0 := nx0&0xf, ny0&0xf, nz0&0xf
		if len(centerSub.storages) != 0 {
			if level := a.propsFromSub(centerSub, byte(lx0), byte(ly0), byte(lz0)).Emission; level > 0 {
				spread.push(lightNode{x: n.x, y: n.y, z: n.z, level: level})
			}
		}
		for face := cube.Face(0); face < 6; face++ {
			d := lightFaceOffsets[face]
			nx, ny, nz := nx0+d[0], ny0+d[1], nz0+d[2]
			if uint(ny-minY) > ySpan || uint(nx-baseX) >= areaSpan || uint(nz-baseZ) >= areaSpan {
				continue
			}
			nlx, nly, nlz := lx0+d[0], ly0+d[1], lz0+d[2]
			toCIdx, toSubIdx := cIdx0, subIdx0
			toSub := centerSub
			if uint(nlx|nly|nlz) >= 16 {
				toCIdx = ((nx - baseX) >> 4) + ((nz-baseZ)>>4)*w
				toSubIdx = (ny - minY) >> 4
				toSub = chunks[toCIdx].sub[toSubIdx]
				nlx, nly, nlz = nx&0xf, ny&0xf, nz&0xf
			}
			level := toSub.BlockLight(byte(nlx), byte(nly), byte(nlz))
			if level == 0 {
				continue
			}
			if level < n.level {
				toSub.SetBlockLight(byte(nlx), byte(nly), byte(nlz), 0)
				a.markTouched(toCIdx, toSubIdx)
				removal.push(lightNode{x: int32(nx), y: int32(ny), z: int32(nz), level: level})
			} else if level > 1 {
				refill.push(lightNode{x: int32(nx), y: int32(ny), z: int32(nz), level: level})
			}
		}
	}
	for !refill.empty() {
		n, _ := refill.pop()
		nx0, ny0, nz0 := int(n.x), int(n.y), int(n.z)
		cIdx0 := ((nx0 - baseX) >> 4) + ((nz0-baseZ)>>4)*w
		subIdx0 := (ny0 - minY) >> 4
		sub := chunks[cIdx0].sub[subIdx0]
		if cur := sub.BlockLight(byte(nx0&0xf), byte(ny0&0xf), byte(nz0&0xf)); cur > 1 {
			a.spreadFromSub(spread, cube.Pos{nx0, ny0, nz0}, sub, cIdx0, subIdx0, false, cur)
		}
	}
	for !spread.empty() {
		a.propagate(spread)
	}
}

func (a *lightArea) relightSky(changed []cube.Pos, heights *skyHeightCache) {
	removal, refill, spread := relightQueues.Get().(*lightQueue), relightQueues.Get().(*lightQueue), relightLevelQueues.Get().(*levelQueue)
	defer putLightQueue(removal)
	defer putLightQueue(refill)
	defer putLevelQueue(spread)

	minY, maxY := a.r.Min(), a.r.Max()
	ySpan := uint(maxY - minY)
	baseX, baseZ := a.baseX, a.baseZ
	areaSpan := uint(a.w << 4)
	w := a.w
	chunks := a.c

	for _, pos := range changed {
		if uint(pos[1]-minY) > ySpan || uint(pos[0]-baseX) >= areaSpan || uint(pos[2]-baseZ) >= areaSpan {
			continue
		}
		cIdx := ((pos[0] - baseX) >> 4) + ((pos[2]-baseZ)>>4)*w
		subIdx := (pos[1] - minY) >> 4
		sub := chunks[cIdx].sub[subIdx]
		lx, ly, lz := byte(pos[0]&0xf), byte(pos[1]&0xf), byte(pos[2]&0xf)
		old := sub.SkyLight(lx, ly, lz)
		removal.push(lightNode{x: int32(pos[0]), y: int32(pos[1]), z: int32(pos[2]), level: old, sky: true})
		if old != 0 {
			sub.SetSkyLight(lx, ly, lz, 0)
			a.markTouched(cIdx, subIdx)
		}
		if h, _ := heights.get(a, pos[0], pos[2]); pos[1] >= h {
			spread.push(lightNode{x: int32(pos[0]), y: int32(pos[1]), z: int32(pos[2]), level: 15, sky: true})
		}
	}
	for !removal.empty() {
		n, _ := removal.pop()
		nx0, ny0, nz0 := int(n.x), int(n.y), int(n.z)
		cIdx0 := ((nx0 - baseX) >> 4) + ((nz0-baseZ)>>4)*w
		subIdx0 := (ny0 - minY) >> 4
		centerSub := chunks[cIdx0].sub[subIdx0]
		lx0, ly0, lz0 := nx0&0xf, ny0&0xf, nz0&0xf
		for face := cube.Face(0); face < 6; face++ {
			d := lightFaceOffsets[face]
			nx, ny, nz := nx0+d[0], ny0+d[1], nz0+d[2]
			if uint(ny-minY) > ySpan || uint(nx-baseX) >= areaSpan || uint(nz-baseZ) >= areaSpan {
				continue
			}
			nlx, nly, nlz := lx0+d[0], ly0+d[1], lz0+d[2]
			toCIdx, toSubIdx := cIdx0, subIdx0
			toSub := centerSub
			if uint(nlx|nly|nlz) >= 16 {
				toCIdx = ((nx - baseX) >> 4) + ((nz-baseZ)>>4)*w
				toSubIdx = (ny - minY) >> 4
				toSub = chunks[toCIdx].sub[toSubIdx]
				nlx, nly, nlz = nx&0xf, ny&0xf, nz&0xf
			}
			level := toSub.SkyLight(byte(nlx), byte(nly), byte(nlz))
			if level == 0 {
				continue
			}
			if level < n.level {
				toSub.SetSkyLight(byte(nlx), byte(nly), byte(nlz), 0)
				a.markTouched(toCIdx, toSubIdx)
				removal.push(lightNode{x: int32(nx), y: int32(ny), z: int32(nz), level: level, sky: true})
			} else if level > 1 {
				refill.push(lightNode{x: int32(nx), y: int32(ny), z: int32(nz), level: level, sky: true})
			}
		}
	}
	for !refill.empty() {
		n, _ := refill.pop()
		nx0, ny0, nz0 := int(n.x), int(n.y), int(n.z)
		cIdx0 := ((nx0 - baseX) >> 4) + ((nz0-baseZ)>>4)*w
		subIdx0 := (ny0 - minY) >> 4
		sub := chunks[cIdx0].sub[subIdx0]
		if cur := sub.SkyLight(byte(nx0&0xf), byte(ny0&0xf), byte(nz0&0xf)); cur > 1 {
			a.spreadFromSub(spread, cube.Pos{nx0, ny0, nz0}, sub, cIdx0, subIdx0, true, cur)
		}
	}
	for !spread.empty() {
		a.propagate(spread)
	}
}

// relight removes the light of type lt from the positions changed and the
// blocks they lit, then spreads light back from the sources found and the
// lit blocks around what was removed.
func (a *lightArea) relight(changed []cube.Pos, lt light, source func(pos cube.Pos) uint8) {
	removal, refill, spread := relightQueues.Get().(*lightQueue), relightQueues.Get().(*lightQueue), relightLevelQueues.Get().(*levelQueue)
	defer putLightQueue(removal)
	defer putLightQueue(refill)
	defer putLevelQueue(spread)
	_, sky := lt.(skyLight)
	for _, pos := range changed {
		if !a.inside(pos) {
			continue
		}
		removal.push(lightNode{x: int32(pos[0]), y: int32(pos[1]), z: int32(pos[2]), level: a.light(pos, lt), sky: sky})
		a.setLight(pos, lt, 0)
	}
	for !removal.empty() {
		n, _ := removal.pop()
		npos := n.pos()
		if level := source(npos); level > 0 {
			spread.push(lightNode{x: n.x, y: n.y, z: n.z, level: level, sky: sky})
		}
		for _, face := range cube.Faces() {
			pos := npos.Side(face)
			if !a.inside(pos) {
				continue
			}
			level := a.light(pos, lt)
			if level == 0 {
				continue
			}
			if level < n.level {
				// The block may have been lit by the one removed.
				a.setLight(pos, lt, 0)
				removal.push(lightNode{x: int32(pos[0]), y: int32(pos[1]), z: int32(pos[2]), level: level, sky: sky})
			} else if level > 1 {
				refill.push(lightNode{x: int32(pos[0]), y: int32(pos[1]), z: int32(pos[2]), level: level, sky: sky})
			}
		}
	}
	for !refill.empty() {
		n, _ := refill.pop()
		npos := n.pos()
		a.spreadFrom(spread, npos, lt, a.light(npos, lt))
	}
	for !spread.empty() {
		a.propagate(spread)
	}
}

// relightQueues holds the queues relight empties, so that relighting after
// every block change does not allocate them anew.
var relightQueues = sync.Pool{New: func() any { return newLightQueue(initialLightQueueCapacity) }}

// relightLevelQueues holds the level queues relight empties.
var relightLevelQueues = sync.Pool{New: func() any { return newLevelQueue() }}

// relightPosPool holds scratch position slices for RelightOptions sky column scans.
var relightPosPool = sync.Pool{New: func() any { s := make([]cube.Pos, 0, 512); return &s }}

// inside reports if pos lies within the lightArea.
func (a *lightArea) inside(pos cube.Pos) bool {
	return pos[1] >= a.r.Min() && pos[1] <= a.r.Max() && pos[0] >= a.baseX && pos[2] >= a.baseZ && pos[0] < a.baseX+a.w*16 && pos[2] < a.baseZ+a.w*16
}
