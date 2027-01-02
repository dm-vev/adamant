package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
)

// pathWorld is what finding a path reads of a world: a transaction, or the
// read view of a world in the parallel phase before entities tick.
type pathWorld interface {
	blockReader
	Range() cube.Range
	BlockLoaded(pos cube.Pos) (world.Block, bool)
	BlockStateID(pos cube.Pos) (uint32, error)
}

var (
	_ pathWorld = (*world.Tx)(nil)
	_ pathWorld = (*world.ReadView)(nil)
)

func pathBlockAt(tx pathWorld, pos cube.Pos) world.Block {
	if pos.OutOfBounds(tx.Range()) {
		return block.Air{}
	}
	b, ok := tx.BlockLoaded(pos)
	if !ok {
		return block.Air{}
	}
	return b
}

// pathChunkVer caches one column's block version for the duration of a single
// immutable pathfinding or classification pass.
type pathChunkVer struct {
	pos     world.ChunkPos
	version uint64
	loaded  bool
}

// pathStateReader amortizes world.Local, world.Range, and ColumnBlockVersion
// lookups across an immutable read pass (one findPath, pathTypeStatic, or
// RandomPos sampling call).
type pathStateReader struct {
	pw            pathWorld
	tx            *world.Tx
	rv            *world.ReadView
	cache         *pathTypeCache
	minY          int
	maxY          int
	keySafeY      bool
	lastCX        int32
	lastCZ        int32
	lastVer       uint64
	lastLoad      bool
	hasLast       bool
	validMask     uint16
	chunks        [16]pathChunkVer
	tracking      bool
	trackOverflow bool
	trackCount    int
	trackCols     [16]world.ChunkPos
	trackVers     [16]uint64
}

func (r *pathStateReader) init(pw pathWorld, cache *pathTypeCache) {
	r.pw = pw
	r.cache = cache
	r.hasLast = false
	r.validMask = 0
	r.tracking = false
	r.trackOverflow = false
	r.trackCount = 0
	rng := pw.Range()
	r.minY, r.maxY = rng.Min(), rng.Max()
	r.keySafeY = r.minY >= -2048 && r.maxY <= 2047
	r.tx, r.rv = nil, nil
	switch w := pw.(type) {
	case *world.Tx:
		r.tx = w
	case *world.ReadView:
		r.rv = w
	}
}

func (r *pathStateReader) startTracking() {
	r.tracking = true
	r.trackOverflow = false
	r.trackCount = 0
}

func (r *pathStateReader) recordTrackedChunk(cx, cz int32, ver uint64, loaded bool) {
	if !r.tracking || r.trackOverflow {
		return
	}
	if !loaded || ver == 0 {
		r.trackOverflow = true
		return
	}
	pos := world.ChunkPos{cx, cz}
	for i := range r.trackCount {
		if r.trackCols[i] == pos {
			return
		}
	}
	if r.trackCount >= len(r.trackCols) {
		r.trackOverflow = true
		return
	}
	r.trackCols[r.trackCount] = pos
	r.trackVers[r.trackCount] = ver
	r.trackCount++
}

func (r *pathStateReader) trackBox(box cube.BBox) {
	if !r.tracking || r.trackOverflow {
		return
	}
	minCX, minCZ := int32(math.Floor(box.Min()[0]))>>4, int32(math.Floor(box.Min()[2]))>>4
	maxCX, maxCZ := int32(math.Floor(box.Max()[0]))>>4, int32(math.Floor(box.Max()[2]))>>4
	if minCX == maxCX && minCZ == maxCZ {
		r.chunkVersion(minCX, minCZ)
		return
	}
	for cx := minCX; cx <= maxCX; cx++ {
		for cz := minCZ; cz <= maxCZ; cz++ {
			r.chunkVersion(cx, cz)
		}
	}
}

func (r *pathStateReader) initFromWorld(pw pathWorld) {
	var cache *pathTypeCache
	if local := worldLocalFor(pw); local != nil {
		cache = &local.typeCache
	}
	r.init(pw, cache)
}

