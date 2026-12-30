package world

// SlotKey names a set of encoded payloads of columns that an adapter keeps
// apart from the others in the caches of columns: those of the clients that
// name blocks alike, for one. A column keeps the payloads of each key it is
// asked for apart, and each change of the column clears those of every key
// alike, as it clears its own. Keys compare by pointer: make one with
// NewSlotKey for each set and keep it.
type SlotKey struct{ name string }

// NewSlotKey returns a new key, of a name that names it in messages alone.
func NewSlotKey(name string) *SlotKey { return &SlotKey{name: name} }

// String returns the name of the key.
func (k *SlotKey) String() string { return k.name }

// ColumnCache holds the encoded payloads of a column of one SlotKey that
// depend on how blocks are named: those of its sub-chunks and of the whole
// chunk. Those of biomes, block entities and height maps, which do not, are
// the column's alone (Column.CachedNetworkBiomePayload and the others).
// A ColumnCache is used as the column it is of is, by the owner of its
// world.
type ColumnCache struct {
	col       *Column
	subChunks []cachedBlockEntityPayload
	full      cachedBlockEntityPayload
}

// Cache returns the cache of the column for a key, made the first time;
// that of nil is the one the methods of the column itself fill, such as
// CacheNetworkSubChunkPayload.
func (c *Column) Cache(k *SlotKey) *ColumnCache {
	if k == nil {
		if c.ownCache.col == nil {
			c.ownCache.col = c
		}
		return &c.ownCache
	}
	if cache, ok := c.caches[k]; ok {
		return cache
	}
	if c.caches == nil {
		c.caches = make(map[*SlotKey]*ColumnCache, 1)
	}
	cache := &ColumnCache{col: c}
	c.caches[k] = cache
	return cache
}

// CachedNetworkSubChunkPayload returns the cached encoded network payload
// of a sub-chunk.
func (c *ColumnCache) CachedNetworkSubChunkPayload(ind int16) ([]byte, bool) {
	if ind < 0 || int(ind) >= len(c.subChunks) {
		return nil, false
	}
	payload := c.subChunks[ind]
	if payload.ready {
		if c.col != nil {
			c.col.touchWireCache()
		}
		return payload.payload, true
	}
	return payload.payload, false
}

// CacheNetworkSubChunkPayload stores the encoded network payload of a
// sub-chunk.
func (c *ColumnCache) CacheNetworkSubChunkPayload(ind int16, payload []byte) {
	if ind < 0 {
		return
	}
	c.subChunks = ensureSubChunkSlice(c.subChunks, c.col, ind)
	var oldLen int
	if prev := c.subChunks[ind]; prev.ready {
		oldLen = len(prev.payload)
	}
	c.subChunks[ind] = cachedBlockEntityPayload{payload: payload, ready: true}
	if c.col != nil {
		c.col.recordWireDelta(int64(len(payload)) - int64(oldLen))
	}
}

// CachedFullChunkPayload returns the cached full chunk raw payload.
func (c *ColumnCache) CachedFullChunkPayload() ([]byte, bool) {
	if c.full.ready {
		if c.col != nil {
			c.col.touchWireCache()
		}
		return c.full.payload, true
	}
	return c.full.payload, false
}

// CacheFullChunkPayload stores the full chunk raw payload.
func (c *ColumnCache) CacheFullChunkPayload(payload []byte) {
	var oldLen int
	if c.full.ready {
		oldLen = len(c.full.payload)
	}
	c.full = cachedBlockEntityPayload{payload: payload, ready: true}
	if c.col != nil {
		c.col.recordWireDelta(int64(len(payload)) - int64(oldLen))
	}
}

// invalidateSubChunk clears the full-chunk payload and the single sub-chunk
// payload at subIdx, returning the total payload bytes freed.
func (c *ColumnCache) invalidateSubChunk(subIdx int16) int64 {
	var freed int64
	if subIdx >= 0 && int(subIdx) < len(c.subChunks) {
		if p := c.subChunks[subIdx]; p.ready {
			freed += int64(len(p.payload))
			c.subChunks[subIdx] = cachedBlockEntityPayload{}
		}
	}
	if c.full.ready {
		freed += int64(len(c.full.payload))
		c.full = cachedBlockEntityPayload{}
	}
	return freed
}

// invalidateFullChunkCaches clears cached full-chunk network payloads on the
// column (for example after lighting changes without block changes).
func (c *Column) invalidateFullChunkCaches() {
	var freed int64
	if c.ownCache.full.ready {
		freed += int64(len(c.ownCache.full.payload))
		c.ownCache.full = cachedBlockEntityPayload{}
	}
	for _, cache := range c.caches {
		if cache.full.ready {
			freed += int64(len(cache.full.payload))
			cache.full = cachedBlockEntityPayload{}
		}
	}
	if freed > 0 {
		c.recordWireDelta(-freed)
	}
}

// invalidate clears the payload of the chunk, and those of the sub-chunks
// if subChunks is set, returning the total payload bytes freed.
func (c *ColumnCache) invalidate(subChunks bool) int64 {
	var freed int64
	if subChunks && len(c.subChunks) > 0 {
		for i, p := range c.subChunks {
			if p.ready {
				freed += int64(len(p.payload))
				c.subChunks[i] = cachedBlockEntityPayload{}
			}
		}
	}
	if c.full.ready {
		freed += int64(len(c.full.payload))
		c.full = cachedBlockEntityPayload{}
	}
	return freed
}

// clearAll releases the sub-chunk map and full payload on eviction or unload.
func (c *ColumnCache) clearAll() {
	c.subChunks = nil
	c.full = cachedBlockEntityPayload{}
}
