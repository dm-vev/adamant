package entity

import (
	"slices"
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
)

func TestNaturalSpawnCaps(t *testing.T) {
	w := world.Config{Synchronous: true, Entities: DefaultRegistry, Seed: 7, RandomTickSpeed: -1}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		// The players are exactly 128 blocks apart. Neither counts mobs in
		// the other's chunk, but both count mobs in the middle chunk.
		left, middle, right := cube.Pos{8, 64, 8}, cube.Pos{72, 64, 8}, cube.Pos{136, 64, 8}
		players := []world.Entity{gridPlayer{pos: left.Vec3()}, gridPlayer{pos: right.Vec3()}}
		tx.AddEntity(NewZombie(world.EntitySpawnOpts{Position: left.Vec3()}))
		persistent := tx.AddEntity(NewZombie(world.EntitySpawnOpts{Position: right.Vec3()}))
		persistent.(*zombie).SetPersistenceRequired(true)

		// The union of the two 17x17 squares covers 25x17 chunks.
		// The global monster cap is floor(70 * 425 / 289) = 102.
		s := acquireSpawnState()
		defer releaseSpawnState(s)
		initSpawnState(s, tx, players, 25*17)
		checkCounts := func(global, first, second int) {
			t.Helper()
			got := [3]int{s.counts[spawnMonster], s.playerCounts[0][spawnMonster], s.playerCounts[1][spawnMonster]}
			if want := [3]int{global, first, second}; got != want {
				t.Errorf("monster counts [global left right] = %v, want %v", got, want)
			}
		}
		checkCounts(1, 1, 0)
		for range 68 {
			s.afterSpawn("minecraft:zombie", left)
		}
		solo := s.playersNear(world.ChunkPos{0, 0})
		shared := s.playersNear(world.ChunkPos{4, 0})
		if !s.canSpawnLocal(spawnMonster, solo) {
			t.Error("left player blocked at 69 monsters")
		}
		s.afterSpawn("minecraft:zombie", middle)
		checkCounts(70, 70, 1)
		if s.canSpawnLocal(spawnMonster, solo) || !s.canSpawnLocal(spawnMonster, shared) {
			t.Error("only the shared chunk should have room at the left player's cap")
		}
		for range 31 {
			s.afterSpawn("minecraft:zombie", right)
		}
		if !s.canSpawnGlobal(spawnMonster) {
			t.Error("global cap reached before 102 monsters")
		}
		s.afterSpawn("minecraft:zombie", right)
		checkCounts(102, 70, 33)
		if s.canSpawnGlobal(spawnMonster) || !s.canSpawnGlobal(spawnCreature) {
			t.Error("the global cap should block only monsters")
		}
	})
}

func TestNaturalSpawnPlayerGrid(t *testing.T) {
	// Vary the number of occupied cells across pooled ticks. Every cell
	// has a unique player, with a second player in every fourth cell.
	w := world.Config{Synchronous: true, Seed: 7, RandomTickSpeed: -1}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		for _, cells := range []int{81, 27, 81} {
			players := make([]world.Entity, cells)
			for i := range cells {
				players[i] = gridPlayer{pos: cube.Pos{256*i + 8, 64, 8}.Vec3()}
			}
			for i := 0; i < cells; i += 4 {
				players = append(players, players[i])
			}
			s := acquireSpawnState()
			initSpawnState(s, tx, players, 17*(16*cells+1))
			for i := range cells {
				want := []int{i}
				if i%4 == 0 {
					want = append(want, cells+i/4)
				}
				if got := s.playersNear(world.ChunkPos{int32(16 * i), 0}); !slices.Equal(got, want) {
					t.Errorf("%d cells, cell %d has players %v, want %v", cells, i, got, want)
				}
			}
			releaseSpawnState(s)
		}
	})
}

func TestNaturalSpawnDensityBudget(t *testing.T) {
	valley, ok := world.BiomeByName("soulsand_valley")
	if !ok {
		t.Fatal("missing Soul Sand Valley biome")
	}
	w := world.Config{Synchronous: true, Dim: world.Nether, Entities: DefaultRegistry, Seed: 7, RandomTickSpeed: -1}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		at := func(x int) cube.Pos { return cube.Pos{x, 64, 8} }
		for _, x := range []int{0, 3, 4, 8, 12} {
			tx.SetBiome(at(x), valley)
		}
		tx.AddEntity(NewSkeleton(world.EntitySpawnOpts{Position: at(0).Vec3()}))
		s := acquireSpawnState()
		defer releaseSpawnState(s)
		initSpawnState(s, tx, []world.Entity{gridPlayer{pos: at(0).Vec3()}}, 289)
		// Each skeleton contributes 0.7 * 0.7 / distance against a 0.15 budget.
		const id = "minecraft:skeleton"
		if s.canSpawn(id, at(3)) || !s.canSpawn(id, at(4)) {
			t.Error("one skeleton should exclude distance 3 and permit distance 4")
		}
		s.afterSpawn(id, at(4))
		if s.canSpawn(id, at(8)) || !s.canSpawn(id, at(12)) {
			t.Error("the new skeleton should add to the existing spawn potential")
		}
	})
}