func (r *pathStateReader) chunkVersionSlow(cx, cz int32) (uint64, bool) {
	chunk := world.ChunkPos{cx, cz}
	slot := uint(((cx & 3) << 2) | (cz & 3))
	if r.validMask&(1<<slot) != 0 && r.chunks[slot].pos == chunk {
		e := r.chunks[slot]
		r.lastCX, r.lastCZ, r.lastVer, r.lastLoad, r.hasLast = cx, cz, e.version, e.loaded, true
		r.recordTrackedChunk(cx, cz, e.version, e.loaded)
		return e.version, e.loaded
	}
	var ver uint64
	var loaded bool
	if r.tx != nil {
		ver, loaded = r.tx.ColumnBlockVersion(chunk)
	} else if r.rv != nil {
		ver, loaded = r.rv.ColumnBlockVersion(chunk)
	}
	r.chunks[slot] = pathChunkVer{pos: chunk, version: ver, loaded: loaded}
	r.validMask |= 1 << slot
	r.lastCX, r.lastCZ, r.lastVer, r.lastLoad, r.hasLast = cx, cz, ver, loaded, true
	r.recordTrackedChunk(cx, cz, ver, loaded)
	return ver, loaded
}

func (r *pathStateReader) chunkVersion(cx, cz int32) (uint64, bool) {
	if r.hasLast && r.lastCX == cx && r.lastCZ == cz {
		if r.tracking && r.trackCount == 0 && !r.trackOverflow {
			r.recordTrackedChunk(cx, cz, r.lastVer, r.lastLoad)
		}
		return r.lastVer, r.lastLoad
	}
	return r.chunkVersionSlow(cx, cz)
}

const (
	ptcRawMask   uint64 = 0x3f
	ptcRawUnset  uint64 = 0x3f
	ptcNbrShift         = 6
	ptcNbrMask   uint64 = 0x3f << ptcNbrShift
	ptcNbrSafe   uint64 = 0x3f
	ptcSwimShift        = 12
	ptcSwimMask  uint64 = 0x7 << ptcSwimShift
	ptcVerShift         = 15
	ptcMaxVer    uint64 = 1 << 49

	swimCellUnset      uint8 = 0
	swimCellWaterClear uint8 = 1
	swimCellWaterSolid uint8 = 2
	swimCellDryAir     uint8 = 3
	swimCellDryNonAir  uint8 = 4
)

func (r *pathStateReader) stateAtMiss(x, y, z int, key int64, ver uint64, idx int) PathType {
	t, ready := computePathTypeFromState(r.pw, cube.Pos{x, y, z})
	if ready {
		// A column still generating changes without a new version.
		e := &r.cache.entries[idx]
		if e.key == key && (e.verType>>ptcVerShift) == ver {
			e.verType = (e.verType &^ ptcRawMask) | uint64(t)
		} else {
			*e = pathTypeCacheEntry{key: key, verType: (ver << ptcVerShift) | uint64(t)}
		}
	}
	return t
}

func (r *pathStateReader) stateAt(x, y, z int) PathType {
	if y < r.minY || y > r.maxY {
		return PathOpen
	}
	if r.cache == nil {
		if r.tracking {
			r.chunkVersion(int32(x>>4), int32(z>>4))
		}
		t, _ := computePathTypeFromState(r.pw, cube.Pos{x, y, z})
		return t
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
		return PathOpen
	}
	if !r.keySafeY || (uint64(x+(1<<25))|uint64(z+(1<<25))) >= (1<<26) || ver == 0 || ver >= ptcMaxVer {
		t, _ := computePathTypeFromState(r.pw, cube.Pos{x, y, z})
		return t
	}
	key := pathNodeKey(x, y, z)
	idx := pathTypeCacheSlot(key)
	e := r.cache.entries[idx]
	if e.key == key && (e.verType>>ptcVerShift) == ver {
		if raw := e.verType & ptcRawMask; raw != ptcRawUnset {
			return PathType(raw)
		}
	}
	return r.stateAtMiss(x, y, z, key, ver, idx)
}

func (r *pathStateReader) pathTypeStatic(pos cube.Pos) PathType {
	t := r.stateAt(pos[0], pos[1], pos[2])
	if t != PathOpen || pos[1] < r.minY+1 {
		return t
	}
	switch below := r.stateAt(pos[0], pos[1]-1, pos[2]); below {
	case PathOpen, PathWater, PathLava, PathWalkable:
		return PathOpen
	case PathFire, PathDamaging, PathStickyHoney, PathDamageCautious:
		return below
	case PathPowderSnow:
		return PathOnTopOfPowderSnow
	case PathTrapdoor:
		return PathOnTopOfTrapdoor
	}
	return r.checkNeighbourBlocks(pos, PathWalkable)
}

