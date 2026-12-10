package session

import (
	"fmt"
	"math/bits"
	"reflect"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	"github.com/dm-vev/adamant/server/world"
)

const (
	hmWorldSurface uint8 = 1 << iota
	hmMotionBlocking
	hmMotionBlockingNoLeaves
)

// blockMap holds precomputed per-BlockRegistry, per-protocol lookup slices so
// hot chunk and block-update paths perform zero map allocations.
type blockMap struct {
	meta           *protoMeta
	reg            world.BlockRegistry
	airRID         uint32
	waterSourceRID uint32
	hasWater       bool

	dry     []int32
	wet     []int32
	dryHM   []uint8
	isWater []bool

	stateIDCache sync.Map // key: (uint64(stateID) << 1) | waterBit -> int32
}

// protoMeta caches Java registry metadata and per-BlockRegistry blockMaps for
// one Java wire protocol version.
type protoMeta struct {
	data            *javadata.Table
	hmFlags         []uint8
	plainsBiomeID   int32
	directBlockBits int
	directBiomeBits int

	defaultMap         atomic.Pointer[blockMap]
	mapsMu             sync.Mutex
	maps               map[world.BlockRegistry]*blockMap
	biomeCacheFast     [256]atomic.Int32 // stored as javaBiomeID + 1; 0 means uncached
	biomeCacheOverflow sync.Map          // uint32 -> int32
}

var protoMetas sync.Map // int32 -> *protoMeta

func metaFor(data *javadata.Table) *protoMeta {
	if data == nil {
		data = javadata.Latest()
	}
	proto := data.Protocol()
	if v, ok := protoMetas.Load(proto); ok {
		return v.(*protoMeta)
	}
	built := buildProtoMeta(data)
	actual, _ := protoMetas.LoadOrStore(proto, built)
	return actual.(*protoMeta)
}

func buildProtoMeta(data *javadata.Table) *protoMeta {
	bsCount := data.BlockStateCount()
	hmFlags := make([]uint8, bsCount)
	hasMotionTag := data.HasTag("block", "minecraft:blocks_motion_in_heightmap")
	hasNoLeavesTag := data.HasTag("block", "minecraft:blocks_motion_in_heightmap_no_leaves")
	var latest *javadata.Table
	if !hasMotionTag || !hasNoLeavesTag {
		latest = javadata.Latest()
	}
	for sid := int32(0); sid < int32(bsCount); sid++ {
		name, _, ok := data.BlockStateByID(sid)
		if !ok {
			continue
		}
		bid, ok := data.BlockID(name)
		if !ok {
			continue
		}
		var flags uint8
		nonAir := !data.TagContainsID("block", "minecraft:air", bid)
		if nonAir {
			flags |= hmWorldSurface
		}
		if blockHasHeightmapFlag(data, latest, name, bid, "minecraft:blocks_motion_in_heightmap", hasMotionTag, nonAir) {
			flags |= hmMotionBlocking
		}
		if blockHasHeightmapFlag(data, latest, name, bid, "minecraft:blocks_motion_in_heightmap_no_leaves", hasNoLeavesTag, nonAir) {
			flags |= hmMotionBlockingNoLeaves
		}
		hmFlags[sid] = flags
	}
	plainsID, _ := data.BiomeID("minecraft:plains")
	return &protoMeta{
		data:            data,
		hmFlags:         hmFlags,
		plainsBiomeID:   plainsID,
		directBlockBits: max(15, bits.Len(uint(max(bsCount-1, 1)))),
		directBiomeBits: max(4, bits.Len(uint(max(data.BiomeCount()-1, 1)))),
		maps:            make(map[world.BlockRegistry]*blockMap),
	}
}

func blockHasHeightmapFlag(data, latest *javadata.Table, name string, bid int32, tag string, hasTag, nonAir bool) bool {
	if hasTag {
		return data.TagContainsID("block", tag, bid)
	}
	if latest != nil {
		if lbid, ok := latest.BlockID(name); ok {
			return latest.TagContainsID("block", tag, lbid)
		}
	}
	return nonAir
}

// warmBlockMapForProtocol pre-builds the runtime block state table for data+reg if available.
func warmBlockMapForProtocol(data *javadata.Table, reg world.BlockRegistry) {
	if reg == nil {
		return
	}
	blockMapForProtocol(data, reg)
}

// warmBlockMap pre-builds the runtime block state table for the latest protocol.
func warmBlockMap(reg world.BlockRegistry) {
	warmBlockMapForProtocol(javadata.Latest(), reg)
}

// blockMapFor returns the cached blockMap for the latest protocol and reg.
func blockMapFor(reg world.BlockRegistry) *blockMap {
	return blockMapForProtocol(javadata.Latest(), reg)
}

