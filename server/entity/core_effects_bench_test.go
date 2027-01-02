package entity

import (
	"strconv"
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// Use passive effects so the measured work is the manager's. Add them out
// of ID order and keep the finite effects alive for the entire benchmark.
func benchmarkEffectManager(n int) *EffectManager {
	const duration = 365 * 24 * time.Hour
	effects := [...]effect.Effect{
		effect.New(effect.Resistance, 2, duration),
		effect.NewInfinite(effect.NightVision, 1).WithoutParticles(),
		effect.NewAmbient(effect.FireResistance, 1, duration),
		effect.New(effect.WaterBreathing, 1, duration),
		effect.New(effect.Weakness, 1, duration),
		effect.New(effect.Haste, 1, duration),
		effect.New(effect.SlowFalling, 1, duration),
		effect.New(effect.Blindness, 1, duration),
	}
	m := NewEffectManager()
	for _, e := range effects[:n] {
		m.Add(e, nil)
	}
	return m
}

func BenchmarkEffectManagerTick(b *testing.B) {
	for _, n := range []int{0, 1, 4, 8} {
		b.Run(strconv.Itoa(n), func(b *testing.B) {
			m := benchmarkEffectManager(n)
			b.ReportAllocs()
			for b.Loop() {
				m.Tick(nil, nil)
			}
		})
	}
}

func BenchmarkEffectManagerEffects(b *testing.B) {
	for _, n := range []int{0, 1, 4, 8} {
		b.Run(strconv.Itoa(n), func(b *testing.B) {
			m := benchmarkEffectManager(n)
			b.ReportAllocs()
			for b.Loop() {
				m.Effects()
			}
		})
	}
}

func BenchmarkMobKnockback(b *testing.B) {
	benchmarkMobKnockback(b, false)
}

func BenchmarkKnockBackResisted(b *testing.B) {
	benchmarkMobKnockback(b, true)
}

func benchmarkMobKnockback(b *testing.B, resisted bool) {
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	b.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		cow := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{3, 64, 4}})).(*Cow)
		src := mgl64.Vec3{0, 64, 0}
		b.ReportAllocs()
		if resisted {
			for b.Loop() {
				knockBackResisted(cow, src, .4, .4, .25)
			}
			return
		}
		for b.Loop() {
			knockBack(cow, src, .4, .4)
		}
	})
}

func BenchmarkMobEffectDamage(b *testing.B) {
	for _, tc := range []struct {
		name string
		n    int
		src  world.DamageSource
	}{
		{"None", 0, AttackDamageSource{}},
		{"Resistance", 1, AttackDamageSource{}},
		{"FireImmune", 4, OnFireDamageSource{}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			m := benchmarkEffectManager(tc.n)
			b.ReportAllocs()
			for b.Loop() {
				mobEffectDamage(m, 12, tc.src)
			}
		})
	}
}

func BenchmarkMobDamage(b *testing.B) {
	for _, tc := range []struct {
		name string
		n    int
		src  world.DamageSource
	}{
		{"Armour", 0, AttackDamageSource{}},
		{"ResistanceAndArmour", 1, AttackDamageSource{}},
		{"FireImmune", 4, OnFireDamageSource{}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			m := benchmarkEffectManager(tc.n)
			b.ReportAllocs()
			for b.Loop() {
				if d, ok := mobEffectDamage(m, 12, tc.src); ok {
					damageAfterArmour(d, tc.src, 16, 4)
				}
			}
		})
	}
}
