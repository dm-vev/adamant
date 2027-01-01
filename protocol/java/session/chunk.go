package session

import (
	"math"
	"math/bits"
	"strconv"
	"strings"
	"sync"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	javatext "github.com/dm-vev/adamant/protocol/java/text"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/text"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
	"github.com/go-gl/mathgl/mgl64"
)

type chunkBatchState struct {
	mu   sync.Mutex
	sent int32
	dim  world.Dimension
}

const (
	chunkSectionCells  = 4096
	biomeSectionCells  = 64
	lightSectionLength = 2048
	netherJavaSections = 16
	maxChunkBatchSize  = 64
)

var (
	fullSkyLightSection = func() []byte {
		b := make([]byte, lightSectionLength)
		for i := range b {
			b[i] = 0xff
		}
		return b
	}()
)

// cachedChunkPacket wraps pre-serialized ChunkData+LightData wire bytes with
// per-coordinate X and Z so ColumnCache hits avoid re-encoding blocks and light.
type cachedChunkPacket struct {
	x, z    int32
	payload []byte
}

func (p *cachedChunkPacket) ID() int32 { return v777.PlayS2CLevelChunkWithLight }
func (p *cachedChunkPacket) Encode(w *java.Writer) {
	w.Int32(p.x)
	w.Int32(p.z)
	w.Bytes(p.payload)
}
func (p *cachedChunkPacket) Decode(*java.Reader) {}

func (s *Session) initChunkLoader(tx *world.Tx, pos mgl64.Vec3) {
	w := tx.World()
	cp := chunkPosFromVec(pos)
	s.dimMu.Lock()
	if s.blockReg == nil && s.conf.BlockRegistry != nil {
		s.blockReg = s.conf.BlockRegistry
	}
	if s.blockReg == nil {
		s.blockReg = w.BlockRegistry()
	}
	s.dim = w.Dimension()
	s.lastChunkPos = cp
	s.dimMu.Unlock()

	s.blockStatesCachedOnce.Do(func() {
		warmBlockMapForProtocol(s.table(), s.blockRegistry())
	})
	radius := int(s.chunkRadius.Load())
	if radius <= 0 {
		radius = defaultRadius
	}
	s.dimMu.Lock()
	s.lastChunkRadius = int32(radius)
	s.dimMu.Unlock()
	s.chunkLoader = world.NewLoader(radius, w, s)
	s.chunkLoader.Move(tx, pos)
	s.writePacket(&v777.PlayS2CSetChunkCacheCenterPacket{X: cp.X(), Z: cp.Z()})
}

func (s *Session) closeChunkLoader(tx *world.Tx) {
	if tx != nil && s.chunkLoader != nil {
		s.chunkLoader.Close(tx)
	}
}

func (s *Session) handleChunkBatchReceived(desired float32) {
	if math.IsNaN(float64(desired)) || math.IsInf(float64(desired), 0) {
		return
	}
	n := int32(math.Round(float64(desired)))
	if n < 1 {
		n = 1
	} else if n > maxChunkBatchSize {
		n = maxChunkBatchSize
	}
	s.chunksPerTick.Store(n)
	s.chunkBatchPending.Store(false)
}

func (s *Session) tickChunks(tx *world.Tx, c Controllable) {
	if s.chunkLoader == nil {
		return
	}
	pos := c.Position()
	s.chunkLoader.Move(tx, pos)
	cp := chunkPosFromVec(pos)
	curRadius := s.chunkRadius.Load()
	s.dimMu.Lock()
	centerChanged := cp != s.lastChunkPos
	radiusChanged := curRadius != s.lastChunkRadius
	if centerChanged {
		s.lastChunkPos = cp
	}
	if radiusChanged {
		s.lastChunkRadius = curRadius
	}
	s.dimMu.Unlock()
	if centerChanged {
		s.writePacket(&v777.PlayS2CSetChunkCacheCenterPacket{X: cp.X(), Z: cp.Z()})
	}
	if centerChanged || radiusChanged || s.chunksEvictDirty.Swap(false) {
		s.unloadEvictedChunks()
	}

	if s.chunkBatchPending.Load() {
		return
	}
	perTick := int(s.chunksPerTick.Load())
	if perTick <= 0 {
		perTick = 10
	}
	s.loadChunkBatch(tx, perTick)
}

func (s *Session) unloadEvictedChunks() {
	var evicted []world.ChunkPos
	s.loadedChunksMu.Lock()
	for pos := range s.loadedChunks {
		if _, ok := s.chunkLoader.Chunk(pos); !ok {
			delete(s.loadedChunks, pos)
			evicted = append(evicted, pos)
		}
	}
	s.loadedChunksMu.Unlock()
	for _, pos := range evicted {
		s.removeVirtualItemFramesInChunk(pos)
		s.clearAnimatingPistonsInChunk(pos)
		s.writePacket(&v777.PlayS2CForgetLevelChunkPacket{
			Pos: v777.ChunkPos{X: pos.X(), Z: pos.Z()},
		})
	}
}

// loadChunkBatch loads up to n chunks inside a 26.3 chunk batch when synchronous
// chunks are delivered during Load.
func (s *Session) loadChunkBatch(tx *world.Tx, n int) {
	state := &chunkBatchState{dim: tx.World().Dimension()}
	s.chunkBatch.Store(state)
	defer s.chunkBatch.Store(nil)

	s.chunkLoader.Load(tx, n)
	state.mu.Lock()
	sent := state.sent
	state.mu.Unlock()
	if sent > 0 {
		s.writePacket(&v777.PlayS2CChunkBatchFinishedPacket{BatchSize: sent})
		s.chunkBatchPending.Store(true)
	}
}

