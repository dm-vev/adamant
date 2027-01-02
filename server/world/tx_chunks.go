package world

import (
	"math"
	"sync"

	"github.com/dm-vev/adamant/server/block/cube"
)

// chunk reads a chunk from the position passed. If a chunk at that position is
// not yet loaded, the chunk is loaded from the provider, or generated if it
// did not yet exist. Additionally, chunks newly loaded have the light in them
// calculated before they are returned.
func (tx *Tx) chunk(pos ChunkPos) *Column {
	if r := tx.region; r != nil {
		return r.columnOrVoid(tx.w, pos)
	}
	w := tx.World()
	if tx.cacheVersion != w.chunksVersion {
		tx.chunkCache.clear()
		tx.cacheVersion = w.chunksVersion
	}
	if c := tx.chunkCache.get(pos); c != nil {
		return c
	}
	c, ok := w.chunks[pos]
	if ok && c.settled {
		tx.chunkCache.put(pos, c)
		w.chunkCache.put(pos, c)
		return c
	}
	if ok {
		w.waitColumnReady(pos, c)
		c.ensureLight(w, pos)
		w.finishChunkRequest(tx, pos, c)
		if c.settled = c.Ready() && c.poisIndexed && c.circuitsIndexed; c.settled {
			delete(w.unsettled, pos)
			tx.chunkCache.put(pos, c)
			w.chunkCache.put(pos, c)
		}
		return c
	}
	c, err := w.loadChunk(pos)
	w.waitColumnReady(pos, c)
	c.ensureLight(w, pos)
	w.finishChunkRequest(tx, pos, c)
	if err != nil {
		w.log.Error("load chunk: "+err.Error(), "X", pos[0], "Z", pos[1])
	}
	return c
}

// validChunkArea checks horizontal bounds before converting to ChunkPos.
// Converting a coordinate outside the int32 chunk range would wrap it into
// an unrelated column.
func validChunkArea(lo, hi cube.Pos) bool {
	return lo[0] <= hi[0] && lo[2] <= hi[2] &&
		lo[0]>>4 >= math.MinInt32 && lo[2]>>4 >= math.MinInt32 &&
		hi[0]>>4 <= math.MaxInt32 && hi[2]>>4 <= math.MaxInt32
}

// LoadArea loads the chunks overlapping the horizontal block area from min to
// max, generating those that do not exist yet ahead of the chunks nothing
// waits for. It does not wait for them: the returned channel is closed once
// every chunk is ready, so a caller off the world goroutine can wait for an
// area without holding up the ticks of the world.
func (tx *Tx) LoadArea(min, max cube.Pos) <-chan struct{} {
	w := tx.World()
	done := make(chan struct{})
	if w.closed.Load() || !validChunkArea(min, max) {
		close(done)
		return done
	}
	if tx.region != nil {
		// Regions load no chunks: the owner starts loading them after the
		// phase.
		tx.deferToOwner(func(tx *Tx) {
			loaded := tx.LoadArea(min, max)
			go func() {
				<-loaded
				close(done)
			}()
		})
		return done
	}
	// Use wider counters so stepping past the last int32 chunk terminates.
	lo, hi := chunkPosFromBlockPos(min), chunkPosFromBlockPos(max)
	minX, minZ, maxX, maxZ := int64(lo[0]), int64(lo[1]), int64(hi[0]), int64(hi[1])
	width, length := maxX-minX+1, maxZ-minZ+1
	if width > math.MaxInt64/length {
		close(done)
		return done
	}
	pending := width * length
	var closeOnce sync.Once
	finish := func() { closeOnce.Do(func() { close(done) }) }
	ready := func(*Tx, *Column) {
		if pending--; pending == 0 {
			finish()
		}
	}
	for x := minX; x <= maxX; x++ {
		for z := minZ; z <= maxZ; z++ {
			pos := ChunkPos{int32(x), int32(z)}
			if !w.loadChunkAsyncCancel(tx, pos, ready, finish) {
				ready(tx, nil)
				continue
			}
			if w.generatorQueue != nil {
				w.generatorQueue.prioritize(pos)
			}
		}
	}
	return done
}

func (tx *Tx) ChunkLoaded(pos ChunkPos) bool {
	_, ready := tx.ChunkState(pos)
	return ready
}

// ChunkReadySignal returns a channel that is closed once the chunk at the given position finishes generation. The
// second return value is false if the chunk is not currently tracked by the world.
func (tx *Tx) ChunkReadySignal(pos ChunkPos) (<-chan struct{}, bool) {
	c, ok := tx.loadedColumn(pos)
	if !ok {
		return nil, false
	}
	return (<-chan struct{})(c.readyCh), true
}

// ChunkState reports whether a chunk at the given position is currently tracked by the world and whether it has
// finished generation. The second value is only meaningful if the first is true.
func (tx *Tx) ChunkState(pos ChunkPos) (loaded bool, ready bool) {
	c, ok := tx.loadedColumn(pos)
	if !ok {
		return false, false
	}
	if tx.region != nil {
		// A region reads settled columns only.
		return true, c.settled
	}
	return true, c.Ready()
}

// ChunkFailed reports whether the chunk at the given position is a stand-in
// for one that failed to load or whose generation panicked: an empty chunk,
// never saved, that the world serves so that nothing waits for the real one.
// It does not load the chunk.
func (tx *Tx) ChunkFailed(pos ChunkPos) bool {
	c, ok := tx.loadedColumn(pos)
	return ok && c.loadErr != nil
}

