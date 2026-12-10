package session

import (
	"fmt"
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

// blockMap holds precomputed per-BlockRegistry lookup slices so hot chunk and
// block-update paths perform zero map allocations.
type blockMap struct {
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

var (
	defaultBlockMap atomic.Pointer[blockMap]
	blockMapMu      sync.Mutex
	blockMaps       = make(map[world.BlockRegistry]*blockMap)

	javaStateFlagsOnce sync.Once
	javaBlockHMFlags   [javadata.BlockStateCount]uint8
	plainsJavaBiomeID  int32
	biomeCacheFast     [256]atomic.Int32 // stored as javaBiomeID + 1; 0 means uncached
	biomeCacheOverflow sync.Map          // uint32 -> int32
)

// warmBlockMap pre-builds the runtime block state table for reg if available.
func warmBlockMap(reg world.BlockRegistry) {
	if reg == nil {
		return
	}
	blockMapFor(reg)
}

// blockMapFor returns the cached blockMap for reg, building it on first use.
func blockMapFor(reg world.BlockRegistry) *blockMap {
	if reg == nil {
		reg = world.DefaultBlockRegistry
	}
	if reg == world.DefaultBlockRegistry {
		if m := defaultBlockMap.Load(); m != nil {
			return m
		}
		reg.Finalize()
		m := buildBlockMap(reg)
		if len(m.dry) > 0 {
			defaultBlockMap.CompareAndSwap(nil, m)
			if cur := defaultBlockMap.Load(); cur != nil {
				return cur
			}
		}
		return m
	}

	reg.Finalize()
	comparableReg := reflect.TypeOf(reg).Comparable()
	if comparableReg {
		blockMapMu.Lock()
		m := blockMaps[reg]
		blockMapMu.Unlock()
		if m != nil && m.lenMatches(reg) {
			return m
		}
	}

	m := buildBlockMap(reg)
	if comparableReg && len(m.dry) > 0 {
		blockMapMu.Lock()
		if existing := blockMaps[reg]; existing != nil && existing.lenMatches(reg) {
			blockMapMu.Unlock()
			return existing
		}
		blockMaps[reg] = m
		blockMapMu.Unlock()
	}
	return m
}

func (m *blockMap) lenMatches(reg world.BlockRegistry) bool {
	return len(m.dry) > 0 && len(m.dry) == reg.BlockCount()
}

func buildBlockMap(reg world.BlockRegistry) *blockMap {
	initJavaMetadataTables()
	count := max(reg.BlockCount(), 0)
	airRID := reg.AirRuntimeID()
	waterRID, hasWater := world.WaterSourceRuntimeID(reg)

	m := &blockMap{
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
		dryID := resolveNativeBlockState(reg, world.NativeState{Block: rid, Liquid: airRID}, false)
		m.dry[i] = dryID
		m.dryHM[i] = heightmapFlagsForState(dryID, isLiq)
		if hasWater {
			if rid == airRID {
				m.wet[i] = resolveNativeBlockState(reg, world.NativeState{Block: waterRID, Liquid: airRID}, false)
			} else {
				m.wet[i] = resolveNativeBlockState(reg, world.NativeState{Block: rid, Liquid: waterRID}, true)
			}
		}
	}
	return m
}

func initJavaMetadataTables() {
	javaStateFlagsOnce.Do(func() {
		if id, ok := javadata.BiomeID("minecraft:plains"); ok {
			plainsJavaBiomeID = id
		}
		for sid := int32(0); sid < javadata.BlockStateCount; sid++ {
			name, _, ok := javadata.BlockStateByID(sid)
			if !ok {
				continue
			}
			bid, ok := javadata.BlockID(name)
			if !ok {
				continue
			}
			var flags uint8
			if !javadata.TagContainsID("block", "minecraft:air", bid) {
				flags |= hmWorldSurface
			}
			if javadata.TagContainsID("block", "minecraft:blocks_motion_in_heightmap", bid) {
				flags |= hmMotionBlocking
			}
			if javadata.TagContainsID("block", "minecraft:blocks_motion_in_heightmap_no_leaves", bid) {
				flags |= hmMotionBlockingNoLeaves
			}
			javaBlockHMFlags[sid] = flags
		}
	})
}

func heightmapFlagsForState(stateID int32, isLiquid bool) uint8 {
	var flags uint8
	if stateID >= 0 && int(stateID) < len(javaBlockHMFlags) {
		flags = javaBlockHMFlags[stateID]
	} else if stateID != 0 {
		flags = hmWorldSurface
	}
	if isLiquid {
		flags |= hmWorldSurface | hmMotionBlocking | hmMotionBlockingNoLeaves
	}
	return flags
}

// mapCell returns the Java 26.3 block state ID and heightmap flags for a chunk cell.
func (m *blockMap) mapCell(rid, liquidRID, retainedStateID uint32) (int32, uint8) {
	wet := liquidRID != m.airRID && m.liquidIsWater(liquidRID)
	if retainedStateID != 0 {
		sid := m.resolveRetained(rid, liquidRID, retainedStateID, wet)
		if wet {
			return sid, hmWorldSurface | hmMotionBlocking | hmMotionBlockingNoLeaves
		}
		return sid, heightmapFlagsForState(sid, int(rid) < len(m.dryHM) && m.reg.LiquidBlock(rid))
	}
	if int(rid) >= len(m.dry) {
		return 0, 0
	}
	if wet && len(m.wet) > 0 {
		return m.wet[rid], hmWorldSurface | hmMotionBlocking | hmMotionBlockingNoLeaves
	}
	return m.dry[rid], m.dryHM[rid]
}

// mapBlock returns the Java 26.3 block state ID for a world.Block.
func (m *blockMap) mapBlock(b world.Block) int32 {
	if b == nil {
		return 0
	}
	if cs, ok := b.(interface{ CanonicalState() world.BlockState }); ok {
		st := cs.CanonicalState()
		return lookupJavaState(st.Name, st.Properties, false)
	}
	rid := m.reg.BlockRuntimeID(b)
	if int(rid) < len(m.dry) {
		return m.dry[rid]
	}
	return 0
}

// mapWaterloggedBlock returns the Java 26.3 block state ID for a primary block
// plus water layer (used for single-block updates across layers 0 and 1).
func (m *blockMap) mapWaterloggedBlock(b world.Block, waterRID uint32) int32 {
	if b == nil {
		if m.hasWater && len(m.wet) > int(m.airRID) {
			return m.wet[m.airRID]
		}
		return 0
	}
	if cs, ok := b.(interface{ CanonicalState() world.BlockState }); ok {
		st := cs.CanonicalState()
		return lookupJavaState(st.Name, st.Properties, m.liquidIsWater(waterRID))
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
	resolved := resolveNativeBlockState(m.reg, ns, wet)
	m.stateIDCache.Store(key, resolved)
	return resolved
}

func resolveNativeBlockState(reg world.BlockRegistry, ns world.NativeState, waterlogged bool) int32 {
	if cs, err := world.CanonicalState(reg, ns); err == nil && cs.Name != "" {
		if id := lookupJavaState(cs.Name, cs.Properties, waterlogged); id != 0 || cs.Name == "minecraft:air" || cs.Name == "minecraft:cave_air" || cs.Name == "minecraft:void_air" {
			return id
		}
	}
	if name, _, found := reg.RuntimeIDToState(ns.Block); found {
		if id, ok := javadata.DefaultBlockStateID(name); ok {
			return id
		}
	}
	return 0
}

func lookupJavaState(name string, rawProps map[string]any, waterlogged bool) int32 {
	if name == "" {
		return 0
	}
	decoded := world.DecodeStateProperties(rawProps)
	props := stringifyProperties(decoded)
	if waterlogged && supportsWaterlogged(name) {
		if props == nil {
			props = make(map[string]string, 1)
		}
		props["waterlogged"] = "true"
	}
	if id, ok := javadata.BlockStateID(name, props); ok {
		return id
	}
	if waterlogged {
		delete(props, "waterlogged")
		if id, ok := javadata.BlockStateID(name, props); ok {
			return id
		}
	}
	if defID, ok := javadata.DefaultBlockStateID(name); ok {
		return defID
	}
	return 0
}

func supportsWaterlogged(name string) bool {
	defID, ok := javadata.DefaultBlockStateID(name)
	if !ok {
		return false
	}
	_, defProps, ok := javadata.BlockStateByID(defID)
	if !ok {
		return false
	}
	_, has := defProps["waterlogged"]
	return has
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

// mapBiomeID maps a native Adamant biome ID to a Java 26.3 synchronized biome ID.
func mapBiomeID(nativeID uint32) int32 {
	initJavaMetadataTables()
	if nativeID < uint32(len(biomeCacheFast)) {
		if v := biomeCacheFast[nativeID].Load(); v != 0 {
			return v - 1
		}
	} else if v, ok := biomeCacheOverflow.Load(nativeID); ok {
		return v.(int32)
	}

	resolved := plainsJavaBiomeID
	if b, ok := world.BiomeByID(int(nativeID)); ok {
		resolved = mapBiome(b)
	}
	if nativeID < uint32(len(biomeCacheFast)) {
		biomeCacheFast[nativeID].Store(resolved + 1)
	} else {
		biomeCacheOverflow.Store(nativeID, resolved)
	}
	return resolved
}

// mapBiome maps a world.Biome to its Java 26.3 synchronized biome ID.
func mapBiome(b world.Biome) int32 {
	initJavaMetadataTables()
	if b == nil {
		return plainsJavaBiomeID
	}
	if id, ok := javadata.BiomeID(world.CanonicalBiomeName(b)); ok {
		return id
	}
	return plainsJavaBiomeID
}
