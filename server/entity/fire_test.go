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

// TestLavaHurtsMobs checks Entity.lavaHurt reaches mobs: a cow standing in
// lava burns to death in two seconds.
func TestLavaHurtsMobs(t *testing.T) {
	t.Parallel()
	w := wolfTestWorld(t)
	var cow *world.EntityHandle
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(cube.Pos{0, 64, 0}, block.Lava{Still: true, Depth: 8}, nil)
		cow = spawnAnimal(t, tx, "minecraft:cow", .5, nil)
	})
	stepWorld(t, w, 40)
	<-w.Exec(func(tx *world.Tx) {
		if e, ok := cow.Entity(tx); ok {
			t.Fatalf("cow in lava for two seconds lives with %.1f health", e.(entity.Living).Health())
		}
	})
}

// TestFireImmuneMobsIgnoreLava checks Entity.fireImmune: lava and fire
// neither hurt nor ignite the mobs Java builds immune to fire.
func TestFireImmuneMobsIgnoreLava(t *testing.T) {
	t.Parallel()
	for _, id := range []string{"minecraft:ghast", "minecraft:blaze", "minecraft:magma_cube", "minecraft:wither_skeleton", "minecraft:strider"} {
		t.Run(id, func(t *testing.T) {
			w := wolfTestWorld(t)
			var h *world.EntityHandle
			<-w.Exec(func(tx *world.Tx) {
				for x := -3; x <= 3; x++ {
					for z := -3; z <= 3; z++ {
						tx.SetBlock(cube.Pos{x, 64, z}, block.Lava{Still: true, Depth: 8}, nil)
						tx.SetBlock(cube.Pos{x, 65, z}, block.Lava{Still: true, Depth: 8}, nil)
					}
				}
				tx.SetBlock(cube.Pos{0, 66, 0}, block.Fire{}, nil)
				h = spawnAnimal(t, tx, id, .5, nil)
			})
			for range 40 {
				stepWorld(t, w, 1)
				<-w.Exec(func(tx *world.Tx) {
					e, ok := h.Entity(tx)
					if !ok {
						t.Fatal("mob immune to fire died in lava")
					}
					l := e.(entity.Living)
					if l.Health() < l.MaxHealth() {
						t.Fatalf("lava hurt the mob immune to fire to %.1f health", l.Health())
					}
					if e.(interface{ OnFireDuration() time.Duration }).OnFireDuration() > 0 {
						t.Fatal("mob immune to fire burns")
					}
				})
			}
		})
	}
}

// TestBurningMobsTakeDamage checks the fire of Entity.baseTick: a mob on fire
// takes a point of damage a second until the fire burns out.
func TestBurningMobsTakeDamage(t *testing.T) {
	t.Parallel()
	w := wolfTestWorld(t)
	var cow *world.EntityHandle
	<-w.Exec(func(tx *world.Tx) {
		cow = spawnAnimal(t, tx, "minecraft:cow", .5, nil)
		e, _ := cow.Entity(tx)
		e.(interface{ SetOnFire(time.Duration) }).SetOnFire(5 * time.Second)
	})
	stepWorld(t, w, 120)
	<-w.Exec(func(tx *world.Tx) {
		e, _ := cow.Entity(tx)
		if h := e.(entity.Living).Health(); h != 5 {
			t.Fatalf("cow on fire for five seconds has %.1f health, want 5", h)
		}
		if e.(interface{ OnFireDuration() time.Duration }).OnFireDuration() > 0 {
			t.Fatal("cow still burns after its fire burnt out")
		}
	})
}

// TestRainPutsOutBurningMobs checks Entity.move: rain puts out a mob on fire.
func TestRainPutsOutBurningMobs(t *testing.T) {
	t.Parallel()
	w := wolfTestWorld(t)
	w.StartRaining(time.Hour)
	var cow *world.EntityHandle
	<-w.Exec(func(tx *world.Tx) {
		cow = spawnAnimal(t, tx, "minecraft:cow", .5, nil)
		e, _ := cow.Entity(tx)
		e.(interface{ SetOnFire(time.Duration) }).SetOnFire(5 * time.Second)
	})
	stepWorld(t, w, 2)
	<-w.Exec(func(tx *world.Tx) {
		e, _ := cow.Entity(tx)
		if e.(interface{ OnFireDuration() time.Duration }).OnFireDuration() > 0 {
			t.Fatal("cow in the rain still burns")
		}
	})
}

// TestZombiesBurnInDaylight checks Mob.burnUndead with the fire of
// Entity.baseTick: a zombie under the noon sun burns to death.
func TestZombiesBurnInDaylight(t *testing.T) {
	t.Parallel()
	w := wolfTestWorld(t)
	w.SetTime(6000)
	var zombie *world.EntityHandle
	<-w.Exec(func(tx *world.Tx) {
		zombie = spawnAnimal(t, tx, "minecraft:zombie", .5, nil)
	})
	for range 1200 {
		stepWorld(t, w, 1)
		dead := false
		<-w.Exec(func(tx *world.Tx) { _, alive := zombie.Entity(tx); dead = !alive })
		if dead {
			return
		}
	}
	t.Fatal("zombie under the noon sun did not burn to death in a minute")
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
