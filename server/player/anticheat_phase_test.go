package player

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client/clienttest"
	"github.com/dm-vev/adamant/server/player/anticheat"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// throughWall returns a trace that steps up to the wall, then through it in
// one move of 1.8 blocks, from a box clear in front of it to one clear
// behind it: NoClip sees no box in the wall.
func throughWall(conf func(c *anticheat.Config)) acTrace {
	front := mgl64.Vec3{float64(wall[0]) - 0.4, floorY, float64(wall[2]) + 0.5}
	return acTrace{name: "through the wall", start: front, conf: conf, positions: func(*world.Tx) []mgl64.Vec3 {
		return []mgl64.Vec3{front, front.Add(mgl64.Vec3{1.8, 0, 0}), front.Add(mgl64.Vec3{1.8, 0, 0})}
	}}
}

// TestPhaseDetectsMovesThroughWalls checks that a move through a wall that
// starts and ends clear of it violates Phase, which logs by default.
func TestPhaseDetectsMovesThroughWalls(t *testing.T) {
	w := traceWorld(t)
	res := runTrace(t, w, throughWall(nil))
	if n, _ := res.count(anticheat.Phase); n != 1 || res.corrections != 0 {
		t.Fatalf("%d violations of Phase, %d corrections; want one logged: %+v", n, res.corrections, res.violations)
	}
	if n, _ := res.count(anticheat.NoClip); n != 0 {
		t.Fatalf("NoClip saw the move: %+v", res.violations)
	}
}

// TestPhaseOffAndExempt checks that a disabled Phase, and a creative
// player, as Java leaves alone, are not judged.
func TestPhaseOffAndExempt(t *testing.T) {
	w := traceWorld(t)
	off := throughWall(func(c *anticheat.Config) {
		p := c.Policy(anticheat.Phase)
		p.Enabled = false
		c.SetPolicy(anticheat.Phase, p)
	})
	if n, _ := runTrace(t, w, off).count(anticheat.Phase); n != 0 {
		t.Fatalf("Phase off: %d violations", n)
	}
	creative := throughWall(nil)
	creative.setup = func(_ *world.Tx, p *Player, _ *simMover) { p.SetGameMode(world.GameModeCreative) }
	if n, _ := runTrace(t, w, creative).count(anticheat.Phase); n != 0 {
		t.Fatalf("a creative player: %d violations", n)
	}
}

func TestPhaseSkipsScaffoldingAndMovingBlockAndUsesClipBox(t *testing.T) {
	w := traceWorld(t)
	r := clienttest.New()
	r.Answers.ChunkRadius = 8
	start := laneStart(laneStone)
	withCheckedPlayer(t, w, r, anticheat.Default(), start, func(tx *world.Tx, p *Player) {
		standThroughJoin(tx, p)
		scaffPos := cube.PosFromVec3(start).Add(cube.Pos{1, 0, 0})
		tx.SetBlock(scaffPos, block.Scaffolding{}, nil)
		tx.SetBlock(scaffPos.Add(cube.Pos{0, 1, 0}), block.MovingBlock{}, nil)

		move := clientMoveAt(start.Add(mgl64.Vec3{1.8, 0, 0}))
		ac := p.anticheat()
		delta := move.Position.Sub(p.Position())
		if p.checkPhase(ac, move, delta) {
			t.Fatal("Phase refused move through Scaffolding/MovingBlock")
		}
		if p.AntiCheatLevel(anticheat.Phase) != 0 {
			t.Fatalf("Phase VL after Scaffolding/MovingBlock = %v, want 0", p.AntiCheatLevel(anticheat.Phase))
		}

		// Put a top slab at y+1 (spans [y+1.5, y+2.0]): blocks a standing player (1.8)
		// but allows a sneaking player (clipBox height 1.49) to pass without Phase VL.
		tx.SetBlock(scaffPos, block.Air{}, nil)
		tx.SetBlock(scaffPos.Add(cube.Pos{0, 1, 0}), block.Slab{Block: block.Stone{}, Top: true}, nil)
		sneak := clientMoveAt(start.Add(mgl64.Vec3{1.8, 0, 0}))
		sneak.Sneaking = true
		if p.checkPhase(ac, sneak, sneak.Position.Sub(p.Position())) {
			t.Fatal("Phase refused sneaking move under top slab at y+1")
		}
		if p.AntiCheatLevel(anticheat.Phase) != 0 {
			t.Fatalf("Phase VL after sneaking under top slab at y+1 = %v, want 0", p.AntiCheatLevel(anticheat.Phase))
		}
	})
}
