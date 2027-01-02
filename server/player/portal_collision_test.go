package player

import (
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client/clienttest"
	"github.com/dm-vev/adamant/server/player/anticheat"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestPortalNonCollidingMovementAndAntiCheat(t *testing.T) {
	w := traceWorld(t)
	portalPos := cube.Pos{wall[0] - 4, int(floorY), wall[2]}
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(portalPos, block.Portal{Axis: cube.Z}, nil)
		tx.SetBlock(portalPos.Side(cube.FaceUp), block.Portal{Axis: cube.Z}, nil)
	})
	start := mgl64.Vec3{float64(portalPos[0]) - 1.5, floorY, float64(portalPos[2]) + 0.5}
	r := clienttest.New()
	r.Answers.ChunkRadius = 8
	withCheckedPlayer(t, w, r, anticheat.Default(), start, func(tx *world.Tx, p *Player) {
		h := &violationRecorder{}
		p.Handle(h)
		standThroughJoin(tx, p)
		r.Reset()

		entered := false
		origDest := p.portalTravel.DestinationWorld
		p.portalTravel.DestinationWorld = func(tx *world.Tx, target world.Dimension) *world.World {
			if target == world.Nether {
				entered = true
				return nil
			}
			return origDest(tx, target)
		}

		// Walk straight through the portal blocks (and slightly above them).
		for x := 0.25; x <= 3.0; x += 0.25 {
			p.ClientMove(clientMoveAt(start.Add(mgl64.Vec3{x, 0, 0})))
			p.Tick(tx, p.tickCount)
		}
		if n := h.count(anticheat.NoClip); n != 0 {
			t.Fatalf("walking through portal triggered %d NoClip violations", n)
		}
		if n := h.count(anticheat.Phase); n != 0 {
			t.Fatalf("walking through portal triggered %d Phase violations", n)
		}
		if n := len(r.CallsTo("CorrectMove")); n != 0 {
			t.Fatalf("walking through portal triggered %d CorrectMove rubberbands", n)
		}
		if !entered {
			t.Fatal("expected Portal.EntityInside to trigger portal entry when walking through portal")
		}

		// Jump through a portal block with no floor beneath it.
		midAirPortal := cube.Pos{portalPos[0] + 6, int(floorY) + 5, portalPos[2]}
		tx.SetBlock(midAirPortal, block.Portal{Axis: cube.X}, nil)
		abovePortal := mgl64.Vec3{float64(midAirPortal[0]) + 0.5, float64(midAirPortal[1]) + 1.0, float64(midAirPortal[2]) + 0.5}
		p.forceTeleport(abovePortal)
		if p.checkOnGround(mgl64.Vec3{}) {
			t.Fatal("checkOnGround treated block.Portal top as solid ground")
		}
		if p.groundAt(abovePortal) {
			t.Fatal("groundAt/groundWithin treated block.Portal top as solid ground")
		}

		// Ensure portalTeleport does not restore stale pre-portal jump velocity.
		portalTeleport(p, start, cube.Rotation{10, 20}, mgl64.Vec3{0.2, 0.42, -0.1})
		if got := p.Velocity(); got != (mgl64.Vec3{}) {
			t.Fatalf("portalTeleport restored stale velocity %v, want zero", got)
		}
	})
}

func TestPortalDelayByGameMode(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		creativeData := &world.EntityData{}
		Config{GameMode: world.GameModeCreative}.Apply(creativeData)
		if got := creativeData.Data.(*playerData).portalTravel.Delay(tx, world.Nether); got != 0 {
			t.Fatalf("creative portal delay = %v, want 0", got)
		}
		survivalData := &world.EntityData{}
		Config{GameMode: world.GameModeSurvival}.Apply(survivalData)
		wantSurvival := 80 * time.Second / 20
		if got := survivalData.Data.(*playerData).portalTravel.Delay(tx, world.Nether); got != wantSurvival {
			t.Fatalf("survival portal delay = %v, want %v", got, wantSurvival)
		}
	})
}
