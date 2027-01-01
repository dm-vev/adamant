package entity_test

import (
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/entity/effect"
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

func TestUndeadInversionFireImmunityAndSculkShriekerSlab(t *testing.T) {
	w := world.Config{Synchronous: true}.New()
	defer w.Close()

	<-w.Exec(func(tx *world.Tx) {
		// Sculk Shrieker has bottom half-slab collision (height 0.5), not full cube.
		pos := cube.Pos{0, 64, 0}
		tx.SetBlock(pos, block.SculkShrieker{}, nil)
		boxes := tx.Block(pos).Model().BBox(pos, tx)
		if len(boxes) != 1 || boxes[0].Max()[1] != 0.5 {
			t.Fatalf("SculkShrieker BBox = %+v, want bottom slab [0..0.5]", boxes)
		}

		// InstantHealth damages undead (zombie), InstantDamage heals undead.
		z := tx.AddEntity(entity.NewZombie(world.EntitySpawnOpts{Position: mgl64.Vec3{2.5, 64, 2.5}})).(entity.Living)
		before := z.Health()
		z.AddEffect(effect.NewInstant(effect.InstantHealth, 1))
		if z.Health() >= before {
			t.Fatalf("InstantHealth did not damage zombie: before=%v after=%v", before, z.Health())
		}
		hurtHP := z.Health()
		z.AddEffect(effect.NewInstant(effect.InstantDamage, 1))
		if z.Health() <= hurtHP {
			t.Fatalf("InstantDamage did not heal zombie: before=%v after=%v", hurtHP, z.Health())
		}

		// Ghast & Shulker are fire-immune.
		gh := tx.AddEntity(entity.NewGhast(world.EntitySpawnOpts{Position: mgl64.Vec3{5, 70, 5}})).(entity.Living)
		if _, hurt := gh.Hurt(4, block.FireDamageSource{}); hurt {
			t.Fatal("Ghast should be immune to fire damage")
		}
		sh := tx.AddEntity(entity.NewShulker(world.EntitySpawnOpts{Position: mgl64.Vec3{8, 64, 8}}, entity.ShulkerBehaviourConfig{})).(entity.Living)
		if _, hurt := sh.Hurt(4, block.FireDamageSource{}); hurt {
			t.Fatal("Shulker should be immune to fire damage")
		}

		// Phantom BBox is 0.9 wide x 0.5 tall.
		ph := tx.AddEntity(entity.NewPhantom(world.EntitySpawnOpts{Position: mgl64.Vec3{10, 70, 10}}))
		pbox := ph.H().Type().BBox(ph)
		if pbox.Width() != 0.9 || pbox.Height() != 0.5 {
			t.Fatalf("Phantom BBox = %vx%v, want 0.9x0.5", pbox.Width(), pbox.Height())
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
