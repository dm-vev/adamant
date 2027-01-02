package player

import (
	"math"
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/client/clienttest"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/event"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/player/anticheat"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestGlideWallImpactOnlyOnCurrentMove(t *testing.T) {
	w, _ := clientTestWorld(t)
	withClientPlayer(t, w, client.Nop{}, func(tx *world.Tx, p *Player) {
		tx.SetBlock(cube.Pos{2, 100, 0}, block.Stone{}, nil)
		p.SetMaxHealth(100)
		p.health.AddHealth(100)
		p.Armour().SetChestplate(item.NewStack(item.Elytra{}, 1))
		p.StartGliding()

		// The short move probes the wall and deals 0.625*10 - 3 damage.
		p.Move(mgl64.Vec3{0.625, 0, 0}, 0, 0)
		hp := p.Health()
		if !p.Gliding() || !p.collidedHorizontally || hp != 96.75 {
			t.Errorf("glide into wall: gliding=%v, collision=%v, health=%v", p.Gliding(), p.collidedHorizontally, hp)
		}

		// A long move skips the collision probe, even in the same tick.
		p.fallDistance = 6
		p.Move(mgl64.Vec3{-3.25, 0, 0}, 0, 0)
		if p.collidedHorizontally || p.Health() != hp {
			t.Errorf("glide away from wall: collision=%v, health=%v, want no collision and %v", p.collidedHorizontally, p.Health(), hp)
		}
		if !p.Gliding() || p.FallDistance() != 1 {
			t.Errorf("long move lost glide state: gliding=%v, fall distance=%v", p.Gliding(), p.FallDistance())
		}
	})
}

func TestTeleportRejectsNonFiniteDestinations(t *testing.T) {
	w, viewer := clientTestWorld(t)
	withClientPlayer(t, w, client.Nop{}, func(tx *world.Tx, p *Player) {
		p.Move(mgl64.Vec3{0.125, -0.5, 0}, 0, 0)
		pos, vel, fall := p.Position(), p.Velocity(), p.FallDistance()
		events := 0
		event.On(p.Events(), event.PriorityNormal, func(*TeleportEvent) { events++ })
		viewer.Reset()
		for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
			for axis := range 3 {
				dest := pos
				dest[axis] = bad
				p.Teleport(dest)
				if p.Position() != pos || p.Velocity() != vel || p.FallDistance() != fall {
					t.Errorf("Teleport(%v) changed position, velocity or fall distance", dest)
				}
			}
		}
		if events != 0 || len(viewer.CallsTo("ViewEntityTeleport")) != 0 {
			t.Error("invalid teleport reached listeners or viewers")
		}
		dest := pos.Add(mgl64.Vec3{1, 0, 1})
		p.Teleport(dest)
		if events != 1 || p.Position() != dest || p.Velocity() != (mgl64.Vec3{}) || p.FallDistance() != 0 {
			t.Error("valid teleport did not dispatch, move and reset motion")
		}
	})
}

func TestTeleportToWorldRejectsNonFiniteBeforeTransfer(t *testing.T) {
	w, _ := clientTestWorld(t)
	dest := world.Config{Synchronous: true, Dim: world.Nether}.New()
	t.Cleanup(func() { _ = dest.Close() })
	r := clienttest.New()
	var h *world.EntityHandle
	withClientPlayer(t, w, r, func(tx *world.Tx, p *Player) {
		h = p.H()
		r.Reset()
		p.TeleportToWorld(tx, dest, mgl64.Vec3{0, math.Inf(1), 0})
	})
	<-dest.Exec(func(tx *world.Tx) {
		if _, ok := h.Entity(tx); ok || len(r.CallsTo("SendRespawn")) != 0 {
			t.Error("invalid destination caused a transfer or respawn")
		}
	})
	<-w.Exec(func(tx *world.Tx) {
		if _, ok := h.Entity(tx); !ok {
			t.Error("invalid teleport removed player from source world")
		}
	})
}

func TestMoveRejectsNonFiniteInput(t *testing.T) {
	w, _ := clientTestWorld(t)
	withCheckedPlayer(t, w, clienttest.New(), anticheat.Default(), mgl64.Vec3{0.5, 100, 0.5}, func(tx *world.Tx, p *Player) {
		pos, rot, vel := p.Position(), p.Rotation(), p.Velocity()
		ac := p.anticheat()
		for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
			for axis := range 3 {
				delta := mgl64.Vec3{0.1, 0, 0}
				delta[axis] = bad
				m := client.Move{Position: pos.Add(delta)}
				if p.blocksTrusted(m) || p.ClientMove(m) != client.MoveRefused {
					t.Errorf("trusted or accepted position %v", m.Position)
				}
				p.Move(delta, 1, 1)
				p.MoveByPiston(delta, tx)
				p.Displace(delta)
			}
			for _, turn := range []cube.Rotation{{bad, 1}, {1, bad}} {
				if p.ClientMove(client.Move{Position: pos, Rotation: turn}) != client.MoveRefused {
					t.Errorf("accepted rotation %v", turn)
				}
				p.Move(mgl64.Vec3{0.1}, turn.Yaw(), turn.Pitch())
			}
			if p.Position() != pos || p.Rotation() != rot || p.Velocity() != vel || p.moved || ac.moved {
				t.Errorf("input containing %v changed movement state", bad)
			}
		}
	})
}

