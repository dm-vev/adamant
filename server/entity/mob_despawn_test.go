package entity_test

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// TestMobsDespawnFarFromPlayers checks Mob.checkDespawn: a monster more than
// 128 blocks from every player leaves the world, unless a name tag made it
// persistent, and an animal stays however far it is.
func TestMobsDespawnFarFromPlayers(t *testing.T) {
	t.Parallel()
	w := happyGhastWorld(t)
	w.SetDifficulty(world.DifficultyNormal)
	var plain, named, cow *world.EntityHandle
	<-w.Exec(func(tx *world.Tx) {
		plain = spawnAnimal(t, tx, "minecraft:husk", .5, nil)
		named = spawnAnimal(t, tx, "minecraft:husk", 4.5, nil)
		cow = spawnAnimal(t, tx, "minecraft:cow", 8.5, nil)
		p := addSurvivalPlayer(tx, mgl64.Vec3{.5, 64, 140.5})
		tx.SetBlock(cube.Pos{0, 63, 140}, block.Stone{}, nil)
		tag := item.NewStack(item.NameTag{}, 1).WithCustomName("Husky")
		p.SetHeldItems(tag, item.Stack{})
		e, _ := named.Entity(tx)
		if !(item.NameTag{}).UseOnEntity(e, tx, p, &item.UseContext{}) {
			t.Fatal("name tag did not name the husk")
		}
	})
	for range 3 {
		w.AdvanceTick()
	}
	<-w.Exec(func(tx *world.Tx) {
		if _, ok := plain.Entity(tx); ok {
			t.Fatal("husk 140 blocks from the only player did not despawn")
		}
		e, ok := named.Entity(tx)
		if !ok {
			t.Fatal("named husk despawned")
		}
		if e.(*entity.Husk).NameTag() != "Husky" {
			t.Fatalf("named husk is called %q, want Husky", e.(*entity.Husk).NameTag())
		}
		if _, ok := cow.Entity(tx); !ok {
			t.Fatal("cow far from players despawned")
		}
	})
}

func TestMobDespawnEdgeCases(t *testing.T) {
	t.Parallel()
	// 1. Only a spectator player in the world: far hostile mob must NOT despawn.
	wSpec := happyGhastWorld(t)
	wSpec.SetDifficulty(world.DifficultyNormal)
	var huskSpec *world.EntityHandle
	<-wSpec.Exec(func(tx *world.Tx) {
		huskSpec = spawnAnimal(t, tx, "minecraft:husk", .5, nil)
		p := addSurvivalPlayer(tx, mgl64.Vec3{.5, 64, 150.5})
		p.SetGameMode(world.GameModeSpectator)
		tx.SetBlock(cube.Pos{0, 63, 150}, block.Stone{}, nil)
	})
	for range 3 {
		wSpec.AdvanceTick()
	}
	<-wSpec.Exec(func(tx *world.Tx) {
		if _, ok := huskSpec.Entity(tx); !ok {
			t.Fatal("husk despawned when only spectator player existed")
		}
	})

	// 2. Spectator close (10 blocks) + survival far (140 blocks): hostile mob MUST despawn.
	//    Survival close (20 blocks) + survival far (140 blocks): hostile mob MUST stay.
	wMix := happyGhastWorld(t)
	wMix.SetDifficulty(world.DifficultyNormal)
	var huskFar, huskNear, codFar *world.EntityHandle
	<-wMix.Exec(func(tx *world.Tx) {
		huskFar = spawnAnimal(t, tx, "minecraft:husk", .5, nil)
		spec := addSurvivalPlayer(tx, mgl64.Vec3{.5, 64, 10.5})
		spec.SetGameMode(world.GameModeSpectator)
		addSurvivalPlayer(tx, mgl64.Vec3{.5, 64, 140.5})
		tx.SetBlock(cube.Pos{0, 63, 140}, block.Stone{}, nil)

		// Cod (water ambient, despawn distance 64) at 70 blocks from survival player at z=140.5 -> despawns!
		tx.SetBlock(cube.Pos{0, 63, 70}, block.Stone{}, nil)
		codFar = entity.NewCod(world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 64, 70.5}})
		tx.AddEntity(codFar)
		// Husk at 20 blocks from survival player at z=140.5 -> stays!
		tx.SetBlock(cube.Pos{0, 63, 120}, block.Stone{}, nil)
		huskNear = entity.NewHusk(world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 64, 120.5}})
		tx.AddEntity(huskNear)
	})
	for range 3 {
		wMix.AdvanceTick()
	}
	<-wMix.Exec(func(tx *world.Tx) {
		if _, ok := huskFar.Entity(tx); ok {
			t.Fatal("husk 140 blocks from survival player (with spectator nearby) did not despawn")
		}
		if _, ok := codFar.Entity(tx); ok {
			t.Fatal("cod 70 blocks (>64) from survival player did not despawn")
		}
		if _, ok := huskNear.Entity(tx); !ok {
			t.Fatal("husk 20 blocks from survival player despawned")
		}
	})
}

