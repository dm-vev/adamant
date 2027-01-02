package entity

import (
	"reflect"
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/item/potion"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func checkCloudConfig(t *testing.T, e world.Entity, want AreaEffectCloudBehaviourConfig) {
	t.Helper()
	if e.H().Type() != entityAreaEffectCloudType {
		t.Fatalf("expected a cloud, got %T", e.H().Type())
	}
	a := e.(*Ent).Behaviour().(*AreaEffectCloudBehaviour)
	if a.Owner() != want.Owner || a.Particle() != want.Particle || a.Radius() != want.Radius || !reflect.DeepEqual(a.conf, want) {
		t.Errorf("cloud configuration = %+v, want %+v", a.conf, want)
	}
}

func TestProjectileImpactClouds(t *testing.T) {
	w := world.Config{Synchronous: true}.New()
	defer w.Close()
	mustDo(t, w, func(tx *world.Tx) {
		owner := tx.AddEntity(NewEnderDragon(world.EntitySpawnOpts{Position: mgl64.Vec3{40, 80, 40}}))
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{1, 80, 1}}
		impact := func(h *world.EntityHandle) world.Entity {
			t.Helper()
			e := tx.AddEntity(h).(*Ent)
			e.Behaviour().(*ProjectileBehaviour).conf.Hit(e, tx, nil)
			for other := range tx.Entities() {
				if other.H().Type() == entityAreaEffectCloudType && other.Position() == opts.Position {
					return other
				}
			}
			t.Fatalf("no impact cloud at %v", opts.Position)
			return nil
		}
		lingering := AreaEffectCloudBehaviourConfig{
			Potion: potion.Strength(), Particle: CloudParticlePotion, Owner: owner.H(),
			Radius: 3, RadiusUseGrowth: -.5, RadiusTickGrowth: -3.0 / 600,
			Duration: 30 * time.Second, DurationScale: .25, ReapplicationDelay: time.Second, WaitTime: time.Second / 2,
		}
		checkCloudConfig(t, impact(NewLingeringPotion(opts, potion.Strength(), owner)), lingering)
		lingering.Owner = nil
		checkCloudConfig(t, tx.AddEntity(NewAreaEffectCloud(opts, potion.Strength())), lingering)

		opts.Position[0] += 10
		conf := dragonFireballConf
		conf.Owner = owner.H()
		breath := AreaEffectCloudBehaviourConfig{
			Potion: potion.StrongHarming(), Particle: CloudParticleDragonBreath, Owner: owner.H(),
			Radius: 3, RadiusTickGrowth: float64(float32(4) / 600),
			Duration: 30 * time.Second, DurationScale: .25, ReapplicationDelay: time.Second, WaitTime: time.Second,
		}
		checkCloudConfig(t, impact(opts.New(entityDragonFireballType, conf)), breath)
		breath.Owner = nil
		checkCloudConfig(t, tx.AddEntity(newDragonBreathCloud(opts.Position, nil, 3, 600, breath.RadiusTickGrowth, 1)), breath)
	})
}

func TestDragonPerchedBreathCloud(t *testing.T) {
	w := world.Config{Synchronous: true}.New()
	defer w.Close()
	mustDo(t, w, func(tx *world.Tx) {
		d := tx.AddEntity(NewEnderDragon(world.EntitySpawnOpts{Position: mgl64.Vec3{4, 80, 4}})).(*enderDragon)
		b := d.behaviour()
		b.parts[dragonPartHead] = d.Position().Add(mgl64.Vec3{2, 0, 0})
		b.ph.flameTicks = 9
		b.tickSittingFlaming(d.Ent, tx)
		cloud, ok := b.ph.flame.Entity(tx)
		if !ok {
			t.Fatal("expected a cloud on the tenth flaming tick")
		}
		checkCloudConfig(t, cloud, AreaEffectCloudBehaviourConfig{
			Potion: potion.Harming(), Particle: CloudParticleDragonBreath, Owner: d.H(), Radius: 5, RadiusUseGrowth: -0.5,
			Duration: 10 * time.Second, DurationScale: .25, ReapplicationDelay: time.Second, WaitTime: time.Second,
		})
	})
}

func TestProjectilePortalState(t *testing.T) {
	shot := ProjectileBehaviourConfig{}.New()
	rocket := fireworkBehaviourConfig{ExistenceDuration: time.Second}.New()
	a, b := shot.PortalTravelComputer(), rocket.PortalTravelComputer()
	if a == nil || b == nil || a == b || a.Cooldown != 15*time.Second || b.Cooldown != 15*time.Second {
		t.Fatal("projectile and rocket need separate, initialised travel state")
	}
	if a != shot.PortalTravelComputer() || b != rocket.PortalTravelComputer() || rocket.passive.Fuse() != time.Second {
		t.Fatal("lost travel state or firework fuse")
	}
}
