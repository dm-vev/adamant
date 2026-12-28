package world

import (
	"math"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/parallel"
	"github.com/dm-vev/adamant/server/world/chunk"
)

// cellLightAt returns the light properties of the blocks of the column c at
// pos, as the light engine reads them.
func (w *World) cellLightAt(c *Column, pos cube.Pos) chunk.LightProperties {
	x, y, z := uint8(pos[0]), int16(pos[1]), uint8(pos[2])
	fg, bg := c.Block(x, y, z, 0), c.Block(x, y, z, 1)
	if lr, ok := w.conf.Blocks.(chunk.LightRegistry); ok {
		return lr.LightProperties(0, fg, bg)
	}
	br := w.conf.Blocks
	return chunk.LightProperties{
		Emission:  max(br.LightBlock(fg), br.LightBlock(bg)),
		Dampening: max(br.FilteringBlock(fg), br.FilteringBlock(bg)),
	}
}

// clearPendingLightChunk drops any queued light updates for pos.
func (w *World) clearPendingLightChunk(pos ChunkPos) {
	if w.pendingSingleValid && w.pendingSinglePos == pos {
		w.pendingSingleValid = false
		w.pendingSingleN = 0
	}
	delete(w.pendingLight, pos)
}

// relightIfChanged queues the light around pos to be updated if the blocks
// there now affect light differently than before.
func (w *World) relightIfChanged(c *Column, pos cube.Pos, before chunk.LightProperties) {
	after := w.cellLightAt(c, pos)
	if after == before {
		return
	}
	skyChanged := hasSkyLight(w.conf.Dim) && (after.Dampening != before.Dampening ||
		after.Occlusion != before.Occlusion ||
		after.Partial != before.Partial ||
		(after.Partial != 0 && after.State != before.State))
	centre := chunkPosFromBlockPos(pos)
	if len(w.pendingLight) == 0 {
		if !w.pendingSingleValid {
			w.pendingSingleValid = true
			w.pendingSinglePos = centre
			w.pendingSingleSky = skyChanged
			w.pendingSingleBuf[0] = pos
			w.pendingSingleN = 1
			return
		}
		if w.pendingSinglePos == centre && w.pendingSingleN < len(w.pendingSingleBuf) {
			w.pendingSingleBuf[w.pendingSingleN] = pos
			w.pendingSingleN++
			w.pendingSingleSky = w.pendingSingleSky || skyChanged
			return
		}
		if w.pendingLight == nil {
			w.pendingLight = make(map[ChunkPos]pendingChunkLight, 4)
		}
		promoted := make([]cube.Pos, w.pendingSingleN, max(w.pendingSingleN+1, 8))
		copy(promoted, w.pendingSingleBuf[:w.pendingSingleN])
		w.pendingLight[w.pendingSinglePos] = pendingChunkLight{positions: promoted, sky: w.pendingSingleSky}
		w.pendingSingleValid = false
		w.pendingSingleN = 0
	}
	entry := w.pendingLight[centre]
	entry.positions = append(entry.positions, pos)
	entry.sky = entry.sky || skyChanged
	w.pendingLight[centre] = entry
}

// flushLight brings the light up to date with the blocks changed since it
// last was. Changes are relit together per chunk, so that many blocks
// changed at once, as a floor being laid, are relit in one go.
func (w *World) flushLight() {
	if w.inRegionPhase() {
		// Light spreads across the columns of regions: the owner brings it
		// up to date after the phase, and regions read it as it was.
		return
	}
	w.flushSpreads()
	if w.pendingSingleValid {
		centre := w.pendingSinglePos
		sky := w.pendingSingleSky
		var posBuf [8]cube.Pos
		n := w.pendingSingleN
		copy(posBuf[:n], w.pendingSingleBuf[:n])
		w.pendingSingleValid = false
		w.pendingSingleN = 0
		var areaBuf [9]*chunk.Chunk
		if chunks, base, ok := w.relightAreaInto(centre, areaBuf[:0]); ok {
			chunk.LightArea(chunks, int(base[0]), int(base[1])).RelightOptions(posBuf[:n], true, sky)
			w.notifyRelightArea(base, chunks)
		}
		return
	}
	if len(w.pendingLight) == 0 {
		return
	}
	pending := w.pendingLight
	w.pendingLight = nil
	if len(pending) == 1 {
		for centre, entry := range pending {
			var areaBuf [9]*chunk.Chunk
			if chunks, base, ok := w.relightAreaInto(centre, areaBuf[:0]); ok {
				chunk.LightArea(chunks, int(base[0]), int(base[1])).RelightOptions(entry.positions, true, entry.sky)
				w.notifyRelightArea(base, chunks)
			}
		}
		return
	}
	if w.relightTogether(pending) {
		return
	}
	// The changes of each chunk are relit in an area of it and the chunks
	// around it. Areas of chunks at the same coordinates modulo 3 share no
	// chunk, so each such class is relit on all cores while the owner
	// waits, as flushSpreads spreads.
	var classes [9][]pendingRelight
	for centre, entry := range pending {
		if relight, ok := w.relightArea(centre, entry.positions, entry.sky); ok {
			class := (centre[0]%3+3)%3*3 + (centre[1]%3+3)%3
			classes[class] = append(classes[class], relight)
		}
	}
	notified := make(map[ChunkPos]struct{})
	for _, relights := range classes {
		parallel.For(len(relights), 1, func(i int) {
			r := relights[i]
			chunk.LightArea(r.chunks, int(r.base[0]), int(r.base[1])).RelightOptions(r.changed, true, r.sky)
		})
		for _, r := range relights {
			collectLightAreaCoords(r.base, len(r.chunks), notified)
		}
	}
	w.notifyLightCoords(notified)
}

