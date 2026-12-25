package entity

import (
	"math"
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func newFrostbiteTestWorld(t *testing.T) *world.World {
	t.Helper()
	w := world.Config{Synchronous: true, Entities: DefaultRegistry, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	return w
}

func TestFrostbiteAndIceBallRegistration(t *testing.T) {
	t.Parallel()

	fbType, ok := DefaultRegistry.Lookup("minecraft:frostbite")
	if !ok || fbType != FrostbiteType {
		t.Fatalf("Lookup(minecraft:frostbite) = (%v, %v), want (FrostbiteType, true)", fbType, ok)
	}
	if got := FrostbiteType.EncodeEntity(); got != "minecraft:frostbite" {
		t.Fatalf("FrostbiteType.EncodeEntity() = %q, want %q", got, "minecraft:frostbite")
	}

	ibType, ok := DefaultRegistry.Lookup("minecraft:ice_ball")
	if !ok || ibType != IceBallType {
		t.Fatalf("Lookup(minecraft:ice_ball) = (%v, %v), want (IceBallType, true)", ibType, ok)
	}
	if got := IceBallType.EncodeEntity(); got != "minecraft:ice_ball" {
		t.Fatalf("IceBallType.EncodeEntity() = %q, want %q", got, "minecraft:ice_ball")
	}

	h := spawnMob("minecraft:frostbite", world.EntitySpawnOpts{Position: mgl64.Vec3{0, 64, 0}})
	if h == nil {
		t.Fatalf("spawnMob(minecraft:frostbite) returned nil")
	}
	if got := h.Type().EncodeEntity(); got != "minecraft:frostbite" {
		t.Fatalf("spawnMob(minecraft:frostbite) produced %q", got)
	}
}

func TestFrostbiteDefaultsAndBBox(t *testing.T) {
	t.Parallel()
	w := newFrostbiteTestWorld(t)

	<-w.Exec(func(tx *world.Tx) {
		e := tx.AddEntity(NewFrostbite(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}}))
		f, ok := e.(*Frostbite)
		if !ok {
			t.Fatalf("expected *Frostbite, got %T", e)
		}
		if f.Health() != 24 || f.MaxHealth() != 24 {
			t.Fatalf("health = %v/%v, want 24/24", f.Health(), f.MaxHealth())
		}
		if !mgl64.FloatEqualThreshold(f.Speed(), float64(float32(0.21)), 1e-6) {
			t.Fatalf("speed = %v, want %v", f.Speed(), float32(0.21))
		}
		wantBox := cube.Box(-0.3, 0, -0.3, 0.3, 1.95, 0.3)
		if got := FrostbiteType.BBox(f); got != wantBox {
			t.Fatalf("adult bbox = %v, want %v", got, wantBox)
		}
		if f.canFreeze() {
			t.Fatalf("frostbite must be immune to freezing")
		}
		f.AddEffect(effect.New(effect.Poison, 1, 100))
		if len(f.Effects()) != 0 {
			t.Fatalf("undead frostbite should ignore Poison, got %v", f.Effects())
		}

		// Baby bbox check.
		var babyData world.EntityData
		frostbiteConfig{baby: true}.Apply(&babyData)
		baby := FrostbiteType.Open(tx, nil, &babyData).(*Frostbite)
		wantBabyBox := cube.Box(-0.245, 0, -0.245, 0.245, 0.98, 0.245)
		if got := FrostbiteType.BBox(baby); got != wantBabyBox {
			t.Fatalf("baby bbox = %v, want %v", got, wantBabyBox)
		}
	})
}

func TestFrostbiteNBTRoundTrip(t *testing.T) {
	t.Parallel()

	var src world.EntityData
	frostbiteConfig{
		health:                17,
		healthSet:             true,
		speed:                 0.25,
		speedSet:              true,
		baby:                  true,
		canBreakDoors:         true,
		canPickupLoot:         true,
		inWaterTime:           321,
		drownedConversionTime: 120,
		drownedConverting:     true,
		head:                  item.NewStack(item.Helmet{Tier: item.ArmourTierIron{}}, 1),
	}.Apply(&src)

	encoded := FrostbiteType.EncodeNBT(&src)
	if !nbtconv.Bool(encoded, "IsBaby") || !nbtconv.Bool(encoded, "CanBreakDoors") || !nbtconv.Bool(encoded, "CanPickUpLoot") {
		t.Fatalf("encoded flags missing: %v", encoded)
	}

	var restored world.EntityData
	FrostbiteType.DecodeNBT(encoded, &restored)
	b := restored.Data.(*frostbiteState)

	if b.health.Health() != 17 {
		t.Fatalf("restored health = %v, want 17", b.health.Health())
	}
	if !mgl64.FloatEqualThreshold(b.speed, 0.25, 1e-6) {
		t.Fatalf("restored speed = %v, want 0.25", b.speed)
	}
	if !b.baby || !b.canBreakDoors || !b.canPickupLoot {
		t.Fatalf("restored flags = (baby=%v, doors=%v, pickup=%v), want all true", b.baby, b.canBreakDoors, b.canPickupLoot)
	}
	if b.inWaterTime != 321 || !b.drownedConverting || b.drownedConversionTime != 120 {
		t.Fatalf("restored drowning state = (inWater=%d, converting=%v, time=%d), want (321, true, 120)",
			b.inWaterTime, b.drownedConverting, b.drownedConversionTime)
	}
	if b.head.Empty() {
		t.Fatalf("restored helmet should not be empty")
	}
}

