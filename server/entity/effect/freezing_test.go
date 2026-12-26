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

type fakeFreezingSpectator struct {
	fakeFreezingLiving
}

func (*fakeFreezingSpectator) GameMode() world.GameMode { return world.GameModeSpectator }

type fakeHealthBoostLiving struct {
	fakeFreezingLiving
	hp    float64
	maxHP float64
}

func (f *fakeHealthBoostLiving) Health() float64    { return f.hp }
func (f *fakeHealthBoostLiving) MaxHealth() float64 { return f.maxHP }
func (f *fakeHealthBoostLiving) SetMaxHealth(v float64) {
	f.maxHP = v
	if f.hp > v {
		f.hp = v
	}
}

type fakeAbsorptionLiving struct {
	fakeFreezingLiving
	abs float64
}

func (f *fakeAbsorptionLiving) Absorption() float64       { return f.abs }
func (f *fakeAbsorptionLiving) SetAbsorption(v float64)   { f.abs = v }

func TestFreezingPreserveTickAndAmplifier(t *testing.T) {
	existing := New(Freezing, 1, 100)
	for range 120 {
		existing = existing.TickDuration()
	}
	next := Freezing.PreserveOnReplace(New(Freezing, 1, 400), existing)
	if next.Tick() != 120 {
		t.Fatalf("PreserveOnReplace tick = %d, want 120", next.Tick())
	}

	e := &fakeFreezingLiving{speed: 0.1}
	Freezing.Start(e, 1)
	Freezing.Replace(e, 1, 2)
	if e.speed != 0.05 {
		t.Fatalf("speed after Replace = %v, want 0.05", e.speed)
	}

	// Level 2 deals 2x damage once past buildup.
	eff := New(Freezing, 2, 0)
	for range 140 {
		eff = eff.TickDuration()
	}
	Freezing.Apply(e, eff)
	if e.damage != 2 {
		t.Fatalf("level 2 Freezing damage = %v, want 2", e.damage)
	}

	// Spectators are immune even when Apply is called directly.
	spec := &fakeFreezingSpectator{}
	Freezing.Apply(spec, eff)
	if spec.hits != 0 {
		t.Fatalf("spectator took %d Freezing hits, want 0", spec.hits)
	}
}

func TestHealthBoostAndAbsorptionReplace(t *testing.T) {
	hb := &fakeHealthBoostLiving{hp: 24, maxHP: 24}
	HealthBoost.Replace(hb, 1, 1)
	if hb.maxHP != 24 || hb.hp != 24 {
		t.Fatalf("HealthBoost refresh = %v/%v, want 24/24", hb.hp, hb.maxHP)
	}
	HealthBoost.Replace(hb, 1, 2)
	if hb.maxHP != 28 || hb.hp != 24 {
		t.Fatalf("HealthBoost upgrade = %v/%v, want 24/28", hb.hp, hb.maxHP)
	}

	ab := &fakeAbsorptionLiving{abs: 10}
	Absorption.Replace(ab, 1, 1)
	if ab.abs != 10 {
		t.Fatalf("Absorption refresh = %v, want 10", ab.abs)
	}
	Absorption.Replace(ab, 1, 3)
	if ab.abs != 12 {
		t.Fatalf("Absorption upgrade = %v, want 12", ab.abs)
	}
}