func TestSprintAndSwimTransitions(t *testing.T) {
	w, _ := clientTestWorld(t)
	withCheckedPlayer(t, w, clienttest.New(), anticheat.Default(), mgl64.Vec3{0.5, 100, 0.5}, func(tx *world.Tx, p *Player) {
		ac := p.anticheat()
		base := p.Speed()
		p.SetFood(6)
		p.StartSprinting()
		if p.Sprinting() || p.Speed() != base || p.moveState(ac, mgl64.Vec3{}).MaySprint {
			t.Error("survival player could sprint at six food points")
		}
		p.SetFood(7)
		p.StartSneaking()
		if !p.moveState(ac, mgl64.Vec3{}).MaySprint {
			t.Error("anti-cheat did not allow starting a sprint at seven food points")
		}
		p.StartSprinting()
		p.StartSprinting()
		if !p.Sprinting() || p.Sneaking() || p.Speed() != base*1.3 || p.moveState(ac, mgl64.Vec3{}).MaySprint {
			t.Error("sprint did not replace sneaking with exactly one speed bonus")
		}
		p.StartSneaking()
		p.StopSprinting()
		if p.Sprinting() || !p.Sneaking() || !mgl64.FloatEqual(p.Speed(), base) {
			t.Error("sneaking did not restore walking speed")
		}
		feet := cube.PosFromVec3(p.Position())
		tx.SetLiquid(feet, block.Water{Still: true, Depth: 8})
		p.StartSwimming()
		if !p.Swimming() || p.Sneaking() || !p.moveState(ac, mgl64.Vec3{}).Liquid {
			t.Error("entering water did not switch from sneaking to swimming")
		}
		tx.SetLiquid(feet, nil)
		p.tickSwimming()
		if p.Swimming() || p.moveState(ac, mgl64.Vec3{}).Liquid || p.EyeHeight() != 1.62 {
			t.Error("leaving water did not restore the standing pose")
		}
	})
}

func TestElytraLastUsableDurability(t *testing.T) {
	w, _ := clientTestWorld(t)
	withCheckedPlayer(t, w, clienttest.New(), anticheat.Default(), mgl64.Vec3{0.5, 100, 0.5}, func(tx *world.Tx, p *Player) {
		ac, m := p.anticheat(), client.Move{Position: p.Position()}
		p.Armour().SetChestplate(item.NewStack(item.Elytra{}, 1).WithDurability(2))
		p.StartGliding()
		if !p.elytraGliding() || p.speedJudged(ac, m) || p.ascendJudged(ac, m) {
			t.Error("usable elytra did not grant glide exemptions")
		}
		for range 19 {
			p.tickFallFlying()
		}
		if !p.Gliding() || p.Armour().Chestplate().Durability() != 2 {
			t.Error("elytra wore out before the twentieth tick")
		}
		p.tickFallFlying()
		p.StartGliding()
		if p.Armour().Chestplate().Durability() != 1 || p.Gliding() || p.glideTicks != 0 || p.hasGlideStartTick {
			t.Error("elytra with one durability left sustained or restarted a glide")
		}
		if !p.speedJudged(ac, m) || !p.ascendJudged(ac, m) {
			t.Error("glide exemptions survived the last usable point of durability")
		}
	})
}

func TestTeleportClearsLastMoveVel(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		p.bindTx(tx)
		p.data.Rot = cube.Rotation{-90, 0} // facing +x
		spear := item.NewStack(item.Spear{Tier: item.ToolTierIron}, 1)
		p.SetHeldItems(spear, item.Stack{})

		p.Move(mgl64.Vec3{1.0, 0, 0}, 0, 0)
		if p.lastMoveVel.ApproxEqual(mgl64.Vec3{}) {
			t.Fatal("expected lastMoveVel to be populated after Move")
		}
		dest := mgl64.Vec3{10.5, tickBenchmarkGround, 0.5}
		p.teleport(dest)
		if !p.lastMoveVel.ApproxEqual(mgl64.Vec3{}) || p.lastMoveTick != 0 {
			t.Fatalf("teleport did not clear lastMoveVel/lastMoveTick: vel=%v tick=%d", p.lastMoveVel, p.lastMoveTick)
		}
		if kv := p.kineticVelocity(); !kv.ApproxEqual(mgl64.Vec3{}) {
			t.Fatalf("kineticVelocity() after teleport = %v, want zero", kv)
		}

		target := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: dest.Add(mgl64.Vec3{3.0, 0.5, 0})})).(entity.Living)
		startHP := target.Health()
		p.startItemUse(spear)
		p.usingTicks = 40
		p.tryKineticWeapon(spear.Item().(item.KineticWeapon))
		if target.Health() != startHP {
			t.Fatalf("kinetic spear hit target using stale pre-teleport velocity: hp %v -> %v", startHP, target.Health())
		}
	})
}

