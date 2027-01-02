package player_test

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/player"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestShieldBlocksBlazeSmallFireball(t *testing.T) {
	w := world.Config{Synchronous: true}.New()
	defer w.Close()

	var ph *world.EntityHandle
	<-w.Exec(func(tx *world.Tx) {
		ph = tx.AddEntity(world.EntitySpawnOpts{
			Position: mgl64.Vec3{0.5, 64, 0.5},
			Rotation: cube.Rotation{0, 0}, // Facing +Z.
		}.New(player.Type, player.Config{
			Name:     "ShieldTester",
			GameMode: world.GameModeSurvival,
			Position: mgl64.Vec3{0.5, 64, 0.5},
			Rotation: cube.Rotation{0, 0},
		})).H()
	})

	<-w.Exec(func(tx *world.Tx) {
		e, _ := ph.Entity(tx)
		p := e.(*player.Player)
		p.SetHeldItems(item.Stack{}, item.NewStack(item.Shield{}, 1))
		p.UseOffHandItem()
		if !p.UsingItem() || !p.UsingOffHand() {
			t.Fatalf("expected off-hand shield use active: using=%v offhand=%v", p.UsingItem(), p.UsingOffHand())
		}

		blaze := tx.AddEntity(entity.NewBlaze(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 5.5}}))
		fb := tx.AddEntity(entity.NewSmallFireball(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 2.5}}, blaze))
		_, hurt := p.Hurt(5, entity.ProjectileDamageSource{Projectile: fb, Owner: blaze, Burning: true})
		if hurt {
			t.Fatal("expected shield to block Blaze fireball")
		}
		if p.Health() != p.MaxHealth() {
			t.Fatalf("health after blocked fireball = %v, want %v", p.Health(), p.MaxHealth())
		}
		if p.OnFireDuration() > 0 {
			t.Fatalf("player ignited despite blocking fireball: fire=%v", p.OnFireDuration())
		}
	})
}
