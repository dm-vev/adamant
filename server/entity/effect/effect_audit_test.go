package effect

import (
	"image/color"
	"maps"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/world"
)

type auditLiving struct {
	fakeFreezingLiving
	kind   string
	healed float64
	raids  int
}

func (l *auditLiving) CanonicalEntityID() string { return l.kind }
func (l *auditLiving) Heal(amount float64, _ world.HealingSource) float64 {
	l.healed += amount
	return amount
}
func (l *auditLiving) ActivateRaidOmen(*world.Tx) bool { l.raids++; return true }

func TestEffectDurationAndParticles(t *testing.T) {
	const step = time.Second / 20
	for _, tc := range []struct{ d, want time.Duration }{
		{math.MinInt64, 0}, {-1, 0}, {0, 0}, {step - 1, 0}, {step, 0}, {step + 1, 1}, {math.MaxInt64, math.MaxInt64 - step},
	} {
		e := NewAmbient(Speed, 2, tc.d).WithoutParticles()
		got := e.TickDuration()
		if got.Duration() != tc.want || got.Tick() != 1 || got.Level() != 2 || !got.Ambient() || !got.ParticlesHidden() || e.Duration() != tc.d || e.Tick() != 0 {
			t.Errorf("tick of %v = %+v, want duration %v with flags preserved", tc.d, got, tc.want)
		}
	}
	instant := NewInstant(InstantHealth, 1)
	if instant.TickDuration() != instant || instant.Duration() != 0 || instant.Ambient() || instant.Infinite() {
		t.Error("instant effect advanced or acquired lasting flags")
	}
	if got := NewInfinite(Speed, 1).TickDuration(); got.Tick() != 1 || got.Duration() != 0 || !got.Infinite() {
		t.Errorf("infinite effect after tick = %+v", got)
	}
	hidden := New(Poison, 1, time.Second).WithoutParticles()
	visible := NewAmbient(Speed, 1, time.Second)
	if c, ambient := ResultingColour([]Effect{hidden, visible}); c != Speed.RGBA() || !ambient {
		t.Errorf("visible ambient colour = %v, %v", c, ambient)
	}
	if c, ambient := ResultingColour([]Effect{hidden}); c != (color.RGBA{0x38, 0x5d, 0xc6, 0xff}) || ambient {
		t.Errorf("hidden colour = %v, %v", c, ambient)
	}
	if c, ambient := ResultingColour([]Effect{visible, New(Blindness, 1, time.Second)}); c != (color.RGBA{0x29, 0x85, 0x91, 0xff}) || ambient {
		t.Errorf("mixed colour = %v, %v", c, ambient)
	}
}

func TestEffectPeriodicLevels(t *testing.T) {
	for _, tc := range []struct {
		typ      LastingType
		interval int
	}{{Poison, 25}, {FatalPoison, 25}, {Wither, 40}, {Regeneration, 50}} {
		name, _ := Name(tc.typ)
		t.Run(name, func(t *testing.T) {
			for _, level := range []int{1, 2, 3, 6, 256, math.MaxInt, math.MinInt, -1, 0} {
				l := &auditLiving{}
				e := NewInfinite(tc.typ, level)
				for tick := 0; tick < 52; tick++ {
					l.damage, l.healed = 0, 0
					tc.typ.Apply(l, e)
					want := 0.
					if level > 0 && tick%max(1, tc.interval>>(level-1)) == 0 {
						want = 1
					}
					if l.damage+l.healed != want {
						t.Fatalf("level %d tick %d: damage %g healing %g, want %g", level, tick, l.damage, l.healed, want)
					}
					e = e.TickDuration()
				}
			}
		})
	}
	l := &auditLiving{}
	l.damage = 19
	Poison.Apply(l, NewInfinite(Poison, 1))
	if l.hits != 0 {
		t.Error("poison hurt a target at one health")
	}
	FatalPoison.Apply(l, NewInfinite(FatalPoison, 1))
	if l.hits != 1 || l.last != (PoisonDamageSource{Fatal: true}) {
		t.Error("fatal poison did not deliver fatal damage")
	}
}

func TestEffectInstantScaling(t *testing.T) {
	for _, tc := range []struct {
		typ  Type
		kind string
		base float64
		heal bool
	}{
		{InstantHealth, "minecraft:cow", 2, true}, {InstantDamage, "minecraft:cow", 3, false},
		{InstantHealth, "minecraft:zombie", 3, false}, {InstantDamage, "minecraft:zombie", 2, true},
	} {
		name, _ := Name(tc.typ)
		t.Run(name+"/"+tc.kind, func(t *testing.T) {
			for _, lvl := range []int{1, 2, 62, 64, 256, 1024, 1025, math.MaxInt, 0, -1, math.MinInt} {
				l := &auditLiving{kind: tc.kind}
				tc.typ.Apply(l, NewInstantWithPotency(tc.typ, lvl, .25))
				// At quarter potency both bases fit through level 1024.
				var want float64
				switch {
				case lvl > 1024:
					want = math.MaxFloat64
				case lvl > 0:
					want = math.Ldexp(tc.base, lvl-2)
				}
				if tc.heal && (l.healed != want || l.damage != 0) || !tc.heal && (l.damage != want || l.healed != 0) {
					t.Errorf("level %d: healed %g damage %g, want %g (heal=%v)", lvl, l.healed, l.damage, want, tc.heal)
				}
			}
			for _, sample := range []struct {
				level   int
				potency float64
			}{{1, math.MaxFloat64}, {math.MaxInt, math.SmallestNonzeroFloat64}} {
				l := &auditLiving{kind: tc.kind}
				tc.typ.Apply(l, NewInstantWithPotency(tc.typ, sample.level, sample.potency))
				if tc.heal && (l.healed != math.MaxFloat64 || l.hits != 0) || !tc.heal && (l.damage != math.MaxFloat64 || l.hits != 1) {
					t.Errorf("level %d potency %g did not saturate: healed %g damage %g", sample.level, sample.potency, l.healed, l.damage)
				}
			}
		})
	}
}

