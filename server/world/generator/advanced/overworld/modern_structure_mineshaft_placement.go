package overworld

import (
	"strings"

	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/generator/advanced/internal/structure"
)

func mineLocal(p minePiece, x, y, z int32) (int32, int32, int32) {
	b := p.box
	switch p.facing {
	case "north":
		return b.Min[0] + x, b.Min[1] + y, b.Max[2] - z
	case "south":
		return b.Min[0] + x, b.Min[1] + y, b.Min[2] + z
	case "west":
		return b.Max[0] - z, b.Min[1] + y, b.Min[2] + x
	default:
		return b.Min[0] + z, b.Min[1] + y, b.Min[2] + x
	}
}

func mineBlockDirection(pieceDirection, local string) string {
	switch pieceDirection {
	case "south":
		switch local {
		case "north":
			return "south"
		case "south":
			return "north"
		}
	case "east":
		switch local {
		case "north":
			return "east"
		case "east":
			return "south"
		case "south":
			return "west"
		case "west":
			return "north"
		}
	case "west":
		switch local {
		case "north":
			return "west"
		case "east":
			return "south"
		case "south":
			return "east"
		case "west":
			return "north"
		}
	}
	return local
}

func mineTransformState(pieceDirection string, state world.BlockState) world.BlockState {
	if len(state.Properties) == 0 {
		return state
	}
	props := make(map[string]any, len(state.Properties))
	hasConnections := false
	for key, value := range state.Properties {
		if direction, ok := value.(string); ok && key == "facing" {
			value = mineBlockDirection(pieceDirection, direction)
		}
		if _, ok := value.(bool); ok && (key == "north" || key == "south" || key == "west" || key == "east") {
			hasConnections = true
			continue
		}
		if shape, ok := value.(string); ok && key == "shape" && state.Name == "minecraft:rail" && (pieceDirection == "east" || pieceDirection == "west") {
			if shape == "north_south" {
				value = "east_west"
			} else if shape == "east_west" {
				value = "north_south"
			}
		}
		props[key] = value
	}
	// Rotate true and false connections together. Leaving false keys in
	// place lets them overwrite a rotated true key in map iteration order.
	if hasConnections {
		for _, direction := range [...]string{"north", "east", "south", "west"} {
			if connected, ok := state.Properties[direction].(bool); ok {
				props[mineBlockDirection(pieceDirection, direction)] = connected
			}
		}
	}
	state.Properties = props
	return state
}

func mineJournalName(j *journalStructureWorld, x, y, z int32) string {
	name, ok := gamedata.BlockStateName(j.getBlockID(x, y, z))
	if !ok {
		panic("overworld: unknown mineshaft source block state")
	}
	return name
}

func mineJournalAir(j *journalStructureWorld, x, y, z int32) bool {
	switch mineJournalName(j, x, y, z) {
	case "minecraft:air", "minecraft:cave_air", "minecraft:void_air":
		return true
	}
	return false
}

func mineDirectName(j *journalStructureWorld, x, y, z int32) string {
	name, ok := gamedata.BlockStateName(j.stateID(x, y, z))
	if !ok {
		panic("overworld: unknown mineshaft source block state")
	}
	return name
}

func mineDirectAir(j *journalStructureWorld, x, y, z int32) bool {
	switch mineDirectName(j, x, y, z) {
	case "minecraft:air", "minecraft:cave_air", "minecraft:void_air":
		return true
	}
	return false
}

func mineCanBeReplaced(j *journalStructureWorld, wood string, x, y, z int32) bool {
	name := mineJournalName(j, x, y, z)
	planks, log, fence := "minecraft:oak_planks", "minecraft:oak_log", "minecraft:oak_fence"
	if wood == "mesa" {
		planks, log, fence = "minecraft:dark_oak_planks", "minecraft:dark_oak_log", "minecraft:dark_oak_fence"
	}
	return name != planks && name != log && name != fence && name != "minecraft:iron_chain"
}

func mineLiquidState(id uint32) bool {
	name, ok := gamedata.BlockStateName(id)
	if !ok {
		panic("overworld: unknown mineshaft liquid-query state")
	}
	if name == "minecraft:water" || name == "minecraft:lava" {
		return true
	}
	waterlogged, ok := gamedata.BlockStateBool(id, "waterlogged")
	return ok && waterlogged
}

