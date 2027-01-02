package player

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client/clienttest"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestPvpFalseBlocksProjectileSpearAndSweep(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		if err := tx.World().SetGameRule("pvp", false); err != nil {
			t.Fatal(err)
		}
		p1Pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p2Pos := mgl64.Vec3{2.5, tickBenchmarkGround, 0.5}
		p1 := tx.AddEntity(world.EntitySpawnOpts{Position: p1Pos, Rotation: cube.Rotation{-90, 0}}.New(Type, Config{Position: p1Pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		p2 := tx.AddEntity(world.EntitySpawnOpts{Position: p2Pos}.New(Type, Config{Position: p2Pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		cow := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{2.0, tickBenchmarkGround, 0.5}})).(entity.Living)

		// Projectile damage from p1 to p2 must be blocked.
		if _, hurt := p2.Hurt(5, entity.ProjectileDamageSource{Owner: p1}); hurt {
			t.Fatal("pvp=false failed to block projectile damage between players")
		}
		// Self-damage must NOT be blocked by pvp=false.
		if _, hurt := p1.Hurt(1, entity.ProjectileDamageSource{Owner: p1}); !hurt {
			t.Fatal("pvp=false unexpectedly blocked self projectile damage")
		}

		// Sweep attack hitting cow next to p2 must not hurt or knock back p2.
		p2HP := p2.Health()
		p2Vel := p2.Velocity()
		p1.onGround = true
		p1.sweepAttack(cow, item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1), 6, 1, false)
		if p2.Health() != p2HP || p2.Velocity() != p2Vel {
			t.Fatalf("pvp=false sweep affected player: hp %v->%v vel %v->%v", p2HP, p2.Health(), p2Vel, p2.Velocity())
		}

		// Piercing spear attack must skip p2.
		p1.SetHeldItems(item.NewStack(item.Spear{Tier: item.ToolTierIron}, 1), item.Stack{})
		p1.attackPiercingWeapon(item.Spear{Tier: item.ToolTierIron}.PiercingWeaponInfo())
		if p2.Health() != p2HP || p2.Velocity() != p2Vel {
			t.Fatalf("pvp=false piercing spear affected player: hp %v->%v vel %v->%v", p2HP, p2.Health(), p2Vel, p2.Velocity())
		}
	})
}

func TestMaceSmashKnockbackPvpFalse(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		if err := tx.World().SetGameRule("pvp", false); err != nil {
			t.Fatalf("SetGameRule: %v", err)
		}
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p1 := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		p2 := tx.AddEntity(world.EntitySpawnOpts{Position: pos.Add(mgl64.Vec3{1, 0, 0})}.New(Type, Config{Position: pos.Add(mgl64.Vec3{1, 0, 0}), GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		target := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: pos.Add(mgl64.Vec3{0.5, 0, 0})}))
		entity.MaceSmashKnockback(tx, p1, target, 10)
		if p2.Velocity().LenSqr() > 0 {
			t.Fatalf("MaceSmashKnockback launched another player while pvp=false: vel=%v", p2.Velocity())
		}
	})
}
