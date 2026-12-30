package entity_test

import (
	"testing"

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
