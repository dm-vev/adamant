package player

import (
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client/clienttest"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/player/anticheat"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestRound5RetryDefaultRespawnGuardsDeadAndClosing(t *testing.T) {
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

func TestRound5AntiCheatResetMovementClearsSupport(t *testing.T) {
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

func TestRound5NoFallZeroDeltaAndSlowFalling(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround + 10, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{
			Position: pos,
			GameMode: world.GameModeSurvival,
			Client:   clienttest.New(),
		})).(*Player)
		p.onGround = false

		p.updateFallState(-5)
		if p.FallDistance() != 5 {
			t.Fatalf("fallDistance after -5 = %v, want 5", p.FallDistance())
		}
		// Zero-Y move while airborne must NOT reset fall distance.
		p.updateFallState(0)
		if p.FallDistance() != 5 {
			t.Fatalf("fallDistance after 0-Y move = %v, want 5", p.FallDistance())
		}
		// Upward move resets fall distance.
		p.updateFallState(0.5)
		if p.FallDistance() != 0 {
			t.Fatalf("fallDistance after upward move = %v, want 0", p.FallDistance())
		}

		// SlowFalling resets fall distance and blocks CauseFallDamage.
		p.SetFallDistance(20)
		p.AddEffect(effect.New(effect.SlowFalling, 1, 10*time.Second))
		p.updateFallState(-5)
		if p.FallDistance() != 0 {
			t.Fatalf("fallDistance with SlowFalling = %v, want 0", p.FallDistance())
		}
		before := p.Health()
		p.CauseFallDamage(20, 1, entity.FallDamageSource{})
		if p.Health() != before {
			t.Fatalf("SlowFalling player took fall damage: health %v -> %v", before, p.Health())
		}

		// Levitation also resets fall distance.
		p.RemoveEffect(effect.SlowFalling)
		p.SetFallDistance(15)
		p.AddEffect(effect.New(effect.Levitation, 1, 10*time.Second))
		p.updateFallState(-5)
		if p.FallDistance() != 0 {
			t.Fatalf("fallDistance with Levitation = %v, want 0", p.FallDistance())
		}
	})
}

func TestRound5PhaseSkipsScaffoldingAndMovingBlockAndUsesClipBox(t *testing.T) {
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

func TestRound5ExplodeSkipsKnockbackForDeadSpectatorFlying(t *testing.T) {
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })

	pos := mgl64.Vec3{1, 2, 3}
	initVel := mgl64.Vec3{0, 0, 0}
	<-w.Exec(func(tx *world.Tx) {
		// Dead player.
		deadP := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{
			Position: pos, Velocity: initVel, Health: 1, MaxHealth: 20, GameMode: world.GameModeSurvival,
		})).(*Player)
		deadP.Explode(playerTestExplosionSource{pos: pos}, 0.5)
		if !deadP.Dead() {
			t.Fatal("expected player to die from explosion")
		}
		if deadP.Velocity() != initVel {
			t.Fatalf("dead player got explosion knockback: %v", deadP.Velocity())
		}

		// Spectator player.
		specP := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{
			Position: pos, Velocity: initVel, Health: 20, MaxHealth: 20, GameMode: world.GameModeSpectator,
		})).(*Player)
		specP.Explode(playerTestExplosionSource{pos: pos}, 0.5)
		if specP.Velocity() != initVel {
			t.Fatalf("spectator player got explosion knockback: %v", specP.Velocity())
		}

		// Flying creative player.
		flyP := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{
			Position: pos, Velocity: initVel, Health: 20, MaxHealth: 20, GameMode: world.GameModeCreative,
		})).(*Player)
		flyP.StartFlying()
		flyP.Explode(playerTestExplosionSource{pos: pos}, 0.5)
		if flyP.Velocity() != initVel {
			t.Fatalf("flying creative player got explosion knockback: %v", flyP.Velocity())
		}
	})
}