// ViewChunk encodes and sends pos/col using ColumnCache when possible.
func (s *Session) ViewChunk(pos world.ChunkPos, dim world.Dimension, col *world.Column) {
	if s == nil || col == nil || col.Chunk == nil {
		return
	}
	s.dimMu.RLock()
	curDim := s.dim
	reg := s.blockReg
	s.dimMu.RUnlock()
	if curDim != nil && dim != nil && dim != curDim {
		return
	}
	if reg == nil {
		reg = s.conf.BlockRegistry
	}
	cache := col.Cache(s.cacheSlotKey())
	payload, ok := cache.CachedFullChunkPayload()
	if !ok {
		bm := blockMapForProtocol(s.table(), reg)
		var err error
		payload, err = encodeChunkPayload(dim, col, bm)
		if err != nil {
			if s.conf.Log != nil {
				s.conf.Log.Error("encode Java chunk failed", "pos", pos, "err", err)
			}
			return
		}
		cache.CacheFullChunkPayload(payload)
	}
	s.dimMu.RLock()
	defer s.dimMu.RUnlock()
	if s.dim != nil && dim != nil && dim != s.dim {
		return
	}
	s.loadedChunksMu.Lock()
	if s.loadedChunks == nil {
		s.loadedChunks = make(map[world.ChunkPos]struct{})
	}
	s.loadedChunks[pos] = struct{}{}
	s.loadedChunksMu.Unlock()

	if state := s.chunkBatch.Load(); state != nil && (state.dim == nil || dim == nil || state.dim == dim) {
		state.mu.Lock()
		if state.sent == 0 {
			s.writePacket(&v777.PlayS2CChunkBatchStartPacket{})
		}
		state.sent++
		state.mu.Unlock()
		s.writePacket(&cachedChunkPacket{x: pos.X(), z: pos.Z(), payload: payload})
		s.syncChunkItemFrames(pos, col)
		return
	}
	s.writePacket(&v777.PlayS2CChunkBatchStartPacket{})
	s.writePacket(&cachedChunkPacket{x: pos.X(), z: pos.Z(), payload: payload})
	s.writePacket(&v777.PlayS2CChunkBatchFinishedPacket{BatchSize: 1})
	s.syncChunkItemFrames(pos, col)
	s.chunkBatchPending.Store(true)
}

// ViewLightUpdate implements world.LightViewer, sending a Java PlayS2CLightUpdatePacket
// whenever block edits or cross-chunk light spreading modify a loaded chunk's light.
func (s *Session) ViewLightUpdate(pos world.ChunkPos, dim world.Dimension, col *world.Column) {
	if s == nil || s.closing.Load() || col == nil || col.Chunk == nil {
		return
	}
	s.dimMu.RLock()
	curDim := s.dim
	s.dimMu.RUnlock()
	if curDim != nil && dim != nil && dim != curDim {
		return
	}
	s.loadedChunksMu.Lock()
	_, loaded := s.loadedChunks[pos]
	s.loadedChunksMu.Unlock()
	if !loaded {
		return
	}
	srcSections := len(col.Sub())
	targetSections := srcSections
	hasSky := false
	if dim != nil {
		srcSections, targetSections, _, _, hasSky = dimensionChunkLayout(dim)
	}
	ld := encodeChunkLight(col.Chunk, srcSections, targetSections, hasSky)
	s.writePacket(&v777.PlayS2CLightUpdatePacket{
		X:         pos.X(),
		Z:         pos.Z(),
		LightData: ld,
	})
}

func chunkPosFromVec(pos mgl64.Vec3) world.ChunkPos {
	bp := cube.PosFromVec3(pos)
	return world.ChunkPos{int32(bp[0] >> 4), int32(bp[2] >> 4)}
}

func dimensionChunkLayout(dim world.Dimension) (srcSections, targetSections, minY, worldHeight int, skyLight bool) {
	r := dim.Range()
	minY = r.Min()
	worldHeight = r.Height() + 1
	srcSections = worldHeight >> 4
	targetSections = srcSections
	skyLight = true
	if hl, ok := dim.(interface{ HasSkyLight() bool }); ok {
		skyLight = hl.HasSkyLight()
	}
	if dim == world.End {
		// Java 26.x (v775-v779) defines minecraft:the_end with has_skylight: 1,
		// so empty sky masks trigger a 16x16 checkerboard lighting glitch.
		skyLight = true
	}
	if dim == world.Nether && targetSections < netherJavaSections {
		// Vanilla minecraft:the_nether expects 16 sections covering Y [0, 256).
		targetSections = netherJavaSections
		worldHeight = netherJavaSections * 16
	}
	return srcSections, targetSections, minY, worldHeight, skyLight
}

