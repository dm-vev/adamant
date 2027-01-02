package overworld

import (
	"fmt"
	"slices"

	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
)

func treeDecoratorPositions(positions []featurePos) []featurePos {
	if len(positions) < 2 {
		return positions
	}
	var set treePositionSet
	defer set.release()
	for _, pos := range positions {
		set.add(pos)
	}
	ordered := set.appendOrdered(make([]featurePos, 0, set.size))
	slices.SortStableFunc(ordered, func(a, b featurePos) int {
		return int(a.y) - int(b.y)
	})
	return ordered
}

func asAnySlice(v any) []any { a, _ := v.([]any); return a }

type treeDecoratorStateIDs struct {
	beeNest, creakingHeart uint32
	paleMoss               [2]uint32
	cocoa                  [4][3]uint32
	shelfMushroom          [4][2]uint32
}

var modernTreeDecoratorIDs = func() treeDecoratorStateIDs {
	literal := func(name string, properties map[string]any) uint32 {
		id, err := gamedata.BlockStateID("minecraft:"+name, properties)
		if err != nil {
			panic(err)
		}
		return id
	}
	var ids treeDecoratorStateIDs
	ids.beeNest = literal("bee_nest", map[string]any{"facing": "south", "honey_level": 0})
	ids.creakingHeart = literal("creaking_heart", map[string]any{"natural": true, "creaking_heart_state": "dormant"})
	for i := range 2 {
		ids.paleMoss[i] = literal("pale_hanging_moss", map[string]any{"tip": i == 1})
	}
	for facing, direction := range [...]string{"north", "east", "south", "west"} {
		for age := range 3 {
			ids.cocoa[facing][age] = literal("cocoa", map[string]any{"facing": direction, "age": age})
			if age < 2 {
				ids.shelfMushroom[facing][age] = literal("shelf_mushroom", map[string]any{"facing": direction, "age": age})
			}
		}
	}
	return ids
}()

func placeModernTreeDecorators(region *featureRegion, raw any, trunks, leaves, roots []featurePos, r *vanilla.Random) {
	if len(asAnySlice(raw)) == 0 {
		return
	}
	trunks = treeDecoratorPositions(trunks)
	leaves = treeDecoratorPositions(leaves)
	roots = treeDecoratorPositions(roots)
	for _, value := range asAnySlice(raw) {
		d := treeMap(value)
		switch treeName(d) {
		case "trunk_vine":
			for _, p := range trunks {
				for _, v := range []struct {
					dx, dz int32
					vineID int
				}{{-1, 0, 4}, {1, 0, 3}, {0, -1, 2}, {0, 1, 1}} {
					if r.NextInt(3) > 0 {
						q := treePos(p, v.dx, 0, v.dz)
						if treeIsAir(region, q) {
							treeDecoratorSetID(region, q, modernVineStateIDs[v.vineID])
						}
					}
				}
			}
		case "leave_vine":
			p := float32(0)
			if v, ok := d["probability"].(float64); ok {
				p = float32(v)
			}
			for _, leaf := range leaves {
				for _, v := range []struct {
					dx, dz int32
					vineID int
				}{{-1, 0, 4}, {1, 0, 3}, {0, -1, 2}, {0, 1, 1}} {
					if r.NextFloat() < p {
						q := treePos(leaf, v.dx, 0, v.dz)
						if treeIsAir(region, q) {
							for i := int32(0); i <= 4; i++ {
								at := treePos(q, 0, -i, 0)
								if !treeIsAir(region, at) {
									break
								}
								treeDecoratorSetID(region, at, modernVineStateIDs[v.vineID])
							}
						}
					}
				}
			}
		case "alter_ground":
			placeTreeAlterGround(region, d, trunks, roots, r)
		case "beehive":
			placeTreeBeeNest(region, d, trunks, leaves, r)
		case "cocoa":
			placeTreeCocoa(region, d, trunks, r)
		case "place_on_ground":
			placeTreeGroundDecorator(region, d, trunks, roots, r)
		case "attached_to_logs":
			placeTreeLogAttachments(region, d, trunks, r)
		case "attached_to_leaves":
			placeTreeLeafAttachments(region, d, leaves, r)
		case "pale_moss":
			placePaleMoss(region, d, trunks, leaves, r)
		case "shelf_mushroom":
			placeShelfMushrooms(region, d, trunks, r)
		case "creaking_heart":
			placeCreakingHeart(region, d, trunks, r)
		default:
			panic("overworld: unsupported tree decorator " + treeName(d))
		}
	}
}

