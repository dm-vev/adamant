package player_test

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/player"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestFallDistanceResetAcrossGameModeSwitches(t *testing.T) {
	w := world.Config{Synchronous: true}.New()
	defer w.Close()

	var ph *world.EntityHandle
	<-w.Exec(func(tx *world.Tx) {
		for x := -2; x <= 2; x++ {
			for z := -2; z <= 2; z++ {
				tx.SetBlock(cube.Pos{x, 63, z}, block.Stone{}, nil)
			}
		}
		ph = tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 90, 0.5}}.New(player.Type, player.Config{
			Name:     "FallTester",
			GameMode: world.GameModeSpectator,
			Position: mgl64.Vec3{0.5, 90, 0.5},
		})).H()
	})

	<-w.Exec(func(tx *world.Tx) {
		e, _ := ph.Entity(tx)
		p := e.(*player.Player)
		// Descend 26 blocks in Spectator mode.
		for y := 89.0; y >= 64.0; y -= 1.0 {
			p.Move(mgl64.Vec3{0, -1, 0}, 0, 0)
		}
		p.SetGameMode(world.GameModeSurvival)
		p.Move(mgl64.Vec3{0, 0, 0}, 0, 0)
		if p.Health() != p.MaxHealth() {
			t.Fatalf("spectator->survival took fall damage: health=%v/%v", p.Health(), p.MaxHealth())
		}

		// Fly down in Creative mode, then switch to Survival.
		p.SetGameMode(world.GameModeCreative)
		p.Teleport(mgl64.Vec3{0.5, 90, 0.5})
		p.StartFlying()
		for y := 89.0; y >= 64.0; y -= 1.0 {
			p.Move(mgl64.Vec3{0, -1, 0}, 0, 0)
		}
		p.SetGameMode(world.GameModeSurvival)
		p.Move(mgl64.Vec3{0, 0, 0}, 0, 0)
		if p.Health() != p.MaxHealth() {
			t.Fatalf("creative->survival took fall damage: health=%v/%v", p.Health(), p.MaxHealth())
		}
	})
}

func TestPlayerDeathExperienceLossVanillaCap(t *testing.T) {
	w := world.Config{Synchronous: true}.New()
	defer w.Close()

	var ph *world.EntityHandle
	<-w.Exec(func(tx *world.Tx) {
		ph = tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}}.New(player.Type, player.Config{
			Name:     "XPTester",
			GameMode: world.GameModeSurvival,
			Position: mgl64.Vec3{0.5, 64, 0.5},
		})).H()
	})

	<-w.Exec(func(tx *world.Tx) {
		e, _ := ph.Entity(tx)
		p := e.(*player.Player)
		p.SetExperienceLevel(30) // 1395 total XP; vanilla death drop is capped at 100.
		p.Hurt(100, entity.VoidDamageSource{})

		droppedXP := 0
		for e := range tx.Entities() {
			if e.H().Type() == entity.ExperienceOrbType {
				if ent, ok := e.(*entity.Ent); ok {
					if orb, ok := ent.Behaviour().(*entity.ExperienceOrbBehaviour); ok {
						droppedXP += orb.Experience()
					}
				}
			}
		}
		if droppedXP != 100 {
			t.Fatalf("level 30 death dropped %d XP, want vanilla cap 100", droppedXP)
		}
		if p.ExperienceLevel() != 0 {
			t.Fatalf("player level after death = %d, want 0", p.ExperienceLevel())
		}
	})
}
