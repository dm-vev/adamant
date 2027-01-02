package entity

import (
	"math"
	"sync"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
)

// patrolSpawners holds each world's PatrolSpawner countdown, which Java
// does not persist either.
var patrolSpawners sync.Map

// patrolSpawnTick ports PatrolSpawner.tick for the overworld.
func patrolSpawnTick(tx *world.Tx, random *vanilla.Random) {
	w := tx.World()
	if w.Dimension() != world.Overworld || w.Difficulty() == world.DifficultyPeaceful || !w.MonsterSpawningEnabled() || !w.GameRuleBool("spawn_patrols") {
		return
	}
	v, _ := patrolSpawners.LoadOrStore(w, new(int))
	next := v.(*int)
	if *next--; *next > 0 {
		return
	}
	*next += 12000 + int(random.NextInt(1200))
	if !brightOutside(tx) || random.NextInt(5) != 0 {
		return
	}
	var players []world.Entity
	for p := range tx.Players() {
		players = append(players, p)
	}
	if len(players) == 0 {
		return
	}
	player := players[random.NextInt(int32(len(players)))]
	if m, ok := player.(interface{ GameMode() world.GameMode }); ok && m.GameMode() == world.GameModeSpectator {
		return
	}
	origin := cube.PosFromVec3(player.Position())
	if tx.POIs().VillageDistance(origin) <= 2 {
		return
	}
	sign := func() int {
		if random.NextBoolean() {
			return -1
		}
		return 1
	}
	dx := (24 + int(random.NextInt(24))) * sign()
	dz := (24 + int(random.NextInt(24))) * sign()
	pos := origin.Add(cube.Pos{dx, 0, dz})
	// Level.hasChunksAt: the chunks within ten blocks are loaded.
	for _, corner := range [4][2]int{{-10, -10}, {10, -10}, {-10, 10}, {10, 10}} {
		if !tx.ChunkLoaded(world.ChunkPos{int32((pos[0] + corner[0]) >> 4), int32((pos[2] + corner[1]) >> 4)}) {
			return
		}
	}
	if !patrolBiomeAllowed(tx, pos) {
		return
	}
	group := int(math.Ceil(float64(tx.LocalDifficulty(pos).Effective))) + 1
	for i := range group {
		if !tx.ChunkLoaded(world.ChunkPos{int32(pos[0] >> 4), int32(pos[2] >> 4)}) {
			// The members drift from the chunks checked above.
			break
		}
		// The MOTION_BLOCKING_NO_LEAVES height map: under leaves and on
		// top of grass.
		pos[1] = tx.MotionBlockingHeight(pos[0], pos[2], true)
		if !spawnPatrolMember(tx, pos, i == 0, random) && i == 0 {
			break
		}
		pos[0] += int(random.NextInt(5)) - int(random.NextInt(5)) //nolint:staticcheck // SA4000: two draws of the random source, as Java's PatrolSpawner.tick does.
		pos[2] += int(random.NextInt(5)) - int(random.NextInt(5)) //nolint:staticcheck // SA4000: two draws of the random source, as Java's PatrolSpawner.tick does.
	}
}

// patrolBiomeAllowed reports Java's CAN_PILLAGER_PATROL_SPAWN biome
// attribute, which is off only in mushroom fields.
func patrolBiomeAllowed(tx *world.Tx, pos cube.Pos) bool {
	return world.CanonicalBiomeName(tx.Biome(pos)) != "mushroom_fields"
}

// spawnPatrolMember ports PatrolSpawner.spawnPatrolMember: a pillager spawns
// in an empty spawn block where checkPatrollingMonsterSpawnRules lets it,
// leading the patrol if it is the first, and is then initialised once with
// the patrol spawn reason.
func spawnPatrolMember(tx *world.Tx, pos cube.Pos, leader bool, random *vanilla.Random) bool {
	if !patrolSpawnSpace(tx, pos) {
		return false
	}
	// PatrollingMonster.checkPatrollingMonsterSpawnRules.
	if tx.BlockLight(pos) > 8 || !patrolSpawnFloor(tx, pos.Side(cube.FaceDown)) {
		return false
	}
	h := NewPillager(world.EntitySpawnOpts{Position: pos.Vec3(), SpawnReason: "patrol", SpawnRandom: random})
	if m, ok := h.WorldlessEntity(tx).(*Pillager); ok && leader {
		s := illagerOf(m)
		s.patrolLeader = true
		// The initial target uses the first-open stream, before MobAI starts.
		s.findPatrolTarget(pos, &s.random)
	}
	tx.AddEntity(h)
	return true
}

// patrolSpawnSpace applies NaturalSpawner.isValidEmptySpawnBlock at the
// pillager's feet. Patrols do not check a second block at head height.
func patrolSpawnSpace(tx *world.Tx, pos cube.Pos) bool {
	b, loaded := tx.BlockLoaded(pos)
	if !loaded {
		return false
	}
	if shape, ok := blockShape(tx, pos); ok && (shape.CollisionFull || shape.SignalSource) {
		return false
	}
	if _, liquid := tx.Liquid(pos); liquid || blockInTag(b, "prevent_mob_spawning_inside") {
		return false
	}
	// Pillagers have the default block immunities and take fire damage.
	if blockInTag(b, "default_immune_to") {
		return true
	}
	switch v := b.(type) {
	case block.Lava, block.Magma, block.Cactus, block.SweetBerries, block.PowderSnow:
		return false
	case block.Campfire:
		return v.Extinguished
	case block.Cauldron:
		return v.FillLevel <= 0 || v.Liquid != block.CauldronLava
	case block.Flower:
		if v.Type == block.WitherRose() {
			return false
		}
	}
	return !blockInTag(b, "fire")
}

// patrolSpawnFloor applies BlockState.isValidSpawn for a pillager. The
// explicit block exceptions take precedence over sturdiness and light.
func patrolSpawnFloor(tx *world.Tx, pos cube.Pos) bool {
	b, loaded := tx.BlockLoaded(pos)
	if !loaded {
		return false
	}
	switch v := b.(type) {
	case block.Bedrock, block.Glass, block.StainedGlass, block.Barrier, block.Scaffolding, block.ChorusFlower,
		block.WoodTrapdoor, block.CopperTrapdoor, block.IronTrapdoor, block.Ice, block.FrostedIce, block.Magma, block.Leaves, block.FireflyBush:
		return false
	case block.SoulSand, block.LitPumpkin, block.Mud, block.RedstoneLamp:
		return true
	case block.Pumpkin:
		if v.Carved {
			return true
		}
	}
	if blockInTag(b, "leaves") || blockInTag(b, "impermeable") || blockInTag(b, "trapdoors") {
		return false
	}
	shape, ok := blockShape(tx, pos)
	if !ok || shape.Sturdy&(1<<uint(cube.FaceUp)) == 0 {
		return false
	}
	emitter, emits := b.(block.LightEmitter)
	return !emits || emitter.LightEmissionLevel() < 14
}
