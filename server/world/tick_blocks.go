package world

import (
	"math/rand/v2"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/parallel"
	"github.com/dm-vev/adamant/server/world/chunk"
)

const maxNeighbourUpdatesPerTick = 16384

// performNeighbourUpdates performs all block updates that came as a result of a neighbouring block being changed.
func (t ticker) performNeighbourUpdates(tx *Tx, tick int64) {
	w := tx.World()
	// Charge deferred entries to the same work budget: a generating chunk must
	// not turn a bounded batch into a scan of the entire backlog.
	deferred := w.deferredNeighbours[:0]
	for examined := 0; examined >= 0; {
		examined = neighbourUpdatesFrom(tx, tick, examined, &deferred)
	}
	// Leave unexamined and newly produced work ahead of generating entries.
	for _, update := range deferred {
		w.neighbourUpdates.push(update)
	}
	w.deferredNeighbours = deferred[:0]
}

// neighbourUpdatesFrom performs the neighbour updates of the queue, examined
// of the batch done already, and returns -1 once the batch is done. A panic
// ends it early: the update, already out of the queue, is skipped and blamed
// on its block, and the count with it returned, so that one recover covers
// the batch.
func neighbourUpdatesFrom(tx *Tx, tick int64, examined int, deferred *[]neighbourUpdate) (next int) {
	w := tx.w
	// pos is the position of the update, ticking the block, or the liquid
	// in it, whose update runs, nil before one does.
	var (
		pos     cube.Pos
		ticking Block
	)
	defer func() {
		if r := recover(); r != nil {
			w.blockPanicked(FaultNeighbourUpdate, tick, pos, w.blockFaultType(ticking), r)
			next = examined + 1
		}
	}()
	for ; examined < maxNeighbourUpdatesPerTick && w.neighbourUpdates.count != 0; examined++ {
		update := w.neighbourUpdates.pop()
		changedNeighbour := update.neighbour
		pos, ticking = update.pos, nil
		b, ready := tx.BlockLoaded(pos)
		if !ready {
			if loaded, ready := tx.ChunkState(chunkPosFromBlockPos(pos)); loaded && !ready {
				*deferred = append(*deferred, update)
			}
			continue
		}
		if ticker, ok := b.(NeighbourUpdateTicker); ok {
			ticking = b
			if len(w.blockFaults.m) == 0 || !w.blockQuarantined(pos, b) {
				ticker.NeighbourUpdateTick(pos, changedNeighbour, tx)
			}
		}
		if liquid, ok := tx.additionalLiquid(pos); ok {
			if ticker, ok := liquid.(NeighbourUpdateTicker); ok {
				ticking = liquid
				if len(w.blockFaults.m) == 0 || !w.blockQuarantined(pos, liquid) {
					ticker.NeighbourUpdateTick(pos, changedNeighbour, tx)
				}
			}
		}
	}
	return -1
}

// randomTicksFrom runs the random ticks of the blocks at positions from i on
// and returns -1 once done. A panic ends it early: the tick is skipped and
// blamed on its block, and the index after it returned, so that one recover
// covers the random ticks of a column.
func randomTicksFrom(tx *Tx, tick int64, positions []cube.Pos, i int) (next int) {
	w := tx.w
	// ticking is the block whose random tick runs, nil before it does.
	var ticking Block
	defer func() {
		if r := recover(); r != nil {
			w.blockPanicked(FaultRandomTick, tick, positions[i], w.blockFaultType(ticking), r)
			next = i + 1
		}
	}()
	for ; i < len(positions); i++ {
		pos := positions[i]
		ticking = nil
		b := tx.Block(pos)
		rb, ok := b.(RandomTicker)
		if !ok {
			continue
		}
		ticking = b
		if len(w.blockFaults.m) != 0 && w.blockQuarantined(pos, b) {
			continue
		}
		rb.RandomTick(pos, tx, w.r)
	}
	return -1
}

// randomTickScan is a column whose blocks tick randomly this tick: its sub
// chunks and the indices of those that may hold blocks that do.
type randomTickScan struct {
	pos     ChunkPos
	sub     []*chunk.SubChunk
	indices []int
}

// randomTickBatch is how many columns a worker scans for blocks that tick
// randomly at once.
const randomTickBatch = 16

