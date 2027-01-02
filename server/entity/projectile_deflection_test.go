package entity

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestDragonDeflectsBreezeWindCharge(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		data := world.EntityData{Pos: mgl64.Vec3{0, 64, 0}, Data: enderDragonBehaviourConfig{Phase: dragonSittingFlaming}.New()}
		dragon := &enderDragon{Ent: &Ent{tx: tx, data: &data}}
		breeze := tx.AddEntity(NewBreezeWindCharge(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 64, 0}}, nil))
		if dealt, hurt := dragon.HurtPart("head", 10, ProjectileDamageSource{Projectile: breeze}); hurt || dealt != 0 {
			t.Fatalf("sitting dragon took damage from minecraft:breeze_wind_charge: dealt=%v hurt=%v", dealt, hurt)
		}
	})
}

func TestNonPiercingArrowDoesNotFreezeInDragonGap(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		dragon := tx.AddEntity(NewEnderDragon(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 64, 0}})).(*enderDragon)
		// Fly through the grown outer BBox gap above the dragon body while missing every sub-part.
		start := mgl64.Vec3{-1, 67.8, 0}
		vel := mgl64.Vec3{2, 0, 0}
		if _, _, hit := dragon.PartHitFrom(start, vel, vel.Len()); hit {
			t.Fatalf("test ray unexpectedly hit a dragon sub-part: parts=%+v", dragon.PartBoxes())
		}
		arrow := tx.AddEntity(NewArrow(world.EntitySpawnOpts{Position: start, Velocity: vel}, nil)).(*Ent)
		arrow.Behaviour().(*ProjectileBehaviour).Tick(arrow, tx)
		if arrow.Velocity().Len() == 0 {
			t.Fatal("non-piercing arrow froze mid-air in Ender Dragon BBox gap")
		}
	})
}

func TestGhastFireballDeflectFollowsPlayerLook(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		// Fireballs recognise a player by its encoded entity ID.
		player := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 65, 0}, Rotation: cube.Rotation{-90, 0}}.New(testPlayerType{}, emptyEntityConfig{}))
		fb := tx.AddEntity(NewGhastFireball(world.EntitySpawnOpts{Position: mgl64.Vec3{2, 66.5, 0}}, nil)).(*Ent)
		b := fb.Behaviour().(*ghastFireballBehaviour)
		b.leftOwner = true
		b.Attack(fb, player, tx)
		// At yaw -90, the player looks along +X.
		vel := fb.Velocity()
		if vel[0] <= 1.0 {
			t.Fatalf("deflected fireball velocity = %v, expected positive X along player look", vel)
		}
		if b.leftOwner {
			t.Fatal("expected deflected fireball to reset leftOwner = false")
		}
		if b.Owner() != player.H() {
			t.Fatal("expected deflected fireball owner to update to deflecting player")
		}
	})
}

func TestBreezeDeflectsWrappedProjectiles(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		breezeEnt := tx.AddEntity(NewBreeze(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}})).(*breeze)

		trident := tx.AddEntity(NewTrident(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65.5, 0.5}}, nil, item.NewStack(item.Trident{}, 1), 0, 0, false)).(*Ent)
		tb := trident.Behaviour().(*tridentBehaviour)
		tb.leftOwner = true
		m := &Movement{e: trident}
		if !breezeEnt.DeflectProjectile(trident, m, mgl64.Vec3{1, 0, 0}) {
			t.Fatal("breeze failed to deflect wrapped trident")
		}
		if tb.leftOwner {
			t.Fatal("expected breeze deflect to reset trident leftOwner")
		}
		if trident.Velocity()[0] != -1 {
			t.Fatalf("deflected trident velocity = %v, want {-1, 0, 0}", trident.Velocity())
		}

		fb := tx.AddEntity(NewGhastFireball(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65.5, 0.5}}, nil)).(*Ent)
		fbBeh := fb.Behaviour().(*ghastFireballBehaviour)
		fbBeh.leftOwner = true
		if !breezeEnt.DeflectProjectile(fb, &Movement{e: fb}, mgl64.Vec3{0, 0, 2}) {
			t.Fatal("breeze failed to deflect wrapped ghast fireball")
		}
		if fbBeh.leftOwner {
			t.Fatal("expected breeze deflect to reset ghast fireball leftOwner")
		}
		if fb.Velocity()[2] != -2 {
			t.Fatalf("deflected fireball velocity = %v, want {0, 0, -2}", fb.Velocity())
		}
	})
}
