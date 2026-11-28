package world

import (
	"math"
	"math/bits"
)

// nextChunkVisitState is the nonzero eight-bit LFSR used by
// TickingAreaView::tick's once-per-second rectangle traversal.
func nextChunkVisitState(state uint8) uint8 {
	feedback := (state ^ state>>2 ^ state>>3 ^ state>>4) & 1
	return state>>1 | feedback<<7
}

// Level::_subTick staggers area randomization by its index in the dimension's
// area vector. Areas beyond the twentieth reuse the corresponding phase.
func randomizeChunkArea(tick int64, index uint64) bool {
	return uint64(tick)%20 == index%20
}

// nativeChunkCircleContains follows TickingAreaView::tick's binary32 sphere
// test at Y=0. The radius is half the inclusive x span plus native sqrt(3),
// and the squared-distance comparison is strict. Bounds are checked separately.
func nativeChunkCircleContains(dx, dz int64, radius int32) bool {
	span := float32(int64(radius)*2 + 1)
	r := float32(span * 0.5)
	r = float32(r + float32(1.7320507764816284))
	x, z := float32(dx), float32(dz)
	return float32(r*r) > float32(float32(x*x)+float32(z*z))
}

var nativeCircleHalfWidth [blockAreaSetIndexMaxRadius + 1][blockAreaSetIndexMaxRadius + 1]int32

func init() {
	for r := 0; r <= blockAreaSetIndexMaxRadius; r++ {
		for dz := 0; dz <= blockAreaSetIndexMaxRadius; dz++ {
			maxDX := int32(-1)
			if dz <= r {
				for dx := 0; dx <= r; dx++ {
					if nativeChunkCircleContains(int64(dx), int64(dz), int32(r)) {
						maxDX = int32(dx)
					}
				}
			}
			nativeCircleHalfWidth[r][dz] = maxDX
		}
	}
}

func blockColumnWithinArea(pos ChunkPos, area loaderActiveArea) bool {
	dx, dz := int64(pos[0])-int64(area.pos[0]), int64(pos[1])-int64(area.pos[1])
	r := int64(area.radius)
	if dx < -r || dx > r || dz < -r || dz > r {
		return false
	}
	if area.square {
		return true
	}
	if area.radius <= blockAreaSetIndexMaxRadius {
		adx, adz := dx, dz
		if adx < 0 {
			adx = -adx
		}
		if adz < 0 {
			adz = -adz
		}
		return adx <= int64(nativeCircleHalfWidth[area.radius][adz])
	}
	return nativeChunkCircleContains(dx, dz, area.radius)
}

func blockColumnWithinAreas(pos ChunkPos, areas []loaderActiveArea) bool {
	for _, area := range areas {
		if blockColumnWithinArea(pos, area) {
			return true
		}
	}
	return false
}

// blockAreaSetIndexMaxRadius is the maximum loader area radius expanded into
// blockAreaSet. Standard Bedrock simulation distances (4..12) stay well below
// this bound; larger custom areas fall back to blockAreaSet.large.
const blockAreaSetIndexMaxRadius = 16

// blockAreaSetMaxGridCells bounds the dense bitset footprint (8 KiB) before
// falling back to the sparse chunks map for widely scattered players.
const blockAreaSetMaxGridCells = 65536

// blockAreaKey identifies the geometry of a loaderActiveArea for deduplication.
type blockAreaKey struct {
	pos    ChunkPos
	radius int32
	square bool
}

// blockAreaSet caches chunk membership across a slice of loaderActiveAreas so
// repeated containment queries are O(1) instead of O(len(areas)).
type blockAreaSet struct {
	chunks     map[ChunkPos]struct{}
	gridBits   []uint64
	minX, minZ int32
	width      int32
	height     int32
	usesGrid   bool
	seenAreas  map[blockAreaKey]struct{}
	unique     []loaderActiveArea
	large      []loaderActiveArea
	expanded   bool
}

func areaCanOverflowInt32(area loaderActiveArea) bool {
	r := int64(area.radius)
	return int64(area.pos[0])-r < math.MinInt32 || int64(area.pos[0])+r > math.MaxInt32 ||
		int64(area.pos[1])-r < math.MinInt32 || int64(area.pos[1])+r > math.MaxInt32
}