func encodeChunkPayload(dim world.Dimension, col *world.Column, bm *blockMap) ([]byte, error) {
	c := col.Chunk
	srcSections, targetSections, minY, worldHeight, hasSky := dimensionChunkLayout(dim)
	overrides := collectColumnBlockStateOverrides(bm, col)

	hmWorld := make([]int32, 256)
	hmMotion := make([]int32, 256)
	hmMotionNoLeaves := make([]int32, 256)

	subs := c.Sub()
	sections := make([]v777.LevelChunkSection, targetSections)
	for i := range targetSections {
		secBaseY := minY + i*16
		var sub *chunk.SubChunk
		if i < srcSections && i < len(subs) {
			sub = subs[i]
		}
		sections[i] = encodeChunkSection(c, sub, secBaseY, minY, bm, overrides, hmWorld, hmMotion, hmMotionNoLeaves)
	}

	sectionBytes, err := v777.EncodeChunkSectionsWith(sections, bm.meta.data.Protocol() >= 778)
	if err != nil {
		return nil, err
	}
	chunkData := v777.ChunkData{
		Heightmaps: []v777.HeightmapEntry{
			{TypeID: v777.HeightmapWorldSurface, Data: v777.PackHeightmapValues(hmWorld, worldHeight)},
			{TypeID: v777.HeightmapMotionBlocking, Data: v777.PackHeightmapValues(hmMotion, worldHeight)},
			{TypeID: v777.HeightmapMotionBlockingNoLeaves, Data: v777.PackHeightmapValues(hmMotionNoLeaves, worldHeight)},
		},
		Data:          sectionBytes,
		BlockEntities: encodeChunkBlockEntities(bm.meta.data, col.BlockEntities),
	}
	lightData := encodeChunkLight(c, srcSections, targetSections, hasSky)

	est := 128 + len(sectionBytes) + (len(lightData.SkyUpdates)+len(lightData.BlockUpdates))*lightSectionLength
	w := java.Writer{B: make([]byte, 0, est)}
	pk := v777.PlayS2CLevelChunkWithLightPacket{ChunkData: chunkData, LightData: lightData}
	pk.EncodeWith(&w, bm.meta.data.Protocol() >= 777)
	if err := w.Err(); err != nil {
		return nil, err
	}
	// Strip the leading 8-byte (X, Z) header and copy exact length so
	// ColumnCache does not retain an oversized backing array.
	raw := w.B[8:]
	out := make([]byte, len(raw))
	copy(out, raw)
	return out, nil
}

func collectColumnBlockStateOverrides(bm *blockMap, col *world.Column) map[cube.Pos]int32 {
	if col == nil || len(col.BlockEntities) == 0 {
		return nil
	}
	return collectBlockStateOverridesWithLiquid(bm.meta.data, col.BlockEntities, func(pos cube.Pos) bool {
		return isColumnPosWaterlogged(bm, col, pos)
	})
}

func isColumnPosWaterlogged(bm *blockMap, col *world.Column, pos cube.Pos) bool {
	if bm == nil || col == nil || col.Chunk == nil {
		return false
	}
	rng := col.Range()
	if pos[1] < rng.Min() || pos[1] > rng.Max() {
		return false
	}
	liq := col.Block(uint8(pos[0]&15), int16(pos[1]), uint8(pos[2]&15), 1)
	return liq != bm.airRID && bm.liquidIsWater(liq)
}

func collectBlockStateOverrides(data *javadata.Table, bes map[cube.Pos]world.Block) map[cube.Pos]int32 {
	return collectBlockStateOverridesWithLiquid(data, bes, nil)
}

func collectBlockStateOverridesWithLiquid(data *javadata.Table, bes map[cube.Pos]world.Block, isWaterlogged func(cube.Pos) bool) map[cube.Pos]int32 {
	var overrides map[cube.Pos]int32
	for pos, b := range bes {
		if p, ok := b.(block.Piston); ok {
			if overrides == nil {
				overrides = make(map[cube.Pos]int32, 4)
			}
			overrides[cube.Pos{pos[0] & 15, pos[1], pos[2] & 15}] = mapPistonState(data, p)
			continue
		}
		wet := isWaterlogged != nil && isWaterlogged(pos)
		if sid, ok := mapChestBlockState(data, pos, b, wet); ok {
			if overrides == nil {
				overrides = make(map[cube.Pos]int32, 4)
			}
			overrides[cube.Pos{pos[0] & 15, pos[1], pos[2] & 15}] = sid
			continue
		}
		cs, ok := b.(interface{ CanonicalState() world.BlockState })
		if !ok {
			continue
		}
		if overrides == nil {
			overrides = make(map[cube.Pos]int32, 4)
		}
		st := cs.CanonicalState()
		overrides[cube.Pos{pos[0] & 15, pos[1], pos[2] & 15}] = lookupJavaState(data, st.Name, st.Properties, false)
	}
	return overrides
}

func encodeChunkSection(
	c *chunk.Chunk,
	sub *chunk.SubChunk,
	secBaseY, minY int,
	bm *blockMap,
	overrides map[cube.Pos]int32,
	hmWorld, hmMotion, hmMotionNoLeaves []int32,
) v777.LevelChunkSection {
	biomes := encodeSectionBiomes(bm.meta, c, secBaseY)
	if sub == nil || (sub.Empty() && !hasOverrideInSection(overrides, secBaseY)) {
		return v777.LevelChunkSection{
			States: v777.NewSinglePalettedContainer(0),
			Biomes: biomes,
		}
	}

	var states [chunkSectionCells]int32
	blockCount, fluidCount := fillSectionStates(sub, secBaseY, minY, bm, overrides, &states, hmWorld, hmMotion, hmMotionNoLeaves)
	return v777.LevelChunkSection{
		BlockCount: blockCount,
		FluidCount: fluidCount,
		States:     buildBlockPalettedContainer(bm.meta.directBlockBits, &states),
		Biomes:     biomes,
	}
}

func hasOverrideInSection(overrides map[cube.Pos]int32, secBaseY int) bool {
	for pos := range overrides {
		if pos[1] >= secBaseY && pos[1] < secBaseY+16 {
			return true
		}
	}
	return false
}