type naturalSpawnFortress struct{ world.NopGenerator }

func (naturalSpawnFortress) SpawnStructures(chunk world.ChunkPos) []world.StructureArea {
	if chunk != (world.ChunkPos{}) {
		return nil
	}
	return []world.StructureArea{{
		ID: "minecraft:fortress", Box: [2]cube.Pos{{0, 60, 0}, {15, 70, 15}},
		Pieces: [][2]cube.Pos{{{8, 60, 0}, {11, 70, 15}}},
	}}
}

func TestNaturalSpawnWeightedLists(t *testing.T) {
	w := world.Config{Synchronous: true, Dim: world.Nether, Generator: naturalSpawnFortress{}, Seed: 7, RandomTickSpeed: -1}.New()
	defer w.Close()
	type pick struct {
		id     string
		weight int
	}
	// These legacy seeds visit every row in six draws. The next draw also
	// catches changes to random consumption that leave the chosen IDs intact.
	wastes := []pick{{"magma_cube", 2}, {"ghast", 50}, {"zombified_piglin", 100}, {"zombified_piglin", 100}, {"piglin", 15}, {"enderman", 1}}
	valley := []pick{{"skeleton", 20}, {"enderman", 1}, {"ghast", 50}, {"ghast", 50}, {"ghast", 50}, {"ghast", 50}}
	fortress := []pick{{"skeleton", 2}, {"zombified_piglin", 5}, {"magma_cube", 3}, {"wither_skeleton", 8}, {"zombified_piglin", 5}, {"blaze", 10}}
	for _, tc := range []struct {
		name, biome string
		x           int
		bricks      bool
		seed        int64
		want        []pick
		next        int32
	}{
		{"wastes", "hell", 2, false, 136, wastes, -1387994301},
		{"valley", "soulsand_valley", 6, false, 26, valley, -1169791762},
		{"fortress piece", "hell", 10, false, 7, fortress, -441191359},
		{"fortress bricks", "hell", 14, true, 7, fortress, -441191359},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, ok := world.BiomeByName(tc.biome)
			if !ok {
				t.Fatalf("missing biome %s", tc.biome)
			}
			<-w.Exec(func(tx *world.Tx) {
				pos := cube.Pos{tc.x, 64, 8}
				tx.SetBiome(pos, b)
				if tc.bricks {
					tx.SetBlock(pos.Side(cube.FaceDown), block.NetherBricks{}, nil)
				}
				s := spawnState{tx: tx}
				r := vanilla.NewLegacyRandom(tc.seed)
				for i, want := range tc.want {
					got, ok := s.randomSpawnMobAt(spawnMonster, pos, &r)
					if !ok || got.ID != "minecraft:"+want.id || got.Weight != want.weight {
						t.Errorf("draw %d returned %+v, want %s with weight %d", i, got, want.id, want.weight)
					}
				}
				if got := r.NextInt32(); got != tc.next {
					t.Errorf("next RNG draw = %d, want %d", got, tc.next)
				}
			})
		})
	}
}