func mineLiquid(env structure.ProcessorEnvironment, x, y, z int32) bool {
	id, err := env.BlockStateID(x, y, z)
	if err != nil {
		panic(err)
	}
	return mineLiquidState(id)
}

func mineInvalid(p minePiece, clip structure.Bounds, env structure.ProcessorEnvironment) bool {
	b := p.box
	x0 := max32(b.Min[0]-1, clip.Min[0])
	x1 := min32(b.Max[0]+1, clip.Max[0])
	y0 := max32(b.Min[1]-1, clip.Min[1])
	y1 := min32(b.Max[1]+1, clip.Max[1])
	z0 := max32(b.Min[2]-1, clip.Min[2])
	z1 := min32(b.Max[2]+1, clip.Max[2])
	if x0 > x1 || y0 > y1 || z0 > z1 {
		return false
	}
	biome := env.BiomeAt((x0+x1)/2, (y0+y1)/2, (z0+z1)/2)
	blocked, err := gamedata.BiomeTagContains("minecraft:mineshaft_blocking", biome)
	if err != nil {
		panic(err)
	}
	if blocked {
		return true
	}
	liquid := func(x, y, z int32) bool { return mineLiquid(env, x, y, z) }
	for x := x0; x <= x1; x++ {
		for z := z0; z <= z1; z++ {
			if liquid(x, y0, z) || liquid(x, y1, z) {
				return true
			}
		}
	}
	for x := x0; x <= x1; x++ {
		for y := y0; y <= y1; y++ {
			if liquid(x, y, z0) || liquid(x, y, z1) {
				return true
			}
		}
	}
	for z := z0; z <= z1; z++ {
		for y := y0; y <= y1; y++ {
			if liquid(x0, y, z) || liquid(x1, y, z) {
				return true
			}
		}
	}
	return false
}

func mineReplaceableByStructures(j *journalStructureWorld, x, y, z int32) bool {
	name := mineDirectName(j, x, y, z)
	return mineDirectAir(j, x, y, z) || name == "minecraft:water" || name == "minecraft:lava" || name == "minecraft:glow_lichen" || name == "minecraft:seagrass" || name == "minecraft:tall_seagrass"
}

func mineFalling(name string) bool {
	switch name {
	case "minecraft:sand", "minecraft:red_sand", "minecraft:gravel", "minecraft:anvil", "minecraft:chipped_anvil", "minecraft:damaged_anvil", "minecraft:dragon_egg", "minecraft:suspicious_sand", "minecraft:suspicious_gravel":
		return true
	}
	return strings.HasSuffix(name, "_concrete_powder")
}

func mineSupportColumn(p minePiece, env structure.ProcessorEnvironment, journal *journalStructureWorld, x, y, z int32, log, fence string) {
	wx, wy, wz := mineLocal(p, x, y, z)
	if !journal.inside(wx, wy, wz) {
		return
	}
	belowActive, aboveActive := true, true
	for distance := int32(1); belowActive || aboveActive; distance++ {
		if belowActive {
			yy := wy - distance
			name := mineDirectName(journal, wx, yy, wz)
			empty := mineReplaceableByStructures(journal, wx, yy, wz) && name != "minecraft:lava"
			if !empty && mineSturdy(journal, wx, yy, wz, 1) {
				for blockY := yy + 1; blockY < wy; blockY++ {
					journal.set(wx, blockY, wz, world.BlockState{Name: "minecraft:" + log, Properties: map[string]any{"axis": "y"}})
				}
				return
			}
			belowActive = distance <= 20 && empty && yy > int32(env.Range.Min()+1)
		}
		if aboveActive {
			yy := wy + distance
			name := mineDirectName(journal, wx, yy, wz)
			if !mineReplaceableByStructures(journal, wx, yy, wz) && !mineFalling(name) && journal.shape(wx, yy, wz).Center&1 != 0 {
				journal.set(wx, wy+1, wz, world.BlockState{Name: "minecraft:" + fence, Properties: map[string]any{"north": false, "south": false, "east": false, "west": false, "waterlogged": false}})
				for blockY := wy + 2; blockY < yy; blockY++ {
					journal.set(wx, blockY, wz, world.BlockState{Name: "minecraft:iron_chain", Properties: map[string]any{"axis": "y", "waterlogged": false}})
				}
				return
			}
			aboveActive = distance <= 50 && mineReplaceableByStructures(journal, wx, yy, wz) && yy < int32(env.Range.Max())
		}
	}
}