// findRandomTicks appends to positions those of the blocks of the columns
// passed that tick randomly this tick, in the order of the columns. As
// Java's ServerLevel.tickChunk, each column picks speed positions in each of
// its sub chunks that may hold such blocks, here from a random stream of its
// own seeded by seed and its position, so that the columns are scanned on
// all cores. Like Java, it keeps a position for the sub chunks above until
// it finds a block that ticks.
func (w *World) findRandomTicks(positions []cube.Pos, scan []randomTickScan, speed int, seed uint64) []cube.Pos {
	batches := (len(scan) + randomTickBatch - 1) / randomTickBatch
	found := w.scratchRandomFound
	for len(found) < batches {
		found = append(found, nil)
	}
	blocks, minSubY := w.conf.Blocks, w.Range().Min()>>4
	parallel.For(batches, 1, func(b int) {
		batch := found[b][:0]
		for _, s := range scan[b*randomTickBatch : min((b+1)*randomTickBatch, len(scan))] {
			g := randomTickStream{state: seed ^ uint64(uint32(s.pos[0]))<<32 ^ uint64(uint32(s.pos[1]))}
			cx, cz := int(s.pos[0])<<4, int(s.pos[1])<<4
			for range speed {
				x, y, z := g.uint4(), g.uint4(), g.uint4()
				for _, subIndex := range s.indices {
					// Blocks with block entities tick through them, so
					// random tickers are read without theirs.
					if rid := s.sub[subIndex].Layers()[0].At(x, y, z); blocks.RandomTickBlock(rid) {
						batch = append(batch, cube.Pos{cx + int(x), (subIndex+minSubY)<<4 + int(y), cz + int(z)})
						x, y, z = g.uint4(), g.uint4(), g.uint4()
					}
				}
			}
		}
		found[b] = batch
	})
	for b := range batches {
		positions = append(positions, found[b]...)
	}
	w.scratchRandomFound = found
	return positions
}

// randomTickStream is a SplitMix64 stream of the random positions a column
// picks for random ticks.
type randomTickStream struct {
	state, bits uint64
	n           uint8
}

// uint4 returns a random number below 16.
func (g *randomTickStream) uint4() uint8 {
	if g.n == 0 {
		g.state += 0x9e3779b97f4a7c15
		z := g.state
		z = (z ^ z>>30) * 0xbf58476d1ce4e5b9
		z = (z ^ z>>27) * 0x94d049bb133111eb
		g.bits, g.n = z^z>>31, 16
	}
	v := uint8(g.bits & 15)
	g.bits >>= 4
	g.n--
	return v
}

// LevelChunk::tickBlockEntities (client 0x32cb7a3..0x32cb839) makes a copy of
// the actor vector, then performs a forward Fisher-Yates shuffle using a raw
// unsigned 32-bit random value modulo i+1. Each chunk is shuffled separately.
func appendShuffledBlockEntities[T any](dst, positions []T, r interface{ Uint32() uint32 }) []T {
	start := len(dst)
	dst = append(dst, positions...)
	for i := 1; i < len(positions); i++ {
		j := int(r.Uint32() % uint32(i+1))
		dst[start+i], dst[start+j] = dst[start+j], dst[start+i]
	}
	return dst
}

// tickBlockEntityRefs ticks the block entities of refs. A panic of one is
// blamed on it and the pass goes on with the next, so that one recover
// covers the pass of a column.
func tickBlockEntityRefs(tx *Tx, tick int64, refs []blockEntityTickRef) {
	for i := 0; i >= 0; {
		i = tickBlockEntityRefsFrom(tx, tick, refs, i)
	}
}

// tickBlockEntityRefsFrom ticks the block entities of refs from i on and
// returns -1 once done. A panic ends it early: the block entity is blamed
// and the index after it returned.
func tickBlockEntityRefsFrom(tx *Tx, tick int64, refs []blockEntityTickRef, i int) (next int) {
	defer func() {
		if r := recover(); r != nil {
			tx.w.blockEntityPanicked(tick, refs[i], r)
			next = i + 1
		}
	}()
	for ; i < len(refs); i++ {
		ref := refs[i]
		c := tx.chunk(chunkPosFromBlockPos(ref.pos))
		// Native storage rechecks the saved actor component pointer after the
		// shuffle. An actor replaced during an earlier callback waits a tick.
		if c.tickerBlockEntityVersions[ref.pos] != ref.version {
			continue
		}
		if len(c.faultyActors) != 0 && tx.w.actorQuarantined(c, ref) {
			continue
		}
		if tb, ok := c.BlockEntities[ref.pos].(TickerBlock); ok {
			c.touch()
			tb.Tick(tick, ref.pos, tx)
		}
	}
	return -1
}

type randUint4 struct {
	x uint64
	n uint8
}

// uint4 returns a random uint4.
func (g *randUint4) uint4(r *rand.Rand) uint8 {
	if g.n == 0 {
		g.x = r.Uint64()
		g.n = 16
	}
	val := g.x & 0b1111

	g.x >>= 4
	g.n--
	return uint8(val)
}
