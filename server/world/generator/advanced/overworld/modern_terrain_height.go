package overworld

import (
	"container/list"
	"math"
	"sync"

	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
)

func (g *Overworld) chunkHeight(c *chunk.Chunk, lx, lz uint8, oceanFloor bool) int32 {
	for y := int32(c.HighestBlock(lx, lz)); y >= modernMinY; y-- {
		rid := c.Block(lx, int16(y), lz, 0)
		if rid == g.airRID {
			continue
		}
		if !oceanFloor || g.blocksMotionInHeightmap(rid) {
			return y + 1
		}
	}
	return modernMinY
}

const rawHeightCacheShards = 16

type rawHeightKey struct {
	pos        world.ChunkPos
	oceanFloor bool
}

type rawHeightEntry struct {
	key     rawHeightKey
	heights [256]int16
}

type rawHeightFlight struct {
	done    chan struct{}
	entry   *rawHeightEntry
	failure any
}

type rawHeightShard struct {
	mu      sync.Mutex
	cap     int
	order   *list.List
	index   map[rawHeightKey]*list.Element
	flights map[rawHeightKey]*rawHeightFlight
}

type rawHeightCache struct {
	shards [rawHeightCacheShards]rawHeightShard
}

func newRawHeightCache(capacity int) *rawHeightCache {
	perShard := max((capacity+rawHeightCacheShards-1)/rawHeightCacheShards, 1)
	c := &rawHeightCache{}
	for i := range c.shards {
		c.shards[i] = rawHeightShard{
			cap:     perShard,
			order:   list.New(),
			index:   make(map[rawHeightKey]*list.Element, perShard),
			flights: make(map[rawHeightKey]*rawHeightFlight),
		}
	}
	return c
}

func (c *rawHeightCache) shard(key rawHeightKey) *rawHeightShard {
	h := uint32(key.pos[0])*0x9e3779b1 ^ uint32(key.pos[1])*0x85ebca77
	if key.oceanFloor {
		h ^= 0x27d4eb2d
	}
	return &c.shards[(h^(h>>15))%rawHeightCacheShards]
}

func (c *rawHeightCache) clear() {
	if c == nil {
		return
	}
	for i := range c.shards {
		s := &c.shards[i]
		s.mu.Lock()
		s.order = list.New()
		s.index = make(map[rawHeightKey]*list.Element, s.cap)
		s.mu.Unlock()
	}
}

func (c *rawHeightCache) load(key rawHeightKey, build func() *rawHeightEntry) *rawHeightEntry {
	s := c.shard(key)
	s.mu.Lock()
	if elem, ok := s.index[key]; ok {
		s.order.MoveToFront(elem)
		entry := elem.Value.(*rawHeightEntry)
		s.mu.Unlock()
		return entry
	}
	if flight, ok := s.flights[key]; ok {
		s.mu.Unlock()
		<-flight.done
		if flight.failure != nil {
			panic(flight.failure)
		}
		return flight.entry
	}
	flight := &rawHeightFlight{done: make(chan struct{})}
	s.flights[key] = flight
	s.mu.Unlock()

	func() {
		defer func() { flight.failure = recover() }()
		flight.entry = build()
	}()

	s.mu.Lock()
	delete(s.flights, key)
	if flight.failure == nil {
		if elem, ok := s.index[key]; ok {
			s.order.MoveToFront(elem)
			elem.Value = flight.entry
		} else {
			elem := s.order.PushFront(flight.entry)
			s.index[key] = elem
			if s.order.Len() > s.cap {
				if tail := s.order.Back(); tail != nil {
					s.order.Remove(tail)
					delete(s.index, tail.Value.(*rawHeightEntry).key)
				}
			}
		}
	}
	close(flight.done)
	s.mu.Unlock()
	if flight.failure != nil {
		panic(flight.failure)
	}
	return flight.entry
}

// rawBaseHeight computes raw base-terrain heights without allocating a full
// 98,304-block chunk while matching chunkHeight on rawCache hits, including
// solid aquifer barriers for ocean-floor queries.
func (g *Overworld) rawBaseHeight(pos world.ChunkPos, lx, lz uint8, oceanFloor bool) int32 {
	key := rawHeightKey{pos: pos, oceanFloor: oceanFloor}
	entry := g.rawHeights.load(key, func() *rawHeightEntry {
		work := g.acquireTerrainScratch()
		defer g.releaseTerrainScratch(work)
		baseX, baseZ := pos[0]*16, pos[1]*16
		work.lattice.PrepareRaw(g.noise, baseX, baseZ)
		work.aquifer.Prepare(g.noise, baseX, baseZ)
		aquiferSkipAbove := work.aquifer.SkipAbove()
		skipAirY := max(aquiferSkipAbove, int32(62))
		out := &rawHeightEntry{key: key}
		for i := range out.heights {
			out.heights[i] = math.MinInt16
		}
		remaining := 256
		for subIdx := 23; subIdx >= 0 && remaining > 0; subIdx-- {
			subMinY := int32(modernMinY) + int32(subIdx)*16
			work.lattice.FillSubChunkDensities(subIdx, &work.densities)
			for z := range int32(16) {
				worldZ := baseZ + z
				for x := range int32(16) {
					idx := int(x)<<4 | int(z)
					if out.heights[idx] != math.MinInt16 {
						continue
					}
					worldX := baseX + x
					colOff := int(x)<<8 | int(z)<<4
					for ly := int32(15); ly >= 0; ly-- {
						y := subMinY + ly
						d := work.densities[colOff|int(ly)]
						if d > 0 {
							out.heights[idx] = int16(y + 1)
							remaining--
							break
						}
						if oceanFloor {
							if y <= aquiferSkipAbove && y >= -54 {
								if mat, _ := work.aquifer.Substance(worldX, y, worldZ, float64(d)); mat == vanilla.AquiferSolid {
									out.heights[idx] = int16(y + 1)
									remaining--
									break
								}
							}
							continue
						}
						if y <= skipAirY {
							if y < -54 {
								out.heights[idx] = int16(y + 1)
								remaining--
								break
							}
							if mat, _ := work.aquifer.Substance(worldX, y, worldZ, float64(d)); mat != vanilla.AquiferAir {
								out.heights[idx] = int16(y + 1)
								remaining--
								break
							}
						}
					}
				}
			}
		}
		for i, h := range out.heights {
			if h == math.MinInt16 {
				out.heights[i] = modernMinY
			}
		}
		return out
	})
	return int32(entry.heights[int(lx)<<4|int(lz)])
}

func (g *Overworld) blocksMotionInHeightmap(rid uint32) bool {
	if rid == g.stoneRID {
		return true
	}
	if rid == g.airRID || rid == g.waterRID || rid == g.lavaRID {
		return false
	}
	if value, ok := g.motionBlocking.Load(rid); ok {
		return value.(bool)
	}
	state, err := world.CanonicalState(world.DefaultBlockRegistry, world.NativeState{Block: rid, Liquid: g.airRID})
	if err != nil {
		panic(err)
	}
	matches, err := gamedata.BlockTagContains("minecraft:blocks_motion_in_heightmap", state.Name)
	if err != nil {
		panic(err)
	}
	g.motionBlocking.Store(rid, matches)
	return matches
}