func TestEffectInvalidInputs(t *testing.T) {
	for _, potency := range []float64{-1, math.NaN(), math.Inf(1), math.Inf(-1)} {
		l := &auditLiving{kind: "minecraft:cow"}
		InstantDamage.Apply(l, NewInstantWithPotency(InstantDamage, 1, potency))
		if l.hits != 0 {
			t.Errorf("invalid potency %v applied damage", potency)
		}
	}
	l := &auditLiving{}
	l.speed = 0.1
	Speed.Start(l, -5)
	Speed.End(l, -5)
	if l.speed != 0.1 {
		t.Errorf("invalid speed level left speed at %v", l.speed)
	}
	if got := MiningFatigue.Multiplier(math.MaxInt); math.IsInf(got, 0) {
		t.Errorf("mining fatigue multiplier overflowed: %v", got)
	}
}

func TestEffectRaidOmenExpiry(t *testing.T) {
	l := &auditLiving{}
	RaidOmen.ApplyWithTx(l, NewInfinite(RaidOmen, 1), nil)
	RaidOmen.ApplyWithTx(l, New(RaidOmen, 1, time.Second), nil)
	if l.raids != 0 {
		t.Error("unexpired omen triggered a raid")
	}
	RaidOmen.ApplyWithTx(l, New(RaidOmen, 1, time.Second/20), nil)
	if l.raids != 1 {
		t.Error("last tick did not trigger exactly one raid")
	}
}

type auditType struct {
	Type
	key any
}

func TestEffectRegistrySnapshot(t *testing.T) {
	// Restore both directions so repeated test runs see only the built-ins.
	oldEffects, oldIDs := maps.Clone(effects), maps.Clone(effectIds)
	t.Cleanup(func() {
		effectMu.Lock()
		defer effectMu.Unlock()
		effects, effectIds = oldEffects, oldIDs
		publishEffectSnapshotLocked()
	})
	for _, id := range []int{-1, 0, 255, 256, math.MaxInt} {
		a, b := auditType{Speed, id}, auditType{Poison, id}
		Register(id, a)
		if got, ok := ByID(id); !ok || got != a {
			t.Errorf("ByID(%d) = %v, %v", id, got, ok)
		}
		Register(id, b)
		if _, ok := ID(a); ok {
			t.Errorf("replaced effect still claims ID %d", id)
		}
		if got, ok := ID(b); !ok || got != id {
			t.Errorf("replacement ID = %d, %v", got, ok)
		}
	}
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Go(func() {
			e := auditType{Speed, i + 100}
			for range 32 {
				Register(i+100, e)
				if got, ok := ByID(i + 100); !ok || got != e {
					t.Errorf("lost effect %d", i)
				}
				if id, ok := ID(e); !ok || id != i+100 {
					t.Errorf("lost ID %d", i)
				}
			}
		})
	}
	wg.Wait()
	for _, invalid := range []Type{nil, auditType{Speed, []int{1}}} {
		Register(1, invalid)
		if got, ok := ByID(1); !ok || got != Speed {
			t.Error("invalid registration overwrote speed")
		}
		if _, ok := ID(invalid); ok {
			t.Error("invalid effect has an ID")
		}
		if _, ok := Name(invalid); ok {
			t.Error("invalid effect has a name")
		}
	}
}

func BenchmarkEffectAudit(b *testing.B) {
	for _, tc := range []struct {
		name string
		eff  Effect
	}{
		{"Finite", New(Speed, 1, 365*24*time.Hour)}, {"Infinite", NewInfinite(Speed, 1)},
		{"Poison", NewInfinite(Poison, 2)}, {"Wither", NewInfinite(Wither, 1)}, {"Regeneration", NewInfinite(Regeneration, 2)},
	} {
		b.Run(tc.name, func(b *testing.B) {
			e, l := tc.eff, &auditLiving{}
			b.ReportAllocs()
			for b.Loop() {
				e.Type().Apply(l, e)
				e = e.TickDuration()
				l.damage = 0
			}
		})
	}
	b.Run("ID", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			ID(Poison)
		}
	})
	b.Run("ByID", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			ByID(19)
		}
	})
}