func fillSectionStates(
	sub *chunk.SubChunk,
	secBaseY, minY int,
	bm *blockMap,
	overrides map[cube.Pos]int32,
	states *[chunkSectionCells]int32,
	hmWorld, hmMotion, hmMotionNoLeaves []int32,
) (blockCount, fluidCount int16) {
	layers := sub.Layers()
	var layer0, layer1 *chunk.PalettedStorage
	if len(layers) > 0 {
		layer0 = layers[0]
	}
	if len(layers) > 1 {
		layer1 = layers[1]
	}
	hasOverrides := hasOverrideInSection(overrides, secBaseY)

	for y := range 16 {
		relY := int32((secBaseY + y + 1) - minY)
		yOff := y << 8
		for z := range 16 {
			yzOff := yOff | (z << 4)
			for x := range 16 {
				rid := bm.airRID
				var retained uint32
				if layer0 != nil {
					rid = layer0.At(byte(x), byte(y), byte(z))
					retained = layer0.StateID(byte(x), byte(y), byte(z))
				}
				liq := bm.airRID
				if layer1 != nil {
					liq = layer1.At(byte(x), byte(y), byte(z))
				}
				sid, hmFlags := bm.mapCell(rid, liq, retained)
				if hasOverrides {
					if ov, ok := overrides[cube.Pos{x, secBaseY + y, z}]; ok {
						sid = ov
						hmFlags = heightmapFlagsForState(bm.meta, sid, false)
					}
				}
				states[yzOff|x] = sid
				if hmFlags&hmWorldSurface != 0 {
					blockCount++
					if zx := (z << 4) | x; relY > hmWorld[zx] {
						hmWorld[zx] = relY
					}
				}
				if bm.liquidIsWater(rid) || bm.liquidIsWater(liq) || bm.liquidBlock(rid) {
					fluidCount++
				}
				if hmFlags&hmMotionBlocking != 0 {
					if zx := (z << 4) | x; relY > hmMotion[zx] {
						hmMotion[zx] = relY
					}
				}
				if hmFlags&hmMotionBlockingNoLeaves != 0 {
					if zx := (z << 4) | x; relY > hmMotionNoLeaves[zx] {
						hmMotionNoLeaves[zx] = relY
					}
				}
			}
		}
	}
	return blockCount, fluidCount
}

func buildBlockPalettedContainer(directBits int, states *[chunkSectionCells]int32) v777.PalettedContainer {
	first := states[0]
	uniform := true
	for i := 1; i < chunkSectionCells; i++ {
		if states[i] != first {
			uniform = false
			break
		}
	}
	if uniform {
		return v777.NewSinglePalettedContainer(first)
	}

	var palette [256]int32
	var indices [chunkSectionCells]int32
	palette[0] = first
	pLen := 1
	indexByID := map[int32]int32(nil)

	for i, sid := range states {
		idx := findOrAddPalette(&palette, &pLen, &indexByID, sid)
		if idx < 0 {
			return v777.PalettedContainer{
				BitsPerEntry: uint8(directBits),
				Data:         v777.PackPalettedIndices(states[:], directBits),
			}
		}
		indices[i] = idx
	}
	bpe := max(4, bits.Len(uint(pLen-1)))
	return v777.PalettedContainer{
		BitsPerEntry: uint8(bpe),
		Palette:      append([]int32(nil), palette[:pLen]...),
		Data:         v777.PackPalettedIndices(indices[:], bpe),
	}
}

func findOrAddPalette(palette *[256]int32, pLen *int, m *map[int32]int32, sid int32) int32 {
	if *m == nil {
		for i := range *pLen {
			if palette[i] == sid {
				return int32(i)
			}
		}
		if *pLen < 16 {
			idx := int32(*pLen)
			palette[*pLen] = sid
			*pLen++
			return idx
		}
		built := make(map[int32]int32, 32)
		for i := range *pLen {
			built[palette[i]] = int32(i)
		}
		*m = built
	}
	if idx, ok := (*m)[sid]; ok {
		return idx
	}
	if *pLen >= len(palette) {
		return -1
	}
	idx := int32(*pLen)
	palette[*pLen] = sid
	*pLen++
	(*m)[sid] = idx
	return idx
}

func encodeSectionBiomes(meta *protoMeta, c *chunk.Chunk, secBaseY int) v777.PalettedContainer {
	r := c.Range()
	minY, maxY := r.Min(), r.Max()

	sampleBaseY := min(max(secBaseY, minY), maxY)
	subIdx := int((int16(sampleBaseY) - int16(minY)) >> 4)
	var st *chunk.PalettedStorage
	if storages := c.BiomeStorages(); subIdx >= 0 && subIdx < len(storages) {
		st = storages[subIdx]
		if st != nil {
			if _, bpi := st.Indices(); bpi == 0 {
				return v777.NewSinglePalettedContainer(meta.mapBiomeID(st.At(0, 0, 0)))
			}
		}
	}
	if meta.data.Protocol() >= 778 {
		return encodeSectionBiomesPerBlock(meta, c, st, secBaseY, minY, maxY)
	}

	var cells [biomeSectionCells]int32
	var palette [8]int32
	pLen := 0
	var indices [biomeSectionCells]int32
	direct := false

	for y4 := range 4 {
		sampleY := min(max(secBaseY+y4*4, minY), maxY)
		for z4 := range 4 {
			for x4 := range 4 {
				cellIdx := (y4 << 4) | (z4 << 2) | x4
				bid := meta.mapBiomeID(c.Biome(uint8(x4*4), int16(sampleY), uint8(z4*4)))
				cells[cellIdx] = bid
				if direct {
					continue
				}
				found := -1
				for i := range pLen {
					if palette[i] == bid {
						found = i
						break
					}
				}
				if found < 0 {
					if pLen < len(palette) {
						found = pLen
						palette[pLen] = bid
						pLen++
					} else {
						direct = true
						continue
					}
				}
				indices[cellIdx] = int32(found)
			}
		}
	}

	if !direct && pLen == 1 {
		return v777.NewSinglePalettedContainer(palette[0])
	}
	if !direct {
		bpe := max(1, bits.Len(uint(pLen-1)))
		return v777.PalettedContainer{
			BitsPerEntry: uint8(bpe),
			Palette:      append([]int32(nil), palette[:pLen]...),
			Data:         v777.PackPalettedIndices(indices[:], bpe),
		}
	}
	return v777.PalettedContainer{
		BitsPerEntry: uint8(meta.directBiomeBits),
		Data:         v777.PackPalettedIndices(cells[:], meta.directBiomeBits),
	}
}

