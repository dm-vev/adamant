package entity

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/world"
)

type omenRecorder struct {
	Living
	events []effect.Type
}

func (r *omenRecorder) TryActivateBadOmen(*world.Tx, int) bool {
	r.events = append(r.events, effect.BadOmen)
	return false
}

func (r *omenRecorder) ActivateRaidOmen(*world.Tx) bool {
	r.events = append(r.events, effect.RaidOmen)
	return false
}

func TestEffectManagerTickOrderAndSnapshots(t *testing.T) {
	const tick = time.Second / 20
	initial := []effect.Effect{
		effect.New(effect.RaidOmen, 1, 2*tick),
		effect.New(effect.NightVision, 1, tick),
		effect.New(effect.BadOmen, 2, 2*tick),
		effect.NewInfinite(effect.FireResistance, 1).WithoutParticles(),
		effect.NewAmbient(effect.WaterBreathing, 1, 3*tick),
		effect.New(effect.Resistance, 1, tick),
	}
	m := NewEffectManager(initial...)
	pending := m.Effects()
	if !slices.Equal(pending, initial) {
		t.Fatalf("pending effects changed order: %v", pending)
	}
	clear(pending)
	r := &omenRecorder{}
	m.Tick(r, nil)
	// Raid Omen activates only on its last tick. Apply must see the
	// duration before the tick, while Effects sees the updated duration.
	if !slices.Equal(r.events, []effect.Type{effect.BadOmen}) {
		t.Fatalf("first tick events = %v", r.events)
	}
	var want []effect.Effect
	for _, i := range []int{5, 3, 4, 1, 2, 0} {
		want = append(want, initial[i].TickDuration())
	}
	snapshot := m.Effects()
	if !slices.Equal(snapshot, want) {
		t.Fatalf("active effects = %+v, want %+v", snapshot, want)
	}
	clear(snapshot)

	r.events = nil
	m.TickWithExpire(r, nil, func(typ effect.Type) {
		r.events = append(r.events, typ)
		// A callback can re-enter the manager. Removing an effect must
		// not change the applications already scheduled for this tick.
		m.Remove(effect.RaidOmen, nil)
	})
	order := []effect.Type{effect.Resistance, effect.NightVision, effect.BadOmen, effect.RaidOmen}
	if !slices.Equal(r.events, order) {
		t.Fatalf("second tick events = %v, want %v", r.events, order)
	}
	if got := m.Effects(); !slices.Equal(got, []effect.Effect{want[1].TickDuration(), want[2].TickDuration(), want[4].TickDuration()}) {
		t.Fatalf("unexpected effects after expiry: %+v", got)
	}
}

// A manager callback invoked under the lock would block on re-entry.
func runEffectCallback(t *testing.T, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("effect callback blocked while re-entering the manager")
	}
}

type restartingEffect struct {
	effect.LastingType
	m      *EffectManager
	events []string
}

func (e *restartingEffect) Start(_ world.Entity, level int) {
	e.events = append(e.events, fmt.Sprintf("start %d", level))
}

func (e *restartingEffect) End(_ world.Entity, level int) {
	e.events = append(e.events, fmt.Sprintf("end %d", level))
	if level == 1 {
		e.m.Add(effect.NewInfinite(e, 2), nil)
	}
}

func (e *restartingEffect) Apply(_ world.Entity, eff effect.Effect) {
	e.events = append(e.events, fmt.Sprintf("apply %d", eff.Level()))
}

func TestEffectManagerReentrantEndAndExpire(t *testing.T) {
	m := NewEffectManager()
	e := &restartingEffect{LastingType: effect.Resistance, m: m}
	m.Add(effect.New(e, 1, 0), nil)
	runEffectCallback(t, func() {
		m.TickWithExpire(nil, nil, func(typ effect.Type) {
			e.events = append(e.events, "expire")
			// End has already started level 2. Replacing it must end
			// level 2 before starting level 3, all within this callback.
			m.Add(effect.NewInfinite(typ.(effect.LastingType), 3), nil)
		})
	})
	want := []string{"start 1", "end 1", "start 2", "expire", "end 2", "start 3"}
	if !slices.Equal(e.events, want) {
		t.Fatalf("callback order = %v, want %v", e.events, want)
	}
	if got, ok := m.Effect(e); !ok || got.Level() != 3 || got.Tick() != 0 {
		t.Fatalf("replacement after expiry = %+v, present %t", got, ok)
	}
	m.Tick(nil, nil)
	if !slices.Equal(e.events, append(want, "apply 3")) {
		t.Fatalf("unexpected callbacks on the next tick: %v", e.events)
	}
}

func TestEffectManagerConcurrentExpiry(t *testing.T) {
	// Force the post-unlock expiry pass on every tick while a second
	// goroutine changes the set of live effects and reads snapshots.
	const ticks = 256
	m := NewEffectManager(effect.NewInfinite(effect.NightVision, 1))
	start, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		<-start
		for range ticks {
			m.Add(effect.NewInfinite(effect.FireResistance, 1), nil)
			m.Effects()
			m.Remove(effect.FireResistance, nil)
		}
	}()
	close(start)
	expired := 0
	for range ticks {
		m.Add(effect.New(effect.Resistance, 1, 0), nil)
		m.TickWithExpire(nil, nil, func(typ effect.Type) {
			if typ != effect.Resistance {
				t.Errorf("unexpected expiry of %T", typ)
			}
			expired++
		})
	}
	<-done
	if got := m.Effects(); expired != ticks || len(got) != 1 || got[0].Type() != effect.NightVision || got[0].Tick() != ticks {
		t.Fatalf("expirations = %d, remaining effects = %+v", expired, got)
	}
}

type resistanceChangingSource struct {
	AttackDamageSource
	change func()
}

func (s resistanceChangingSource) Fire() bool {
	s.change()
	return false
}

func TestMobEffectDamageCallbacks(t *testing.T) {
	m := NewEffectManager(effect.NewInfinite(effect.FireResistance, 1))
	if d, hit := mobEffectDamage(m, 10, OnFireDamageSource{}); hit || d != 0 {
		t.Fatalf("pending fire resistance allowed damage %v, hit %t", d, hit)
	}
	// Fire runs outside the lock and may change Resistance for this hit.
	check := func(change func(), want float64) {
		t.Helper()
		var d float64
		var hit bool
		runEffectCallback(t, func() {
			d, hit = mobEffectDamage(m, 10, resistanceChangingSource{change: change})
		})
		if !hit || d != want {
			t.Fatalf("damage after Fire = %v, hit %t, want %v and true", d, hit, want)
		}
	}
	check(func() { m.Add(effect.NewInfinite(effect.Resistance, 2), nil) }, 6)
	if d, hit := mobEffectDamage(m, 10, VoidDamageSource{}); !hit || d != 10 {
		t.Fatalf("void damage = %v, hit %t, want 10 and true", d, hit)
	}
	check(func() { m.Remove(effect.Resistance, nil) }, 10)
}
