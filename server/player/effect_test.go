package player

import (
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/client/clienttest"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestTurtleHelmetOnlyReappliesBelowNineSeconds(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		r := clienttest.New()
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: r})).(*Player)
		p.Armour().SetHelmet(item.NewStack(item.TurtleShell{}, 1))
		p.tickSwimming()
		r.Reset()
		p.effects.Tick(p, tx)
		p.tickSwimming()
		if len(r.CallsTo("SendEffectModification")) != 0 {
			t.Fatalf("turtle helmet reapplied Water Breathing above 9s: %+v", r.CallsTo("SendEffectModification"))
		}
		p.RemoveEffect(effect.WaterBreathing)
		p.AddEffect(effect.New(effect.WaterBreathing, 1, time.Second*8).WithoutParticles())
		r.Reset()
		p.tickSwimming()
		if len(r.CallsTo("SendEffectModification")) == 0 {
			t.Fatal("turtle helmet did not refresh Water Breathing below 9s")
		}
	})
}

func TestEffectExpirationNotifiesClient(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		r := clienttest.New()
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: r})).(*Player)
		p.AddEffect(effect.New(effect.Speed, 1, 50*time.Millisecond))
		r.Reset()
		// Tick twice: first tick decrements remaining duration from 1 tick to 0; second tick expires it.
		p.Tick(tx, tx.CurrentTick()+1)
		p.Tick(tx, tx.CurrentTick()+2)
		calls := r.CallsTo("SendEffectRemoval")
		if len(calls) != 1 {
			t.Fatalf("expected 1 SendEffectRemoval call on natural expiration, got %d (%+v)", len(calls), calls)
		}
		if calls[0].Args[0] != effect.Speed {
			t.Fatalf("SendEffectRemoval got %v, want %v", calls[0].Args[0], effect.Speed)
		}
	})
}

func TestInstantEffectsDoNotSendClientEffectAndLastingEffectsExpire(t *testing.T) {
	instantDamageCases := []struct {
		name string
		eff  effect.Effect
		want float64
	}{
		{"InstantDamage1", effect.NewInstant(effect.InstantDamage, 1), 6},
		{"InstantDamage2", effect.NewInstant(effect.InstantDamage, 2), 12},
		{"InstantDamage1PotencyHalf", effect.NewInstantWithPotency(effect.InstantDamage, 1, 0.5), 3},
		{"InstantDamage2PotencyHalf", effect.NewInstantWithPotency(effect.InstantDamage, 2, 0.5), 6},
	}
	for _, tc := range instantDamageCases {
		t.Run(tc.name, func(t *testing.T) {
			w := tickBenchmarkWorld(t)
			<-w.Exec(func(tx *world.Tx) {
				pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
				r := clienttest.New()
				p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: r})).(*Player)
				startHP := p.Health()
				r.Reset()

				p.AddEffect(tc.eff)

				if got := startHP - p.Health(); got != tc.want {
					t.Fatalf("%s damage = %v, want %v (hp %v -> %v)", tc.name, got, tc.want, startHP, p.Health())
				}
				if effs := p.Effects(); len(effs) != 0 {
					t.Fatalf("%s stored in p.Effects(): %+v", tc.name, effs)
				}
				if calls := r.CallsTo("SendEffect"); len(calls) != 0 {
					t.Fatalf("%s sent SendEffect: %+v", tc.name, calls)
				}
				if calls := r.CallsTo("SendEffectModification"); len(calls) != 0 {
					t.Fatalf("%s sent SendEffectModification: %+v", tc.name, calls)
				}
			})
		})
	}

	instantHealthCases := []struct {
		name string
		eff  effect.Effect
		want float64
	}{
		{"InstantHealth1", effect.NewInstant(effect.InstantHealth, 1), 4},
		{"InstantHealth2", effect.NewInstant(effect.InstantHealth, 2), 8},
	}
	for _, tc := range instantHealthCases {
		t.Run(tc.name, func(t *testing.T) {
			w := tickBenchmarkWorld(t)
			<-w.Exec(func(tx *world.Tx) {
				pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
				r := clienttest.New()
				p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: r})).(*Player)
				p.Hurt(12, StarvationDamageSource{})
				startHP := p.Health()
				r.Reset()

				p.AddEffect(tc.eff)

				if got := p.Health() - startHP; got != tc.want {
					t.Fatalf("%s heal = %v, want %v (hp %v -> %v)", tc.name, got, tc.want, startHP, p.Health())
				}
				if effs := p.Effects(); len(effs) != 0 {
					t.Fatalf("%s stored in p.Effects(): %+v", tc.name, effs)
				}
				if calls := r.CallsTo("SendEffect"); len(calls) != 0 {
					t.Fatalf("%s sent SendEffect: %+v", tc.name, calls)
				}
				if calls := r.CallsTo("SendEffectModification"); len(calls) != 0 {
					t.Fatalf("%s sent SendEffectModification: %+v", tc.name, calls)
				}
			})
		})
	}

	lastingCases := []struct {
		name string
		typ  effect.LastingType
	}{
		{"Poison", effect.Poison},
		{"Saturation", effect.Saturation},
		{"Speed", effect.Speed},
	}
	for _, tc := range lastingCases {
		t.Run("Lasting_"+tc.name, func(t *testing.T) {
			w := tickBenchmarkWorld(t)
			<-w.Exec(func(tx *world.Tx) {
				pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
				r := clienttest.New()
				p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: r})).(*Player)
				r.Reset()

				p.AddEffect(effect.New(tc.typ, 1, 50*time.Millisecond))
				if calls := r.CallsTo("SendEffect"); len(calls) != 1 {
					t.Fatalf("%s expected 1 SendEffect, got %d (%+v)", tc.name, len(calls), calls)
				}
				r.Reset()

				p.Tick(tx, tx.CurrentTick()+1)
				p.Tick(tx, tx.CurrentTick()+2)
				calls := r.CallsTo("SendEffectRemoval")
				if len(calls) != 1 || calls[0].Args[0] != tc.typ {
					t.Fatalf("%s expected 1 SendEffectRemoval(%v), got %+v", tc.name, tc.typ, calls)
				}
			})
		})
	}
}