// encodeSectionBiomesPerBlock encodes a 16x16x16 (4096-entry) biome PalettedContainer
// matching Java Edition 26.4+ Strategy.createForBiomes (bitsPerAxis=4, maxIndirectBits=8).
func encodeSectionBiomesPerBlock(meta *protoMeta, c *chunk.Chunk, st *chunk.PalettedStorage, secBaseY, minY, maxY int) v777.PalettedContainer {
	var cells [chunkSectionCells]int32
	inBounds := st != nil && secBaseY >= minY && secBaseY+15 <= maxY
	var lastRaw uint32
	var lastMapped int32
	haveLast := false

	for y := range 16 {
		sampleY := int16(min(max(secBaseY+y, minY), maxY))
		yOff := y << 8
		for z := range 16 {
			yzOff := yOff | (z << 4)
			for x := range 16 {
				var raw uint32
				if inBounds {
					raw = st.At(byte(x), byte(y), byte(z))
				} else {
					raw = c.Biome(uint8(x), sampleY, uint8(z))
				}
				if !haveLast || raw != lastRaw {
					lastRaw = raw
					lastMapped = meta.mapBiomeID(raw)
					haveLast = true
				}
				cells[yzOff|x] = lastMapped
			}
		}
	}
	return buildBiomePalettedContainer264(meta.directBiomeBits, &cells)
}

func buildBiomePalettedContainer264(directBits int, cells *[chunkSectionCells]int32) v777.PalettedContainer {
	first := cells[0]
	uniform := true
	for i := 1; i < chunkSectionCells; i++ {
		if cells[i] != first {
			uniform = false
			break
		}
	}
	if uniform {
		return v777.NewSinglePalettedContainer(first)
	}

	var palette [256]int32
	var indices [chunkSectionCells]int32
	palette[0] = first
	pLen := 1
	var indexByID map[int32]int32

	for i, bid := range cells {
		idx := findOrAddPalette(&palette, &pLen, &indexByID, bid)
		if idx < 0 {
			gb := max(9, directBits)
			return v777.PalettedContainer{
				BitsPerEntry: uint8(gb),
				Data:         v777.PackPalettedIndices(cells[:], gb),
			}
		}
		indices[i] = idx
	}
	bpe := max(1, bits.Len(uint(pLen-1)))
	return v777.PalettedContainer{
		BitsPerEntry: uint8(bpe),
		Palette:      append([]int32(nil), palette[:pLen]...),
		Data:         v777.PackPalettedIndices(indices[:], bpe),
	}
}

func encodeChunkLight(c *chunk.Chunk, srcSections, targetSections int, hasSky bool) v777.LightData {
	totalBits := targetSections + 2
	words := (totalBits + 63) / 64

	ld := v777.LightData{
		BlockYMask:    make([]int64, words),
		EmptyBlockMsk: make([]int64, words),
	}
	if hasSky {
		ld.SkyYMask = make([]int64, words)
		ld.EmptySkyMask = make([]int64, words)
	}

	subs := c.Sub()
	// Below-world border light section (bit 0).
	setLightBit(ld.EmptyBlockMsk, 0)
	if hasSky {
		setLightBit(ld.EmptySkyMask, 0)
	}

	var scratch [lightSectionLength]byte
	for i := range targetSections {
		bit := i + 1
		var sub *chunk.SubChunk
		if i < srcSections && i < len(subs) {
			sub = subs[i]
		}
		if blockArr, nonEmpty := extractYZXLightInto(sub, false, &scratch); nonEmpty {
			setLightBit(ld.BlockYMask, bit)
			ld.BlockUpdates = append(ld.BlockUpdates, blockArr)
		} else {
			setLightBit(ld.EmptyBlockMsk, bit)
		}
		if hasSky {
			if skyArr, nonEmpty := extractYZXLightInto(sub, true, &scratch); nonEmpty {
				setLightBit(ld.SkyYMask, bit)
				ld.SkyUpdates = append(ld.SkyUpdates, skyArr)
			} else {
				setLightBit(ld.EmptySkyMask, bit)
			}
		}
	}

	// Above-world border light section (bit targetSections+1).
	topBit := targetSections + 1
	setLightBit(ld.EmptyBlockMsk, topBit)
	if hasSky {
		setLightBit(ld.SkyYMask, topBit)
		ld.SkyUpdates = append(ld.SkyUpdates, fullSkyLightSection)
	}
	return ld
}

func setLightBit(mask []int64, bit int) {
	mask[bit>>6] |= 1 << uint(bit&63)
}

func extractYZXLight(sub *chunk.SubChunk, sky bool) ([]byte, bool) {
	var scratch [lightSectionLength]byte
	return extractYZXLightInto(sub, sky, &scratch)
}

// extractYZXLightInto converts Adamant sub-chunk light nibbles into a 2048-byte
// Java YZX array indexed by (y<<8)|(z<<4)|x, returning false if all zero.
func extractYZXLightInto(sub *chunk.SubChunk, sky bool, scratch *[lightSectionLength]byte) ([]byte, bool) {
	if sub == nil {
		return nil, false
	}
	allZero, allFull := sub.CopyLightYZX(scratch, sky)
	if allZero {
		return nil, false
	}
	if allFull {
		return fullSkyLightSection, true
	}
	out := make([]byte, lightSectionLength)
	copy(out, scratch[:])
	return out, true
}

