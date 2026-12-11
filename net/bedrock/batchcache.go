package bedrock

import (
	"bytes"
	"hash/maphash"
	"sync"
)

const (
	// batchCacheShards is the number of independent shards (power of two).
	batchCacheShards = 32
	// batchCacheWays is the associativity per shard (128 entries total).
	batchCacheWays = 4
	// batchCacheMaxBody skips caching single batches larger than 64 KiB so
	// rare oversized batches do not churn or bloat the cache.
	batchCacheMaxBody = 64 << 10
	// batchCacheShardMaxBytes caps retained bytes per shard (~3 MiB across
	// 32 shards), while still allowing one entry up to batchCacheMaxBody.
	batchCacheShardMaxBytes = 96 << 10
	// batchCacheShrinkAbove is the capacity threshold above which a slot's
	// backing array is replaced if it is more than twice the new entry's size.
	batchCacheShrinkAbove = 8 << 10
)

// BatchCache keeps the last batches the connections sharing it compressed,
// so that a body that many send alike, as the moves of the entities around
// a crowd on one tick, is compressed once for all of them. A batch is taken
// by the algorithm byte it starts with, whatever level of the algorithm
// compressed it, as any decompresses alike. Its methods are safe for
// concurrent use.
type BatchCache struct {
	seed   maphash.Seed
	shards [batchCacheShards]batchCacheShard
}

// batchCacheShard is a 4-way set-associative shard with its own RWMutex.
// Sized to 192 bytes (3 cache lines) on 64-bit platforms to avoid false sharing.
type batchCacheShard struct {
	mu      sync.RWMutex
	entries [batchCacheWays]batchCacheEntry
	next    uint32
	bytes   int32
}

// batchBufCaps are half-power-of-2 backing capacities for batchCacheEntry slices.
// Recycling evicted and resized buffers eliminates heap churn when a shard
// alternates between small tick batches and large SubChunk batches.
var batchBufCaps = [...]int{
	512, 1024, 1536, 2048, 3072, 4096, 6144, 8192,
	12288, 16384, 24576, 32768, 49152, 65536, 98304, 131072,
}

var batchBufPools [len(batchBufCaps)]sync.Pool

func batchBufClassForLen(need int) (idx, size int) {
	for i, c := range batchBufCaps {
		if c >= need {
			return i, c
		}
	}
	return -1, need
}

func batchBufClassExact(c int) int {
	for i, size := range batchBufCaps {
		if size == c {
			return i
		}
	}
	return -1
}

func getBatchBuf(need int) ([]byte, *[]byte) {
	cls, size := batchBufClassForLen(need)
	if cls < 0 {
		return make([]byte, need), nil
	}
	if bp, _ := batchBufPools[cls].Get().(*[]byte); bp != nil {
		b := (*bp)[:need]
		return b, bp
	}
	b := make([]byte, need, size)
	bp := new([]byte)
	*bp = b
	return b, bp
}

func putBatchBuf(bp *[]byte) {
	if bp == nil {
		return
	}
	cls := batchBufClassExact(cap(*bp))
	if cls < 0 {
		return
	}
	*bp = (*bp)[:0]
	batchBufPools[cls].Put(bp)
}

// batchCacheEntry holds a cached body and its compressed message packed into
// a single backing slice.
type batchCacheEntry struct {
	sum     uint64
	bodyLen uint32
	alg     uint16
	data    []byte // data[:bodyLen] is body, data[bodyLen:] is msg
	poolBuf *[]byte
}

// algFlateSegment and algSnappySegment are the BatchCache algorithm keys for
// individually compressed segments of segmented batches.
const (
	algFlateSegment  = AlgorithmFlate | 0x8000
	algSnappySegment = AlgorithmSnappy | 0x8000
)

// NewBatchCache returns a BatchCache that holds nothing.
func NewBatchCache() *BatchCache { return &BatchCache{seed: maphash.MakeSeed()} }

// lookup checks if body under algorithm key a is cached and, on hit, appends
// the cached bytes to dst and increments batchCacheHits.
func (bc *BatchCache) lookup(dst []byte, a uint16, body []byte) ([]byte, bool) {
	if len(body) > batchCacheMaxBody {
		return dst, false
	}
	sum := maphash.Bytes(bc.seed, body)
	s := &bc.shards[sum&(batchCacheShards-1)]
	out, ok := s.lookup(dst, sum, a, body)
	if ok {
		batchCacheHits.Inc()
	}
	return out, ok
}

