package chunk

import (
	"sync"

	"github.com/dm-vev/adamant/server/block/cube"
)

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
		for _, pos := range changed {
			if !a.inside(pos) {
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

// relightPosPool holds scratch position slices for RelightOptions sky column scans.
var relightPosPool = sync.Pool{New: func() any { s := make([]cube.Pos, 0, 512); return &s }}
