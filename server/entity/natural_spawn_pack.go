package entity

import (
	"math"
	"slices"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// spawnCategoryForChunk ports NaturalSpawner.spawnCategoryForChunk: a group
// spawns around a random position in the chunk below its surface.
func (s *spawnState) spawnCategoryForChunk(c naturalSpawnCategory, chunk world.ChunkPos, r *vanilla.Random) {
	tx := s.tx
	x, z := int(chunk[0])*16+int(r.NextInt(16)), int(chunk[1])*16+int(r.NextInt(16))
	minY := tx.Range()[0]
	// The WORLD_SURFACE height map: the first empty block above the highest
	// block, or the bottom of an empty column.
	top := tx.HighestBlock(x, z) + 1
	if top == minY+1 {
		if _, air := tx.Block(cube.Pos{x, minY, z}).(block.Air); air {
			top = minY
		}
	}
	y := minY + int(r.NextInt(int32(top-minY+1)))
	if y >= minY+1 {
		s.spawnCategoryForPosition(c, chunk, cube.Pos{x, y, z}, r)
	}
}

// spawnCategoryForPosition ports NaturalSpawner.spawnCategoryForPosition: up
// to three groups of the same kind of mob spawn around a position, each
// mob a few blocks from the last, until the kind's cluster size is reached.
func (s *spawnState) spawnCategoryForPosition(c naturalSpawnCategory, chunk world.ChunkPos, start cube.Pos, r *vanilla.Random) {
	tx := s.tx
	if redstoneConductorAt(tx, start) {
		return
	}
	spawn := tx.World().EntityRegistry().Config().SpawnMob
	if spawn == nil {
		return
	}
	clusterSize := 0
	for range 3 {
		x, z := start[0], start[2]
		var data *world.NaturalSpawnEntry
		var group *world.EntitySpawnGroup
		maxCount := int(math.Ceil(float64(r.NextFloat() * 4)))
		groupSize := 0
		for ll := 0; ll < maxCount; ll++ {
			x += int(r.NextInt(6)) - int(r.NextInt(6)) //nolint:staticcheck // SA4000: two draws of the random source, as Java's NaturalSpawner.spawnCategoryForPosition does.
			z += int(r.NextInt(6)) - int(r.NextInt(6)) //nolint:staticcheck // SA4000: two draws of the random source, as Java's NaturalSpawner.spawnCategoryForPosition does.
			pos := cube.Pos{x, start[1], z}
			xx, zz := float64(x)+.5, float64(z)+.5
			dist, ok := s.nearestPlayerDistSqr(mgl64.Vec3{xx, float64(start[1]), zz})
			if !ok || !s.rightDistanceToPlayerAndSpawn(chunk, pos, dist) {
				continue
			}
			if data == nil {
				next, ok := s.randomSpawnMobAt(c, pos, r)
				if !ok {
					break
				}
				data = next
				maxCount = sampleSpawnCount(*data, r)
			}
			if !s.validSpawnPositionForType(c, *data, pos, dist, r) || !s.canSpawn(data.ID, pos) {
				continue
			}
			// Allocate once for the pack, only if a candidate reaches the factory.
			if group == nil {
				group = &world.EntitySpawnGroup{}
			}
			// Mob.finalizeSpawn draws from the level random the spawner
			// draws from.
			opts := world.EntitySpawnOpts{Position: mgl64.Vec3{xx, float64(start[1]), zz}, Rotation: cube.Rotation{float64(r.NextFloat() * 360), 0},
				SpawnReason: "natural", SpawnRandom: r, SpawnGroup: group}
			handle := spawn(data.ID, opts)
			if handle == nil {
				return
			}
			if !validPositionForMob(tx, handle, data.ID, pos, dist) {
				continue
			}
			e := tx.AddEntity(handle)
			clusterSize++
			groupSize++
			s.afterSpawn(data.ID, pos)
			if clusterSize >= maxSpawnClusterSize(data.ID) {
				return
			}
			if g, ok := e.(interface{ maxGroupSizeReached(int) bool }); ok && g.maxGroupSizeReached(groupSize) {
				break
			}
		}
	}
}

// sampleSpawnCount ports SpawnerData.count().sample: a constant count draws
// nothing.
func sampleSpawnCount(e world.NaturalSpawnEntry, r *vanilla.Random) int {
	if e.MinCount == e.MaxCount {
		return e.MinCount
	}
	return e.MinCount + int(r.NextInt(int32(e.MaxCount-e.MinCount+1)))
}

// maxSpawnClusterSize ports Mob.getMaxSpawnClusterSize.
func maxSpawnClusterSize(id string) int {
	switch id {
	case "minecraft:cod", "minecraft:salmon", "minecraft:tropical_fish", "minecraft:pufferfish", "minecraft:wolf":
		return 8
	case "minecraft:pillager", "minecraft:happy_ghast", "minecraft:ghast":
		return 1
	case "minecraft:horse", "minecraft:donkey", "minecraft:mule", "minecraft:skeleton_horse", "minecraft:zombie_horse", "minecraft:llama",
		"minecraft:trader_llama", "minecraft:camel", "minecraft:camel_husk":
		return 6
	}
	return 4
}

// rightDistanceToPlayerAndSpawn ports
// NaturalSpawner.isRightDistanceToPlayerAndSpawnPoint: mobs spawn more than
// 24 blocks from players and the world spawn, in entity-ticking chunks.
func (s *spawnState) rightDistanceToPlayerAndSpawn(chunk world.ChunkPos, pos cube.Pos, dist float64) bool {
	if dist <= 576 {
		return false
	}
	// The world spawn keeps mobs away only in the dimension it lies in, the
	// Overworld.
	if w := s.tx.World(); w.Dimension() == world.Overworld {
		if spawn := w.Spawn(); spawn.Vec3Centre().Sub(mgl64.Vec3{float64(pos[0]) + .5, float64(pos[1]), float64(pos[2]) + .5}).LenSqr() < 24*24 {
			return false
		}
	}
	at := world.ChunkPos{int32(pos[0] >> 4), int32(pos[2] >> 4)}
	return at == chunk || s.tx.EntityTicking(at)
}

// validSpawnPositionForType ports NaturalSpawner.isValidSpawnPostitionForType.
func (s *spawnState) validSpawnPositionForType(c naturalSpawnCategory, data world.NaturalSpawnEntry, pos cube.Pos, dist float64, r *vanilla.Random) bool {
	tx := s.tx
	category, ok := mobCategories[data.ID]
	if !ok || category == spawnMisc {
		return false
	}
	far := despawnDistance(data.ID)
	if data.ID != "minecraft:pillager" && data.ID != "minecraft:shulker" && dist > far*far {
		return false
	}
	if !slices.Contains(s.mobsAt(c, pos), data) || !spawnPositionOk(tx, data.ID, pos) || !checkSpawnRules(tx, data.ID, pos, r) {
		return false
	}
	t, ok := tx.World().EntityRegistry().Lookup(data.ID)
	if !ok {
		return false
	}
	return spawnNoCollision(tx, t.BBox(nil).Translate(mgl64.Vec3{float64(pos[0]) + .5, float64(pos[1]), float64(pos[2]) + .5}))
}

// validPositionForMob ports NaturalSpawner.isValidPositionForMob for a mob
// made but not yet in the world.
func validPositionForMob(tx *world.Tx, handle *world.EntityHandle, id string, pos cube.Pos, dist float64) bool {
	e := handle.WorldlessEntity(tx)
	m, ok := mobOf(e)
	if !ok {
		return true
	}
	far := despawnDistance(id)
	if dist > far*far && mobRemoveWhenFarAway(m, id, dist) {
		return false
	}
	box := handle.Type().BBox(e).Translate(e.Position())
	return mobSpawnWalkTarget(m, id, pos) && mobSpawnObstruction(tx, id, box)
}

// mobSpawnWalkTarget ports PathfinderMob.checkSpawnRules: a pathfinding mob
// spawns only where it would like to walk.
func mobSpawnWalkTarget(m *Mob, id string, pos cube.Pos) bool {
	switch id {
	case "minecraft:slime", "minecraft:magma_cube", "minecraft:sulfur_cube", "minecraft:ghast", "minecraft:phantom", "minecraft:bat", "minecraft:ender_dragon":
		// Mob.checkSpawnRules: these are no PathfinderMob.
		return true
	}
	if w, ok := m.Behaviour().(mobWalkTarget); ok {
		return w.walkTargetValue(m, pos) >= 0
	}
	if persistentAnimalIDs[id] {
		if _, grass := m.tx.Block(pos.Side(cube.FaceDown)).(block.Grass); grass {
			return true
		}
		return pathfindingLightCost(m.tx, pos) >= 0
	}
	if mobCategories[id] == spawnMonster {
		return -pathfindingLightCost(m.tx, pos) >= 0
	}
	return true
}

// mobSpawnObstruction ports Mob.checkSpawnObstruction and its overrides: a
// mob does not spawn in a fluid, unless it lives in one, nor into another
// living entity.
func mobSpawnObstruction(tx *world.Tx, id string, box cube.BBox) bool {
	unobstructed := !livingEntityIn(tx, box)
	switch id {
	case "minecraft:guardian", "minecraft:elder_guardian", "minecraft:drowned", "minecraft:strider", "minecraft:nautilus", "minecraft:zombie_nautilus",
		"minecraft:axolotl", "minecraft:dolphin", "minecraft:squid", "minecraft:glow_squid", "minecraft:cod", "minecraft:salmon",
		"minecraft:pufferfish", "minecraft:tropical_fish", "minecraft:tadpole":
		return unobstructed
	case "minecraft:ravager":
		return !liquidIn(tx, box)
	case "minecraft:ocelot":
		if !unobstructed || liquidIn(tx, box) {
			return false
		}
		pos := cube.PosFromVec3(box.Min().Add(box.Max()).Mul(.5))
		pos[1] = int(math.Floor(box.Min()[1]))
		if pos[1] < seaLevel(tx) {
			return false
		}
		below := tx.Block(pos.Side(cube.FaceDown))
		_, grass := below.(block.Grass)
		return grass || blockInTag(below, "leaves")
	}
	return unobstructed && !liquidIn(tx, box)
}

// playerCell is the size of the cells of spawnState.grid: the 128 blocks
// within which players count for spawning, so that every player that near
// a position is in its cell or one beside it.
const playerCell = 128

// playerLinearScanMax is the player count up to which scanning playerPos
// linearly in L1 cache is faster than grid hashing and map lookups.
const playerLinearScanMax = 24

// playerCellOf returns the cell of the grid holding x and z.
func playerCellOf(x, z float64) [2]int32 {
	return [2]int32{int32(math.Floor(x / playerCell)), int32(math.Floor(z / playerCell))}
}

// spawnGridCell pairs a grid cell coordinate with its slice of player indices
// for contiguous iteration without Go map iterator overhead.
type spawnGridCell struct {
	cell    [2]int32
	indices []int
}

// indexPlayers caches positions for cap counting and pack placement. Each
// distinct cell takes one old bucket before rebuildGridCells replaces the list.
func (s *spawnState) indexPlayers() {
	useGrid := len(s.players) > playerLinearScanMax
	spare := s.gridCells[:cap(s.gridCells)]
	for i, p := range s.players {
		pos := p.Position()
		s.playerPos[i] = pos
		if useGrid {
			c := playerCellOf(pos[0], pos[2])
			bucket := s.grid[c]
			if bucket == nil && len(s.grid) < len(spare) {
				bucket = spare[len(s.grid)].indices[:0]
			}
			s.grid[c] = append(bucket, i)
		}
	}
	if useGrid {
		s.rebuildGridCells()
	}
}

func (s *spawnState) rebuildGridCells() {
	s.gridCells = slices.Grow(s.gridCells[:0], len(s.grid))
	for cell, indices := range s.grid {
		s.gridCells = append(s.gridCells, spawnGridCell{cell: cell, indices: indices})
	}
}

// ensurePlayerPos populates and returns the cached player positions on s.
func (s *spawnState) ensurePlayerPos() []mgl64.Vec3 {
	if len(s.playerPos) == len(s.players) {
		return s.playerPos
	}
	s.playerPos = make([]mgl64.Vec3, len(s.players))
	for i, p := range s.players {
		s.playerPos[i] = p.Position()
	}
	return s.playerPos
}

// playersAround calls f with the index of each player in the cell of x and
// z or a cell beside it.
func (s *spawnState) playersAround(x, z float64, f func(i int)) {
	c := playerCellOf(x, z)
	for dx := int32(-1); dx <= 1; dx++ {
		for dz := int32(-1); dz <= 1; dz++ {
			for _, i := range s.grid[[2]int32{c[0] + dx, c[1] + dz}] {
				f(i)
			}
		}
	}
}

// playersNear ports ChunkMap.getPlayersCloseForSpawning: the players within
// 128 blocks of the centre of the chunk.
func (s *spawnState) playersNear(pos world.ChunkPos) []int {
	if len(s.players) == 1 {
		ppos := s.ensurePlayerPos()
		x, z := float64(pos[0])*16+8, float64(pos[1])*16+8
		dx, dz := x-ppos[0][0], z-ppos[0][2]
		if dx*dx+dz*dz < playerCell*playerCell {
			return singlePlayerNear[:]
		}
		return nil
	}
	if s.nearSpans != nil {
		if span, ok := s.nearSpans[pos]; ok {
			return s.nearFlat[span[0]:span[1]]
		}
		ppos := s.ensurePlayerPos()
		start := len(s.nearFlat)
		x, z := float64(pos[0])*16+8, float64(pos[1])*16+8
		if len(ppos) <= playerLinearScanMax || len(s.grid) == 0 {
			for i, p := range ppos {
				px, pz := x-p[0], z-p[2]
				if px*px+pz*pz < playerCell*playerCell {
					s.nearFlat = append(s.nearFlat, i)
				}
			}
		} else {
			c := playerCellOf(x, z)
			for dx := int32(-1); dx <= 1; dx++ {
				for dz := int32(-1); dz <= 1; dz++ {
					for _, i := range s.grid[[2]int32{c[0] + dx, c[1] + dz}] {
						p := ppos[i]
						px, pz := x-p[0], z-p[2]
						if px*px+pz*pz < playerCell*playerCell {
							s.nearFlat = append(s.nearFlat, i)
						}
					}
				}
			}
		}
		end := len(s.nearFlat)
		s.nearSpans[pos] = [2]int32{int32(start), int32(end)}
		return s.nearFlat[start:end]
	}
	if near, ok := s.near[pos]; ok {
		return near
	}
	ppos := s.ensurePlayerPos()
	var near []int
	x, z := float64(pos[0])*16+8, float64(pos[1])*16+8
	if len(ppos) <= playerLinearScanMax || len(s.grid) == 0 {
		for i, p := range ppos {
			dx, dz := x-p[0], z-p[2]
			if dx*dx+dz*dz < playerCell*playerCell {
				near = append(near, i)
			}
		}
	} else {
		s.playersAround(x, z, func(i int) {
			p := ppos[i]
			dx, dz := x-p[0], z-p[2]
			if dx*dx+dz*dz < playerCell*playerCell {
				near = append(near, i)
			}
		})
	}
	s.near[pos] = near
	return near
}

// cellMinDistSqr returns the minimum squared horizontal distance from (x, z)
// to any point in the given playerCell-sized grid cell.
func cellMinDistSqr(cell [2]int32, x, z float64) float64 {
	x0, x1 := float64(cell[0])*playerCell, float64(int64(cell[0])+1)*playerCell
	var dx float64
	if x < x0 {
		dx = x0 - x
	} else if x > x1 {
		dx = x - x1
	}
	z0, z1 := float64(cell[1])*playerCell, float64(int64(cell[1])+1)*playerCell
	var dz float64
	if z < z0 {
		dz = z0 - z
	} else if z > z1 {
		dz = z - z1
	}
	return dx*dx + dz*dz
}

// ringMinEdge returns the minimum horizontal distance from (x, z) to any cell
// outside Chebyshev distance ring of cell c.
func ringMinEdge(c [2]int32, ring int32, x, z float64) float64 {
	dXLo := x - float64(int64(c[0])-int64(ring))*playerCell
	dXHi := float64(int64(c[0])+int64(ring)+1)*playerCell - x
	dZLo := z - float64(int64(c[1])-int64(ring))*playerCell
	dZHi := float64(int64(c[1])+int64(ring)+1)*playerCell - z
	m := min(dXLo, dXHi, dZLo, dZHi)
	if m < 0 {
		return 0
	}
	return m
}

// nearestPlayerDistSqr returns the squared distance to the nearest player
// that is not spectating.
func (s *spawnState) nearestPlayerDistSqr(pos mgl64.Vec3) (float64, bool) {
	if len(s.players) == 0 {
		return 0, false
	}
	ppos := s.ensurePlayerPos()
	best, found := 0., false
	px, py, pz := pos[0], pos[1], pos[2]
	if len(ppos) <= playerLinearScanMax || len(s.grid) == 0 {
		for _, p := range ppos {
			dx, dy, dz := p[0]-px, p[1]-py, p[2]-pz
			if d := dx*dx + dy*dy + dz*dz; !found || d < best {
				best, found = d, true
			}
		}
		return best, found
	}
	c := playerCellOf(px, pz)
	scanCell := func(cell [2]int32) {
		if found && cellMinDistSqr(cell, px, pz) >= best {
			return
		}
		for _, i := range s.grid[cell] {
			p := ppos[i]
			dx, dy, dz := p[0]-px, p[1]-py, p[2]-pz
			if d := dx*dx + dy*dy + dz*dz; !found || d < best {
				best, found = d, true
			}
		}
	}
	// Ring 0: the cell containing pos.
	for _, i := range s.grid[c] {
		p := ppos[i]
		dx, dy, dz := p[0]-px, p[1]-py, p[2]-pz
		if d := dx*dx + dy*dy + dz*dz; !found || d < best {
			best, found = d, true
		}
	}
	if found {
		if edge := ringMinEdge(c, 0, px, pz); edge > 0 && best < edge*edge {
			return best, true
		}
	}
	// Expand Chebyshev rings while probing the ring border is cheaper than
	// scanning all populated cells in s.grid.
	var scanned int32
	for ring := int32(1); ring <= 2 && 8*int(ring) <= len(s.grid); ring++ {
		for dx := -ring; dx <= ring; dx++ {
			scanCell([2]int32{c[0] + dx, c[1] - ring})
			scanCell([2]int32{c[0] + dx, c[1] + ring})
		}
		for dz := -ring + 1; dz <= ring-1; dz++ {
			scanCell([2]int32{c[0] - ring, c[1] + dz})
			scanCell([2]int32{c[0] + ring, c[1] + dz})
		}
		scanned = ring
		if found {
			if edge := ringMinEdge(c, ring, px, pz); edge > 0 && best < edge*edge {
				return best, true
			}
		}
	}
	// Lazily build contiguous gridCells slice if a caller populated s.grid
	// directly without initSpawnState.
	if len(s.gridCells) != len(s.grid) {
		s.rebuildGridCells()
	}
	// Fallback: inspect remaining populated cells outside the scanned rings,
	// pruning any cell whose minimum horizontal distance already meets best.
	for _, gc := range s.gridCells {
		cell := gc.cell
		if cell[0] >= c[0]-scanned && cell[0] <= c[0]+scanned && cell[1] >= c[1]-scanned && cell[1] <= c[1]+scanned {
			continue
		}
		if found && cellMinDistSqr(cell, px, pz) >= best {
			continue
		}
		for _, i := range gc.indices {
			p := ppos[i]
			dx, dy, dz := p[0]-px, p[1]-py, p[2]-pz
			if d := dx*dx + dy*dy + dz*dz; !found || d < best {
				best, found = d, true
			}
		}
	}
	return best, found
}
