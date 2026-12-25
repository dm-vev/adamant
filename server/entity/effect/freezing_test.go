package effect

import (
	"image/color"
	"testing"

	"github.com/dm-vev/adamant/server/world"
)

type fakeFreezingLiving struct {
	world.Entity
	speed  float64
	damage float64
	hits   int
	last   world.DamageSource
}

func (f *fakeFreezingLiving) Health() float64                      { return 20 - f.damage }
func (f *fakeFreezingLiving) MaxHealth() float64                   { return 20 }
func (f *fakeFreezingLiving) SetMaxHealth(float64)                 {}
func (f *fakeFreezingLiving) Heal(float64, world.HealingSource) float64 { return 0 }
func (f *fakeFreezingLiving) Speed() float64                       { return f.speed }
func (f *fakeFreezingLiving) SetSpeed(v float64)                   { f.speed = v }
func (f *fakeFreezingLiving) H() *world.EntityHandle               { return nil }
func (f *fakeFreezingLiving) Hurt(d float64, s world.DamageSource) (float64, bool) {
	f.damage += d
	f.hits++
	f.last = s
	return d, true
}

func TestFreezingRegistrationAndBehaviour(t *testing.T) {
	if id, ok := ID(Freezing); !ok || id != 38 {
		t.Fatalf("ID(Freezing) = %d, %v, want 38, true", id, ok)
	}
	if typ, ok := ByID(38); !ok || typ != Freezing {
		t.Fatalf("ByID(38) = %T, %v, want Freezing, true", typ, ok)
	}
	if name, ok := Name(Freezing); !ok || name != "freezing" {
		t.Fatalf("Name(Freezing) = %q, %v, want freezing, true", name, ok)
	}
	if got := Freezing.RGBA(); got != (color.RGBA{R: 0x9e, G: 0xee, B: 0xee, A: 0xff}) {
		t.Fatalf("Freezing.RGBA() = %#v", got)
	}

	e := &fakeFreezingLiving{speed: 0.1}
	Freezing.Start(e, 1)
	if e.speed != 0.05 {
		t.Fatalf("speed after Start = %v, want 0.05", e.speed)
	}

	eff := New(Freezing, 1, 0)
	for range 200 {
		Freezing.Apply(e, eff)
		eff = eff.TickDuration()
	}
	// Damage fires at tick 140 and tick 180.
	if e.hits != 2 || e.damage != 2 {
		t.Fatalf("hits=%d damage=%v, want 2 hits and 2 damage", e.hits, e.damage)
	}
	src, ok := e.last.(FreezingDamageSource)
	if !ok {
		t.Fatalf("damage source = %T, want FreezingDamageSource", e.last)
	}
	if !src.ReducedByResistance() || src.ReducedByArmour() || src.Fire() || src.IgnoreTotem() {
		t.Fatalf("unexpected FreezingDamageSource flags: %#v", src)
	}

	Freezing.End(e, 1)
	if e.speed != 0.1 {
		t.Fatalf("speed after End = %v, want 0.1", e.speed)
	}
}
