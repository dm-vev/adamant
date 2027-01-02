package entity

import (
	"math"
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestEntTeleportPreservesHeadYawAndUpdatesPrevPos(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	w.Do(func(tx *world.Tx) {
		tx.SetBlock(cube.Pos{0, 63, 0}, block.Stone{}, nil)
		tx.SetBlock(cube.Pos{20, 63, 20}, block.Stone{}, nil)
		h := tx.AddEntity(NewCow(world.EntitySpawnOpts{
			Position: mgl64.Vec3{0.5, 64, 0.5},
			Rotation: cube.Rotation{10, 0},
		}))
		cow := h.(*Cow)
		ai := cow.MobAI()
		ai.started = true
		ai.headYaw = 90
		ai.prevPos = cow.Position()

		dest := mgl64.Vec3{20.5, 64, 20.5}
		cow.Teleport(dest)

		if ai.prevPos != dest {
			t.Fatalf("ai.prevPos = %v, want %v", ai.prevPos, dest)
		}
		// MoveTracker must record headYaw (90), not body yaw (10).
		// Calling Move with the same headYaw and position should report no MoveHeadYaw.
		move, teleport := cow.data.Moves.Move(dest, cube.Rotation{10, 0}, 90, mgl64.Vec3{}, cow.data.OnGround, true, 0)
		if teleport || (move != nil && move.Changed&world.MoveHeadYaw != 0) {
			t.Fatalf("unexpected move after teleport with unchanged headYaw: move=%+v teleport=%v", move, teleport)
		}
	})
}

func TestMobAIMoveSelfClearsStaleOnGroundWithZeroYDelta(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	w.Do(func(tx *world.Tx) {
		tx.SetBlock(cube.Pos{0, 63, 0}, block.Stone{}, nil)
		h := tx.AddEntity(NewCow(world.EntitySpawnOpts{
			Position: mgl64.Vec3{0.5, 64, 0.5},
		}))
		cow := h.(*Cow)
		ai := cow.MobAI()
		m := ai.Mob(cow.Ent, cow)
		ai.NoGravity = true
		ai.onGround = true
		ai.collidedVertically = true
		ai.collidedBelow = true

		// Moving horizontally while still over the block keeps onGround=true and clears vertical collision flags.
		ai.moveSelf(m, mgl64.Vec3{0.2, 0, 0})
		if !ai.onGround {
			t.Fatal("expected onGround=true while still supported")
		}
		if ai.collidedVertically || ai.collidedBelow {
			t.Fatal("expected collidedVertically and collidedBelow cleared when delta.Y == 0")
		}

		// Moving off the ledge with zero Y delta must clear stale onGround.
		ai.moveSelf(m, mgl64.Vec3{2.0, 0, 0})
		if ai.onGround {
			t.Fatal("expected onGround=false after moving off ledge with delta.Y == 0")
		}
	})
}

func TestRandomTeleportRejectsSolidCollision(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		// Floor at y=63, solid block at y=65 blocking enderman's 2.9-block height.
		tx.SetBlock(cube.Pos{5, 63, 5}, block.Stone{}, nil)
		tx.SetBlock(cube.Pos{5, 65, 5}, block.Stone{}, nil)
		e := tx.AddEntity(NewEnderman(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}})).(*Enderman)
		ai, _ := e.Ent.mobAI()
		m := &Mob{Ent: e.Ent, AI: ai, Self: e}
		if randomTeleport(m, 5.5, 64, 5.5, func(world.Block) bool { return false }, func(float64, float64, float64) bool { return true }) {
			t.Fatal("randomTeleport allowed enderman to teleport into a solid block")
		}
	})
}

func TestGuardianAndDrownedMoveControlZeroDistanceNoNaN(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, 64, 0.5}
		bp := cube.PosFromVec3(pos)
		g := tx.AddEntity(NewGuardian(world.EntitySpawnOpts{Position: pos})).(*guardian)
		gai, _ := g.Ent.mobAI()
		gm := &Mob{Ent: g.Ent, AI: gai, Self: g}
		gm.AI.move.SetWantedPosition(pos[0], pos[1], pos[2], 1)
		gm.AI.nav.path = newMobPath([]*pathNodeData{{x: bp[0], y: bp[1], z: bp[2]}}, bp, false)
		(&guardianMoveControl{}).tick(gm)
		if math.IsNaN(g.Velocity()[0]) || math.IsNaN(g.Velocity()[1]) || math.IsNaN(g.Velocity()[2]) {
			t.Fatalf("guardianMoveControl produced NaN velocity: %v", g.Velocity())
		}

		d := tx.AddEntity(NewDrowned(world.EntitySpawnOpts{Position: pos})).(*Drowned)
		dai, _ := d.Ent.mobAI()
		dm := &Mob{Ent: d.Ent, AI: dai, Self: d}
		dm.AI.move.SetWantedPosition(pos[0], pos[1], pos[2], 1)
		dm.AI.nav.path = newMobPath([]*pathNodeData{{x: bp[0], y: bp[1], z: bp[2]}}, bp, false)
		(&drownedMoveControl{}).tick(dm)
		if math.IsNaN(d.Velocity()[0]) || math.IsNaN(d.Velocity()[1]) || math.IsNaN(d.Velocity()[2]) {
			t.Fatalf("drownedMoveControl produced NaN velocity: %v", d.Velocity())
		}
	})
}
