package player

import (
	"io"
	"log/slog"
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client/clienttest"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

func TestCrossDimensionRespawnRespectsOverworldBed(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	dims := map[world.Dimension]*world.World{}
	var overworld *world.World
	owConf := world.Config{
		Log: log,
		PortalDestination: func(dim world.Dimension) *world.World {
			return dims[dim]
		},
	}
	owConf.DefaultWorld = func() *world.World { return overworld }
	overworld = owConf.New()
	dims[world.Overworld] = overworld
	t.Cleanup(func() { _ = overworld.Close() })

	nether := world.Config{
		Log:               log,
		Dim:               world.Nether,
		PortalDestination: func(dim world.Dimension) *world.World { return dims[dim] },
		DefaultWorld:      func() *world.World { return overworld },
	}.New()
	dims[world.Nether] = nether
	t.Cleanup(func() { _ = nether.Close() })

	bedPos := cube.Pos{20, 64, 20}
	safePos := cube.Pos{19, 64, 20}
	<-overworld.Exec(func(tx *world.Tx) {
		tx.SetBlock(bedPos, block.Bed{Facing: cube.East, Head: true}, nil)
		tx.SetBlock(bedPos.Side(cube.FaceWest), block.Bed{Facing: cube.East}, nil)
		tx.SetBlock(safePos.Side(cube.FaceDown), block.Stone{}, nil)
	})

	id := uuid.New()
	handle := world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}, ID: id}.New(Type, Config{
		Client:           clienttest.New(),
		Position:         mgl64.Vec3{0.5, 64, 0.5},
		UUID:             id,
		GameMode:         world.GameModeSurvival,
		RespawnDimension: world.Overworld,
		RespawnPosition:  bedPos,
		HasRespawnPoint:  true,
	})
	<-nether.Exec(func(tx *world.Tx) {
		p := tx.AddEntity(handle).(*Player)
		p.addHealth(-p.MaxHealth())
		p.respawn(nil)
	})
	<-overworld.Exec(func(tx *world.Tx) {
		e, ok := handle.Entity(tx)
		if !ok {
			t.Fatal("player dying in Nether did not respawn in Overworld at bed")
		}
		if e.Position().Sub(safePos.Vec3Middle()).Len() > 2.5 {
			t.Fatalf("player respawned at %v, want near bed safe spawn %v", e.Position(), safePos.Vec3Middle())
		}
	})
}

type respawnOverrideHandler struct {
	NopHandler
	overridePos   mgl64.Vec3
	overrideWorld *world.World
}

func (h *respawnOverrideHandler) HandleRespawn(_ *Player, pos *mgl64.Vec3, w **world.World) {
	*pos = h.overridePos
	if h.overrideWorld != nil {
		*w = h.overrideWorld
	}
}

func TestRespawnOverrideAndStaleRespawnCleared(t *testing.T) {
	overworld := world.Config{Synchronous: true, Dim: world.Overworld}.New()
	nether := world.Config{Synchronous: true, Dim: world.Nether}.New()
	t.Cleanup(func() {
		_ = nether.Close()
		_ = overworld.Close()
	})

	overridePos := mgl64.Vec3{12.5, 70, 12.5}
	h := world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}}.New(Type, Config{
		Position: mgl64.Vec3{0.5, 65, 0.5},
		GameMode: world.GameModeSurvival,
		Client:   clienttest.New(),
	})

	// Same-dim stale respawn point is cleared on respawn (but NOT lost before respawn message).
	<-overworld.Exec(func(tx *world.Tx) {
		p := tx.AddEntity(h).(*Player)
		p.hasRespawnPoint = true
		p.respawnDimension = world.Overworld
		p.respawnPosition = cube.Pos{5, 65, 5} // no bed here
		p.kill(entity.VoidDamageSource{})
		if !p.hasRespawnPoint {
			t.Fatal("kill() cleared hasRespawnPoint prematurely before respawn notification")
		}
		p.respawn(nil)
		if p.hasRespawnPoint || p.respawnDimension != nil {
			t.Fatalf("expected stale respawn point cleared, got has=%v dim=%v", p.hasRespawnPoint, p.respawnDimension)
		}
	})

	// HandleRespawn override is preserved even when player has a stale cross-dim respawn point.
	<-overworld.Exec(func(tx *world.Tx) {
		p, ok := h.Entity(tx)
		if !ok {
			t.Fatal("player missing in overworld")
		}
		pl := p.(*Player)
		pl.Handle(&respawnOverrideHandler{overridePos: overridePos})
		pl.hasRespawnPoint = true
		pl.respawnDimension = world.Nether
		pl.respawnPosition = cube.Pos{2, 65, 2}
		pl.kill(entity.VoidDamageSource{})
		pl.respawn(nil)
		if pl.Position() != overridePos {
			t.Fatalf("respawn override clobbered: got %v, want %v", pl.Position(), overridePos)
		}
		if pl.hasRespawnPoint || pl.respawnDimension != nil {
			t.Fatalf("expected unreachable respawn point cleared, got has=%v dim=%v", pl.hasRespawnPoint, pl.respawnDimension)
		}
	})
}

func TestRetryDefaultRespawnGuardsDeadAndClosing(t *testing.T) {
	w := tickBenchmarkWorld(t)
	r := clienttest.New()
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{
			Position: pos,
			GameMode: world.GameModeSurvival,
			Client:   r,
		})).(*Player)

		// Dead player must not be respawned/transferred by retryDefaultRespawn.
		p.Hurt(1000, entity.VoidDamageSource{})
		if !p.Dead() {
			t.Fatal("expected player to be dead")
		}
		p.scheduleDefaultRespawnRetry(w)
		p.retryDefaultRespawn(tx, w)
		if len(r.CallsTo("SendRespawn")) != 0 {
			t.Fatalf("retryDefaultRespawn sent respawn for dead player: %v", r.CallsTo("SendRespawn"))
		}

		// Closing player must not be respawned/transferred either.
		p2 := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{
			Position: pos,
			GameMode: world.GameModeSurvival,
			Client:   r,
		})).(*Player)
		p2.closing.Store(true)
		p2.scheduleDefaultRespawnRetry(w)
		p2.retryDefaultRespawn(tx, w)
		if len(r.CallsTo("SendRespawn")) != 0 {
			t.Fatalf("retryDefaultRespawn sent respawn for closing player: %v", r.CallsTo("SendRespawn"))
		}
	})
}
