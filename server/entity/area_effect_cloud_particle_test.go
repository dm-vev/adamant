package entity

import (
	"slices"
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item/potion"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestAreaEffectCloudPotionAndExtraEffects(t *testing.T) {
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{8.5, 64, 8.5}}
		target := tx.AddEntity(NewCow(opts)).(Living)
		extra := effect.NewInfinite(effect.JumpBoost, 2)
		cloud := tx.AddEntity(opts.New(entityAreaEffectCloudType, AreaEffectCloudBehaviourConfig{
			Potion: potion.Swiftness(), Effects: []effect.Effect{extra}, DurationScale: 0.25,
		})).(*Ent)
		a := cloud.Behaviour().(*AreaEffectCloudBehaviour)
		// Callers can modify the public slice without changing the next scan.
		clear(a.Effects())
		a.Tick(cloud, tx)
		got := target.Effects()
		if len(got) != 2 || !slices.Contains(got, effect.New(effect.Speed, 1, 45*time.Second)) || !slices.Contains(got, extra) {
			t.Errorf("cloud applied %v, want scaled Speed and infinite Jump Boost", got)
		}
		if effects, _ := entityAreaEffectCloudType.EncodeNBT(cloud.data)["mobEffects"].([]any); len(effects) != 1 {
			t.Errorf("mobEffects = %v, want just the extra effect", effects)
		}
	})
}

// TestAreaEffectCloudParticleNBTRoundTrip checks that the world format stores
// the particle of a cloud as its ParticleId, leaves it out for the particles of
// the potion, and keeps a ParticleId the game has no name for.
func TestAreaEffectCloudParticleNBTRoundTrip(t *testing.T) {
	for _, c := range []struct {
		particle CloudParticle
		stored   any
	}{
		{CloudParticlePotion, nil},
		{CloudParticleDragonBreath, int32(47)},
		{CloudParticle(68), int32(68)},
	} {
		m := entityAreaEffectCloudType.EncodeNBT(&world.EntityData{Data: AreaEffectCloudBehaviourConfig{Particle: c.particle}.New()})
		if got := m["ParticleId"]; got != c.stored {
			t.Errorf("particle %d: stored ParticleId %#v, want %#v", c.particle, got, c.stored)
		}
		decoded := new(world.EntityData)
		entityAreaEffectCloudType.DecodeNBT(m, decoded)
		if got := decoded.Data.(*AreaEffectCloudBehaviour).Particle(); got != c.particle {
			t.Errorf("particle %d: decoded particle %d", c.particle, got)
		}
	}
}

func TestAreaEffectCloudIgnoresDead(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		cloud := tx.AddEntity(NewAreaEffectCloud(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}}, potion.Poison())).(*Ent)
		cb := cloud.Behaviour().(*AreaEffectCloudBehaviour)
		deadCow := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}})).(*Cow)
		deadCow.Hurt(1000, VoidDamageSource{})
		if cb.applyEffects(cloud.Position(), cloud, tx) {
			t.Fatal("area effect cloud applied effects to a dead entity")
		}
	})
}