// lightAreaWidth returns the side length of a square LightArea slice.
func lightAreaWidth(n int) int32 {
	if n == 9 {
		return 3
	}
	if n == 1 {
		return 1
	}
	return int32(math.Sqrt(float64(n)))
}

// collectLightAreaCoords inserts every chunk position covered by a square
// LightArea starting at base into dst.
func collectLightAreaCoords(base ChunkPos, n int, dst map[ChunkPos]struct{}) {
	width := lightAreaWidth(n)
	for z := range width {
		for x := range width {
			dst[ChunkPos{base[0] + x, base[1] + z}] = struct{}{}
		}
	}
}

// notifyRelightArea invalidates keyed wire payloads and notifies lightViewers
// for every loaded chunk in the relit square LightArea starting at base.
func (w *World) notifyRelightArea(base ChunkPos, chunks []*chunk.Chunk) {
	width := lightAreaWidth(len(chunks))
	for z := range width {
		for x := range width {
			p := ChunkPos{base[0] + x, base[1] + z}
			if col, ok := w.chunks[p]; ok {
				w.notifyChunkLight(p, col)
			}
		}
	}
}

// pendingRelight holds the changes of a chunk and the chunks of the area
// they are relit in, from the chunk at base.
type pendingRelight struct {
	chunks  []*chunk.Chunk
	base    ChunkPos
	changed []cube.Pos
	sky     bool
}

// flushLightAt brings the light up to date for reading it in the column c,
// which may be nil, at pos, as flushLight does, first spreading the light
// deferred around it unless its entities tick, near which light is never
// deferred.
func (w *World) flushLightAt(pos ChunkPos, c *Column) {
	if len(w.deferredSpreads) != 0 && (c == nil || !w.entitiesTick(c)) && !w.inRegionPhase() {
		w.undeferSpreadsNear(pos)
	}
	w.flushLight()
}

// maxRelightArea is the most chunks across the changes of several chunks
// may span to be relit as one area.
const maxRelightArea = 8

// relightTogether relights the changes of several chunks in one area that
// spans them and the chunks around them, so that light removed by the
// change of one chunk is not spread back and removed again by that of its
// neighbour. It reports false, relighting nothing, if the changes span too
// many chunks or the area is not all lit.
func (w *World) relightTogether(pending map[ChunkPos]pendingChunkLight) bool {
	minX, minZ, maxX, maxZ := int32(math.MaxInt32), int32(math.MaxInt32), int32(math.MinInt32), int32(math.MinInt32)
	totalPos := 0
	anySky := false
	for pos, entry := range pending {
		minX, minZ = min(minX, pos[0]), min(minZ, pos[1])
		maxX, maxZ = max(maxX, pos[0]), max(maxZ, pos[1])
		totalPos += len(entry.positions)
		anySky = anySky || entry.sky
	}
	size := max(int64(maxX)-int64(minX), int64(maxZ)-int64(minZ)) + 1
	if size > maxRelightArea {
		return false
	}
	// A square area with a margin of a chunk, which light changes reach.
	width := int32(size) + 2
	baseX, baseZ := minX-1, minZ-1
	area := make([]*chunk.Chunk, 0, width*width)
	for z := int32(0); z < width; z++ {
		for x := int32(0); x < width; x++ {
			col, ok := w.chunks[ChunkPos{baseX + x, baseZ + z}]
			if !ok || !col.Ready() || !col.lightReady.Load() {
				return false
			}
			area = append(area, col.Chunk)
		}
	}
	changed := make([]cube.Pos, 0, totalPos)
	for _, entry := range pending {
		changed = append(changed, entry.positions...)
	}
	chunk.LightArea(area, int(baseX), int(baseZ)).RelightOptions(changed, true, anySky)
	w.notifyRelightArea(ChunkPos{baseX, baseZ}, area)
	return true
}

