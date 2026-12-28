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

type pistonTeleportViewer struct {
	world.NopViewer
	teleports []mgl64.Vec3
}

func (v *pistonTeleportViewer) ViewEntityTeleport(_ world.Entity, pos mgl64.Vec3) {
	v.teleports = append(v.teleports, pos)
}

type overrideBlockSource struct {
	base world.BlockSource
	pos  cube.Pos
	blk  world.Block
}

func (s overrideBlockSource) Block(pos cube.Pos) world.Block {
	if pos == s.pos {
		return s.blk
	}
	return s.base.Block(pos)
}

func TestPlayerMoveByPistonClipsAndPreservesVelocity(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	var (
		startPos = mgl64.Vec3{1.2, 65, 0.5}
		viewer   = &pistonTeleportViewer{}
		recorder = clienttest.New()
	)
	<-w.Exec(func(tx *world.Tx) {
		l := world.NewLoader(1, w, viewer)
		l.Move(tx, startPos)
		l.Load(tx, 9)
		for x := -2; x <= 4; x++ {
			for z := -2; z <= 2; z++ {
				tx.SetBlock(cube.Pos{x, 64, z}, block.Stone{}, nil)
			}
		}
		// Solid wall at x=2 blocks pushing past maxX=2.0 (player center x=1.7).
		tx.SetBlock(cube.Pos{2, 65, 0}, block.Stone{}, nil)
		tx.SetBlock(cube.Pos{2, 66, 0}, block.Stone{}, nil)
	})
	w.AdvanceTick()

	withCheckedPlayer(t, w, recorder, anticheat.Default(), startPos, func(tx *world.Tx, p *Player) {
		// Verify interface matches what server/block/piston.go expects.
		var _ interface {
			MoveByPiston(mgl64.Vec3, world.BlockSource)
		} = p

		// Simulate slime launch velocity set right before MoveByPiston.
		slimeVel := mgl64.Vec3{1, 0, 0}
		p.data.Vel = slimeVel
		ac := p.anticheat()
		ac.graceUntil = 0
		beforeSelfTeleports := len(recorder.CallsTo("ViewEntityTeleport"))

		// Request push of +0.8 east (would reach x=2.0, maxX=2.3 inside stone at x=2).
		p.MoveByPiston(mgl64.Vec3{0.8, 0, 0}, tx)

		if got, want := p.Position()[0], 1.7; !mgl64.FloatEqualThreshold(got, want, 1e-6) {
			t.Fatalf("clipped x = %v, want %v", got, want)
		}
		if p.data.Vel != slimeVel {
			t.Fatalf("MoveByPiston clobbered velocity: got %v, want %v", p.data.Vel, slimeVel)
		}
		if ac.graceUntil <= p.tickCount {
			t.Fatalf("expected anticheat grace to be started: graceUntil=%d tickCount=%d", ac.graceUntil, p.tickCount)
		}
		if len(viewer.teleports) == 0 || !mgl64.FloatEqualThreshold(viewer.teleports[len(viewer.teleports)-1][0], 1.7, 1e-6) {
			t.Fatalf("expected viewer teleport to x=1.7, got %v", viewer.teleports)
		}
		if got := recorder.CallsTo("ViewEntityTeleport")[beforeSelfTeleports:]; len(got) != 0 {
			t.Fatalf("expected MoveByPiston not to self-teleport pushed player, got %v", got)
		}

		// Verify custom world.BlockSource override is respected (virtual stone at x=2 when moving from x=1.2).
		p.setPosition(mgl64.Vec3{1.2, 65, 2.5})
		p.data.Vel = mgl64.Vec3{0, 1, 0}
		src := overrideBlockSource{base: tx, pos: cube.Pos{2, 65, 2}, blk: block.Stone{}}
		p.MoveByPiston(mgl64.Vec3{0.8, 0, 0}, src)
		if got, want := p.Position()[0], 1.7; !mgl64.FloatEqualThreshold(got, want, 1e-6) {
			t.Fatalf("custom source clipped x = %v, want %v", got, want)
		}
		if p.data.Vel != (mgl64.Vec3{0, 1, 0}) {
			t.Fatalf("custom source MoveByPiston clobbered velocity: got %v", p.data.Vel)
		}
		if got := recorder.CallsTo("ViewEntityTeleport")[beforeSelfTeleports:]; len(got) != 0 {
			t.Fatalf("expected custom source MoveByPiston not to self-teleport pushed player, got %v", got)
		}
	})
}
