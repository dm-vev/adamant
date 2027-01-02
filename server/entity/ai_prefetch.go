package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// Prefetch implements world.Prefetcher. In the parallel phase before the
// entities of a world tick, a mob reads what its tick is going to read from
// the world as it stands: the fluids around its box and the collision boxes
// of the blocks it may move through. The tick uses a result only while the
// box it was read for and the block versions of the columns it read still
// match, so it gets exactly what reading the world itself would give.
func (e *Ent) Prefetch(self world.Entity, v *world.ReadView) {
	if motion := e.mobMotion(); motion != nil {
		motion.prefetch(e, self, v)
	}
}

var _ world.Prefetcher = (*Ent)(nil)

// verifyPrefetch makes ticks that use a prefetched result read the world
// as well and panic if the two differ, counting the checks in
// verifiedFluids and verifiedCollisions. Tests set it.
var (
	verifyPrefetch                                    bool
	verifiedFluids, verifiedCollisions, verifiedPaths int
)

// prefetchColumns is the most columns a prefetched result depends on.
const prefetchColumns = 9

// columnVersions are the block versions of the columns a prefetched result
// was read from.
type columnVersions struct {
	n   int
	pos [prefetchColumns]world.ChunkPos
	ver [prefetchColumns]uint64
}

// record notes the versions of the columns under the blocks from lo to hi,
// inclusive. It fails if one is not readable or there are too many.
func (c *columnVersions) record(v *world.ReadView, lo, hi cube.Pos) bool {
	c.n = 0
	for cx := int32(lo[0]) >> 4; cx <= int32(hi[0])>>4; cx++ {
		for cz := int32(lo[2]) >> 4; cz <= int32(hi[2])>>4; cz++ {
			if c.n == prefetchColumns {
				return false
			}
			ver, ok := v.ColumnBlockVersion(world.ChunkPos{cx, cz})
			if !ok {
				return false
			}
			c.pos[c.n], c.ver[c.n] = world.ChunkPos{cx, cz}, ver
			c.n++
		}
	}
	return true
}

// current reports whether none of the columns changed since record.
func (c *columnVersions) current(tx *world.Tx) bool {
	for i := range c.n {
		if ver, ok := tx.ColumnBlockVersion(c.pos[i]); !ok || ver != c.ver[i] {
			return false
		}
	}
	return true
}

// collisionPrefetch holds the collision boxes of the blocks from lo up to hi,
// exclusive, in the order blockBBoxsAround visits them.
type collisionPrefetch struct {
	ok     bool
	lo, hi cube.Pos
	cells  []collisionCell
	boxes  []cube.BBox
	cols   columnVersions
}

// collisionCell is a block with collision boxes; its boxes, moved to its
// position, are boxes[from:to] of the prefetch.
type collisionCell struct {
	pos      cube.Pos
	from, to int32
}

// fluidReadRange returns the blocks measureFluids may read for box: those
// it measures and their neighbours, whose liquid it compares.
func fluidReadRange(box cube.BBox) (cube.Pos, cube.Pos) {
	lo, hi := box.Min(), box.Max()
	return cube.Pos{int(math.Floor(lo[0])) - 1, int(math.Floor(lo[1])) - 1, int(math.Floor(lo[2])) - 1},
		cube.Pos{int(math.Ceil(hi[0])) + 1, int(math.Ceil(hi[1])) + 1, int(math.Ceil(hi[2])) + 1}
}

// read reads the collision boxes of the blocks area spans, as
// blockBBoxsAround would for area.
func (c *collisionPrefetch) read(v *world.ReadView, area cube.BBox) {
	c.ok = false
	c.cells, c.boxes = c.cells[:0], c.boxes[:0]
	lo, hi := area.Min(), area.Max()
	c.lo = cube.Pos{int(math.Floor(lo[0])), int(math.Floor(lo[1])), int(math.Floor(lo[2]))}
	c.hi = cube.Pos{int(math.Ceil(hi[0])), int(math.Ceil(hi[1])), int(math.Ceil(hi[2]))}
	reg := v.World().BlockRegistry()
	rng := v.Range()
	yStart := max(c.lo[1], rng[0])
	yEnd := min(c.hi[1], rng[1]+1)
	for y := yStart; y < yEnd; y++ {
		fy := float64(y)
		for x := c.lo[0]; x < c.hi[0]; x++ {
			fx := float64(x)
			for z := c.lo[2]; z < c.hi[2]; z++ {
				pos := cube.Pos{x, y, z}
				rid, ok := v.BlockRID(pos)
				if !ok {
					return
				}
				flags := reg.BlockFlags(rid)
				if flags.EmptyCollision() {
					continue
				}
				from := int32(len(c.boxes))
				if flags.FullCubeCollision() {
					fz := float64(z)
					c.boxes = append(c.boxes, cube.Box(fx, fy, fz, fx+1, fy+1, fz+1))
					c.cells = append(c.cells, collisionCell{pos: pos, from: from, to: int32(len(c.boxes))})
					continue
				}
				boxes := v.Block(pos).Model().BBox(pos, v)
				if len(boxes) == 0 {
					continue
				}
				offset := mgl64.Vec3{fx, fy, float64(z)}
				for _, bb := range boxes {
					c.boxes = append(c.boxes, bb.Translate(offset))
				}
				c.cells = append(c.cells, collisionCell{pos: pos, from: from, to: int32(len(c.boxes))})
			}
		}
	}
	// Models of a block may look at the blocks beside it.
	if !v.Missed() && c.cols.record(v, c.lo.Sub(cube.Pos{1, 1, 1}), c.hi) {
		c.ok = true
	}
}

// boxesAround appends what blockBBoxsAround(tx, box, buf) returns from the
// prefetched boxes, if they cover box and are current.
func (c *collisionPrefetch) boxesAround(tx *world.Tx, box cube.BBox, buf []cube.BBox) ([]cube.BBox, bool) {
	if !c.ok {
		return buf, false
	}
	grown := box.Grow(0.25)
	min, max := grown.Min(), grown.Max()
	lo := cube.Pos{int(math.Floor(min[0])), int(math.Floor(min[1])), int(math.Floor(min[2]))}
	hi := cube.Pos{int(math.Ceil(max[0])), int(math.Ceil(max[1])), int(math.Ceil(max[2]))}
	if lo[0] < c.lo[0] || lo[1] < c.lo[1] || lo[2] < c.lo[2] || hi[0] > c.hi[0] || hi[1] > c.hi[1] || hi[2] > c.hi[2] {
		return buf, false
	}
	if !c.cols.current(tx) {
		c.ok = false
		return buf, false
	}
	for _, cell := range c.cells {
		p := cell.pos
		if p[0] < lo[0] || p[0] >= hi[0] || p[1] < lo[1] || p[1] >= hi[1] || p[2] < lo[2] || p[2] >= hi[2] {
			continue
		}
		buf = append(buf, c.boxes[cell.from:cell.to]...)
	}
	return buf, true
}