// relightAreaInto populates dst (which should have capacity >= 9) with the
// chunks of the area around centre, returning the populated slice and base pos.
func (w *World) relightAreaInto(centre ChunkPos, dst []*chunk.Chunk) ([]*chunk.Chunk, ChunkPos, bool) {
	col, ok := w.chunks[centre]
	if !ok || !col.lightReady.Load() {
		return nil, ChunkPos{}, false
	}
	area := dst[:0]
	for z := int32(-1); z <= 1; z++ {
		for x := int32(-1); x <= 1; x++ {
			neighbour, ok := w.chunks[ChunkPos{centre[0] + x, centre[1] + z}]
			if !ok || !neighbour.Ready() || !neighbour.lightReady.Load() {
				area = append(area[:0], col.Chunk)
				return area, centre, true
			}
			area = append(area, neighbour.Chunk)
		}
	}
	return area, ChunkPos{centre[0] - 1, centre[1] - 1}, true
}

// relightArea returns the area to relight the changes at positions in the
// chunk at centre in, whose blocks changed in the light they emit or filter,
// or false if the light of the chunk is yet to be filled from its blocks.
// Light crosses into neighbouring chunks if they are lit; otherwise it is
// spread to them once they are, by spreadLight.
func (w *World) relightArea(centre ChunkPos, changed []cube.Pos, sky bool) (pendingRelight, bool) {
	chunks, base, ok := w.relightAreaInto(centre, make([]*chunk.Chunk, 0, 9))
	if !ok {
		return pendingRelight{}, false
	}
	return pendingRelight{chunks: chunks, base: base, changed: changed, sky: sky}, true
}

// relightChunks recomputes the light of the chunks passed after many of
// their blocks changed at once, and of the chunks around them that their
// light reaches into.
func (w *World) relightChunks(changed []ChunkPos) {
	refill := make(map[ChunkPos]struct{}, len(changed)*9)
	for _, pos := range changed {
		for x := int32(-1); x <= 1; x++ {
			for z := int32(-1); z <= 1; z++ {
				refill[ChunkPos{pos[0] + x, pos[1] + z}] = struct{}{}
			}
		}
	}
	type fill struct {
		pos ChunkPos
		c   *chunk.Chunk
	}
	fills := make([]fill, 0, len(refill))
	for pos := range refill {
		// Filling the chunk takes in every change pending in it.
		w.clearPendingLightChunk(pos)
		col, ok := w.chunks[pos]
		if !ok || !col.lightReady.Load() {
			continue
		}
		fills = append(fills, fill{pos: pos, c: col.Chunk})
	}
	// Each chunk is filled on its own, so they are filled on all cores.
	parallel.For(len(fills), 1, func(i int) {
		chunk.LightArea([]*chunk.Chunk{fills[i].c}, int(fills[i].pos[0]), int(fills[i].pos[1])).Fill()
	})
	spread := make(map[ChunkPos]struct{}, len(fills)*2)
	for _, f := range fills {
		for x := int32(-1); x <= 1; x++ {
			for z := int32(-1); z <= 1; z++ {
				spread[ChunkPos{f.pos[0] + x, f.pos[1] + z}] = struct{}{}
			}
		}
	}
	for pos := range spread {
		if _, ok := w.chunks[pos]; ok {
			w.spreadLight(pos)
		}
	}
	w.flushSpreads()
	for _, f := range fills {
		if col, ok := w.chunks[f.pos]; ok {
			w.notifyChunkLight(f.pos, col)
		}
	}
}

// LightBlockedInto ports LightEngine.getLightBlockInto for light passing
// from the block at pos into its neighbour on the face passed: 16 where the
// faces of the two blocks occlude it, or else the dampening of the
// neighbour.
func (tx *Tx) LightBlockedInto(pos cube.Pos, face cube.Face) int {
	w := tx.World()
	to := pos.Side(face)
	if to.OutOfBounds(w.Range()) || pos.OutOfBounds(w.Range()) {
		return 0
	}
	from, into := w.cellLightAt(tx.chunk(chunkPosFromBlockPos(pos)), pos), w.cellLightAt(tx.chunk(chunkPosFromBlockPos(to)), to)
	if chunk.FacesOcclude(from, into, face) {
		return 16
	}
	return int(into.Dampening)
}
