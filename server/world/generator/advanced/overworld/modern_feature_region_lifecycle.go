package overworld

import (
	"sync"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
	"github.com/dm-vev/adamant/server/world/generator/advanced/internal/structure"
)

type featureTickReservation struct {
	pos      cube.Pos
	kind     chunk.ScheduledTickKind
	typeName string
}

type featureRegion struct {
	f            *ModernFeatures
	c            *chunk.Chunk
	registry     chunk.BlockRegistry
	minY, maxY   int32
	airRID       uint32
	blockCount   uint32
	isDefaultReg bool
	writeOriginX int32
	writeOriginZ int32
	target       world.ChunkPos
	// hasTarget is false for a region that records the features of an
	// origin: every position is then read from the overlay and the source.
	hasTarget bool
	// recording collects the writes and side outputs of the origin step that
	// runs while it is set.
	recording *originStep
	// recordBeyondOrigin limits recording to positions outside the origin
	// chunk: those of a piece placed beyond its chunk, whose origin chunk
	// places it itself.
	recordBeyondOrigin bool
	// structureRecording is the step the structures placed beyond their
	// chunk record into while an origin record is computed.
	structureRecording *originStep
	result             *world.GenerationResult
	// overlay holds the states written to the region.
	overlay featureOverlay
	// columns holds the overlay tops and heightmap heights of the columns,
	// by featureColumnKey.
	columns map[uint64]featureColumn
	// base is the source of the region when it is the generated terrain,
	// whose immutable chunks baseGrid and baseChunks keep once read.
	base            *modernTerrainSource
	baseChunksSrc   BaseChunkSource
	baseGridOriginX int32
	baseGridOriginZ int32
	baseGridValid   bool
	baseGrid        [25]*chunk.Chunk
	heightsGrid     [25]*worldgenHeights
	baseChunks      map[world.ChunkPos]*chunk.Chunk
	lastBasePos     world.ChunkPos
	lastBase        *chunk.Chunk
	lastBaseMinY    int32
	lastBaseMaxY    int32
	// lastHeights holds the WORLDGEN heightmaps of the base terrain of the
	// chunk at lastHeightsPos, last read by worldgenHeight.
	lastHeightsPos          world.ChunkPos
	lastHeights             *worldgenHeights
	placementPending        []placementFrame
	placementOut            []featurePos
	currentOreName          string
	lastOreName             string
	lastOreTargets          [2]fastOreTarget
	lastOreCount            int
	lastOreAllFast          bool
	lastOreMask             uint32
	regionRandoms           map[[2]int32]*vanilla.Random
	scheduledTicks          map[featureTickReservation]struct{}
	blockActorRecords       map[cube.Pos]structure.Block
	blockActorData          map[cube.Pos]map[string]any
	nativeProjections       map[cube.Pos]struct{}
	discardActorMaps        bool
	treeDecorationPositions *treePositionSet
}

// BaseChunkSource is optionally implemented by a FeatureSource to expose
// immutable base-terrain chunks so featureRegion caches 5x5 chunk pointers
// locally instead of querying BaseState per block.
type BaseChunkSource interface {
	BaseChunk(pos world.ChunkPos) *chunk.Chunk
}

const (
	regionColumnHint       = 128
	regionPlacementHint    = 256
	maxPooledRegionEntries = 2048
	maxPooledPlacementCap  = 4096
)

var featureRegionPool = sync.Pool{New: func() any {
	return &featureRegion{
		columns:           make(map[uint64]featureColumn, regionColumnHint),
		placementPending:  make([]placementFrame, 0, regionPlacementHint),
		placementOut:      make([]featurePos, 0, regionPlacementHint),
		scheduledTicks:    make(map[featureTickReservation]struct{}),
		blockActorRecords: make(map[cube.Pos]structure.Block),
		blockActorData:    make(map[cube.Pos]map[string]any),
		nativeProjections: make(map[cube.Pos]struct{}),
		regionRandoms:     make(map[[2]int32]*vanilla.Random),
	}
}}

type recordingChunkKey struct {
	registry chunk.BlockRegistry
	r        cube.Range
}

var recordingChunkCache sync.Map // recordingChunkKey -> *chunk.Chunk

func recordingDummyChunk(registry chunk.BlockRegistry, r cube.Range) *chunk.Chunk {
	key := recordingChunkKey{registry: registry, r: r}
	if cached, ok := recordingChunkCache.Load(key); ok {
		return cached.(*chunk.Chunk)
	}
	c := chunk.New(registry, r)
	actual, _ := recordingChunkCache.LoadOrStore(key, c)
	return actual.(*chunk.Chunk)
}