func TestDespawnWithPlayerInAnotherRegion(t *testing.T) {
	w := world.Config{Synchronous: true, Regions: true, Entities: entity.DefaultRegistry}.New()
	defer w.Close()
	w.SetDifficulty(world.DifficultyNormal)
	var plain, persistent *world.EntityHandle
	<-w.Exec(func(tx *world.Tx) {
		p := addSurvivalPlayer(tx, mgl64.Vec3{8, 64, 0})
		plain = entity.NewHusk(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 64, 0}})
		persistent = entity.NewHusk(world.EntitySpawnOpts{Position: mgl64.Vec3{2, 64, 0}})
		if tx.AddEntity(plain).(*entity.Husk).DespawnCheck(tx) {
			t.Error("husk despawned with a nearby player")
		}
		tx.AddEntity(persistent).(*entity.Husk).SetPersistenceRequired(true)
		// Synchronous region ticks share the owner's warm cache. Reinsert
		// the same handle so its owning column changes before the next tick.
		h := tx.RemoveEntity(p)
		h.SetPosition(mgl64.Vec3{2048, 64, 0})
		tx.AddEntity(h)
	})
	w.AdvanceTick()
	<-w.Exec(func(tx *world.Tx) {
		if _, ok := plain.Entity(tx); ok {
			t.Error("ordinary husk remained with the only player in a distant region")
		}
		if _, ok := persistent.Entity(tx); !ok {
			t.Error("persistent husk despawned")
		}
	})
}

// BenchmarkMobDespawn64 measures one pass over 64 mobs without ticking their
// other AI. The corners put some mobs within 32 blocks and others between
// 32 and 128. In the crowded case every mob has a player nearby.
func BenchmarkMobDespawn64(b *testing.B) {
	for _, tc := range []struct {
		name string
		step int
	}{
		{"FourPlayers", 128},
		{"Crowded", 16},
	} {
		b.Run(tc.name, func(b *testing.B) {
			w := world.Config{Synchronous: true, Entities: entity.DefaultRegistry}.New()
			b.Cleanup(func() { _ = w.Close() })
			w.SetDifficulty(world.DifficultyNormal)
			b.ReportAllocs()
			<-w.Exec(func(tx *world.Tx) {
				for x := 0; x <= 128; x += tc.step {
					for z := 0; z <= 128; z += tc.step {
						addSurvivalPlayer(tx, mgl64.Vec3{float64(x), 64, float64(z)})
					}
				}
				var mobs [64]*entity.Husk
				for i := range mobs {
					pos := mgl64.Vec3{float64(i%8*16 + 8), 64, float64(i/8*16 + 8)}
					mobs[i] = tx.AddEntity(entity.NewHusk(world.EntitySpawnOpts{Position: pos})).(*entity.Husk)
					if mobs[i].DespawnCheck(tx) {
						b.Error("unexpected despawn during warmup")
						return
					}
				}
				for b.Loop() {
					for _, mob := range mobs {
						mob.DespawnCheck(tx)
					}
				}
			})
		})
	}
}

func BenchmarkMobTickTown100(b *testing.B) {
	w := world.Config{Synchronous: true, Entities: entity.DefaultRegistry}.New()
	b.Cleanup(func() { _ = w.Close() })
	w.SetDifficulty(world.DifficultyNormal)
	var mobs []*world.EntityHandle
	<-w.Exec(func(tx *world.Tx) {
		for x := -60; x <= 60; x += 16 {
			for z := -60; z <= 60; z += 16 {
				tx.SetBlock(cube.Pos{x, 63, z}, block.Stone{}, nil)
			}
		}
		for i := range 100 {
			x := float64((i%10)*10) - 45 + .5
			z := float64((i/10)*10) - 45 + .5
			addSurvivalPlayer(tx, mgl64.Vec3{x, 64, z})
		}
		for i := range 20 {
			x := float64((i%5)*16) - 32 + .5
			z := float64((i/5)*16) - 24 + .5
			h := entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{x, 64, z}})
			tx.AddEntity(h)
			mobs = append(mobs, h)
		}
	})
	// Warm up a couple ticks.
	for range 3 {
		w.AdvanceTick()
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		w.AdvanceTick()
	}
	if len(mobs) == 0 {
		b.Fatal("no mobs")
	}
}
