package entity

import (
	"cmp"
	"math"
	"slices"
	"sync"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// This file ports NaturalSpawner and the spawning half of
// ServerChunkCache.tickChunks.

// spawnCategoryMagicNumber is NaturalSpawner.MAGIC_NUMBER, the chunks around
// one player: a mob cap counts per 17 by 17 chunks.
const spawnCategoryMagicNumber = 17 * 17

// pointCharge is a PotentialCalculator.PointCharge.
type pointCharge struct {
	pos    cube.Pos
	charge float64
}

var singlePlayerNear = [1]int{0}

// spawnState ports NaturalSpawner.SpawnState with its LocalMobCapCalculator.
type spawnState struct {
	tx           *world.Tx
	players      []world.Entity
	chunkCount   int
	counts       [8]int
	charges      []pointCharge
	near         map[world.ChunkPos][]int
	playerCounts [][8]int
	lastPos      cube.Pos
	lastType     string
	lastCharge   float64
	lastValid    bool
	// grid holds the indices of the players in cells of playerCell blocks,
	// so that the players near a position are found among few.
	grid      map[[2]int32][]int
	gridCells []spawnGridCell
	// playerPos caches each player's position in players order.
	playerPos []mgl64.Vec3

	// Reusable scratch buffers when acquired via acquireSpawnState.
	pooled         bool
	trackersBuf    []world.Entity
	centresBuf     []world.ChunkPos
	stripsBuf      []chunkRun
	runsBuf        []chunkRun
	trackerRunsBuf []chunkRun
	chunkX, chunkZ []int32
	posX, posZ     []float64
	byX, byZ       []int
	column         []int
	ends, nearBuf  []int
	spawnOut       []spawnChunk
	nearFlat       []int
	nearSpans      map[world.ChunkPos][2]int32
	typeCache      map[world.EntityType]spawnTypeInfo
}

var spawnStatePool = sync.Pool{
	New: func() any {
		return &spawnState{
			pooled:    true,
			near:      make(map[world.ChunkPos][]int, 32),
			nearSpans: make(map[world.ChunkPos][2]int32, 64),
			grid:      make(map[[2]int32][]int, 16),
			typeCache: make(map[world.EntityType]spawnTypeInfo, 64),
		}
	},
}

func acquireSpawnState() *spawnState {
	return spawnStatePool.Get().(*spawnState)
}

func releaseSpawnState(s *spawnState) {
	if s == nil || !s.pooled {
		return
	}
	s.players = nil
	clear(s.trackersBuf)
	s.trackersBuf = s.trackersBuf[:0]
	s.tx = nil
	s.lastValid = false
	s.counts = [8]int{}
	s.charges = s.charges[:0]
	s.playerPos = s.playerPos[:0]
	s.playerCounts = s.playerCounts[:0]
	s.centresBuf = s.centresBuf[:0]
	s.stripsBuf = s.stripsBuf[:0]
	s.runsBuf = s.runsBuf[:0]
	s.trackerRunsBuf = s.trackerRunsBuf[:0]
	s.nearBuf = s.nearBuf[:0]
	s.ends = s.ends[:0]
	s.nearFlat = s.nearFlat[:0]
	for i := range s.spawnOut {
		s.spawnOut[i].near = nil
	}
	s.spawnOut = s.spawnOut[:0]
	clear(s.near)
	clear(s.nearSpans)
	clear(s.grid)
	// Keep small index buffers in their grid slots for the next tick.
	for i, cell := range s.gridCells {
		if cap(cell.indices) > 256 {
			s.gridCells[i].indices = nil
		}
	}
	s.gridCells = s.gridCells[:0]
	spawnStatePool.Put(s)
}

// spawnNaturally ports ServerChunkCache.tickChunks for natural spawning: each
// chunk within eight chunks of a player and 128 blocks of one spawns the
// categories of mobs that are under their caps.
func spawnNaturally(tx *world.Tx, players []world.Entity, r *vanilla.Random) {
	state := acquireSpawnState()
	defer releaseSpawnState(state)

	// DistanceManager.naturalSpawnChunkCounter: the chunks within eight of
	// a player, spectators included while they generate chunks.
	trackers := players
	if tx.World().GameRuleBool("spectators_generate_chunks") {
		state.trackersBuf = state.trackersBuf[:0]
		for p := range tx.Players() {
			state.trackersBuf = append(state.trackersBuf, p)
		}
		trackers = state.trackersBuf
	}
	state.centresBuf, state.stripsBuf, state.trackerRunsBuf = chunkRunsInto(trackers, 8, state.centresBuf[:0], state.stripsBuf[:0], state.trackerRunsBuf[:0])
	trackerRuns := state.trackerRunsBuf
	chunkCount := 0
	for _, run := range trackerRuns {
		chunkCount += int(run.z1-run.z0) + 1
	}
	initSpawnState(state, tx, players, chunkCount)
	w := tx.World()
	// ServerChunkCache.spawnEnemies follows the spawn_monsters rule alone:
	// on peaceful the spawn rules of each kind turn monsters away, and
	// hoglins and piglins still spawn.
	enemies := w.MonsterSpawningEnabled()
	persistent := tx.CurrentTick()%400 == 0
	var catBuf [len(spawningCategories)]naturalSpawnCategory
	categories := catBuf[:0]
	for _, c := range spawningCategories {
		friendly, isPersistent := c != spawnMonster, c == spawnCreature
		if (enemies || friendly) && (persistent || !isPersistent) && state.canSpawnGlobal(c) {
			categories = append(categories, c)
		}
	}
	// A chunk with a player within 128 blocks of its centre is within eight
	// chunks of the player, so the chunks around the players spawning hold
	// every chunk the trackers' do that may spawn mobs.
	runs := trackerRuns
	if len(trackers) != len(players) {
		state.centresBuf, state.stripsBuf, state.runsBuf = chunkRunsInto(players, 8, state.centresBuf[:0], state.stripsBuf[:0], state.runsBuf[:0])
		runs = state.runsBuf
	}
	chunks := state.spawningChunks(runs)
	// Util.shuffle.
	for i := len(chunks); i > 1; i-- {
		j := int(r.NextInt(int32(i)))
		chunks[i-1], chunks[j] = chunks[j], chunks[i-1]
	}
	if len(categories) == 0 {
		return
	}
	for _, chunk := range chunks {
		for _, c := range categories {
			if state.canSpawnLocal(c, chunk.near) {
				state.spawnCategoryForChunk(c, chunk.pos, r)
			}
		}
	}
}

// chunkRun is a run of chunks in the column of chunk X x, from chunk Z z0
// to z1.
type chunkRun struct{ x, z0, z1 int32 }

// chunkOf returns the chunk holding the entity passed.
func chunkOf(e world.Entity) world.ChunkPos {
	pos := e.Position()
	return world.ChunkPos{int32(math.Floor(pos[0])) >> 4, int32(math.Floor(pos[2])) >> 4}
}

// chunkRunsAround returns the chunks within r chunks of the chunks of the
// entities passed, as runs that do not overlap, in order of X and then Z.
func chunkRunsAround(entities []world.Entity, r int32) []chunkRun {
	_, _, runs := chunkRunsInto(entities, r, nil, nil, nil)
	return runs
}

func chunkRunsInto(entities []world.Entity, r int32, centres []world.ChunkPos, strips, runs []chunkRun) ([]world.ChunkPos, []chunkRun, []chunkRun) {
	if cap(centres) < len(entities) {
		centres = make([]world.ChunkPos, 0, len(entities))
	} else {
		centres = centres[:0]
	}
	for _, e := range entities {
		centres = append(centres, chunkOf(e))
	}
	slices.SortFunc(centres, compareChunks)
	centres = slices.Compact(centres)
	// Centres are sorted by (x, z): merge overlapping [z-r, z+r] intervals per
	// unique x before expanding across [x-r, x+r], shrinking the run count to
	// sort by ~5x in crowded towns while keeping identical merged output.
	strips = strips[:0]
	for _, c := range centres {
		z0, z1 := c[1]-r, c[1]+r
		if n := len(strips); n > 0 && strips[n-1].x == c[0] && z0 <= strips[n-1].z1+1 {
			strips[n-1].z1 = max(strips[n-1].z1, z1)
			continue
		}
		strips = append(strips, chunkRun{x: c[0], z0: z0, z1: z1})
	}
	need := len(strips) * int(2*r+1)
	if cap(runs) < need {
		runs = make([]chunkRun, 0, need)
	} else {
		runs = runs[:0]
	}
	for _, st := range strips {
		for x := st.x - r; x <= st.x+r; x++ {
			runs = append(runs, chunkRun{x: x, z0: st.z0, z1: st.z1})
		}
	}
	slices.SortFunc(runs, func(a, b chunkRun) int {
		return cmp.Or(cmp.Compare(a.x, b.x), cmp.Compare(a.z0, b.z0))
	})
	merged := runs[:0]
	for _, run := range runs {
		if n := len(merged); n > 0 && merged[n-1].x == run.x && run.z0 <= merged[n-1].z1+1 {
			merged[n-1].z1 = max(merged[n-1].z1, run.z1)
			continue
		}
		merged = append(merged, run)
	}
	return centres, strips, merged
}

// compareChunks orders chunks by X and then Z.
func compareChunks(a, b world.ChunkPos) int {
	return cmp.Or(cmp.Compare(a[0], b[0]), cmp.Compare(a[1], b[1]))
}

// spawnChunk is a chunk mobs may spawn in and the indices of the players
// near it.
type spawnChunk struct {
	pos  world.ChunkPos
	near []int
}

func (s *spawnState) spawningChunksSingle(runs []chunkRun) []spawnChunk {
	chunks := s.spawnOut[:0]
	p := s.players[0].Position()
	px, pz := p[0], p[2]
	const limit = playerCell * playerCell
	for _, run := range runs {
		dx := float64(run.x)*16 + 8 - px
		dx2 := dx * dx
		if dx2 >= limit {
			continue
		}
		for z := run.z0; z <= run.z1; z++ {
			dz := float64(z)*16 + 8 - pz
			if dx2+dz*dz < limit {
				if pos := (world.ChunkPos{run.x, z}); s.tx.EntityTicking(pos) {
					chunks = append(chunks, spawnChunk{pos: pos, near: singlePlayerNear[:]})
				}
			}
		}
	}
	s.spawnOut = chunks
	return chunks
}

func (s *spawnState) preparePlayerSweep() {
	n := len(s.players)
	if cap(s.chunkX) < n {
		s.chunkX, s.chunkZ = make([]int32, n), make([]int32, n)
		s.posX, s.posZ = make([]float64, n), make([]float64, n)
		s.byX, s.byZ = make([]int, n), make([]int, n)
	} else {
		s.chunkX, s.chunkZ = s.chunkX[:n], s.chunkZ[:n]
		s.posX, s.posZ = s.posX[:n], s.posZ[:n]
		s.byX, s.byZ = s.byX[:n], s.byZ[:n]
	}
	chunkX, chunkZ, posX, posZ, byX, byZ := s.chunkX, s.chunkZ, s.posX, s.posZ, s.byX, s.byZ
	ppos := s.ensurePlayerPos()
	for i := range n {
		pos := ppos[i]
		chunkX[i] = int32(math.Floor(pos[0])) >> 4
		chunkZ[i] = int32(math.Floor(pos[2])) >> 4
		posX[i], posZ[i] = pos[0], pos[2]
		byX[i], byZ[i] = i, i
	}
	slices.SortStableFunc(byX, func(a, b int) int { return cmp.Compare(chunkX[a], chunkX[b]) })
	slices.SortStableFunc(byZ, func(a, b int) int { return cmp.Compare(chunkZ[a], chunkZ[b]) })
}

// spawningChunks ports ChunkMap.collectSpawningChunks with the check of
// ServerLevel.canSpawnEntitiesInChunk: the entity-ticking chunks of the runs
// passed with players near, in the order of the runs. The players near each
// are found among those within eight chunks of it, which are swept along
// the runs.
func (s *spawnState) spawningChunks(runs []chunkRun) []spawnChunk {
	n := len(s.players)
	if n == 0 {
		return nil
	}
	if n == 1 {
		return s.spawningChunksSingle(runs)
	}
	s.preparePlayerSweep()
	chunkX, chunkZ, posX, posZ, byX, byZ := s.chunkX, s.chunkZ, s.posX, s.posZ, s.byX, s.byZ
	chunks, ends, near, column := s.spawnOut[:0], s.ends[:0], s.nearBuf[:0], s.column[:0]
	var columnX int32
	start, end := 0, 0
	prevStart, prevEnd := -1, -1
	for k, run := range runs {
		if k == 0 || run.x != columnX {
			columnX = run.x
			for end < n && chunkX[byX[end]] <= columnX+8 {
				end++
			}
			for start < end && chunkX[byX[start]] < columnX-8 {
				start++
			}
			if start != prevStart || end != prevEnd {
				prevStart, prevEnd = start, end
				column = column[:0]
				switch end - start {
				case 0:
				case 1:
					column = append(column, byX[start])
				default:
					loX, hiX := columnX-8, columnX+8
					for _, idx := range byZ {
						if cx := chunkX[idx]; cx >= loX && cx <= hiX {
							column = append(column, idx)
						}
					}
				}
			}
		}
		if len(column) == 0 {
			continue
		}
		lo, hi := 0, 0
		x := float64(run.x)*16 + 8
		for z := run.z0; z <= run.z1; z++ {
			for hi < len(column) && chunkZ[column[hi]] <= z+8 {
				hi++
			}
			for lo < hi && chunkZ[column[lo]] < z-8 {
				lo++
			}
			if lo == hi {
				continue
			}
			pos := world.ChunkPos{run.x, z}
			checkedTicking := false
			if hi-lo > 4 {
				if !s.tx.EntityTicking(pos) {
					continue
				}
				checkedTicking = true
			}
			first := len(near)
			zz := float64(z)*16 + 8
			for _, i := range column[lo:hi] {
				if dx, dz := x-posX[i], zz-posZ[i]; dx*dx+dz*dz < playerCell*playerCell {
					near = append(near, i)
				}
			}
			if len(near) == first {
				continue
			}
			if checkedTicking || s.tx.EntityTicking(pos) {
				chunks = append(chunks, spawnChunk{pos: pos})
				ends = append(ends, len(near))
				continue
			}
			near = near[:first]
		}
	}
	first := 0
	for i := range chunks {
		chunks[i].near, first = near[first:ends[i]:ends[i]], ends[i]
	}
	s.spawnOut, s.ends, s.nearBuf, s.column = chunks, ends, near, column
	return chunks
}

// initSpawnState ports NaturalSpawner.createState: the mobs that may despawn
// count towards the caps of their categories, near which players they are,
// and the spawn potential of the mobs with spawn costs.
func initSpawnState(s *spawnState, tx *world.Tx, players []world.Entity, chunkCount int) {
	s.tx = tx
	s.players = players
	s.chunkCount = chunkCount
	n := len(players)
	if cap(s.playerPos) < n {
		s.playerPos = make([]mgl64.Vec3, n)
		s.playerCounts = make([][8]int, n)
	} else {
		s.playerPos = s.playerPos[:n]
		s.playerCounts = s.playerCounts[:n]
		clear(s.playerCounts)
	}
	s.indexPlayers()
	matchFn := countsTowardsCaps
	if s.typeCache != nil {
		matchFn = func(t world.EntityType) bool {
			return s.typeInfo(t).counts
		}
	}
	for e := range tx.EntitiesOfType(matchFn) {
		m, isMob := mobOf(e)
		if isMob && (m.AI.persistent || mobRequiresCustomPersistence(m)) {
			continue
		}
		var id string
		var category naturalSpawnCategory
		var hasCost bool
		if typed, ok := e.(interface{ CanonicalEntityID() string }); ok {
			id = typed.CanonicalEntityID()
			var valid bool
			category, valid = mobCategories[id]
			if !valid {
				continue
			}
			hasCost = world.HasSpawnCost(id)
		} else {
			info := s.typeInfo(e.H().Type())
			if !info.counts {
				continue
			}
			id, category, hasCost = info.id, info.category, info.hasCost
		}
		pos := cube.PosFromVec3(e.Position())
		chunk := world.ChunkPos{int32(pos[0] >> 4), int32(pos[2] >> 4)}
		if !tx.ChunkLoaded(chunk) {
			continue
		}
		if hasCost {
			if cost, ok := biomeSpawnsOf(tx.Biome(pos)).costs[id]; ok {
				s.charges = append(s.charges, pointCharge{pos: pos, charge: cost.Charge})
			}
		}
		if isMob {
			s.addLocal(chunk, category)
		}
		s.counts[category]++
	}
}

// addLocal ports LocalMobCapCalculator.addMob.
func (s *spawnState) addLocal(pos world.ChunkPos, c naturalSpawnCategory) {
	for _, i := range s.playersNear(pos) {
		s.playerCounts[i][c]++
	}
}

// canSpawnGlobal ports SpawnState.canSpawnForCategoryGlobal.
func (s *spawnState) canSpawnGlobal(c naturalSpawnCategory) bool {
	return s.counts[c] < maxInstancesPerChunk(c)*s.chunkCount/spawnCategoryMagicNumber
}

// canSpawnLocal ports LocalMobCapCalculator.canSpawn: a player near the chunk,
// of those whose indices are passed, has room left for a mob of the
// category.
func (s *spawnState) canSpawnLocal(c naturalSpawnCategory, near []int) bool {
	for _, i := range near {
		if s.playerCounts[i][c] < maxInstancesPerChunk(c) {
			return true
		}
	}
	return false
}

// canSpawn ports SpawnState.canSpawn: a mob with a spawn cost spawns only if
// it adds little enough to the spawn potential.
func (s *spawnState) canSpawn(id string, pos cube.Pos) bool {
	s.lastPos, s.lastType, s.lastValid = pos, id, true
	if !world.HasSpawnCost(id) {
		s.lastCharge = 0
		return true
	}
	cost, ok := biomeSpawnsOf(s.tx.Biome(pos)).costs[id]
	if !ok {
		s.lastCharge = 0
		return true
	}
	s.lastCharge = cost.Charge
	return s.potentialChange(pos, cost.Charge) <= cost.EnergyBudget
}

// potentialChange ports PotentialCalculator.getPotentialEnergyChange.
func (s *spawnState) potentialChange(pos cube.Pos, charge float64) float64 {
	change := 0.
	for _, c := range s.charges {
		dx, dy, dz := float64(c.pos[0]-pos[0]), float64(c.pos[1]-pos[1]), float64(c.pos[2]-pos[2])
		dist := dx*dx + dy*dy + dz*dz
		if dist == 0 {
			change += math.Inf(1)
			continue
		}
		change += c.charge / math.Sqrt(dist)
	}
	return change * charge
}

// afterSpawn ports SpawnState.afterSpawn.
func (s *spawnState) afterSpawn(id string, pos cube.Pos) {
	charge := 0.
	if s.lastValid && pos == s.lastPos && id == s.lastType {
		charge = s.lastCharge
	} else if !world.HasSpawnCost(id) {
		// No biome gives the mob a spawn cost.
	} else if cost, ok := biomeSpawnsOf(s.tx.Biome(pos)).costs[id]; ok {
		charge = cost.Charge
	}
	// A mob without a spawn cost adds a charge of zero, which still keeps
	// mobs with a cost from spawning in its very block.
	s.charges = append(s.charges, pointCharge{pos: pos, charge: charge})
	c := mobCategories[id]
	s.counts[c]++
	s.addLocal(world.ChunkPos{int32(pos[0] >> 4), int32(pos[2] >> 4)}, c)
}