func (r *pathStateReader) checkNeighbourBlocks(pos cube.Pos, t PathType) PathType {
	x, y, z := pos[0], pos[1], pos[2]
	if r.cache != nil && r.keySafeY && y-1 >= r.minY && y+1 <= r.maxY &&
		uint64(x+(1<<25)-1) < (1<<26)-2 && uint64(z+(1<<25)-1) < (1<<26)-2 {
		if (x&15) >= 1 && (x&15) <= 14 && (z&15) >= 1 && (z&15) <= 14 {
			ver, loaded := r.chunkVersion(int32(x>>4), int32(z>>4))
			if !loaded {
				return t
			}
			if ver != 0 && ver < ptcMaxVer {
				return r.checkNeighbourBlocksInterior(x, y, z, ver, t)
			}
		} else {
			return r.checkNeighbourBlocksBoundary(x, y, z, t)
		}
	}
	return r.checkNeighbourBlocksFallback(x, y, z, t)
}

func (r *pathStateReader) checkNeighbourBlocksInterior(x, y, z int, ver uint64, t PathType) PathType {
	entries := &r.cache.entries
	centerKey := pathNodeKey(x, y, z)
	centerIdx := pathTypeCacheSlot(centerKey)
	if ce := entries[centerIdx]; ce.key == centerKey && (ce.verType>>ptcVerShift) == ver {
		if nbr := (ce.verType & ptcNbrMask) >> ptcNbrShift; nbr != 0 {
			if nbr == ptcNbrSafe {
				return t
			}
			return PathType(nbr - 1)
		}
	}
	danger := ptcNbrSafe
	result := t
	found := false
	for dx := -1; dx <= 1 && !found; dx++ {
		nx := x + dx
		xKey := int64(nx&0x3ffffff) << 38
		for dy := -1; dy <= 1 && !found; dy++ {
			ny := y + dy
			xyKey := xKey | int64(ny&0xfff)
			for dz := -1; dz <= 1; dz++ {
				if dx == 0 && dz == 0 {
					continue
				}
				nz := z + dz
				key := xyKey | int64(nz&0x3ffffff)<<12
				idx := pathTypeCacheSlot(key)
				e := entries[idx]
				var nt PathType
				if e.key == key && (e.verType>>ptcVerShift) == ver && (e.verType&ptcRawMask) != ptcRawUnset {
					nt = PathType(e.verType & ptcRawMask)
				} else {
					nt = r.stateAtMiss(nx, ny, nz, key, ver, idx)
				}
				switch nt {
				case PathDamaging:
					result, danger, found = PathDamagingInNeighbour, uint64(PathDamagingInNeighbour)+1, true
				case PathFire, PathLava:
					result, danger, found = PathFireInNeighbour, uint64(PathFireInNeighbour)+1, true
				case PathWater:
					result, danger, found = PathWaterBorder, uint64(PathWaterBorder)+1, true
				case PathDamageCautious:
					result, danger, found = PathDamageCautious, uint64(PathDamageCautious)+1, true
				}
				if found {
					break
				}
			}
		}
	}
	ce := &entries[centerIdx]
	if ce.key == centerKey && (ce.verType>>ptcVerShift) == ver {
		ce.verType = (ce.verType &^ ptcNbrMask) | (danger << ptcNbrShift)
	}
	return result
}