// compress appends the batch of body compressed with alg to dst: the one a
// connection compressed alike before if the cache holds it, compressed
// now and kept otherwise.
func (bc *BatchCache) compress(dst []byte, alg Compression, body []byte) ([]byte, error) {
	a := alg.Algorithm()
	if len(body) > batchCacheMaxBody {
		return alg.Compress(append(dst, byte(a)), body)
	}
	sum := maphash.Bytes(bc.seed, body)
	s := &bc.shards[sum&(batchCacheShards-1)]
	if out, ok := s.lookup(dst, sum, a, body); ok {
		batchCacheHits.Inc()
		return out, nil
	}

	start := len(dst)
	dst, err := alg.Compress(append(dst, byte(a)), body)
	if err != nil {
		return dst, err
	}
	s.store(sum, a, body, dst[start:])
	return dst, nil
}

// compressSegment appends the sync-flushed non-final fixed DEFLATE block for
// seg to dst, caching segments by content under algFlateSegment.
func (bc *BatchCache) compressSegment(dst []byte, _ Flate, seg []byte) ([]byte, error) {
	if len(seg) > batchCacheMaxBody {
		return fixedDeflateBlock(dst, seg, false), nil
	}
	sum := maphash.Bytes(bc.seed, seg)
	s := &bc.shards[sum&(batchCacheShards-1)]
	if out, ok := s.lookup(dst, sum, algFlateSegment, seg); ok {
		batchCacheHits.Inc()
		return out, nil
	}

	start := len(dst)
	dst = fixedDeflateBlock(dst, seg, false)
	s.store(sum, algFlateSegment, seg, dst[start:])
	return dst, nil
}

// compressSnappySegment appends the raw Snappy body (without an uncompressed
// length header) for seg to dst, caching segments by content under
// algSnappySegment.
func (bc *BatchCache) compressSnappySegment(dst, seg []byte) []byte {
	if len(seg) > batchCacheMaxBody {
		return compressSnappyRaw(dst, seg)
	}
	sum := maphash.Bytes(bc.seed, seg)
	s := &bc.shards[sum&(batchCacheShards-1)]
	if out, ok := s.lookup(dst, sum, algSnappySegment, seg); ok {
		batchCacheHits.Inc()
		return out
	}

	start := len(dst)
	dst = compressSnappyRaw(dst, seg)
	s.store(sum, algSnappySegment, seg, dst[start:])
	return dst
}

func (s *batchCacheShard) lookup(dst []byte, sum uint64, a uint16, body []byte) ([]byte, bool) {
	s.mu.RLock()
	for i := range s.entries {
		e := &s.entries[i]
		if e.data != nil && e.sum == sum && e.alg == a && int(e.bodyLen) == len(body) && bytes.Equal(e.data[:e.bodyLen], body) {
			dst = append(dst, e.data[e.bodyLen:]...)
			s.mu.RUnlock()
			return dst, true
		}
	}
	s.mu.RUnlock()
	return dst, false
}

func (s *batchCacheShard) store(sum uint64, a uint16, body, msg []byte) {
	s.mu.Lock()
	for i := range s.entries {
		e := &s.entries[i]
		if e.data != nil && e.sum == sum && e.alg == a && int(e.bodyLen) == len(body) && bytes.Equal(e.data[:e.bodyLen], body) {
			s.mu.Unlock()
			return
		}
	}
	idx := int(s.next)
	e := &s.entries[idx]
	s.bytes -= int32(cap(e.data))

	need := len(body) + len(msg)
	if cap(e.data) < need || (cap(e.data) > batchCacheShrinkAbove && cap(e.data) > need*2) {
		putBatchBuf(e.poolBuf)
		e.data, e.poolBuf = getBatchBuf(need)
	} else {
		e.data = e.data[:need]
	}
	copy(e.data, body)
	copy(e.data[len(body):], msg)
	e.sum, e.alg, e.bodyLen = sum, a, uint32(len(body))
	s.bytes += int32(cap(e.data))
	s.next = (s.next + 1) % batchCacheWays

	for step := range batchCacheWays - 1 {
		if s.bytes <= batchCacheShardMaxBytes {
			break
		}
		ev := &s.entries[(idx+1+step)%batchCacheWays]
		if ev.data != nil {
			s.bytes -= int32(cap(ev.data))
			putBatchBuf(ev.poolBuf)
			*ev = batchCacheEntry{}
		}
	}
	s.mu.Unlock()
}
