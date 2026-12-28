package player

import (
	"math"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/client/clienttest"
	"github.com/dm-vev/adamant/server/player/anticheat"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestBlocksTrustedRejectsLargeVerticalDelta(t *testing.T) {
	w, _ := clientTestWorld(t)
	withCheckedPlayer(t, w, clienttest.New(), anticheat.Default(), mgl64.Vec3{0.5, 100, 0.5}, func(_ *world.Tx, p *Player) {
		if p.blocksTrusted(client.Move{Position: mgl64.Vec3{0.5, 1000, 0.5}}) {
			t.Fatal("blocksTrusted accepted vertical jump > 64 blocks")
		}
		got := p.sweepStep(Type.BBox(p), p.Position(), mgl64.Vec3{500, 0, 0})
		if got != (mgl64.Vec3{}) {
			t.Fatalf("sweepStep with >64 delta = %v, want zero", got)
		}
	})
}

func TestCanReachBlockEnforcesUncheckedCapEvenInLogMode(t *testing.T) {
	w, _ := clientTestWorld(t)
	r := clienttest.New()
	logOnly := withPolicy(anticheat.BlockReach, func(pol *anticheat.Policy) {
		pol.Enabled = true
		pol.Action = anticheat.Log
	})
	withCheckedPlayer(t, w, r, logOnly, mgl64.Vec3{0.5, 100, 0.5}, func(tx *world.Tx, p *Player) {
		r.SetHandlingInput(true)
		far := cube.Pos{10000, 100, 10000}
		if p.canReachBlock(far) {
			t.Fatal("canReachBlock allowed unloaded far block under anticheat.Log")
		}
		if tx.ChunkLoaded(world.ChunkPosition(far)) {
			t.Fatal("canReachBlock loaded distant unloaded chunk")
		}
	})
}

func TestMovementAndInputRejectNaNAndOutOfWorld(t *testing.T) {
	w, _ := clientTestWorld(t)
	withCheckedPlayer(t, w, clienttest.New(), anticheat.Default(), mgl64.Vec3{0.5, 100, 0.5}, func(_ *world.Tx, p *Player) {
		start := p.Position()
		p.Teleport(mgl64.Vec3{math.NaN(), 100, 0})
		p.Teleport(mgl64.Vec3{40_000_000, 100, 0})
		p.Move(mgl64.Vec3{40_000_000, 0, 0}, 0, 0)
		p.Move(mgl64.Vec3{1, 0, 0}, math.Inf(1), 0)
		if p.Position() != start {
			t.Fatalf("position mutated by invalid Teleport/Move: got %v, want %v", p.Position(), start)
		}
		p.SetVelocity(mgl64.Vec3{math.NaN(), 0, 0})
		if math.IsNaN(p.Velocity()[0]) {
			t.Fatal("SetVelocity stored NaN")
		}
		p.UseItemOnBlock(cube.Pos{0, 100, 1}, cube.Face(99), mgl64.Vec3{0.5, 0.5, 0.5})
		p.UseItemOnBlock(cube.Pos{0, 100, 1}, cube.FaceUp, mgl64.Vec3{math.NaN(), 0.5, 0.5})
		nanPt := mgl64.Vec3{math.NaN(), 100, 0}
		if p.canReachEntity(p.anticheat(), p, &nanPt) {
			t.Fatal("canReachEntity accepted NaN point")
		}
	})
}