func (r *pathStateReader) checkNeighbourBlocksBoundary(x, y, z int, t PathType) PathType {
	entries := &r.cache.entries
	cx0, cx1, cx2 := int32((x-1)>>4), int32(x>>4), int32((x+1)>>4)
	cz0, cz1, cz2 := int32((z-1)>>4), int32(z>>4), int32((z+1)>>4)
	cxs := [3]int32{cx0, cx1, cx2}
	czs := [3]int32{cz0, cz1, cz2}
	var vers [3][3]uint64
	var loads [3][3]bool
	for i := range 3 {
		if i > 0 && cxs[i] == cxs[i-1] {
			vers[i], loads[i] = vers[i-1], loads[i-1]
			continue
		}
		for j := range 3 {
			if j > 0 && czs[j] == czs[j-1] {
				vers[i][j], loads[i][j] = vers[i][j-1], loads[i][j-1]
				continue
			}
			vers[i][j], loads[i][j] = r.chunkVersion(cxs[i], czs[j])
		}
	}
	for dx := -1; dx <= 1; dx++ {
		nx := x + dx
		vrow, lrow := vers[dx+1], loads[dx+1]
		xKey := int64(nx&0x3ffffff) << 38
		for dy := -1; dy <= 1; dy++ {
			ny := y + dy
			xyKey := xKey | int64(ny&0xfff)
			for dz := -1; dz <= 1; dz++ {
				if dx == 0 && dz == 0 || !lrow[dz+1] {
					continue
				}
				nz := z + dz
				ver := vrow[dz+1]
				var nt PathType
				if ver == 0 || ver >= ptcMaxVer {
					nt, _ = computePathTypeFromState(r.pw, cube.Pos{nx, ny, nz})
				} else {
					key := xyKey | int64(nz&0x3ffffff)<<12
					idx := pathTypeCacheSlot(key)
					e := entries[idx]
					if e.key == key && (e.verType>>ptcVerShift) == ver && (e.verType&ptcRawMask) != ptcRawUnset {
						nt = PathType(e.verType & ptcRawMask)
					} else {
						nt = r.stateAtMiss(nx, ny, nz, key, ver, idx)
					}
				}
				switch nt {
				case PathDamaging:
					return PathDamagingInNeighbour
				case PathFire, PathLava:
					return PathFireInNeighbour
				case PathWater:
					return PathWaterBorder
				case PathDamageCautious:
					return PathDamageCautious
				}
			}
		}
	}
	return t
}

func (r *pathStateReader) checkNeighbourBlocksFallback(x, y, z int, t PathType) PathType {
	for dx := -1; dx <= 1; dx++ {
		for dy := -1; dy <= 1; dy++ {
			for dz := -1; dz <= 1; dz++ {
				if dx == 0 && dz == 0 {
					continue
				}
				switch r.stateAt(x+dx, y+dy, z+dz) {
				case PathDamaging:
					return PathDamagingInNeighbour
				case PathFire, PathLava:
					return PathFireInNeighbour
				case PathWater:
					return PathWaterBorder
				case PathDamageCautious:
					return PathDamageCautious
				}
			}
		}
	}
	return t
}

// pathTypeStatic ports WalkNodeEvaluator.getPathTypeStatic: the type of a
// block, where an open block above a floor is walkable unless the floor or
// a neighbour is dangerous.
func pathTypeStatic(tx pathWorld, pos cube.Pos) PathType {
	var r pathStateReader
	r.initFromWorld(tx)
	return r.pathTypeStatic(pos)
}

// checkNeighbourBlocks ports WalkNodeEvaluator.checkNeighbourBlocks.
func checkNeighbourBlocks(tx pathWorld, pos cube.Pos, t PathType) PathType {
	var r pathStateReader
	r.initFromWorld(tx)
	return r.checkNeighbourBlocks(pos, t)
}

// pathTypeFromState ports WalkNodeEvaluator.getPathTypeFromState, reading
// the type through the world's PathTypeCache when read through a
// transaction.
func pathTypeFromState(pw pathWorld, pos cube.Pos) PathType {
	var r pathStateReader
	r.initFromWorld(pw)
	return r.stateAt(pos[0], pos[1], pos[2])
}

const (
	pathTypeCacheSize = 8192
	pathTypeCacheMask = pathTypeCacheSize - 1
)

// pathTypeCache ports PathTypeCache, which a ServerLevel keeps to look the
// path types of blocks up by position. Each 16-byte entry packs the column
// block version (high 56 bits) and cached PathType (low 8 bits) alongside the
// packed BlockPos key so invalidation on block changes is automatic.
type pathTypeCache struct {
	entries [pathTypeCacheSize]pathTypeCacheEntry
}

type pathTypeCacheEntry struct {
	key     int64
	verType uint64
}

// pathTypeCacheSlot mixes a packed position key into a pathTypeCache slot.
func pathTypeCacheSlot(key int64) int {
	h := uint64(key) * 0x9e3779b97f4a7c15
	h ^= h >> 32
	h ^= h >> 16
	return int(h & pathTypeCacheMask)
}
