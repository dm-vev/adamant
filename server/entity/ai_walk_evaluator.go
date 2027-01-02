package entity

import (
	"math"
	"math/bits"
	"strings"
	"sync"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// walkNodeEvaluator finds the nodes a walking mob may step to, ported from
// Java's WalkNodeEvaluator and NodeEvaluator.
type walkNodeEvaluator struct {
	canPassDoors, canOpenDoors, canFloat, canWalkOverFences bool
	// amphibious selects the evaluation of AmphibiousNodeEvaluator, which
	// makes deep water cost more if prefersShallow.
	amphibious, prefersShallow bool
	// frog selects the evaluation of Frog.FrogNodeEvaluator: a frog starts
	// at the bottom of its box in water, and finds open what stands on a
	// block it likes to jump to.
	frog bool
	// fly gives blocks the path types of FlyNodeEvaluator.
	fly bool
	// blocked, if set, blocks the positions it reports, as evaluators
	// overriding getPathType to return BLOCKED do.
	blocked func(m *Mob, pos cube.Pos) bool

	// The maluses an amphibious evaluator saves and restores while it finds a path.
	oldWalkable, oldWaterBorder float64
	hadWalkable, hadWaterBorder bool

	m *Mob
	// pw is what the evaluator reads the world through, the transaction
	// of m unless a parallel phase set a read view before prepare.
	pw      pathWorld
	scratch *pathSearchScratch
	// maxFall is Mob.getMaxFallDistance for the path being found.
	maxFall                                int
	entityWidth, entityHeight, entityDepth int
	multiCell                              bool
	mobWidth, mobHeight, maxStepUp         float64
	jumpStep                               int
	mobPos                                 cube.Pos
	mobOnRailChecked, mobOnRail            bool
	seaLevel                               int
	reusable                               [4]*pathNodeData
}

func (w *walkNodeEvaluator) pathWorld(m *Mob) pathWorld {
	if w.pw != nil {
		return w.pw
	}
	return m.tx
}

func (w *walkNodeEvaluator) prepare(m *Mob, scratch *pathSearchScratch, cache *pathTypeCache) {
	w.m = m
	w.scratch = scratch
	if w.pw == nil {
		w.pw, w.maxFall = m.tx, m.maxFallDistance()
	}
	if w.amphibious {
		// AmphibiousNodeEvaluator.prepare: swimming costs nothing, walking
		// costs and the water's edge too.
		w.oldWalkable, w.hadWalkable = m.AI.maluses[PathWalkable]
		w.oldWaterBorder, w.hadWaterBorder = m.AI.maluses[PathWaterBorder]
		m.AI.SetPathfindingMalus(PathWater, 0)
		m.AI.SetPathfindingMalus(PathWalkable, 6)
		m.AI.SetPathfindingMalus(PathWaterBorder, 4)
	}
	scratch.malus = pathMaluses
	for t, malus := range m.AI.maluses {
		scratch.malus[t] = malus
	}
	scratch.nodes.reset()
	scratch.types.reset()
	scratch.floors.reset()
	scratch.reader.init(w.pw, cache)
	scratch.reader.startTracking()

	bb := m.BBox()
	w.mobWidth, w.mobHeight = bb.Width(), bb.Height()
	w.entityWidth = int(math.Floor(w.mobWidth + 1))
	w.entityHeight = int(math.Floor(w.mobHeight + 1))
	w.entityDepth = w.entityWidth
	w.multiCell = w.entityWidth > 1 || w.entityHeight > 1 || w.entityDepth > 1
	if w.multiCell {
		scratch.blockTypes.reset()
	}
	w.maxStepUp = math.Max(1.125, m.AI.StepHeight)
	w.jumpStep = int(math.Floor(math.Max(1, m.AI.StepHeight)))
	w.mobPos = m.BlockPos()
	w.mobOnRailChecked, w.mobOnRail = false, false
	if w.amphibious && w.prefersShallow {
		w.seaLevel = seaLevel(m.tx)
	}
}

func (w *walkNodeEvaluator) done() {
	if w.amphibious && w.m != nil {
		if w.hadWalkable {
			w.m.AI.maluses[PathWalkable] = w.oldWalkable
		} else {
			delete(w.m.AI.maluses, PathWalkable)
		}
		if w.hadWaterBorder {
			w.m.AI.maluses[PathWaterBorder] = w.oldWaterBorder
		} else {
			delete(w.m.AI.maluses, PathWaterBorder)
		}
	}
	w.m, w.pw, w.scratch = nil, nil, nil
}

func (w *walkNodeEvaluator) node(x, y, z int) *pathNodeData {
	return w.scratch.nodes.getOrAlloc(x, y, z, &w.scratch.arena)
}

// blockAt returns the block at a position, or air if its chunk isn't
// loaded, as a PathNavigationRegion holds no unloaded chunks.
func (w *walkNodeEvaluator) blockAt(pos cube.Pos) world.Block {
	return pathBlockAt(w.pw, pos)
}

func (w *walkNodeEvaluator) cachedPathType(x, y, z int) PathType {
	key := pathNodeKey(x, y, z)
	if t, ok := w.scratch.types.get(key); ok {
		return t
	}
	t := w.pathTypeOfMob(x, y, z)
	w.scratch.types.put(key, t)
	return t
}

func (w *walkNodeEvaluator) cachedBlockType(x, y, z int) PathType {
	if !w.multiCell {
		return w.blockType(cube.Pos{x, y, z})
	}
	key := pathNodeKey(x, y, z)
	if t, ok := w.scratch.blockTypes.get(key); ok {
		return t
	}
	t := w.blockType(cube.Pos{x, y, z})
	w.scratch.blockTypes.put(key, t)
	return t
}

func (w *walkNodeEvaluator) isMobOnRail() bool {
	if !w.mobOnRailChecked {
		w.mobOnRailChecked = true
		w.mobOnRail = w.scratch.reader.pathTypeStatic(w.mobPos) == PathRail ||
			w.scratch.reader.pathTypeStatic(w.mobPos.Side(cube.FaceDown)) == PathRail
	}
	return w.mobOnRail
}

// pathTypeOfMob ports WalkNodeEvaluator.getPathTypeOfMob: the type of the
// blocks the mob would stand in.
func (w *walkNodeEvaluator) pathTypeOfMob(x, y, z int) PathType {
	var mask uint32
	count := 0
	var only, originRaw PathType
	for dx := range w.entityWidth {
		for dy := range w.entityHeight {
			for dz := range w.entityDepth {
				t := w.cachedBlockType(x+dx, y+dy, z+dz)
				if dx == 0 && dy == 0 && dz == 0 {
					originRaw = t
				}
				if t == PathDoorWoodClosed && w.canOpenDoors && w.canPassDoors {
					t = PathWalkableDoor
				}
				if t == PathDoorOpen && !w.canPassDoors {
					t = PathBlocked
				}
				if t == PathRail && !w.isMobOnRail() {
					t = PathUnpassableRail
				}
				bit := uint32(1) << t
				if mask&bit == 0 {
					mask |= bit
					count++
					only = t
				}
			}
		}
	}
	if count == 1 {
		return only
	}
	if mask&(1<<PathFence) != 0 {
		return PathFence
	}
	if mask&(1<<PathUnpassableRail) != 0 {
		return PathUnpassableRail
	}
	malusTable := &w.scratch.malus
	highest, highestMalus := PathBlocked, malusTable[PathBlocked]
	for rem := mask; rem != 0; rem &= rem - 1 {
		t := PathType(bits.TrailingZeros32(rem))
		malus := malusTable[t]
		if malus < 0 {
			return t
		}
		if malus >= highestMalus {
			highest, highestMalus = t, malus
		}
	}
	if w.entityWidth > 1 {
		cheaper := malusTable[originRaw] < highestMalus
		if cheaper && malusTable[PathBigMobsCloseToDanger] < highestMalus {
			return PathBigMobsCloseToDanger
		}
		return highest
	}
	if originRaw == PathOpen && highest != PathOpen && highestMalus == 0 {
		return PathOpen
	}
	return highest
}

// frogPreferJumpTo checks whether the block below pos is in the
// frog_prefer_jump_to tag using the block state ID bitset when available.
func (w *walkNodeEvaluator) frogPreferJumpTo(below cube.Pos) bool {
	if below[1] < w.scratch.reader.minY || below[1] > w.scratch.reader.maxY {
		return false
	}
	w.scratch.reader.chunkVersion(int32(below[0]>>4), int32(below[2]>>4))
	if id, err := w.pw.BlockStateID(below); err == nil && id != 0 {
		in, _ := gamedata.BlockTagContainsID("frog_prefer_jump_to", id)
		return in
	}
	return blockInTag(w.blockAt(below), "frog_prefer_jump_to")
}

// blockType returns the path type of a block, as WalkNodeEvaluator.getPathType
// and those of AmphibiousNodeEvaluator, to which water next to a solid block
// is its border, and FlyNodeEvaluator.
func (w *walkNodeEvaluator) blockType(pos cube.Pos) PathType {
	if w.blocked != nil && w.blocked(w.m, pos) {
		return PathBlocked
	}
	if w.fly {
		return w.scratch.reader.flyPathType(w.mobPos, pos)
	}
	if w.frog && w.frogPreferJumpTo(pos.Side(cube.FaceDown)) {
		return PathOpen
	}
	r := &w.scratch.reader
	if !w.amphibious || r.stateAt(pos[0], pos[1], pos[2]) != PathWater {
		return r.pathTypeStatic(pos)
	}
	for _, f := range cube.Faces() {
		s := pos.Side(f)
		if r.stateAt(s[0], s[1], s[2]) == PathBlocked {
			return PathWaterBorder
		}
	}
	return PathWater
}

// pathType returns the path type of a single block for the mob, as
// NodeEvaluator.getPathType.
func (w *walkNodeEvaluator) pathType(m *Mob, pos cube.Pos) PathType {
	if w.fly {
		return flyPathType(m, pos)
	}
	return pathTypeStatic(m.tx, pos)
}

// pathTypesByState caches the path types of blocks by Java block state ID,
// as the PathTypeCache of a ServerLevel caches them by position.
var pathTypesByState sync.Map

// computePathTypeFromState computes what pathTypeFromState returns for a
// block and reports whether its column was ready to be read.
func computePathTypeFromState(tx pathWorld, pos cube.Pos) (PathType, bool) {
	b, ok := tx.BlockLoaded(pos)
	if !ok {
		return PathOpen, false
	}
	if _, air := b.(block.Air); air {
		if _, wet := tx.Liquid(pos); !wet {
			return PathOpen, true
		}
	}
	id, err := tx.BlockStateID(pos)
	if err == nil && id != 0 {
		if t, ok := pathTypesByState.Load(id); ok {
			return t.(PathType), true
		}
	}
	t := computePathType(tx, pos, b, id)
	if err == nil && id != 0 {
		pathTypesByState.Store(id, t)
	}
	return t, true
}

func computePathType(tx pathWorld, pos cube.Pos, b world.Block, id uint32) PathType {
	name, props := "", map[string]any(nil)
	if id != 0 {
		name, props, _ = gamedata.BlockStateFromID(id)
	} else if state, err := world.CanonicalStateOf(b); err == nil {
		name, props = state.Name, state.Properties
	}
	name = strings.TrimPrefix(name, "minecraft:")
	tagged := func(tag string) bool {
		in, _ := gamedata.BlockTagContains(tag, "minecraft:"+name)
		return in
	}
	liquid, wet := tx.Liquid(pos)
	lava := wet && liquid.LiquidType() == "lava"
	water := wet && liquid.LiquidType() == "water"
	switch {
	case name == "air" || name == "cave_air" || name == "void_air" || name == "":
		if lava {
			return PathLava
		}
		if water {
			return PathWater
		}
		if name == "" && len(b.Model().BBox(pos, tx)) != 0 {
			return PathBlocked
		}
		return PathOpen
	case tagged("minecraft:trapdoors") || name == "lily_pad" || name == "big_dripleaf":
		return PathTrapdoor
	case name == "powder_snow":
		return PathPowderSnow
	case name == "cactus" || name == "sweet_berry_bush":
		return PathDamaging
	case name == "honey_block":
		return PathStickyHoney
	case name == "cocoa":
		return PathCocoa
	case name == "wither_rose" || tagged("minecraft:speleothems"):
		return PathDamageCautious
	case lava:
		return PathLava
	case tagged("minecraft:fire") || name == "magma_block" || name == "lava_cauldron" || tagged("minecraft:campfires") && props["lit"] == true:
		return PathFire
	case tagged("minecraft:doors"):
		if props["open"] == true {
			return PathDoorOpen
		}
		if name == "iron_door" {
			return PathDoorIronClosed
		}
		return PathDoorWoodClosed
	case tagged("minecraft:rails"):
		return PathRail
	case tagged("minecraft:leaves"):
		return PathLeaves
	case tagged("minecraft:fences") || tagged("minecraft:walls") || tagged("minecraft:fence_gates") && props["open"] != true:
		return PathFence
	case !pathfindableLandState(tx, pos, b, name, props, tagged):
		return PathBlocked
	case water:
		return PathWater
	}
	return PathOpen
}

// pathfindableLand reports if a land mob may walk through a block, as
// BlockState.isPathfindable(PathComputationType.LAND).
func pathfindableLand(tx pathWorld, pos cube.Pos, b world.Block) bool {
	state, err := world.CanonicalStateOf(b)
	if err != nil {
		return len(b.Model().BBox(pos, tx)) == 0
	}
	name := strings.TrimPrefix(state.Name, "minecraft:")
	return pathfindableLandState(tx, pos, b, name, state.Properties, func(tag string) bool {
		in, _ := gamedata.BlockTagContains(tag, state.Name)
		return in
	})
}

// pathfindableLandState ports the isPathfindable overrides of the blocks of
// Java for land: the blocks a mob never paths through although they don't
// fill their block, and the default of blocks without a full collision box.
func pathfindableLandState(tx pathWorld, pos cube.Pos, b world.Block, name string, props map[string]any, tagged func(string) bool) bool {
	switch {
	case tagged("minecraft:doors") || tagged("minecraft:fence_gates") || tagged("minecraft:trapdoors"):
		return props["open"] == true
	case name == "water" || name == "powder_snow":
		return true
	case name == "lava":
		return false
	case name == "snow":
		layers, _ := props["layers"].(int32)
		return layers < 5
	case tagged("minecraft:beds") || tagged("minecraft:cauldrons") || tagged("minecraft:anvil") || tagged("minecraft:candle_cakes") ||
		tagged("minecraft:campfires") || tagged("minecraft:fences") || tagged("minecraft:walls") || tagged("minecraft:slabs") ||
		tagged("minecraft:stairs") || tagged("minecraft:flower_pots") || tagged("minecraft:speleothems"):
		return false
	case strings.HasSuffix(name, "_skull") || strings.HasSuffix(name, "_head") || strings.HasSuffix(name, "chain") ||
		strings.HasSuffix(name, "chest") || strings.HasSuffix(name, "lantern") || strings.HasSuffix(name, "glass_pane") ||
		strings.HasSuffix(name, "_bars") || strings.HasSuffix(name, "lightning_rod") || strings.HasSuffix(name, "copper_golem_statue") ||
		strings.HasSuffix(name, "_shelf") || strings.HasSuffix(name, "_wall_hanging_sign") || strings.HasSuffix(name, "sculk_sensor"):
		return false
	}
	switch name {
	case "azalea", "flowering_azalea", "bamboo", "bell", "brewing_stand", "cactus", "cake", "chorus_plant", "cocoa", "composter",
		"conduit", "decorated_pot", "dragon_egg", "enchanting_table", "end_portal_frame", "farmland", "grindstone", "heavy_core",
		"hopper", "lectern", "mud", "dirt_path", "respawn_anchor", "end_rod", "sea_pickle", "soul_sand", "stonecutter", "iron_bars":
		return false
	}
	return !fullCollisionCube(tx, pos, b)
}

// fullCollisionCube reports if the collision shape of a block fills it.
func fullCollisionCube(tx world.BlockSource, pos cube.Pos, b world.Block) bool {
	boxes := b.Model().BBox(pos, tx)
	if len(boxes) != 1 {
		return false
	}
	bb := boxes[0]
	return bb.Min() == (mgl64.Vec3{}) && bb.Max() == (mgl64.Vec3{1, 1, 1})
}

// isPassable reports whether a loaded block has no collision boxes.
func isPassable(tx *world.Tx, pos cube.Pos) bool {
	b, loaded := tx.BlockLoaded(pos)
	if !loaded {
		return false
	}
	if isAir(b) {
		return true
	}
	return len(b.Model().BBox(pos, tx)) == 0
}

// isAir reports if a block is air.
func isAir(b world.Block) bool {
	_, ok := b.(block.Air)
	return ok
}

// pathWater reports if a position holds water.
func pathWater(tx pathWorld, pos cube.Pos) bool {
	rid, ok := tx.LiquidRID(pos)
	if !ok {
		return false
	}
	kind, _, _ := tx.World().BlockRegistry().LiquidInfo(rid)
	return kind == liquidKindWater
}
