package entity

import (
	"sync"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

var spawnPlayersPool = sync.Pool{
	New: func() any {
		s := make([]world.Entity, 0, 16)
		return &s
	},
}

// NaturalSpawnTick is invoked on the world owner every game tick. It uses the
// Java legacy random stream independently of terrain and decoration generation.
func naturalSpawnTick(tx *world.Tx) {
	w := tx.World()
	// WanderingTraderSpawner owns its own random and ticks without players.
	traderRandom := vanilla.NewLegacyRandom(w.Seed() ^ int64(uint64(tx.CurrentTick())*0x632be59bd9b4e019))
	wanderingTraderSpawnTick(tx, &traderRandom)
	// Java skips every spawning category and custom spawner without
	// spawn_mobs, but still despawns.
	if !w.SpawnMobsEnabled() {
		return
	}
	bufPtr := spawnPlayersPool.Get().(*[]world.Entity)
	players := (*bufPtr)[:0]
	for p := range tx.Players() {
		mode, ok := p.(interface{ GameMode() world.GameMode })
		if !ok || mode.GameMode() != world.GameModeSpectator {
			players = append(players, p)
		}
	}
	defer func() {
		clear(players)
		*bufPtr = players[:0]
		spawnPlayersPool.Put(bufPtr)
	}()
	if len(players) == 0 {
		return
	}
	random := levelRandom(w)
	spawnNaturally(tx, players, random)
	// ServerLevel.tickCustomSpawners after the chunks spawned their mobs.
	phantomSpawnTick(tx, players, random)
	patrolSpawnTick(tx, random)
	catSpawnTick(tx, random)
	villageSiegeTick(tx, w.Difficulty() != world.DifficultyPeaceful && w.MonsterSpawningEnabled(), random)
}

// columnReady reports whether the column holding the block column x, z is
// loaded and generated. The world owner reads nothing from a column that is
// not: Tx.Block and what reads through it wait for the generation of the
// column, which holds up every tick of the world, behind however many columns
// the generator has queued. Java never waits for a player's own chunk, as it
// is always loaded, and the spawners skip a position whose chunk is not.
func columnReady(tx *world.Tx, x, z int) bool {
	return tx.ChunkLoaded(world.ChunkPos{int32(x >> 4), int32(z >> 4)})
}

// levelRandoms are the Level.random streams of the worlds mobs spawn in.
var levelRandoms sync.Map

// levelRandom returns the random stream of a world that mob spawning draws
// from, as Level.random.
func levelRandom(w *world.World) *vanilla.Random {
	if r, ok := levelRandoms.Load(w); ok {
		return r.(*vanilla.Random)
	}
	r := vanilla.NewLegacyRandom(w.Seed() ^ 0x5deece66d)
	actual, _ := levelRandoms.LoadOrStore(w, &r)
	return actual.(*vanilla.Random)
}

// phantomNextTicks are the PhantomSpawner.nextTick of the worlds.
var phantomNextTicks sync.Map

// phantomSpawnTick ports PhantomSpawner.tick: once a minute or two, at night
// or in a dimension without sky light, a player who has not slept in three
// days and sees the sky may have phantoms spawn above them.
func phantomSpawnTick(tx *world.Tx, players []world.Entity, random *vanilla.Random) {
	w := tx.World()
	if w.Dimension() != world.Overworld || w.Difficulty() == world.DifficultyPeaceful || !w.MonsterSpawningEnabled() || !w.GameRuleBool("spawn_phantoms") {
		return
	}
	var nextPtr *int
	if v, ok := phantomNextTicks.Load(w); ok {
		nextPtr = v.(*int)
	} else {
		n := 0
		actual, _ := phantomNextTicks.LoadOrStore(w, &n)
		nextPtr = actual.(*int)
	}
	*nextPtr--
	if *nextPtr > 0 {
		return
	}
	*nextPtr += (60 + int(random.NextInt(60))) * 20
	skyLight := w.Dimension() == world.Overworld
	if tx.SkyDarken() < 5 && skyLight {
		return
	}
	spawn := w.EntityRegistry().Config().SpawnMob
	if spawn == nil {
		return
	}
	for _, player := range players {
		pos := cube.PosFromVec3(player.Position())
		if !columnReady(tx, pos[0], pos[2]) {
			continue
		}
		if skyLight && (pos[1] < seaLevel(tx) || !canSeeSky(tx, pos)) {
			continue
		}
		difficulty := tx.LocalDifficulty(pos)
		if !(difficulty.Effective > random.NextFloat()*3) {
			continue
		}
		rest := int32(1)
		if r, ok := player.(interface{ TimeSinceRest() int32 }); ok {
			rest = max(r.TimeSinceRest(), 1)
		}
		if random.NextInt(rest) < 72000 {
			continue
		}
		spawnPos := cube.Pos{pos[0], pos[1] + 20 + int(random.NextInt(15)), pos[2]}
		spawnPos[0] += -10 + int(random.NextInt(21))
		spawnPos[2] += -10 + int(random.NextInt(21))
		if !columnReady(tx, spawnPos[0], spawnPos[2]) {
			continue
		}
		if !validEmptySpawnBlock(tx, spawnPos, "minecraft:phantom") {
			continue
		}
		group := &world.EntitySpawnGroup{}
		for range 1 + random.NextInt(int32(difficultyID(w.Difficulty())+1)) {
			handle := spawn("minecraft:phantom", world.EntitySpawnOpts{
				Position:    mgl64.Vec3{float64(spawnPos[0]) + .5, float64(spawnPos[1]), float64(spawnPos[2]) + .5},
				SpawnReason: "natural", SpawnRandom: random, SpawnGroup: group,
			})
			if handle != nil {
				tx.AddEntity(handle)
			}
		}
	}
}