func encodeChunkBlockEntities(data *javadata.Table, bes map[cube.Pos]world.Block) []v777.BlockEntityInfo {
	if len(bes) == 0 {
		return nil
	}
	out := make([]v777.BlockEntityInfo, 0, len(bes))
	for pos, b := range bes {
		if info, ok := toJavaBlockEntityInfo(data, pos, b); ok {
			out = append(out, info)
		}
	}
	return out
}

func toJavaBlockEntityInfo(data *javadata.Table, pos cube.Pos, b world.Block) (v777.BlockEntityInfo, bool) {
	if data == nil {
		data = javadata.Latest()
	}
	nbter, ok := b.(world.NBTer)
	if !ok {
		return v777.BlockEntityInfo{}, false
	}
	raw := nbter.EncodeNBT()
	id, _ := raw["id"].(string)
	javaName, ok := mapBlockEntityName(id, b)
	if !ok {
		return v777.BlockEntityInfo{}, false
	}
	typeID, _, _, ok := data.ResolveBlockEntityType(javaName)
	if !ok {
		return v777.BlockEntityInfo{}, false
	}
	tag := translateBlockEntityNBT(javaName, raw)
	var wireTag any
	if len(tag) > 0 {
		wireTag = tag
	}
	return v777.BlockEntityInfo{
		PackedXZ: v777.PackBlockEntityXZ(pos[0], pos[2]),
		Y:        int16(pos[1]),
		TypeID:   typeID,
		Tag:      wireTag,
	}, true
}

var bedrockToJavaBlockEntityIDs = map[string]string{
	"Furnace":               "minecraft:furnace",
	"Chest":                 "minecraft:chest",
	"CopperChest":           "minecraft:chest",
	"EnderChest":            "minecraft:ender_chest",
	"Jukebox":               "minecraft:jukebox",
	"Dispenser":             "minecraft:dispenser",
	"Dropper":               "minecraft:dropper",
	"Sign":                  "minecraft:sign",
	"HangingSign":           "minecraft:hanging_sign",
	"MobSpawner":            "minecraft:mob_spawner",
	"CreakingHeart":         "minecraft:creaking_heart",
	"MovingBlock":           "minecraft:piston",
	"BrewingStand":          "minecraft:brewing_stand",
	"EnchantTable":          "minecraft:enchanting_table",
	"EndPortal":             "minecraft:end_portal",
	"Beacon":                "minecraft:beacon",
	"Skull":                 "minecraft:skull",
	"DaylightDetector":      "minecraft:daylight_detector",
	"Hopper":                "minecraft:hopper",
	"Comparator":            "minecraft:comparator",
	"Banner":                "minecraft:banner",
	"StructureBlock":        "minecraft:structure_block",
	"EndGateway":            "minecraft:end_gateway",
	"CommandBlock":          "minecraft:command_block",
	"ShulkerBox":            "minecraft:shulker_box",
	"Conduit":               "minecraft:conduit",
	"Barrel":                "minecraft:barrel",
	"Smoker":                "minecraft:smoker",
	"BlastFurnace":          "minecraft:blast_furnace",
	"Lectern":               "minecraft:lectern",
	"Bell":                  "minecraft:bell",
	"Jigsaw":                "minecraft:jigsaw",
	"Campfire":              "minecraft:campfire",
	"Beehive":               "minecraft:beehive",
	"SculkSensor":           "minecraft:sculk_sensor",
	"CalibratedSculkSensor": "minecraft:calibrated_sculk_sensor",
	"SculkCatalyst":         "minecraft:sculk_catalyst",
	"SculkShrieker":         "minecraft:sculk_shrieker",
	"ChiseledBookshelf":     "minecraft:chiseled_bookshelf",
	"Shelf":                 "minecraft:shelf",
	"BrushableBlock":        "minecraft:brushable_block",
	"DecoratedPot":          "minecraft:decorated_pot",
	"Crafter":               "minecraft:crafter",
	"TrialSpawner":          "minecraft:trial_spawner",
	"Vault":                 "minecraft:vault",
	"CopperGolemStatue":     "minecraft:copper_golem_statue",
	"PotentSulfur":          "minecraft:potent_sulfur",
}

func mapBlockEntityName(bedrockID string, b world.Block) (string, bool) {
	if bedrockID == "Chest" && b != nil {
		if name, _ := b.EncodeBlock(); name == "minecraft:trapped_chest" {
			return "minecraft:trapped_chest", true
		}
	}
	javaName, ok := bedrockToJavaBlockEntityIDs[bedrockID]
	return javaName, ok
}

func translateBlockEntityNBT(javaName string, raw map[string]any) map[string]any {
	out := make(map[string]any)
	if name, ok := raw["CustomName"].(string); ok && name != "" {
		out["CustomName"] = javatext.NBT(text.Literal(name))
	}
	switch javaName {
	case "minecraft:sign", "minecraft:hanging_sign":
		if waxed, ok := raw["IsWaxed"].(uint8); ok && waxed != 0 {
			out["is_waxed"] = byte(1)
		}
		if front, ok := raw["FrontText"].(map[string]any); ok {
			out["front_text"] = translateSignSideNBT(front)
		}
		if back, ok := raw["BackText"].(map[string]any); ok {
			out["back_text"] = translateSignSideNBT(back)
		}
	case "minecraft:banner":
		if patterns := translateBannerPatterns(raw["Patterns"]); len(patterns) > 0 {
			out["patterns"] = patterns
		}
	case "minecraft:decorated_pot":
		if sherds, ok := raw["sherds"].([]any); ok && len(sherds) > 0 {
			out["sherds"] = sherds
		}
	case "minecraft:beacon":
		if levels, ok := raw["Levels"].(int32); ok {
			out["Levels"] = levels
		}
	case "minecraft:piston":
		translateMovingBlockNBT(raw, out)
	case "minecraft:shelf":
		out["Items"] = translateContainerItemsNBT(raw["Items"])
	case "minecraft:chiseled_bookshelf":
		if rawItems, ok := raw["Items"]; ok {
			out["Items"] = translateContainerItemsNBT(rawItems)
		}
	case "minecraft:campfire":
		translateCampfireNBT(raw, out)
	case "minecraft:end_gateway":
		translateEndGatewayNBT(raw, out)
	case "minecraft:mob_spawner":
		translateMobSpawnerNBT(raw, out)
	case "minecraft:brushable_block":
		if dirVal, hasDir := raw["brush_direction"]; hasDir {
			if dir := toIntValue(dirVal); dir >= 0 && dir <= 5 {
				out["hit_direction"] = byte(dir)
			}
		}
		if itemMap, ok := raw["item"].(map[string]any); ok {
			if entry := translateContainerItemEntry(itemMap, 0); entry != nil {
				delete(entry, "Slot")
				out["item"] = entry
			}
		}
	}
	return out
}

