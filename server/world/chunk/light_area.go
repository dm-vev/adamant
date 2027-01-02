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
	if a.w == 1 {
		a.fillChunk()
		return
	}
	// Both source scans operate on c[0]. Restrict propagation to that same
	// chunk until Spread joins the edges of the area.
	single := *a
	single.w = 1
	for i := range a.c {
		single.c = a.c[i : i+1]
		single.baseX = a.baseX + (i%a.w)*16
		single.baseZ = a.baseZ + (i/a.w)*16
		single.fillChunk()
	}
}

func (a *lightArea) fillChunk() {
	c := a.c[0]
	if !initialiseLightSlices(c) {
		return
	}
	queue := relightLevelQueues.Get().(*levelQueue)
	defer putLevelQueue(queue)
	a.insertBlockLightNodes(queue)
	a.insertSkyLightNodes(queue)

	for !queue.empty() {
		a.propagate(queue)
	}
	shareUniformLight(c)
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

// initialiseLightSlices resets the chunk and reports whether it has blocks
// to light. An empty chunk already has its final light after this pass.
func initialiseLightSlices(c *Chunk) bool {
	hasBlocks := false
	for i := len(c.sub) - 1; i >= 0; i-- {
		sub := c.sub[i]
		// A refill replaces both slices. The pool excludes shared constants.
		returnLightSlice(sub.skyLight)
		returnLightSlice(sub.blockLight)
		hasBlocks = hasBlocks || !sub.Empty()
		sub.blockLight = noLight
		if hasBlocks {
			sub.skyLight = noLight
		} else {
			sub.skyLight = fullLight
		}
	}
	return hasBlocks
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

// inside reports if pos lies within the lightArea.
func (a *lightArea) inside(pos cube.Pos) bool {
	return pos[1] >= a.r.Min() && pos[1] <= a.r.Max() && pos[0] >= a.baseX && pos[2] >= a.baseZ && pos[0] < a.baseX+a.w*16 && pos[2] < a.baseZ+a.w*16
}
