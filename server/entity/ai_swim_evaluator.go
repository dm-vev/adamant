package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
)

// swimNodeEvaluator finds the nodes a mob swims to through water, ported
// from Java's SwimNodeEvaluator.
type swimNodeEvaluator struct {
	// allowBreaching lets the mob leap out of the water, as dolphins do.
	allowBreaching bool

	m                                      *Mob
	scratch                                *pathSearchScratch
	reg                                    world.BlockRegistry
	airRID                                 uint32
	minY, maxY                             int
	entityWidth, entityHeight, entityDepth int
}

func (w *swimNodeEvaluator) pathWorld(m *Mob) pathWorld { return m.tx }

func (w *swimNodeEvaluator) prepare(m *Mob, scratch *pathSearchScratch, cache *pathTypeCache) {
	w.m = m
	w.scratch = scratch
	w.reg = m.tx.World().BlockRegistry()
	w.airRID = w.reg.AirRuntimeID()
	scratch.malus = pathMaluses
	for t, malus := range m.AI.maluses {
		scratch.malus[t] = malus
	}
	scratch.nodes.reset()
	scratch.types.reset()
	scratch.reader.init(m.tx, cache)
	rng := m.tx.Range()
	w.minY, w.maxY = rng.Min(), rng.Max()
	bb := m.BBox()
	w.entityWidth = int(math.Floor(bb.Width() + 1))
	w.entityHeight = int(math.Floor(bb.Height() + 1))
	w.entityDepth = w.entityWidth
}

func (w *swimNodeEvaluator) done() { w.m, w.scratch, w.reg = nil, nil, nil }

func (w *swimNodeEvaluator) node(x, y, z int) *pathNodeData {
	return w.scratch.nodes.getOrAlloc(x, y, z, &w.scratch.arena)
}

func (w *swimNodeEvaluator) blockAt(pos cube.Pos) world.Block {
	if pos[1] < w.minY || pos[1] > w.maxY {
		return block.Air{}
	}
	b, ok := w.m.tx.BlockLoaded(pos)
	if !ok {
		return block.Air{}
	}
	return b
}

// start ports SwimNodeEvaluator.getStart.
func (w *swimNodeEvaluator) start() *pathNodeData {
	bb := w.m.BBox()
	return w.node(int(math.Floor(bb.Min()[0])), int(math.Floor(bb.Min()[1]+.5)), int(math.Floor(bb.Min()[2])))
}

// swimDirections are Java's Direction.values() in order: down, up, north,
// south, west and east.
var swimDirections = [6]cube.Pos{{0, -1, 0}, {0, 1, 0}, {0, 0, -1}, {0, 0, 1}, {-1, 0, 0}, {1, 0, 0}}

// swimHorizontal are Direction.Plane.HORIZONTAL indices into swimDirections:
// north, east, south, west.
var swimHorizontal = [4]int{2, 5, 3, 4}

// neighbours ports SwimNodeEvaluator.getNeighbors.
func (w *swimNodeEvaluator) neighbours(out []*pathNodeData, pos *pathNodeData) int {
	count := 0
	var around [6]*pathNodeData
	for i, d := range swimDirections {
		n := w.findAcceptedNode(pos.x+d[0], pos.y+d[1], pos.z+d[2])
		around[i] = n
		if n != nil && !n.closed {
			out[count] = n
			count++
		}
	}
	for i, d := range swimHorizontal {
		second := swimHorizontal[(i+1)&3]
		na, nb := around[d], around[second]
		if na == nil || na.costMalus < 0 || nb == nil || nb.costMalus < 0 {
			continue
		}
		a, b := swimDirections[d], swimDirections[second]
		n := w.findAcceptedNode(pos.x+a[0]+b[0], pos.y, pos.z+a[2]+b[2])
		if n != nil && !n.closed {
			out[count] = n
			count++
		}
	}
	return count
}

// findAcceptedNode ports SwimNodeEvaluator.findAcceptedNode: water, or the
// air a breaching mob leaps through at a cost.
func (w *swimNodeEvaluator) findAcceptedNode(x, y, z int) *pathNodeData {
	key := pathNodeKey(x, y, z)
	if n := w.scratch.nodes.get(key); n != nil && n.evaluated {
		return n
	}
	t := w.cachedType(key, x, y, z)
	if (!w.allowBreaching || t != PathBreach) && t != PathWater {
		return nil
	}
	cost := w.scratch.malus[t]
	if cost < 0 {
		return nil
	}
	n := w.node(x, y, z)
	n.typ = t
	n.costMalus = max(n.costMalus, float32(cost))
	if t == PathBreach {
		if w.entityWidth == 1 && w.entityHeight == 1 && w.entityDepth == 1 {
			n.costMalus += 8
		} else if cell := w.swimCellAt(x, y, z); cell != swimCellWaterClear && cell != swimCellWaterSolid {
			n.costMalus += 8
		}
	}
	n.evaluated = true
	return n
}