// ColumnBlockVersion returns the block version of the loaded column at pos,
// which changes whenever one of its blocks does, and false if the column is
// not loaded. It does not load the column.
func (tx *Tx) ColumnBlockVersion(pos ChunkPos) (uint64, bool) {
	c, ok := tx.loadedColumn(pos)
	if !ok {
		return 0, false
	}
	return c.blockVersion, true
}

// Light returns the light level at the position passed. This is the highest of
// the sky- and block light. The light value returned is a value in the range
// 0-15, where 0 means there is no light present, whereas 15 means the block is
// fully lit. Light does not load chunks: 0 is returned for positions in chunks
// that are not currently loaded.
func (tx *Tx) Light(pos cube.Pos) uint8 {
	return tx.light(pos)
}

// BlockLight returns the light blocks emit at pos. It does not load chunks:
// 0 is returned for positions in chunks that are not loaded.
func (tx *Tx) BlockLight(pos cube.Pos) uint8 {
	return tx.blockLight(pos)
}

// SkyLight returns the skylight level at the position passed. This light level
// is not influenced by blocks that emit light, such as torches. The light
// value, similarly to Light, is a value in the range 0-15, where 0 means no
// light is present. Unlike Light, SkyLight loads or generates the chunk at the
// position if it is not currently loaded.
func (tx *Tx) SkyLight(pos cube.Pos) uint8 {
	return tx.skyLight(pos)
}

// light returns the light level at the position passed. This is the highest of
// the sky and block light. The light value returned is a value in the range
// 0-15, where 0 means there is no light present, whereas 15 means the block is
// fully lit.
func (tx *Tx) light(pos cube.Pos) uint8 {
	w := tx.World()
	w.flushLight()
	if pos[1] < w.ra[0] {
		// Fast way out.
		w.flushLight()
		return 0
	}
	if !hasSkyLight(w.conf.Dim) {
		// Without a sky, only blocks light the world.
		return tx.blockLight(pos)
	}
	if pos[1] > w.ra[1] {
		// Above the rest of the world, so full skylight.
		w.flushLight()
		return 15
	}
	chunkPos := chunkPosFromBlockPos(pos)
	c, ok := tx.lightReadyColumn(chunkPos)
	w.flushLightAt(chunkPos, c)
	if !ok {
		return 0
	}
	return c.Light(uint8(pos[0]), int16(pos[1]), uint8(pos[2]))
}

// skyLight returns the skylight level at the position passed. This light level
// is not influenced by blocks that emit light, such as torches. The light
// value, similarly to light, is a value in the range 0-15, where 0 means no
// light is present.
func (tx *Tx) skyLight(pos cube.Pos) uint8 {
	w := tx.World()
	if pos[1] < w.ra[0] || !hasSkyLight(w.conf.Dim) {
		// Fast way out.
		w.flushLight()
		return 0
	}
	if pos[1] > w.ra[1] {
		// Above the rest of the world, so full skylight.
		w.flushLight()
		return 15
	}
	chunkPos := chunkPosFromBlockPos(pos)
	c := tx.chunk(chunkPos)
	w.flushLightAt(chunkPos, c)
	return c.SkyLight(uint8(pos[0]), int16(pos[1]), uint8(pos[2]))
}

// SetBiome sets the Biome at the position passed. If a chunk is not yet loaded
// at that position, the chunk is first loaded or generated if it could not be
// found in the world save.
func (tx *Tx) SetBiome(pos cube.Pos, b Biome) {
	tx.setBiome(pos, b)
}

// Biome reads the Biome at the position passed. If a chunk is not yet loaded
// at that position, the chunk is loaded, or generated if it could not be found
// in the world save, and the Biome returned.
func (tx *Tx) Biome(pos cube.Pos) Biome {
	return tx.biome(pos)
}

// biome reads the Biome at the position passed. If a chunk is not yet loaded
// at that position, the chunk is loaded, or generated if it could not be found
// in the world save, and the Biome returned.
func (tx *Tx) biome(pos cube.Pos) Biome {
	if pos.OutOfBounds(tx.Range()) {
		// Fast way out.
		return ocean()
	}
	id := int(tx.chunk(chunkPosFromBlockPos(pos)).Biome(uint8(pos[0]), int16(pos[1]), uint8(pos[2])))
	b, ok := BiomeByID(id)
	if !ok {
		tx.World().log.Error("biome not found by ID", "ID", id)
		return unknownBiome{id: id}
	}
	return b
}

// setBiome sets the Biome at the position passed. If a chunk is not yet loaded
// at that position, the chunk is first loaded or generated if it could not be
// found in the world save.
func (tx *Tx) setBiome(pos cube.Pos, b Biome) {
	if pos.OutOfBounds(tx.Range()) {
		// Fast way out.
		return
	}
	if tx.region != nil && !tx.regionWrites(pos) {
		tx.deferToOwner(func(tx *Tx) { tx.setBiome(pos, b) })
		return
	}
	c := tx.chunk(chunkPosFromBlockPos(pos))
	c.setModified()
	c.SetBiome(uint8(pos[0]), int16(pos[1]), uint8(pos[2]), uint32(b.EncodeBiome()))
	c.invalidateNetworkBiomePayload()
}
