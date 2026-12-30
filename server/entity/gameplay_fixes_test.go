package entity_test

import (
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestMooshroomShearDropsAllFiveAndSheepVaries(t *testing.T) {
	w := world.Config{Synchronous: true}.New()
	defer w.Close()

	<-w.Exec(func(tx *world.Tx) {
		m := tx.AddEntity(entity.NewMooshroom(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}})).(*entity.Mooshroom)
		shorn := m.Shear(tx)
		if shorn.Count() != 5 {
			t.Fatalf("mooshroom shear count = %d, want 5", shorn.Count())
		}

		seenCounts := map[int]bool{}
		for i := range 30 {
			s := tx.AddEntity(entity.NewSheep(world.EntitySpawnOpts{
				Position:  mgl64.Vec3{float64(i) + 0.5, 64, 0.5},
				SpawnSeed: int64(i + 1),
			})).(*entity.Sheep)
			wool := s.Shear(tx)
			if wool.Count() < 1 || wool.Count() > 3 {
				t.Fatalf("sheep shear count = %d, want 1..3", wool.Count())
			}
			seenCounts[wool.Count()] = true
		}
		if len(seenCounts) < 2 {
			t.Fatalf("sheep shear counts had no variation across 30 shears: %v", seenCounts)
		}
	})
}

func TestUndeadSunBurnUnderOpenSky(t *testing.T) {
	w := world.Config{Synchronous: true}.New()
	defer w.Close()

	<-w.Exec(func(tx *world.Tx) {
		tx.World().SetTime(6000)
		// Place a stone floor so the zombie stands on y=64 under open sky.
		for x := -1; x <= 1; x++ {
			for z := -1; z <= 1; z++ {
				tx.SetBlock(cube.Pos{x, 63, z}, block.Stone{}, nil)
			}
		}
		z := tx.AddEntity(entity.NewZombie(world.EntitySpawnOpts{
			Position:  mgl64.Vec3{0.5, 64, 0.5},
			SpawnSeed: 42,
		}))
		flam := z.(interface{ OnFireDuration() time.Duration })
		ticker := z.(interface{ Tick(*world.Tx, int64) })
		// Tick up to 100 ticks so random daylight ignition triggers reliably.
		ignited := false
		for i := range int64(100) {
			ticker.Tick(tx, i+1)
			if flam.OnFireDuration() > 0 {
				ignited = true
				break
			}
		}
		if !ignited {
			t.Fatal("zombie did not catch fire under open daytime sky within 100 ticks")
		}
	})
}