func (w *swimNodeEvaluator) cachedType(key int64, x, y, z int) PathType {
	if t, ok := w.scratch.types.get(key); ok {
		return t
	}
	t := w.pathTypeOfMob(x, y, z)
	w.scratch.types.put(key, t)
	return t
}

func (w *swimNodeEvaluator) computeSwimCell(x, y, z int) uint8 {
	tx := w.m.tx
	pos := cube.Pos{x, y, z}
	lrid, liquid := tx.LiquidRID(pos)
	if !liquid {
		if y < w.minY || y > w.maxY {
			return swimCellDryAir
		}
		rid, ok := tx.BlockRID(pos)
		if !ok || rid == w.airRID {
			return swimCellDryAir
		}
		return swimCellDryNonAir
	}
	if kind, _, _ := w.reg.LiquidInfo(lrid); kind != liquidKindWater {
		return swimCellDryNonAir
	}
	if y < w.minY || y > w.maxY {
		return swimCellWaterClear
	}
	rid, ok := tx.BlockRID(pos)
	if !ok {
		return swimCellWaterClear
	}
	flags := w.reg.BlockFlags(rid)
	if flags.EmptyCollision() {
		return swimCellWaterClear
	}
	if flags.FullCubeCollision() {
		return swimCellWaterSolid
	}
	if len(w.blockAt(pos).Model().BBox(pos, tx)) == 0 {
		return swimCellWaterClear
	}
	return swimCellWaterSolid
}

func (w *swimNodeEvaluator) swimCellAt(x, y, z int) uint8 {
	r := &w.scratch.reader
	if r.cache == nil || !r.keySafeY || y < r.minY || y > r.maxY ||
		(uint64(x+(1<<25))|uint64(z+(1<<25))) >= (1<<26) {
		return w.computeSwimCell(x, y, z)
	}
	cx, cz := int32(x>>4), int32(z>>4)
	var ver uint64
	var loaded bool
	if r.hasLast && r.lastCX == cx && r.lastCZ == cz {
		ver, loaded = r.lastVer, r.lastLoad
	} else {
		ver, loaded = r.chunkVersionSlow(cx, cz)
	}
	if !loaded {
		return swimCellDryAir
	}
	if ver == 0 || ver >= ptcMaxVer {
		return w.computeSwimCell(x, y, z)
	}
	key := pathNodeKey(x, y, z)
	idx := pathTypeCacheSlot(key)
	e := &r.cache.entries[idx]
	if e.key == key && (e.verType>>ptcVerShift) == ver {
		if sc := uint8((e.verType & ptcSwimMask) >> ptcSwimShift); sc != swimCellUnset {
			return sc
		}
		sc := w.computeSwimCell(x, y, z)
		e.verType = (e.verType &^ ptcSwimMask) | (uint64(sc) << ptcSwimShift)
		return sc
	}
	sc := w.computeSwimCell(x, y, z)
	*e = pathTypeCacheEntry{key: key, verType: (ver << ptcVerShift) | (uint64(sc) << ptcSwimShift) | ptcRawUnset}
	return sc
}

// pathTypeOfMob ports SwimNodeEvaluator.getPathTypeOfMob: water the whole
// mob fits in, the air above water a mob may breach into, or blocked.
func (w *swimNodeEvaluator) pathTypeOfMob(x, y, z int) PathType {
	if w.entityWidth == 1 && w.entityHeight == 1 && w.entityDepth == 1 {
		switch w.swimCellAt(x, y, z) {
		case swimCellWaterClear:
			return PathWater
		case swimCellDryAir:
			if w.swimCellAt(x, y-1, z) == swimCellWaterClear {
				return PathBreach
			}
			return PathBlocked
		default:
			return PathBlocked
		}
	}
	var lastCell uint8
	for xx := x; xx < x+w.entityWidth; xx++ {
		for yy := y; yy < y+w.entityHeight; yy++ {
			for zz := z; zz < z+w.entityDepth; zz++ {
				cell := w.swimCellAt(xx, yy, zz)
				lastCell = cell
				if cell != swimCellWaterClear && cell != swimCellWaterSolid {
					if cell == swimCellDryAir && w.swimCellAt(xx, yy-1, zz) == swimCellWaterClear {
						return PathBreach
					}
					return PathBlocked
				}
			}
		}
	}
	if lastCell == swimCellWaterClear {
		return PathWater
	}
	return PathBlocked
}

// pathfindableWater ports BlockState.isPathfindable for
// PathComputationType.WATER: water a mob swims through without bumping into
// a block.
func pathfindableWater(m *Mob, pos cube.Pos) bool {
	tx := m.tx
	if !pathWater(tx, pos) {
		return false
	}
	rid, ok := tx.BlockRID(pos)
	if !ok {
		return true
	}
	flags := tx.World().BlockRegistry().BlockFlags(rid)
	if flags.EmptyCollision() {
		return true
	}
	if flags.FullCubeCollision() {
		return false
	}
	return len(pathBlockAt(tx, pos).Model().BBox(pos, tx)) == 0
}