func mineOceanFloorState(id uint32) bool {
	name, ok := gamedata.BlockStateName(id)
	if !ok {
		panic("overworld: unknown mineshaft heightmap block state")
	}
	matches, err := gamedata.BlockTagContains("minecraft:blocks_motion_in_heightmap", name)
	if err != nil {
		panic(err)
	}
	return matches
}

func mineOceanFloorHeight(env structure.ProcessorEnvironment, journal *journalStructureWorld, x, z int32) int32 {
	baseHeight := env.BaseHeight(x, z, true)
	topRemoved, highestAdded := false, baseHeight
	for pos, id := range journal.writes {
		if pos[0] != x || pos[2] != z {
			continue
		}
		if pos[1] == baseHeight-1 && !mineOceanFloorState(id) {
			topRemoved = true
		}
		if pos[1] >= highestAdded && mineOceanFloorState(id) {
			highestAdded = pos[1] + 1
		}
	}
	if !topRemoved || highestAdded > baseHeight {
		return highestAdded
	}
	// The old top was removed and no higher solid block replaces it.
	for y := baseHeight - 2; y >= int32(env.Range.Min()); y-- {
		if mineOceanFloorState(journal.stateID(x, y, z)) {
			return y + 1
		}
	}
	return int32(env.Range.Min())
}

func mineInterior(p minePiece, clip structure.Bounds, env structure.ProcessorEnvironment, journal *journalStructureWorld, x, y, z int32) bool {
	wx, wy, wz := mineLocal(p, x, y+1, z)
	return journal.inside(wx, wy, wz) && wy < mineOceanFloorHeight(env, journal, wx, wz)
}

func mineSturdy(journal *journalStructureWorld, x, y, z int32, face uint8) bool {
	return journal.shape(x, y, z).Sturdy&(1<<face) != 0
}

func mineMaybeCobweb(p minePiece, clip structure.Bounds, env structure.ProcessorEnvironment, journal *journalStructureWorld, random *vanilla.Random, probability float32, x, y, z int32) {
	wx, wy, wz := mineLocal(p, x, y, z)
	if !mineInterior(p, clip, env, journal, x, y, z) || random.NextFloat() >= probability {
		return
	}
	sturdy := 0
	for _, d := range [][4]int32{{1, 0, 0, 4}, {-1, 0, 0, 5}, {0, 1, 0, 0}, {0, -1, 0, 1}, {0, 0, 1, 2}, {0, 0, -1, 3}} {
		nx, ny, nz := wx+d[0], wy+d[1], wz+d[2]
		if !journal.inside(nx, ny, nz) {
			continue
		}
		if mineSturdy(journal, nx, ny, nz, uint8(d[3])) {
			sturdy++
			if sturdy >= 2 {
				if mineCanBeReplaced(journal, p.wood, wx, wy, wz) {
					journal.set(wx, wy, wz, world.BlockState{Name: "minecraft:cobweb"})
				}
				return
			}
		}
	}
}

func mineLootChest(p minePiece, out *structure.Placement, journal *journalStructureWorld, random *vanilla.Random, x, y, z int32, loot string) {
	wx, wy, wz := mineLocal(p, x, y, z)
	if !journal.inside(wx, wy, wz) || !mineDirectAir(journal, wx, wy, wz) || mineDirectAir(journal, wx, wy-1, wz) {
		return
	}
	shape := "east_west"
	if random.NextBoolean() {
		shape = "north_south"
	}
	rail := mineTransformState(p.facing, world.BlockState{Name: "minecraft:rail", Properties: map[string]any{"shape": shape, "waterlogged": false}})
	journal.set(wx, wy, wz, rail)
	lootSeed := random.NextLong()
	out.Entities = append(out.Entities, structure.Entity{Pos: [3]float64{float64(wx) + 0.5, float64(wy) + 0.5, float64(wz) + 0.5}, BlockPos: [3]int32{wx, wy, wz}, NBT: map[string]any{"id": "minecraft:chest_minecart", "LootTable": loot, "LootTableSeed": lootSeed}, SpawnReason: "CHUNK_GENERATION"})
}