func TestClipMoveAgainstSourceBoundsDelta(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival})).(*Player)
		for _, delta := range []mgl64.Vec3{
			{1e9, 0, 0},
			{0, -1e9, 0},
			{0, 0, 16.1},
			{math.NaN(), 0, 0},
			{math.Inf(1), 0, 0},
		} {
			if got := p.clipMoveAgainstSource(tx, pos, delta); got != (mgl64.Vec3{}) {
				t.Errorf("clipMoveAgainstSource(%v) = %v, want zero", delta, got)
			}
		}
	})
}

func TestJumpBoostAddsToBaseVelocity(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		p.onGround = true
		p.AddEffect(effect.New(effect.JumpBoost, 1, 10*time.Second))
		p.Jump()
		if math.Abs(p.Velocity()[1]-0.52) > 1e-6 {
			t.Fatalf("Jump Boost I Y velocity = %v, want 0.52", p.Velocity()[1])
		}
	})
}

func TestZeroDeltaMoveDoesNotSetOnGround(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround + 10, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		p.onGround = false
		p.Move(mgl64.Vec3{}, 0, 0)
		if p.OnGround() {
			t.Fatal("Move(0,0,0) forced onGround=true in mid-air")
		}
	})
}

func TestSwimmingAndClipBoxValidation(t *testing.T) {
	w := traceWorld(t)
	start := laneStart(laneStone)
	withCheckedPlayer(t, w, clienttest.New(), anticheat.Default(), start, func(tx *world.Tx, p *Player) {
		p.StartSwimming()
		if p.Swimming() {
			t.Fatal("StartSwimming allowed swimming on dry land")
		}
		// Raw client posture flags must NOT shrink clipBox on open dry land.
		standing := Type.BBox(p)
		for _, tc := range []struct {
			name string
			m    client.Move
		}{
			{"gliding", client.Move{Gliding: true}},
			{"swimming", client.Move{Swimming: true}},
			{"crawling", client.Move{Crawling: true}},
		} {
			got := p.clipBox(tc.m)
			if got != standing {
				t.Fatalf("clipBox(%s) shrank hitbox on dry open land: got %v, want %v", tc.name, got, standing)
			}
		}
		// In water, StartSwimming and clipBox swimming work.
		tx.SetLiquid(cube.PosFromVec3(start), block.Water{Still: true, Depth: 8})
		if got := p.clipBox(client.Move{Swimming: true}); got.Max()[1] > 0.61 {
			t.Fatalf("clipBox(swimming) did not allow 0.6 height in water: %v", got)
		}
		p.StartSwimming()
		if !p.Swimming() {
			t.Fatal("StartSwimming failed while touching water")
		}
		// Remove water and tick: swimming stops.
		tx.SetLiquid(cube.PosFromVec3(start), nil)
		p.tickSwimming()
		if p.Swimming() {
			t.Fatal("tickSwimming did not stop swimming after leaving water")
		}
		// Ceiling block forces crawling clipBox.
		tx.SetBlock(cube.PosFromVec3(start).Add(cube.Pos{0, 1, 0}), block.Stone{}, nil)
		if got := p.clipBox(client.Move{Crawling: true}); got.Max()[1] > 0.61 {
			t.Fatalf("clipBox(crawling) did not allow 0.6 height under ceiling: %v", got)
		}
	})
}

func TestStartCrawlingAndAutoUncrawl(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		// No ceiling above: StartCrawling must refuse.
		p.StartCrawling()
		if p.Crawling() {
			t.Fatal("StartCrawling succeeded without a solid ceiling")
		}
		// Place ceiling at y+1: StartCrawling succeeds.
		ceilPos := cube.PosFromVec3(pos).Add(cube.Pos{0, 1, 0})
		tx.SetBlock(ceilPos, block.Stone{}, nil)
		p.StartCrawling()
		if !p.Crawling() {
			t.Fatal("StartCrawling failed under a solid ceiling")
		}
		// Remove ceiling: tickCrawling clears crawling.
		tx.SetBlock(ceilPos, block.Air{}, nil)
		p.tickCrawling()
		if p.Crawling() {
			t.Fatal("tickCrawling did not clear crawling after ceiling was removed")
		}
	})
}
