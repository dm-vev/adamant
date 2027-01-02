package player

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/player/anticheat"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestAntiCheatResetMovementClearsSupport(t *testing.T) {
	ac := &acState{
		supported: true,
		support:   mgl64.Vec3{100, 64, 200},
		hover:     42,
	}
	ac.resetMovement()
	if ac.supported || ac.support != (mgl64.Vec3{}) || ac.hover != 0 {
		t.Fatalf("resetMovement did not clear support state: supported=%v support=%v hover=%d", ac.supported, ac.support, ac.hover)
	}
}

func TestGroundWithinIgnoresMidAirWall(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, 100, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival})).(*Player)
		// Place a wall next to the player's torso (y=101), nothing at feet (y=99..100).
		tx.SetBlock(cube.Pos{1, 101, 0}, block.Stone{}, nil)
		if p.groundWithin(pos, 0.3, 0.1) {
			t.Fatal("mid-air wall at torso height must not satisfy groundWithin")
		}
		// A block right under feet must still satisfy groundWithin.
		tx.SetBlock(cube.Pos{0, 99, 0}, block.Stone{}, nil)
		if !p.groundWithin(pos, 0.0, 0.05) {
			t.Fatal("solid block below feet must satisfy groundWithin")
		}
	})
}

func TestEnvelopeNoDoubleSprintJumpBoost(t *testing.T) {
	rising := anticheat.State{
		Speed:        0.13,
		MaySprint:    true,
		Friction:     0.6,
		PrevFriction: 0.6,
		Ground:       false,
		PrevGround:   true,
		PrevVertical: 0.42,
		Rises:        true,
	}
	onGround := rising
	onGround.PrevVertical = 0
	diff := anticheat.HorizontalAllowance(onGround) - anticheat.HorizontalAllowance(rising)
	if diff < anticheat.SprintJumpBoost-1e-9 {
		t.Fatalf("expected PrevVertical > 0 not to grant SprintJumpBoost: diff=%v want>=%v", diff, anticheat.SprintJumpBoost)
	}
}