func newFeatureRegion(f *ModernFeatures, c *chunk.Chunk, target world.ChunkPos, result *world.GenerationResult) *featureRegion {
	if f == nil || c == nil || result == nil {
		panic("overworld: invalid feature region")
	}
	var base *modernTerrainSource
	var baseChunksSrc BaseChunkSource
	if source, ok := f.source.(modernTerrainSource); ok && source.generator != nil {
		base = &source
	} else if src, ok := f.source.(BaseChunkSource); ok {
		baseChunksSrc = src
	}
	reg := c.BlockRegistry()
	cr := c.Range()
	r := featureRegionPool.Get().(*featureRegion)
	r.f = f
	r.c = c
	r.registry = reg
	r.minY, r.maxY = int32(cr[0]), int32(cr[1])
	r.airRID = reg.AirRuntimeID()
	r.blockCount = uint32(reg.BlockCount())
	r.isDefaultReg = reg == world.DefaultBlockRegistry
	r.target = target
	r.hasTarget = true
	r.result = result
	r.base = base
	r.baseChunksSrc = baseChunksSrc
	r.baseGridOriginX, r.baseGridOriginZ = target[0]-2, target[1]-2
	r.baseGridValid = true
	return r
}

// release returns the pooled memory of the region. The region must not be
// used afterwards.
func (r *featureRegion) release() {
	r.resetForReuse()
	featureRegionPool.Put(r)
}

// Actor data is a subset of actor records. Check the maps before a deletion
// and at release, since a small final length can hide a much larger peak.
func (r *featureRegion) oversizedActorMaps() bool {
	return len(r.blockActorRecords) > maxPooledRegionEntries ||
		len(r.blockActorData) > maxPooledRegionEntries ||
		len(r.nativeProjections) > maxPooledRegionEntries
}

// Keep only empty scratch buffers. In particular, neither a recording nor
// its per-origin random streams and cached terrain may reach the next use.
func (r *featureRegion) resetForReuse() {
	r.overlay.release()
	if r.discardActorMaps || r.oversizedActorMaps() {
		r.blockActorRecords = make(map[cube.Pos]structure.Block)
		r.blockActorData = make(map[cube.Pos]map[string]any)
		r.nativeProjections = make(map[cube.Pos]struct{})
	} else {
		clear(r.blockActorRecords)
		clear(r.blockActorData)
		clear(r.nativeProjections)
	}
	*r = featureRegion{
		columns:           resetRegionMap(r.columns, regionColumnHint),
		baseChunks:        resetRegionMap(r.baseChunks, 0),
		regionRandoms:     resetRegionMap(r.regionRandoms, 0),
		scheduledTicks:    resetRegionMap(r.scheduledTicks, 0),
		blockActorRecords: r.blockActorRecords,
		blockActorData:    r.blockActorData,
		nativeProjections: r.nativeProjections,
		placementPending:  resetPlacementBuffer(r.placementPending),
		placementOut:      resetPlacementBuffer(r.placementOut),
	}
}

// clear keeps the map's backing storage. Replace large maps after unusually
// dense features, using the same size hint as a new region.
func resetRegionMap[K comparable, V any](m map[K]V, hint int) map[K]V {
	if len(m) > maxPooledRegionEntries {
		return make(map[K]V, hint)
	}
	clear(m)
	return m
}

// Both placement stacks contain only positions and integers.
func resetPlacementBuffer[T placementFrame | featurePos](buf []T) []T {
	if cap(buf) > maxPooledPlacementCap {
		return make([]T, 0, regionPlacementHint)
	}
	return buf[:0]
}

// newRecordingRegion returns a region without a target chunk, which records
// what an origin's features write. registry and r describe the chunks the
// records are applied to.
func newRecordingRegion(f *ModernFeatures, registry chunk.BlockRegistry, r cube.Range) *featureRegion {
	region := newFeatureRegion(f, recordingDummyChunk(registry, r), world.ChunkPos{}, &world.GenerationResult{})
	region.hasTarget = false
	region.baseGridValid = false
	return region
}

func (r *featureRegion) SetOrigin(chunkX, chunkZ int32) {
	r.writeOriginX, r.writeOriginZ = chunkX, chunkZ
	if !r.hasTarget && !r.baseGridValid {
		r.baseGridOriginX, r.baseGridOriginZ = chunkX-2, chunkZ-2
		r.baseGridValid = true
	}
}

// inTarget reports whether p lies in the target chunk.
func (r *featureRegion) inTarget(p featurePos) bool {
	return r.hasTarget && featureInsideTarget(r.target, p)
}