// reset deduplicates areas into s.unique and clears any previously expanded set.
func (s *blockAreaSet) reset(areas []loaderActiveArea) {
	s.expanded = false
	s.usesGrid = false
	s.unique = s.unique[:0]
	s.large = s.large[:0]
	if len(areas) == 0 {
		return
	}
	if s.seenAreas == nil {
		s.seenAreas = make(map[blockAreaKey]struct{}, len(areas))
	} else {
		clear(s.seenAreas)
	}
	for _, area := range areas {
		if area.radius < 0 {
			continue
		}
		key := blockAreaKey{pos: area.pos, radius: area.radius, square: area.square}
		if _, dup := s.seenAreas[key]; dup {
			continue
		}
		s.seenAreas[key] = struct{}{}
		s.unique = append(s.unique, area)
	}
}

// expand precomputes the exact set of ChunkPos covered by s.unique (up to
// blockAreaSetIndexMaxRadius), placing unusually large areas in s.large.
func (s *blockAreaSet) expand() {
	s.usesGrid = false
	var minX, maxX, minZ, maxZ int32
	hasSmall := false
	for _, area := range s.unique {
		if area.radius > blockAreaSetIndexMaxRadius || areaCanOverflowInt32(area) {
			s.large = append(s.large, area)
			continue
		}
		ax0, ax1 := area.pos[0]-area.radius, area.pos[0]+area.radius
		az0, az1 := area.pos[1]-area.radius, area.pos[1]+area.radius
		if !hasSmall {
			minX, maxX, minZ, maxZ = ax0, ax1, az0, az1
			hasSmall = true
		} else {
			minX = min(minX, ax0)
			maxX = max(maxX, ax1)
			minZ = min(minZ, az0)
			maxZ = max(maxZ, az1)
		}
	}
	if !hasSmall {
		if s.chunks != nil {
			clear(s.chunks)
		}
		s.expanded = true
		return
	}
	w := int64(maxX) - int64(minX) + 1
	h := int64(maxZ) - int64(minZ) + 1
	if w > 0 && h > 0 && w*h <= blockAreaSetMaxGridCells {
		s.expandGrid(minX, minZ, int32(w), int32(h))
		s.expanded = true
		return
	}
	s.expandMap()
	s.expanded = true
}

func (s *blockAreaSet) expandGrid(minX, minZ, width, height int32) {
	s.usesGrid = true
	s.minX, s.minZ, s.width, s.height = minX, minZ, width, height
	words := (int(width)*int(height) + 63) >> 6
	if cap(s.gridBits) < words {
		s.gridBits = make([]uint64, words)
	} else {
		s.gridBits = s.gridBits[:words]
		clear(s.gridBits)
	}
	w := int(width)
	for _, area := range s.unique {
		if area.radius > blockAreaSetIndexMaxRadius || areaCanOverflowInt32(area) {
			continue
		}
		r := area.radius
		if r == 0 {
			idx := int(area.pos[1]-minZ)*w + int(area.pos[0]-minX)
			s.gridBits[idx>>6] |= uint64(1) << (uint(idx) & 63)
			continue
		}
		cx := int(area.pos[0] - minX)
		cz := int(area.pos[1] - minZ)
		for dz := -r; dz <= r; dz++ {
			half := r
			if !area.square {
				adz := dz
				if adz < 0 {
					adz = -adz
				}
				half = nativeCircleHalfWidth[r][adz]
				if half < 0 {
					continue
				}
			}
			rowStart := (cz+int(dz))*w + cx - int(half)
			setBitRange(s.gridBits, rowStart, int(half)*2+1)
		}
	}
}

func (s *blockAreaSet) expandMap() {
	if s.chunks == nil {
		s.chunks = make(map[ChunkPos]struct{})
	} else {
		clear(s.chunks)
	}
	for _, area := range s.unique {
		if area.radius == 0 {
			s.chunks[area.pos] = struct{}{}
			continue
		}
		if area.radius > blockAreaSetIndexMaxRadius || areaCanOverflowInt32(area) {
			continue
		}
		r := area.radius
		for dz := -r; dz <= r; dz++ {
			half := r
			if !area.square {
				adz := dz
				if adz < 0 {
					adz = -adz
				}
				half = nativeCircleHalfWidth[r][adz]
				if half < 0 {
					continue
				}
			}
			z := area.pos[1] + dz
			for dx := -half; dx <= half; dx++ {
				s.chunks[ChunkPos{area.pos[0] + dx, z}] = struct{}{}
			}
		}
	}
}