// blockMapForProtocol returns the cached blockMap for data and reg, building it on first use.
func blockMapForProtocol(data *javadata.Table, reg world.BlockRegistry) *blockMap {
	pm := metaFor(data)
	if reg == nil {
		reg = world.DefaultBlockRegistry
	}
	if reg == world.DefaultBlockRegistry {
		if m := pm.defaultMap.Load(); m != nil {
			return m
		}
		reg.Finalize()
		m := buildBlockMap(pm, reg)
		if len(m.dry) > 0 {
			pm.defaultMap.CompareAndSwap(nil, m)
			if cur := pm.defaultMap.Load(); cur != nil {
				return cur
			}
		}
		return m
	}

	reg.Finalize()
	comparableReg := reflect.TypeOf(reg).Comparable()
	if comparableReg {
		pm.mapsMu.Lock()
		m := pm.maps[reg]
		pm.mapsMu.Unlock()
		if m != nil && m.lenMatches(reg) {
			return m
		}
	}

	m := buildBlockMap(pm, reg)
	if comparableReg && len(m.dry) > 0 {
		pm.mapsMu.Lock()
		if existing := pm.maps[reg]; existing != nil && existing.lenMatches(reg) {
			pm.mapsMu.Unlock()
			return existing
		}
		pm.maps[reg] = m
		pm.mapsMu.Unlock()
	}
	return m
}

func (m *blockMap) lenMatches(reg world.BlockRegistry) bool {
	return len(m.dry) > 0 && len(m.dry) == reg.BlockCount()
}

func buildBlockMap(pm *protoMeta, reg world.BlockRegistry) *blockMap {
	count := max(reg.BlockCount(), 0)
	airRID := reg.AirRuntimeID()
	waterRID, hasWater := world.WaterSourceRuntimeID(reg)

	m := &blockMap{
		meta:           pm,
		reg:            reg,
		airRID:         airRID,
		waterSourceRID: waterRID,
		hasWater:       hasWater,
		dry:            make([]int32, count),
		isWater:        make([]bool, count),
	}
	if hasWater {
		m.wet = make([]int32, count)
	}
	if count > 0 {
		m.dryHM = make([]uint8, count)
	}

	for i := range count {
		rid := uint32(i)
		kind, _, _ := reg.LiquidInfo(rid)
		isLiq := reg.LiquidBlock(rid)
		m.isWater[i] = kind == 1
		dryID := resolveNativeBlockState(pm.data, reg, world.NativeState{Block: rid, Liquid: airRID}, false)
		m.dry[i] = dryID
		m.dryHM[i] = heightmapFlagsForState(pm, dryID, isLiq)
		if hasWater {
			if rid == airRID {
				m.wet[i] = resolveNativeBlockState(pm.data, reg, world.NativeState{Block: waterRID, Liquid: airRID}, false)
			} else {
				m.wet[i] = resolveNativeBlockState(pm.data, reg, world.NativeState{Block: rid, Liquid: waterRID}, true)
			}
		}
	}
	return m
}

func heightmapFlagsForState(pm *protoMeta, stateID int32, isLiquid bool) uint8 {
	var flags uint8
	if stateID >= 0 && int(stateID) < len(pm.hmFlags) {
		flags = pm.hmFlags[stateID]
	} else if stateID != 0 {
		flags = hmWorldSurface
	}
	if isLiquid {
		flags |= hmWorldSurface | hmMotionBlocking | hmMotionBlockingNoLeaves
	}
	return flags
}

// mapCell returns the Java block state ID and heightmap flags for a chunk cell.
func (m *blockMap) mapCell(rid, liquidRID, retainedStateID uint32) (int32, uint8) {
	wet := liquidRID != m.airRID && m.liquidIsWater(liquidRID)
	if retainedStateID != 0 {
		sid := m.resolveRetained(rid, liquidRID, retainedStateID, wet)
		if wet {
			return sid, hmWorldSurface | hmMotionBlocking | hmMotionBlockingNoLeaves
		}
		return sid, heightmapFlagsForState(m.meta, sid, int(rid) < len(m.dryHM) && m.reg.LiquidBlock(rid))
	}
	if int(rid) >= len(m.dry) {
		return 0, 0
	}
	if wet && len(m.wet) > 0 {
		return m.wet[rid], hmWorldSurface | hmMotionBlocking | hmMotionBlockingNoLeaves
	}
	return m.dry[rid], m.dryHM[rid]
}

// mapBlock returns the Java block state ID for a world.Block.
func (m *blockMap) mapBlock(b world.Block) int32 {
	if b == nil {
		return 0
	}
	if cs, ok := b.(interface{ CanonicalState() world.BlockState }); ok {
		st := cs.CanonicalState()
		return lookupJavaState(m.meta.data, st.Name, st.Properties, false)
	}
	rid := m.reg.BlockRuntimeID(b)
	if int(rid) < len(m.dry) {
		return m.dry[rid]
	}
	return 0
}