func TestFrostbiteMeleeAndDeath(t *testing.T) {
	t.Parallel()
	w := newFrostbiteTestWorld(t)

	<-w.Exec(func(tx *world.Tx) {
		fb := tx.AddEntity(NewFrostbite(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}})).(*Frostbite)
		victim := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{1.0, 64, 0.5}})).(*Cow)
		startHP := victim.Health()

		mob := fb.state().ai.Mob(fb.Ent, fb)
		if !fb.state().doHurtTarget(mob, victim) {
			t.Fatalf("expected Frostbite melee hit to succeed")
		}
		if victim.Health() >= startHP {
			t.Fatalf("expected victim health to drop below %v, got %v", startHP, victim.Health())
		}
		var hasFreezing bool
		for _, eff := range victim.Effects() {
			if eff.Type() == effect.Freezing {
				hasFreezing = true
				break
			}
		}
		if !hasFreezing {
			t.Fatalf("expected victim to receive effect.Freezing on Frostbite melee hit (effects=%v)", victim.Effects())
		}

		// Killing Frostbite should not panic even without minecraft:entities/frostbite loot table.
		fb.Hurt(100, AttackDamageSource{})
		if !fb.Dead() {
			t.Fatalf("expected Frostbite to be dead after lethal damage")
		}
	})
}

func TestIceBallSpawnTickAndCollisions(t *testing.T) {
	t.Parallel()
	w := newFrostbiteTestWorld(t)

	<-w.Exec(func(tx *world.Tx) {
		wantBox := cube.Box(-0.125, 0, -0.125, 0.125, 0.25, 0.125)
		if got := IceBallType.BBox(nil); got != wantBox {
			t.Fatalf("ice ball bbox = %v, want %v", got, wantBox)
		}

		// Verify NBT decode initializes projectile behaviour.
		var data world.EntityData
		IceBallType.DecodeNBT(map[string]any{}, &data)
		if _, ok := data.Data.(*ProjectileBehaviour); !ok {
			t.Fatalf("DecodeNBT produced %T, want *ProjectileBehaviour", data.Data)
		}

		// Verify ticking applies drag and gravity in open air.
		ib := tx.AddEntity(NewIceBall(world.EntitySpawnOpts{
			Position: mgl64.Vec3{0.5, 80, 0.5},
			Velocity: mgl64.Vec3{1, 0, 0},
		}, nil)).(*Ent)
		ib.Tick(tx, 1)
		if ib.Position()[0] <= 0.5 {
			t.Fatalf("expected ice ball to move forward, pos = %v", ib.Position())
		}
		if ib.Velocity()[1] >= 0 {
			t.Fatalf("expected gravity to reduce Y velocity, vel = %v", ib.Velocity())
		}

		// Verify entity collision deals ceil(speed * 1.3) damage and marks projectile to close.
		victim := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{10.5, 64, 0.5}})).(*Cow)
		startHP := victim.Health()
		shotVel := mgl64.Vec3{2, 0, 0}
		shot := tx.AddEntity(NewIceBall(world.EntitySpawnOpts{
			Position: mgl64.Vec3{9.2, 64.5, 0.5},
			Velocity: shotVel,
		}, nil)).(*Ent)
		shot.Tick(tx, 2)
		if victim.Health() >= startHP {
			t.Fatalf("expected ice ball to damage victim (start=%v, got=%v)", startHP, victim.Health())
		}
		// After drag (0.99) and gravity (-0.03), speed is ~sqrt((1.98)^2 + (-0.03)^2) ~= 1.9802 -> ceil(1.9802 * 1.3) = 3.
		expectedVel := mgl64.Vec3{shotVel[0] * 0.99, shotVel[1]*0.99 - 0.03, shotVel[2] * 0.99}
		wantDmg := math.Ceil(expectedVel.Len() * 1.3)
		if gotDmg := startHP - victim.Health(); !mgl64.FloatEqualThreshold(gotDmg, wantDmg, 1e-6) {
			t.Fatalf("ice ball damage = %v, want %v", gotDmg, wantDmg)
		}
		if !shot.Behaviour().(*ProjectileBehaviour).close {
			t.Fatalf("expected ice ball to close after hitting entity")
		}

		// Verify block collision closes the ice ball.
		tx.SetBlock(cube.Pos{20, 64, 0}, block.Stone{}, nil)
		bshot := tx.AddEntity(NewIceBall(world.EntitySpawnOpts{
			Position: mgl64.Vec3{19.5, 64.5, 0.5},
			Velocity: mgl64.Vec3{2, 0, 0},
		}, nil)).(*Ent)
		bshot.Tick(tx, 3)
		if !bshot.Behaviour().(*ProjectileBehaviour).close {
			t.Fatalf("expected ice ball to close after hitting block")
		}
	})
}
