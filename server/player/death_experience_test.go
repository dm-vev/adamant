package player_test

import (
	"testing"

	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/player"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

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
