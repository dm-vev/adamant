package session

import (
	"fmt"
	"math/bits"
	"reflect"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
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

	dry      []int32
	wet      []int32
	dryHM    []uint8
	isWater  []bool
	isLiquid []bool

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
	blockCount := data.BlockCount()
	airSet, _ := blockTagMembership(data, "minecraft:air", blockCount)
	motionSet, hasMotionTag := blockTagMembership(data, "minecraft:blocks_motion_in_heightmap", blockCount)
	noLeavesSet, hasNoLeavesTag := blockTagMembership(data, "minecraft:blocks_motion_in_heightmap_no_leaves", blockCount)
	var latest *javadata.Table
	var latestMotionSet, latestNoLeavesSet []bool
	if !hasMotionTag || !hasNoLeavesTag {
		latest = javadata.Latest()
		if !hasMotionTag {
			latestMotionSet, _ = blockTagMembership(latest, "minecraft:blocks_motion_in_heightmap", latest.BlockCount())
		}
		if !hasNoLeavesTag {
			latestNoLeavesSet, _ = blockTagMembership(latest, "minecraft:blocks_motion_in_heightmap_no_leaves", latest.BlockCount())
		}
	}
	for bid := int32(0); bid < int32(blockCount); bid++ {
		name, start, count, ok := data.BlockStateRange(bid)
		if !ok || count <= 0 || start < 0 {
			continue
		}
		nonAir := !tagSetContains(airSet, bid)
		var lbid int32 = -1
		if latest != nil {
			if id, lok := latest.BlockID(name); lok {
				lbid = id
			}
		}
		var flags uint8
		if nonAir {
			flags |= hmWorldSurface
		}
		if hasBlockHeightmapTag(bid, hasMotionTag, motionSet, lbid, latestMotionSet, nonAir) {
			flags |= hmMotionBlocking
		}
		if hasBlockHeightmapTag(bid, hasNoLeavesTag, noLeavesSet, lbid, latestNoLeavesSet, nonAir) {
			flags |= hmMotionBlockingNoLeaves
		}
		end := min(int(start+count), len(hmFlags))
		for sid := int(start); sid < end; sid++ {
			hmFlags[sid] = flags
		}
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

func blockTagMembership(data *javadata.Table, tag string, count int) ([]bool, bool) {
	if data == nil || count <= 0 || !data.HasTag("block", tag) {
		return nil, false
	}
	ids, ok := data.VanillaTagIDs("block", tag)
	if !ok || len(ids) == 0 {
		return nil, false
	}
	set := make([]bool, count)
	for _, id := range ids {
		if id >= 0 && int(id) < len(set) {
			set[id] = true
		}
	}
	return set, true
}

func tagSetContains(set []bool, id int32) bool {
	return id >= 0 && int(id) < len(set) && set[id]
}

func hasBlockHeightmapTag(bid int32, hasTag bool, set []bool, lbid int32, latestSet []bool, nonAir bool) bool {
	if hasTag {
		return tagSetContains(set, bid)
	}
	if lbid >= 0 && latestSet != nil {
		return tagSetContains(latestSet, lbid)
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
		isLiquid:       make([]bool, count),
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
		dryID := resolveNativeBlockState(pm.data, reg, world.NativeState{Block: rid, Liquid: airRID}, false)
		intrinsicFluid := isIntrinsicFluidState(pm.data, dryID)
		m.isWater[i] = kind == 1
		m.isLiquid[i] = isLiq || intrinsicFluid
		m.dry[i] = dryID
		m.dryHM[i] = heightmapFlagsForState(pm, dryID, isLiq)
		if hasWater {
			if rid == airRID {
				m.wet[i] = resolveNativeBlockState(pm.data, reg, world.NativeState{Block: waterRID, Liquid: airRID}, false)
			} else {
				wetID := resolveNativeBlockState(pm.data, reg, world.NativeState{Block: rid, Liquid: waterRID}, true)
				if wetID == 0 && dryID != 0 {
					wetID = dryID
				}
				m.wet[i] = wetID
			}
		}
	}
	return m
}

func isIntrinsicFluidState(data *javadata.Table, stateID int32) bool {
	if data == nil || stateID <= 0 {
		return false
	}
	name, _, ok := data.BlockStateByID(stateID)
	if !ok {
		return false
	}
	switch name {
	case "minecraft:seagrass", "minecraft:tall_seagrass", "minecraft:kelp", "minecraft:kelp_plant", "minecraft:bubble_column":
		return true
	}
	return false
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
		return sid, heightmapFlagsForState(m.meta, sid, int(rid) < len(m.dryHM) && m.liquidBlock(rid))
	}
	if int(rid) >= len(m.dry) {
		return 0, 0
	}
	if wet && len(m.wet) > 0 {
		if rid == m.airRID && int(liquidRID) < len(m.dry) {
			return m.dry[liquidRID], hmWorldSurface | hmMotionBlocking | hmMotionBlockingNoLeaves
		}
		return m.wet[rid], hmWorldSurface | hmMotionBlocking | hmMotionBlockingNoLeaves
	}
	return m.dry[rid], m.dryHM[rid]
}

// mapBlock returns the Java block state ID for a world.Block.
func (m *blockMap) mapBlock(b world.Block) int32 {
	if b == nil {
		return 0
	}
	if p, ok := b.(block.Piston); ok {
		return mapPistonState(m.meta.data, p)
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

// mapPistonState maps block.Piston to its exact Java piston/sticky_piston state
// including extended=true/false (which EncodeBlock omits on Bedrock).
func mapPistonState(data *javadata.Table, p block.Piston) int32 {
	if data == nil {
		data = javadata.Latest()
	}
	name := "minecraft:piston"
	if p.Sticky {
		name = "minecraft:sticky_piston"
	}
	extended := "false"
	// pistonStateExtending == 1, pistonStateExtended == 2 (retracted == 0, retracting == 3).
	if p.State == 1 || p.State == 2 {
		extended = "true"
	}
	props := map[string]string{
		"facing":   p.Facing.String(),
		"extended": extended,
	}
	if id, _, _, ok := data.ResolveBlockState(name, props); ok {
		return id
	}
	return 0
}

func chestBlockInfo(b world.Block) (name string, facing cube.Direction, pairedWith func(cube.Pos) (cube.Pos, bool), ok bool) {
	switch c := b.(type) {
	case block.Chest:
		name, _ = c.EncodeBlock()
		return name, c.Facing, c.PairedWith, true
	case block.TrappedChest:
		name, _ = c.EncodeBlock()
		return name, c.Facing, c.PairedWith, true
	case block.CopperChest:
		name, _ = c.EncodeBlock()
		return name, c.Facing, c.PairedWith, true
	default:
		return "", 0, nil, false
	}
}

func (m *blockMap) mapChestState(pos cube.Pos, b world.Block, waterlogged bool) (int32, bool) {
	return mapChestBlockState(m.meta.data, pos, b, waterlogged)
}

func mapChestBlockState(data *javadata.Table, pos cube.Pos, b world.Block, waterlogged bool) (int32, bool) {
	name, facing, pairedWith, ok := chestBlockInfo(b)
	if !ok {
		return 0, false
	}
	pairPos, paired := pairedWith(pos)
	if !paired {
		return 0, false
	}
	var chestType string
	switch pairPos {
	case pos.Side(facing.RotateRight().Face()):
		chestType = "left"
	case pos.Side(facing.RotateLeft().Face()):
		chestType = "right"
	default:
		return 0, false
	}
	if data == nil {
		data = javadata.Latest()
	}
	props := map[string]string{
		"facing":      facing.String(),
		"type":        chestType,
		"waterlogged": strconv.FormatBool(waterlogged),
	}
	id, _, _, resolved := data.ResolveBlockState(name, props)
	return id, resolved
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
		wet := m.liquidIsWater(waterRID)
		if id := lookupJavaState(m.meta.data, st.Name, st.Properties, wet); id != 0 || !wet {
			return id
		}
		return lookupJavaState(m.meta.data, st.Name, st.Properties, false)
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

func (m *blockMap) liquidBlock(rid uint32) bool {
	if rid == m.airRID {
		return false
	}
	if int(rid) < len(m.isLiquid) {
		return m.isLiquid[rid]
	}
	return m.reg.LiquidBlock(rid)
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
	if wet && resolved == 0 && rid != m.airRID {
		resolved = resolveNativeBlockState(m.meta.data, m.reg, world.NativeState{Block: rid, Liquid: m.airRID, StateID: stateID}, false)
	}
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
	if waterlogged {
		dryNS := world.NativeState{Block: ns.Block, Liquid: reg.AirRuntimeID(), StateID: ns.StateID}
		if cs, err := world.CanonicalState(reg, dryNS); err == nil && cs.Name != "" {
			if id := lookupJavaState(data, cs.Name, cs.Properties, false); id != 0 || cs.Name == "minecraft:air" || cs.Name == "minecraft:cave_air" || cs.Name == "minecraft:void_air" {
				return id
			}
		}
	}
	if name, props, found := reg.RuntimeIDToState(ns.Block); found {
		if clamped := clampGroundLayerProps(name, props); clamped != nil {
			if id := lookupJavaState(data, name, clamped, waterlogged); id != 0 {
				return id
			}
		}
		if id, _, _, ok := data.ResolveBlockState(name, nil); ok {
			return id
		}
	}
	return 0
}

// clampGroundLayerProps maps Bedrock 0..7 growth values on leaf_litter,
// pink_petals, and wildflowers to Java's 1..4 segment/flower_amount while
// preserving cardinal facing.
func clampGroundLayerProps(name string, rawProps map[string]any) map[string]any {
	var propKey string
	switch name {
	case "minecraft:leaf_litter":
		propKey = "segment_amount"
	case "minecraft:pink_petals", "minecraft:wildflowers":
		propKey = "flower_amount"
	default:
		return nil
	}
	out := make(map[string]any, 2)
	if g, ok := rawProps["growth"]; ok {
		out[propKey] = clampIntRange(toIntValue(g)+1, 1, 4)
	}
	if f, ok := rawProps["minecraft:cardinal_direction"]; ok {
		out["facing"] = f
	} else if f, ok := rawProps["facing"]; ok {
		out["facing"] = f
	}
	return out
}

func clampIntRange(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func toIntValue(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int32:
		return int(x)
	case int64:
		return int(x)
	case uint8:
		return int(x)
	case string:
		n, _ := strconv.Atoi(x)
		return n
	default:
		return 0
	}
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
	switch name {
	case "minecraft:leaf_litter":
		if props != nil {
			if raw, ok := props["segment_amount"]; ok {
				props["segment_amount"] = strconv.Itoa(clampIntRange(toIntValue(raw), 1, 4))
			}
		}
	case "minecraft:pink_petals", "minecraft:wildflowers":
		if props != nil {
			if raw, ok := props["flower_amount"]; ok {
				props["flower_amount"] = strconv.Itoa(clampIntRange(toIntValue(raw), 1, 4))
			}
		}
	}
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