func setBitRange(dst []uint64, start, count int) {
	if count <= 0 {
		return
	}
	end := start + count
	wStart := start >> 6
	wEnd := (end - 1) >> 6
	startBit := uint(start & 63)
	endBit := uint(end & 63)
	if wStart == wEnd {
		mask := ^uint64(0) << startBit
		if endBit != 0 {
			mask &= (uint64(1) << endBit) - 1
		}
		dst[wStart] |= mask
		return
	}
	dst[wStart] |= ^uint64(0) << startBit
	for w := wStart + 1; w < wEnd; w++ {
		dst[w] = ^uint64(0)
	}
	if endBit == 0 {
		dst[wEnd] = ^uint64(0)
	} else {
		dst[wEnd] |= (uint64(1) << endBit) - 1
	}
}

// forEachGrid calls fn for every set bit in the dense grid with its linear index and ChunkPos.
func (s *blockAreaSet) forEachGrid(fn func(idx int, pos ChunkPos)) {
	w := int(s.width)
	for wi, word := range s.gridBits {
		for word != 0 {
			bit := bits.TrailingZeros64(word)
			word &= word - 1
			idx := wi<<6 + bit
			z := idx / w
			x := idx - z*w
			fn(idx, ChunkPos{s.minX + int32(x), s.minZ + int32(z)})
		}
	}
}

// contains reports whether pos lies within any area of s, with exact
// equivalence to blockColumnWithinAreas(pos, areas).
func (s *blockAreaSet) contains(pos ChunkPos) bool {
	if !s.expanded {
		return blockColumnWithinAreas(pos, s.unique)
	}
	if s.usesGrid {
		dx := pos[0] - s.minX
		dz := pos[1] - s.minZ
		if uint32(dx) < uint32(s.width) && uint32(dz) < uint32(s.height) {
			idx := int(dz)*int(s.width) + int(dx)
			if (s.gridBits[idx>>6]>>(uint(idx)&63))&1 != 0 {
				return true
			}
		}
		return len(s.large) != 0 && blockColumnWithinAreas(pos, s.large)
	}
	if _, ok := s.chunks[pos]; ok {
		return true
	}
	return len(s.large) != 0 && blockColumnWithinAreas(pos, s.large)
}

// visitChunkRectangle visits each coordinate once. Ordinary ticks use z/x
// raster order; shuffled ticks consume two bounded draws, then walk independent
// nonzero LFSR cycles for x and z. Callbacks execute inline so an earlier area's
// actors consume RNG before the following area's traversal is selected.
// Native area spans fit in unsigned bytes. Larger custom areas use the caller's
// existing fallback instead of truncating their bounds.
func visitChunkRectangle(minimum, maximum ChunkPos, shuffled bool, bounded func(int) int, visit func(ChunkPos)) bool {
	width, depth := int64(maximum[0])-int64(minimum[0])+1, int64(maximum[1])-int64(minimum[1])+1
	if width < 1 || depth < 1 || width > 255 || depth > 255 {
		return false
	}
	if !shuffled {
		for z := int64(minimum[1]); z <= int64(maximum[1]); z++ {
			for x := int64(minimum[0]); x <= int64(maximum[0]); x++ {
				visit(ChunkPos{int32(x), int32(z)})
			}
		}
		return true
	}
	xStart, zStart := uint8(bounded(255)+1), uint8(bounded(255)+1)
	x := xStart
	for {
		x = nextChunkVisitState(x)
		if int64(x) <= width {
			z := zStart
			for {
				z = nextChunkVisitState(z)
				if int64(z) <= depth {
					visit(ChunkPos{minimum[0] + int32(x) - 1, minimum[1] + int32(z) - 1})
				}
				if z == zStart {
					break
				}
			}
		}
		if x == xStart {
			break
		}
	}
	return true
}