func translateMobSpawnerNBT(raw, out map[string]any) {
	if entID, ok := raw["EntityIdentifier"].(string); ok && entID != "" {
		cid := world.CanonicalEntityTypeID(entID)
		if !strings.ContainsRune(cid, ':') {
			cid = "minecraft:" + cid
		}
		out["SpawnData"] = map[string]any{
			"entity": map[string]any{
				"id": cid,
			},
		}
	}
	for _, key := range []string{
		"Delay",
		"MinSpawnDelay",
		"MaxSpawnDelay",
		"SpawnCount",
		"MaxNearbyEntities",
		"RequiredPlayerRange",
		"SpawnRange",
	} {
		if v, ok := raw[key]; ok {
			if s16, ok := v.(int16); ok {
				out[key] = s16
			} else {
				out[key] = int16(toIntValue(v))
			}
		}
	}
}

func translateEndGatewayNBT(raw, out map[string]any) {
	if age, ok := raw["Age"].(int64); ok {
		out["Age"] = age
	} else {
		out["Age"] = int64(toIntValue(raw["Age"]))
	}
	if exact, ok := raw["ExactTeleport"].(uint8); ok && exact != 0 {
		out["ExactTeleport"] = byte(1)
	}
	if ep, ok := raw["ExitPortal"].(map[string]any); ok {
		out["exit_portal"] = []int32{
			int32(toIntValue(ep["X"])),
			int32(toIntValue(ep["Y"])),
			int32(toIntValue(ep["Z"])),
		}
	}
}

func translateCampfireNBT(raw, out map[string]any) {
	items := make([]map[string]any, 0, 4)
	times := make([]int32, 4)
	totals := []int32{600, 600, 600, 600}
	for i := range 4 {
		idx := strconv.Itoa(i + 1)
		times[i] = int32(toIntValue(raw["ItemTime"+idx]))
		if rawItem, ok := raw["Item"+idx].(map[string]any); ok {
			if entry := translateContainerItemEntry(rawItem, i); entry != nil {
				entry["Slot"] = byte(i)
				items = append(items, entry)
			}
		}
	}
	out["Items"] = items
	out["CookingTimes"] = times
	out["CookingTotalTimes"] = totals
}

func translateMovingBlockNBT(raw, out map[string]any) {
	if exp, ok := raw["expanding"].(uint8); ok {
		out["extending"] = exp
	} else if exp, ok := raw["extending"].(uint8); ok {
		out["extending"] = exp
	}
	if facing, ok := raw["facing"].(int32); ok {
		out["facing"] = facing
	} else if facing, ok := raw["facing"].(uint8); ok {
		out["facing"] = int32(facing)
	}
	if progress, ok := raw["progress"].(float32); ok {
		out["progress"] = progress
	}
	if source, ok := raw["source"].(uint8); ok {
		out["source"] = source
	}
	if mb, ok := raw["movingBlock"].(map[string]any); ok {
		if bs := translateMovingBlockStateNBT(mb); len(bs) > 0 {
			out["blockState"] = bs
		}
	}
}

func translateMovingBlockStateNBT(mb map[string]any) map[string]any {
	name, _ := mb["name"].(string)
	if name == "" {
		return nil
	}
	if canonical, ok := bedrockToJavaAlias[name]; ok {
		name = canonical
	}
	bs := map[string]any{"Name": name}
	if rawStates, ok := mb["states"].(map[string]any); ok && len(rawStates) > 0 {
		props := make(map[string]any, len(rawStates))
		for k, v := range rawStates {
			props[k] = formatPropertyValue(v)
		}
		bs["Properties"] = props
	}
	return bs
}

func translateContainerItemsNBT(raw any) []map[string]any {
	var maps []map[string]any
	switch list := raw.(type) {
	case []map[string]any:
		maps = list
	case []any:
		maps = make([]map[string]any, 0, len(list))
		for _, el := range list {
			if m, ok := el.(map[string]any); ok {
				maps = append(maps, m)
			}
		}
	default:
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(maps))
	for i, m := range maps {
		entry := translateContainerItemEntry(m, i)
		if entry != nil {
			out = append(out, entry)
		}
	}
	return out
}