// mapWaterloggedBlock returns the Java block state ID for a primary block plus water layer.
func (m *blockMap) mapWaterloggedBlock(b world.Block, waterRID uint32) int32 {
	if b == nil {
		if m.hasWater && len(m.wet) > int(m.airRID) {
			return m.wet[m.airRID]
		}
		return 0
	}
	if cs, ok := b.(interface{ CanonicalState() world.BlockState }); ok {
		st := cs.CanonicalState()
		return lookupJavaState(m.meta.data, st.Name, st.Properties, m.liquidIsWater(waterRID))
	}
	rid := m.reg.BlockRuntimeID(b)
	id, _ := m.mapCell(rid, waterRID, 0)
	return id
}

func (m *blockMap) liquidIsWater(rid uint32) bool {
	if rid == m.airRID {
		return false
	}
	if int(rid) < len(m.isWater) {
		return m.isWater[rid]
	}
	kind, _, _ := m.reg.LiquidInfo(rid)
	return kind == 1
}

func (m *blockMap) resolveRetained(rid, liquidRID, stateID uint32, wet bool) int32 {
	key := uint64(stateID) << 1
	if wet {
		key |= 1
	}
	if cached, ok := m.stateIDCache.Load(key); ok {
		return cached.(int32)
	}
	ns := world.NativeState{Block: rid, Liquid: liquidRID, StateID: stateID}
	resolved := resolveNativeBlockState(m.meta.data, m.reg, ns, wet)
	m.stateIDCache.Store(key, resolved)
	return resolved
}

func resolveNativeBlockState(data *javadata.Table, reg world.BlockRegistry, ns world.NativeState, waterlogged bool) int32 {
	if data == nil {
		data = javadata.Latest()
	}
	if cs, err := world.CanonicalState(reg, ns); err == nil && cs.Name != "" {
		if id := lookupJavaState(data, cs.Name, cs.Properties, waterlogged); id != 0 || cs.Name == "minecraft:air" || cs.Name == "minecraft:cave_air" || cs.Name == "minecraft:void_air" {
			return id
		}
	}
	if name, _, found := reg.RuntimeIDToState(ns.Block); found {
		if id, _, _, ok := data.ResolveBlockState(name, nil); ok {
			return id
		}
	}
	return 0
}

func lookupJavaState(data *javadata.Table, name string, rawProps map[string]any, waterlogged bool) int32 {
	if name == "" {
		return 0
	}
	if data == nil {
		data = javadata.Latest()
	}
	decoded := world.DecodeStateProperties(rawProps)
	props := stringifyProperties(decoded)
	if waterlogged {
		if props == nil {
			props = make(map[string]string, 1)
		}
		props["waterlogged"] = "true"
	}
	if id, _, _, ok := data.ResolveBlockState(name, props); ok {
		return id
	}
	return 0
}

func stringifyProperties(props map[string]any) map[string]string {
	if len(props) == 0 {
		return nil
	}
	out := make(map[string]string, len(props))
	for k, v := range props {
		out[k] = formatPropertyValue(v)
	}
	return out
}

func formatPropertyValue(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case int:
		return strconv.Itoa(x)
	case int32:
		return strconv.FormatInt(int64(x), 10)
	case int64:
		return strconv.FormatInt(x, 10)
	case uint8:
		return strconv.FormatUint(uint64(x), 10)
	default:
		return fmt.Sprint(x)
	}
}

// mapBiomeID maps a native Adamant biome ID to the latest Java biome ID.
func mapBiomeID(nativeID uint32) int32 {
	return metaFor(javadata.Latest()).mapBiomeID(nativeID)
}

func (pm *protoMeta) mapBiomeID(nativeID uint32) int32 {
	if nativeID < uint32(len(pm.biomeCacheFast)) {
		if v := pm.biomeCacheFast[nativeID].Load(); v != 0 {
			return v - 1
		}
	} else if v, ok := pm.biomeCacheOverflow.Load(nativeID); ok {
		return v.(int32)
	}

	resolved := pm.plainsBiomeID
	if b, ok := world.BiomeByID(int(nativeID)); ok {
		resolved = pm.mapBiome(b)
	}
	if nativeID < uint32(len(pm.biomeCacheFast)) {
		pm.biomeCacheFast[nativeID].Store(resolved + 1)
	} else {
		pm.biomeCacheOverflow.Store(nativeID, resolved)
	}
	return resolved
}

func (pm *protoMeta) mapBiome(b world.Biome) int32 {
	if b == nil {
		return pm.plainsBiomeID
	}
	if id, _, _, ok := pm.data.ResolveBiome(world.CanonicalBiomeName(b)); ok {
		return id
	}
	return pm.plainsBiomeID
}