func TestNaturalSpawnPlacement(t *testing.T) {
	w := world.Config{Synchronous: true, Seed: 7, RandomTickSpeed: -1}.New()
	defer w.Close()
	w.SetTime(6000)
	w.StopTime()
	<-w.Exec(func(tx *world.Tx) {
		pos := cube.Pos{8, 61, 8}
		below, above := pos.Side(cube.FaceDown), pos.Side(cube.FaceUp)
		const zombieID = "minecraft:zombie"
		tx.SetBlock(below, block.Glass{}, nil)
		if spawnPositionOk(tx, zombieID, pos) {
			t.Error("glass accepted as a spawn floor")
		}
		tx.SetBlock(below, block.Stone{}, nil)
		if !spawnPositionOk(tx, zombieID, pos) || spawnPositionOk(tx, "minecraft:cod", pos) {
			t.Error("dry stone should allow ground mobs and exclude fish")
		}
		dark := func() bool {
			r := vanilla.NewLegacyRandom(7)
			return isDarkEnoughToSpawn(tx, pos, &r)
		}
		if !canSeeSkyFromBelowWater(tx, pos) || !isBrightEnoughToSpawn(tx, pos) || dark() {
			t.Error("expected open daytime sky and bright ground")
		}
		tx.SetBlock(above, block.Stone{}, nil)
		if spawnPositionOk(tx, zombieID, pos) || canSeeSkyFromBelowWater(tx, pos) {
			t.Error("solid ceiling should block headroom and sky")
		}
		for _, face := range []cube.Face{cube.FaceWest, cube.FaceEast, cube.FaceNorth, cube.FaceSouth} {
			tx.SetBlock(pos.Side(face), block.Stone{}, nil)
		}
		if isBrightEnoughToSpawn(tx, pos) || !dark() {
			t.Error("enclosed cell should be dark")
		}
		tx.SetBlock(pos.Side(cube.FaceEast), block.Glowstone{}, nil)
		if !isBrightEnoughToSpawn(tx, pos) || dark() {
			t.Error("glowstone should prevent dark spawns")
		}
		water := cube.Pos{3, 61, 3}
		for y := 60; y <= 62; y++ {
			tx.SetLiquid(cube.Pos{3, y, 3}, block.Water{Still: true, Depth: 8})
		}
		if !spawnPositionOk(tx, "minecraft:cod", water) || !checkSurfaceWaterSpawnRules(tx, water, 13, 0) || spawnPositionOk(tx, "minecraft:strider", water) {
			t.Error("surface water should allow cod and exclude lava spawns")
		}
		tx.SetBlock(water.Side(cube.FaceUp), block.Stone{}, nil)
		if spawnPositionOk(tx, "minecraft:cod", water) {
			t.Error("water spawn accepted beneath a solid block")
		}
	})
}

// BenchmarkNaturalSpawn measures cap accounting separately and as part of a
// complete spawnNaturally tick, including candidate selection and shuffling.
func BenchmarkNaturalSpawn(b *testing.B) {
	for _, layout := range []string{"Clustered", "Spread"} {
		b.Run(layout+"/State", func(b *testing.B) { benchmarkNaturalSpawn(b, layout, false) })
		b.Run(layout+"/Tick", func(b *testing.B) { benchmarkNaturalSpawn(b, layout, true) })
	}
}

func benchmarkNaturalSpawn(b *testing.B, layout string, tick bool) {
	w := world.Config{Synchronous: true, Entities: DefaultRegistry, Seed: 7, RandomTickSpeed: -1}.New()
	defer w.Close()
	// The supplied player positions are synthetic, so use them as trackers too.
	if err := w.SetGameRule("spectators_generate_chunks", false); err != nil {
		b.Fatal(err)
	}
	<-w.Exec(func(tx *world.Tx) {
		// Both layouts have 81 ticking chunks and 49 mobs. Glass lets packs
		// try positions without growing the population. Empty spread chunks
		// isolate the player grid, chunk sweep and category draws.
		var players []world.Entity
		step := 16
		if layout == "Spread" {
			step = 128
		} else {
			fillFlatFloor(tx, -64, 79, -64, 79, 63, block.Glass{})
		}
		for x := -4; x <= 4; x++ {
			for z := -4; z <= 4; z++ {
				p := cube.Pos{x*step + 8, 64, z*step + 8}
				tx.Block(p)
				if layout == "Spread" || (x == -1 || x == 1) && (z == -1 || z == 1) {
					players = append(players, gridPlayer{pos: p.Vec3Centre()})
				}
				if x > -4 && x < 4 && z > -4 && z < 4 {
					tx.AddEntity(NewZombie(world.EntitySpawnOpts{Position: p.Add(cube.Pos{2, 0, 2}).Vec3()}))
				}
			}
		}
		runs := chunkRunsAround(players, 8)
		count := 0
		for _, run := range runs {
			count += int(run.z1-run.z0) + 1
		}
		s := acquireSpawnState()
		initSpawnState(s, tx, players, count)
		if n := len(s.spawningChunks(runs)); n != 81 || s.counts[spawnMonster] != 49 {
			b.Errorf("got %d ticking chunks and %d monsters, want 81 and 49", n, s.counts[spawnMonster])
		}
		releaseSpawnState(s)
		r := vanilla.NewLegacyRandom(42)
		spawnNaturally(tx, players, &r)
		b.ReportAllocs()
		if tick {
			for b.Loop() {
				spawnNaturally(tx, players, &r)
			}
		} else {
			for b.Loop() {
				s := acquireSpawnState()
				initSpawnState(s, tx, players, count)
				releaseSpawnState(s)
			}
		}
		n := 0
		for range tx.Entities() {
			n++
		}
		if n != 49 {
			b.Errorf("population changed during benchmark: got %d entities, want 49", n)
		}
	})
}