func translateContainerItemEntry(m map[string]any, defaultSlot int) map[string]any {
	slot := defaultSlot
	if rawSlot, hasSlot := m["Slot"]; hasSlot {
		slot = toIntValue(rawSlot)
	}
	if slot < 0 || slot > 255 {
		return nil
	}
	st := item.ReadNBT(m)
	if !st.Empty() {
		entry := map[string]any{
			"Slot":  byte(slot),
			"id":    javaItemName(st.Item()),
			"count": int32(st.Count()),
		}
		if comps := itemNBTComponents(st); len(comps) > 0 {
			entry["components"] = comps
		}
		return entry
	}
	name, _ := m["Name"].(string)
	if name == "" {
		name, _ = m["id"].(string)
	}
	if name == "" {
		return nil
	}
	if canonical, ok := bedrockToJavaAlias[name]; ok {
		name = canonical
	}
	count := toIntValue(m["Count"])
	if count == 0 {
		count = toIntValue(m["count"])
	}
	if count <= 0 {
		return nil
	}
	return map[string]any{
		"Slot":  byte(slot),
		"id":    name,
		"count": int32(count),
	}
}

func itemNBTComponents(st item.Stack) map[string]any {
	var comps map[string]any
	if name := st.CustomName(); name != "" {
		comps = map[string]any{
			"minecraft:custom_name": javatext.NBT(text.ParseLegacy(name)),
		}
	}
	if enchants := st.Enchantments(); len(enchants) > 0 {
		levels := make(map[string]any, len(enchants))
		for _, e := range enchants {
			if id := item.CanonicalEnchantmentID(e.Type()); id != "" {
				levels[id] = int32(e.Level())
			}
		}
		if len(levels) > 0 {
			if comps == nil {
				comps = make(map[string]any, 1)
			}
			key := "minecraft:enchantments"
			if _, isBook := st.Item().(item.EnchantedBook); isBook {
				key = "minecraft:stored_enchantments"
			}
			comps[key] = levels
		}
	}
	return comps
}

func translateSignSideNBT(side map[string]any) map[string]any {
	rawText, _ := side["Text"].(string)
	lines := strings.SplitN(rawText, "\n", 4)
	msgs := make([]map[string]any, 4)
	for i := range 4 {
		var line string
		if i < len(lines) {
			line = lines[i]
		}
		msgs[i] = javatext.NBT(text.Literal(line)).(map[string]any)
	}
	colorName := "black"
	if rawColor, ok := side["SignTextColor"].(int32); ok && rawColor != 0 {
		colorName = closestSignDyeColor(rawColor)
	}
	res := map[string]any{
		"messages": msgs,
		"color":    colorName,
	}
	if glowing, ok := side["IgnoreLighting"].(uint8); ok && glowing != 0 {
		res["has_glowing_text"] = byte(1)
	}
	return res
}

func closestSignDyeColor(argb int32) string {
	r := int(uint8(argb >> 16))
	g := int(uint8(argb >> 8))
	b := int(uint8(argb))
	bestName := "black"
	bestDist := math.MaxInt
	for _, col := range item.Colours() {
		rgba := col.SignRGBA()
		dr := r - int(rgba.R)
		dg := g - int(rgba.G)
		db := b - int(rgba.B)
		if dist := dr*dr + dg*dg + db*db; dist < bestDist {
			bestDist = dist
			bestName = col.String()
		}
	}
	return bestName
}

var bedrockBannerPatterns = map[string]string{
	"bo":  "minecraft:border",
	"bri": "minecraft:bricks",
	"mc":  "minecraft:circle",
	"cre": "minecraft:creeper",
	"cr":  "minecraft:cross",
	"cbo": "minecraft:curly_border",
	"ld":  "minecraft:diagonal_left",
	"rd":  "minecraft:diagonal_right",
	"lud": "minecraft:diagonal_up_left",
	"rud": "minecraft:diagonal_up_right",
	"flo": "minecraft:flower",
	"gra": "minecraft:gradient",
	"gru": "minecraft:gradient_up",
	"hh":  "minecraft:half_horizontal",
	"hhb": "minecraft:half_horizontal_bottom",
	"vh":  "minecraft:half_vertical",
	"vhr": "minecraft:half_vertical_right",
	"moj": "minecraft:mojang",
	"mr":  "minecraft:rhombus",
	"sku": "minecraft:skull",
	"ss":  "minecraft:small_stripes",
	"sc":  "minecraft:straight_cross",
	"bl":  "minecraft:square_bottom_left",
	"br":  "minecraft:square_bottom_right",
	"tl":  "minecraft:square_top_left",
	"tr":  "minecraft:square_top_right",
	"bs":  "minecraft:stripe_bottom",
	"cs":  "minecraft:stripe_center",
	"dls": "minecraft:stripe_downleft",
	"drs": "minecraft:stripe_downright",
	"ls":  "minecraft:stripe_left",
	"ms":  "minecraft:stripe_middle",
	"rs":  "minecraft:stripe_right",
	"ts":  "minecraft:stripe_top",
	"bt":  "minecraft:triangle_bottom",
	"tt":  "minecraft:triangle_top",
	"bts": "minecraft:triangles_bottom",
	"tts": "minecraft:triangles_top",
	"glb": "minecraft:globe",
	"pig": "minecraft:piglin",
	"flw": "minecraft:flow",
	"gus": "minecraft:guster",
}

var invertedDyeNames = [16]string{
	"black", "red", "green", "brown",
	"blue", "purple", "cyan", "light_gray",
	"gray", "pink", "lime", "yellow",
	"light_blue", "magenta", "orange", "white",
}

func translateBannerPatterns(raw any) []map[string]any {
	items, ok := raw.([]any)
	if !ok || len(items) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(items))
	for _, entry := range items {
		m, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		pat, _ := m["Pattern"].(string)
		javaPat, ok := bedrockBannerPatterns[pat]
		if !ok {
			continue
		}
		colorIdx, _ := m["Color"].(int32)
		if colorIdx < 0 || int(colorIdx) >= len(invertedDyeNames) {
			colorIdx = 0
		}
		out = append(out, map[string]any{
			"pattern": javaPat,
			"color":   invertedDyeNames[colorIdx],
		})
	}
	return out
}