func treeDecoratorSet(region *featureRegion, p featurePos, provider any, r *vanilla.Random) bool {
	state, actor, ok := region.SampleNativeState(provider, p, r)
	if !ok {
		return false
	}
	if region.treeDecorationPositions != nil {
		region.treeDecorationPositions.add(p)
	}
	return featureSetNativeBlockFlag19(region, p, state, actor)
}

func treeDecoratorSetID(region *featureRegion, p featurePos, id uint32) bool {
	if region.treeDecorationPositions != nil {
		region.treeDecorationPositions.add(p)
	}
	return region.setWithFlags(p, world.ResolveStateID(region.c.BlockRegistry(), id), 19)
}

func treeProbability(d map[string]any, key string, def float32) float32 {
	if v, ok := d[key].(float64); ok {
		return float32(v)
	}
	return def
}

func treeShufflePositions(in []featurePos, r *vanilla.Random) []featurePos {
	out := append([]featurePos(nil), in...)
	for i := len(out) - 1; i > 0; i-- {
		j := int(r.NextInt(int32(i + 1)))
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func treeDirections(raw any) []string {
	out := make([]string, 0)
	for _, v := range asAnySlice(raw) {
		out = append(out, normalizeResource(fmt.Sprint(v)))
	}
	return out
}

func treeNeighbor(p featurePos, d string) featurePos {
	switch d {
	case "down":
		return treePos(p, 0, -1, 0)
	case "up":
		return treePos(p, 0, 1, 0)
	case "north":
		return treePos(p, 0, 0, -1)
	case "south":
		return treePos(p, 0, 0, 1)
	case "west":
		return treePos(p, -1, 0, 0)
	default:
		return treePos(p, 1, 0, 0)
	}
}

func placeTreeBeeNest(region *featureRegion, d map[string]any, trunks, leaves []featurePos, r *vanilla.Random) {
	if len(trunks) == 0 || r.NextFloat() >= treeProbability(d, "probability", 0) {
		return
	}
	var hiveY int32
	if len(leaves) > 0 {
		hiveY = max(leaves[0].y-1, trunks[0].y+1)
	} else {
		hiveY = min(trunks[0].y+1+r.NextInt(3), trunks[len(trunks)-1].y)
	}
	dirs := [3]string{"east", "south", "west"}
	placements := make([]featurePos, 0)
	for _, p := range trunks {
		if p.y == hiveY {
			for _, dir := range dirs {
				placements = append(placements, treeNeighbor(p, dir))
			}
		}
	}
	for i := len(placements) - 1; i > 0; i-- {
		j := int(r.NextInt(int32(i + 1)))
		placements[i], placements[j] = placements[j], placements[i]
	}
	for _, p := range placements {
		if !treeIsAir(region, p) || !treeIsAir(region, treeNeighbor(p, "south")) {
			continue
		}
		if !treeDecoratorSetID(region, p, modernTreeDecoratorIDs.beeNest) {
			return
		}
		count := 2 + r.NextInt(2)
		bees := make([]any, 0, count)
		for range count {
			bees = append(bees, map[string]any{"entity_data": map[string]any{"id": "minecraft:bee"}, "ticks_in_hive": r.NextInt(599), "min_ticks_in_hive": int32(600)})
		}
		featureRecordBlockEntity(region, p, map[string]any{"id": "minecraft:beehive", "bees": bees})
		return
	}
}

func placeTreeCocoa(region *featureRegion, d map[string]any, trunks []featurePos, r *vanilla.Random) {
	if len(trunks) == 0 || r.NextFloat() >= treeProbability(d, "probability", 0) {
		return
	}
	baseY := trunks[0].y
	directions := [4]struct{ direction, opposite string }{{"north", "south"}, {"east", "west"}, {"south", "north"}, {"west", "east"}}
	for _, log := range trunks {
		if log.y-baseY > 2 {
			continue
		}
		for i, side := range directions {
			if r.NextFloat() <= .25 {
				p := treeNeighbor(log, side.opposite)
				if treeIsAir(region, p) {
					treeDecoratorSetID(region, p, modernTreeDecoratorIDs.cocoa[i][r.NextInt(3)])
				}
			}
		}
	}
}

func treeLowestTrunkRoots(trunks, roots []featurePos) []featurePos {
	if len(roots) == 0 {
		return trunks
	}
	if len(trunks) > 0 && roots[0].y == trunks[0].y {
		return append(append([]featurePos(nil), trunks...), roots...)
	}
	return roots
}

func placeTreeGroundDecorator(region *featureRegion, d map[string]any, trunks, roots []featurePos, r *vanilla.Random) {
	positions := treeLowestTrunkRoots(trunks, roots)
	if len(positions) == 0 {
		return
	}
	origin := positions[0]
	minY, minX, maxX, minZ, maxZ := origin.y, origin.x, origin.x, origin.z, origin.z
	for _, p := range positions {
		if p.y == minY {
			minX = min(minX, p.x)
			maxX = max(maxX, p.x)
			minZ = min(minZ, p.z)
			maxZ = max(maxZ, p.z)
		}
	}
	radius, height, tries := treeInt(d["radius"], 2, r), treeInt(d["height"], 1, r), treeInt(d["tries"], 128, r)
	provider := d["block_state_provider"]
	for range tries {
		p := featurePos{minX - radius + r.NextInt(maxX-minX+2*radius+1), minY - height + r.NextInt(height*2+1), minZ - radius + r.NextInt(maxZ-minZ+2*radius+1)}
		above := treePos(p, 0, 1, 0)
		n, _ := region.State(above)
		if normalizeResource(n) != "air" && normalizeResource(n) != "vine" {
			continue
		}
		if !treeSolidRender(region, p) || region.placementHeight(p.x, p.z, "MOTION_BLOCKING_NO_LEAVES") > above.y {
			continue
		}
		treeDecoratorSet(region, above, provider, r)
	}
}

func placeTreeAlterGround(region *featureRegion, d map[string]any, trunks, roots []featurePos, r *vanilla.Random) {
	positions := treeLowestTrunkRoots(trunks, roots)
	if len(positions) == 0 {
		return
	}
	minY := positions[0].y
	for _, p := range positions {
		if p.y != minY {
			continue
		}
		for _, offset := range [4][2]int32{{-1, -1}, {2, -1}, {-1, 2}, {2, 2}} {
			treeAlterGroundCircle(region, d["provider"], treePos(p, offset[0], 0, offset[1]), r)
		}
		for range 5 {
			selection := r.NextInt(64)
			x, z := selection%8, selection/8
			if x == 0 || x == 7 || z == 0 || z == 7 {
				treeAlterGroundCircle(region, d["provider"], treePos(p, -3+x, 0, -3+z), r)
			}
		}
	}
}

func treeAlterGroundCircle(region *featureRegion, provider any, origin featurePos, r *vanilla.Random) {
	for x := int32(-2); x <= 2; x++ {
		for z := int32(-2); z <= 2; z++ {
			if abs32(x) == 2 && abs32(z) == 2 {
				continue
			}
			for dy := int32(2); dy >= -3; dy-- {
				p := treePos(origin, x, dy, z)
				block, ok := sampleOptionalBlockState(region, p, provider, r)
				if ok {
					state, actor := region.resolveFeatureBlock(block, p)
					featureSetNativeBlockFlag19(region, p, state, actor)
					break
				}
				if !treeIsAir(region, p) && dy < 0 {
					break
				}
			}
		}
	}
}

func placeTreeLogAttachments(region *featureRegion, d map[string]any, trunks []featurePos, r *vanilla.Random) {
	dirs := treeDirections(d["directions"])
	for _, p := range treeShufflePositions(trunks, r) {
		dir := dirs[r.NextInt(int32(len(dirs)))]
		at := treeNeighbor(p, dir)
		if r.NextFloat() <= treeProbability(d, "probability", 0) && treeIsAir(region, at) {
			treeDecoratorSet(region, at, d["block_provider"], r)
		}
	}
}

func placeTreeLeafAttachments(region *featureRegion, d map[string]any, leaves []featurePos, r *vanilla.Random) {
	dirs := treeDirections(d["directions"])
	blacklist := make(map[featurePos]bool)
	for _, p := range treeShufflePositions(leaves, r) {
		dir := dirs[r.NextInt(int32(len(dirs)))]
		at := treeNeighbor(p, dir)
		if blacklist[at] || r.NextFloat() >= treeProbability(d, "probability", 0) {
			continue
		}
		empty := treeInt(d["required_empty_blocks"], 1, r)
		valid := true
		check := p
		for i := int32(0); i < empty; i++ {
			check = treeNeighbor(check, dir)
			if !treeIsAir(region, check) {
				valid = false
				break
			}
		}
		if !valid {
			continue
		}
		ex := treeInt(d["exclusion_radius_xz"], 0, r)
		ey := treeInt(d["exclusion_radius_y"], 0, r)
		for x := -ex; x <= ex; x++ {
			for y := -ey; y <= ey; y++ {
				for z := -ex; z <= ex; z++ {
					blacklist[treePos(at, x, y, z)] = true
				}
			}
		}
		treeDecoratorSet(region, at, d["block_provider"], r)
	}
}

func placePaleMoss(region *featureRegion, d map[string]any, trunks, leaves []featurePos, r *vanilla.Random) {
	logs := treeShufflePositions(trunks, r)
	if len(logs) == 0 {
		return
	}
	origin := logs[0]
	for _, p := range logs {
		if p.y < origin.y {
			origin = p
		}
	}
	if r.NextFloat() < treeProbability(d, "ground_probability", 0) {
		region.PlaceValue("pale_moss_patch", treePos(origin, 0, 1, 0), r)
	}
	for _, p := range trunks {
		if r.NextFloat() < treeProbability(d, "trunk_probability", 0) {
			down := treePos(p, 0, -1, 0)
			if treeIsAir(region, down) {
				treeHangMoss(region, down, r)
			}
		}
	}
	for _, p := range leaves {
		if r.NextFloat() < treeProbability(d, "leaves_probability", 0) {
			down := treePos(p, 0, -1, 0)
			if treeIsAir(region, down) {
				treeHangMoss(region, down, r)
			}
		}
	}
}

func treeHangMoss(region *featureRegion, p featurePos, r *vanilla.Random) {
	for treeIsAir(region, treePos(p, 0, -1, 0)) && !(r.NextFloat() < .5) {
		treeDecoratorSetID(region, p, modernTreeDecoratorIDs.paleMoss[0])
		p.y--
	}
	treeDecoratorSetID(region, p, modernTreeDecoratorIDs.paleMoss[1])
}

func treeShelfMushroom(region *featureRegion, p featurePos, facing string, standing bool, r *vanilla.Random) {
	if !treeCanBeReplaced(region, p) || treeIsWaterNearby(region, p) {
		return
	}
	if standing {
		below := treePos(p, 0, -1, 0)
		belowName, _ := region.State(below)
		if normalizeResource(belowName) == "shelf_mushroom" {
			return
		}
	}
	facingIndex := 0
	switch facing {
	case "east":
		facingIndex = 1
	case "south":
		facingIndex = 2
	case "west":
		facingIndex = 3
	}
	treeDecoratorSetID(region, p, modernTreeDecoratorIDs.shelfMushroom[facingIndex][r.NextInt(2)])
}

func treeIsWaterNearby(region *featureRegion, p featurePos) bool {
	for _, dir := range []string{"east", "west", "north", "south"} {
		name, _ := region.State(treeNeighbor(p, dir))
		if normalizeResource(name) == "water" {
			return true
		}
	}
	name, _ := region.State(p)
	return normalizeResource(name) == "water"
}

func placeShelfMushrooms(region *featureRegion, d map[string]any, trunks []featurePos, r *vanilla.Random) {
	if r.NextFloat() >= treeProbability(d, "probability", 0) || len(trunks) == 0 {
		return
	}
	if trunks[0].y == trunks[len(trunks)-1].y {
		first, last := trunks[0], trunks[len(trunks)-1]
		dirs := []string{"east", "west"}
		if first.x != last.x {
			dirs = []string{"north", "south"}
		}
		for _, log := range trunks {
			for _, facing := range dirs {
				if r.NextFloat() <= .25 {
					p := treeNeighbor(log, facing)
					if treeCanBeReplaced(region, p) && !treeIsWaterNearby(region, p) {
						adjacent := false
						for _, direction := range []string{"north", "east", "south", "west"} {
							if name, _ := region.State(treeNeighbor(p, direction)); normalizeResource(name) == "shelf_mushroom" {
								adjacent = true
							}
							if name, _ := region.State(treeNeighbor(log, direction)); normalizeResource(name) == "shelf_mushroom" {
								adjacent = true
							}
						}
						if !adjacent {
							treeShelfMushroom(region, p, facing, false, r)
						}
					}
				}
			}
		}
		return
	}
	dir := treeDirection(r.NextInt(4))
	clockwise := [2]int32{-dir[1], dir[0]}
	directions := []string{treeDirName(dir), treeDirName(clockwise)}
	baseY := trunks[0].y
	for _, log := range trunks {
		dy := log.y - baseY
		if dy < 1 || dy > 4 {
			continue
		}
		for _, facing := range directions {
			if r.NextFloat() <= .25 {
				p := treeNeighbor(log, facing)
				if !treeCanBeReplaced(region, p) || treeIsWaterNearby(region, p) {
					continue
				}
				below := treePos(p, 0, -1, 0)
				name, _ := region.State(below)
				if normalizeResource(name) != "shelf_mushroom" {
					treeShelfMushroom(region, p, facing, true, r)
					break
				}
			}
		}
	}
}

func treeDirName(dir [2]int32) string {
	if dir[0] < 0 {
		return "west"
	}
	if dir[0] > 0 {
		return "east"
	}
	if dir[1] < 0 {
		return "north"
	}
	return "south"
}

func placeCreakingHeart(region *featureRegion, d map[string]any, trunks []featurePos, r *vanilla.Random) {
	if len(trunks) == 0 || r.NextFloat() >= treeProbability(d, "probability", 0) {
		return
	}
	for _, p := range treeShufflePositions(trunks, r) {
		valid := true
		for _, dir := range []string{"down", "up", "north", "south", "west", "east"} {
			name := treeSourceStateName(region.nativeState(treeNeighbor(p, dir)).CanonicalID(region.c.BlockRegistry()))
			if !treeTagContains("#minecraft:logs", name) {
				valid = false
				break
			}
		}
		if valid {
			if treeDecoratorSetID(region, p, modernTreeDecoratorIDs.creakingHeart) {
				featureRecordBlockEntity(region, p, map[string]any{"id": "minecraft:creaking_heart"})
			}
			return
		}
	}
}
