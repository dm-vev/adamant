package entity

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestProjectilesBreakPotsPerGamerules(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: DefaultRegistry}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		pos := cube.Pos{0, 64, 0}
		mob := tx.AddEntity(NewSkeleton(world.EntitySpawnOpts{Position: mgl64.Vec3{4, 64, 0}}))
		cases := []struct {
			name             string
			owner            world.Entity
			breakRule, grief bool
			broken           bool
		}{
			{"unowned snowball", nil, true, true, true},
			{"projectiles_can_break_blocks off", nil, false, true, false},
			{"mob-owned with mob_griefing off", mob, true, false, false},
			{"mob-owned with mob_griefing on", mob, true, true, true},
		}
		for _, c := range cases {
			_ = tx.World().SetGameRule("projectiles_can_break_blocks", c.breakRule)
			_ = tx.World().SetGameRule("mob_griefing", c.grief)
			tx.SetBlock(pos, block.DecoratedPot{}, nil)
			opts := world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 66, 0.5}}
			var snowball world.Entity
			if c.owner != nil {
				snowball = tx.AddEntity(NewSnowball(opts, c.owner))
			} else {
				snowball = tx.AddEntity(opts.New(entitySnowballType, snowballConf))
			}
			tx.Block(pos).(block.DecoratedPot).ProjectileHit(pos, tx, snowball, cube.FaceUp)
			_, still := tx.Block(pos).(block.DecoratedPot)
			if still == c.broken {
				t.Errorf("%s: pot broken=%v, want %v", c.name, !still, c.broken)
			}
			_ = snowball.(interface{ CloseIn(*world.Tx) error }).CloseIn(tx)
		}
	})
}

// TestSnowballHurtsBlazes follows Snowball.onHitEntity: a blaze hit by a
// snowball takes 3 damage, other mobs none.
func TestSnowballHurtsBlazes(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, Entities: DefaultRegistry}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		blaze := tx.AddEntity(NewBlaze(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 70, 0.5}}))
		cow := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{4.5, 70, 0.5}}))
		if got := snowballConf.targetDamage(blaze); got != 3 {
			t.Fatalf("snowball deals %v to a blaze, want 3", got)
		}
		if got := snowballConf.targetDamage(cow); got != 0 {
			t.Fatalf("snowball deals %v to a cow, want 0", got)
		}
	})
}

type entityActionRecorderViewer struct {
	world.NopViewer
	actions []world.EntityAction
}

func (v *entityActionRecorderViewer) ViewEntityAction(_ world.Entity, a world.EntityAction) {
	v.actions = append(v.actions, a)
}

func (v *entityActionRecorderViewer) hasHurtAction() bool {
	for _, a := range v.actions {
		if _, ok := a.(HurtAction); ok {
			return true
		}
	}
	return false
}

func TestSnowballAndEggAffectMobs(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: DefaultRegistry}.New()
	t.Cleanup(func() { _ = w.Close() })
	viewer := &entityActionRecorderViewer{}
	loader := world.NewLoader(2, w, viewer)
	pos := mgl64.Vec3{0.5, 70, 0.5}
	<-w.Exec(func(tx *world.Tx) {
		loader.Move(tx, pos)
		loader.Load(tx, 1)
	})

	<-w.Exec(func(tx *world.Tx) {
		defer loader.Close(tx)

		// Negative damage must still be rejected.
		cow := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: pos})).(*Cow)
		if dmg, ok := cow.Hurt(-1, ProjectileDamageSource{}); ok || dmg != 0 {
			t.Fatalf("cow.Hurt(-1) = (%v, %v), want (0, false)", dmg, ok)
		}

		// Snowball hitting a cow triggers hurt flash, knockback, and 0 HP loss.
		snowball := tx.AddEntity(NewSnowball(world.EntitySpawnOpts{Position: pos}, nil)).(*Ent)
		cowHP := cow.Health()
		viewer.actions = nil
		snowball.Behaviour().(*ProjectileBehaviour).hitEntity(cow, snowball, mgl64.Vec3{1, 0, 0}, "", tx)
		if cow.Health() != cowHP {
			t.Fatalf("cow health changed on snowball hit: got %v, want %v", cow.Health(), cowHP)
		}
		if !viewer.hasHurtAction() {
			t.Fatal("snowball hit on cow did not emit HurtAction")
		}
		if cow.Velocity().Len() == 0 {
			t.Fatal("snowball hit on cow did not apply knockback")
		}
		// Second 0-damage hit during the 10-tick immunity window is rejected.
		if dmg, ok := cow.Hurt(0, ProjectileDamageSource{Projectile: snowball}); ok || dmg != 0 {
			t.Fatalf("cow.Hurt(0) during cooldown = (%v, %v), want (0, false)", dmg, ok)
		}

		// Egg hitting a cow triggers hurt flash, knockback, and 0 HP loss.
		cow2 := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: pos})).(*Cow)
		egg := tx.AddEntity(NewEgg(world.EntitySpawnOpts{Position: pos}, nil)).(*Ent)
		cow2HP := cow2.Health()
		viewer.actions = nil
		egg.Behaviour().(*eggBehaviour).projectile.hitEntity(cow2, egg, mgl64.Vec3{1, 0, 0}, "", tx)
		if cow2.Health() != cow2HP {
			t.Fatalf("cow health changed on egg hit: got %v, want %v", cow2.Health(), cow2HP)
		}
		if !viewer.hasHurtAction() {
			t.Fatal("egg hit on cow did not emit HurtAction")
		}
		if cow2.Velocity().Len() == 0 {
			t.Fatal("egg hit on cow did not apply knockback")
		}

		// Snowball hitting a blaze deals 3 damage, hurt flash, and knockback.
		blaze := tx.AddEntity(NewBlaze(world.EntitySpawnOpts{Position: pos})).(*blaze)
		blazeHP := blaze.Health()
		viewer.actions = nil
		snowball.Behaviour().(*ProjectileBehaviour).hitEntity(blaze, snowball, mgl64.Vec3{1, 0, 0}, "", tx)
		if blaze.Health() != blazeHP-3 {
			t.Fatalf("blaze health after snowball = %v, want %v", blaze.Health(), blazeHP-3)
		}
		if !viewer.hasHurtAction() {
			t.Fatal("snowball hit on blaze did not emit HurtAction")
		}
		if blaze.Velocity().Len() == 0 {
			t.Fatal("snowball hit on blaze did not apply knockback")
		}
	})
}
