package entity

import (
	"math"
	"testing"
	"time"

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

func TestFreezingRefreshTimerAndHealthBoostRefresh(t *testing.T) {
	t.Parallel()
	w := newFrostbiteTestWorld(t)

	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(cube.Pos{0, 63, 0}, block.Stone{}, nil)
		tx.SetBlock(cube.Pos{3, 63, 0}, block.Stone{}, nil)
		cow := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}})).(*Cow)
		cow.behaviour().ai.NoAI = true
		startHP := cow.Health()
		cow.AddEffect(effect.New(effect.Freezing, 1, 10*time.Second))
		for i := range 100 {
			cow.Tick(tx, int64(i+1))
		}
		// Refresh Freezing with a longer duration; the 140-tick buildup must NOT reset.
		cow.AddEffect(effect.New(effect.Freezing, 1, 20*time.Second))
		eff, ok := cow.Effects()[0], len(cow.Effects()) == 1
		if !ok || eff.Tick() != 100 {
			t.Fatalf("Freezing tick after refresh = %d (ok=%v), want 100", eff.Tick(), ok)
		}
		// Advance 41 more ticks so tick 140 fires and deals damage.
		for i := range 41 {
			cow.Tick(tx, int64(101+i))
		}
		if cow.Health() >= startHP {
			t.Fatalf("expected Freezing damage after refreshed timer reached 140 ticks (hp=%v/%v)", cow.Health(), startHP)
		}
		// FrozenTicks should be synced for the client overlay (< 140 after TickFreezing).
		if got := cow.FrozenTicks(); got == 0 || got >= 140 {
			t.Fatalf("FrozenTicks while Freezing active = %d, want in (0, 140)", got)
		}

		// HealthBoost refresh/upgrade must not clamp current HP down to base max HP.
		hbCow := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{3.5, 64, 0.5}})).(*Cow)
		baseMax := hbCow.MaxHealth()
		hbCow.AddEffect(effect.New(effect.HealthBoost, 1, 10*time.Second))
		hbCow.Heal(4, effect.InstantHealingSource{})
		boostedHP := hbCow.Health()
		if boostedHP != baseMax+4 {
			t.Fatalf("boosted HP = %v, want %v", boostedHP, baseMax+4)
		}
		hbCow.AddEffect(effect.New(effect.HealthBoost, 1, 20*time.Second))
		if hbCow.Health() != boostedHP || hbCow.MaxHealth() != baseMax+4 {
			t.Fatalf("after HealthBoost refresh = %v/%v, want %v/%v", hbCow.Health(), hbCow.MaxHealth(), boostedHP, baseMax+4)
		}
		hbCow.AddEffect(effect.New(effect.HealthBoost, 2, 20*time.Second))
		if hbCow.Health() != boostedHP || hbCow.MaxHealth() != baseMax+8 {
			t.Fatalf("after HealthBoost upgrade = %v/%v, want %v/%v", hbCow.Health(), hbCow.MaxHealth(), boostedHP, baseMax+8)
		}
	})
}

func TestFreezingImmunityAndPowderSnowNoDoubleDamage(t *testing.T) {
	t.Parallel()
	w := newFrostbiteTestWorld(t)

	<-w.Exec(func(tx *world.Tx) {
		for _, id := range []string{"minecraft:frostbite", "minecraft:stray", "minecraft:snow_golem", "minecraft:polar_bear", "minecraft:wither"} {
			h := spawnMob(id, world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}})
			if h == nil {
				t.Fatalf("spawnMob(%s) returned nil", id)
			}
			l := tx.AddEntity(h).(Living)
			l.AddEffect(effect.New(effect.Freezing, 1, 10*time.Second))
			if len(l.Effects()) != 0 {
				t.Fatalf("%s should be immune to effect.Freezing, got %v", id, l.Effects())
			}
		}

		// Direct Frostbite.AddEffect guard.
		fb := tx.AddEntity(NewFrostbite(world.EntitySpawnOpts{Position: mgl64.Vec3{2.5, 64, 0.5}})).(*Frostbite)
		fb.AddEffect(effect.New(effect.Freezing, 1, 10*time.Second))
		if len(fb.Effects()) != 0 {
			t.Fatalf("Frostbite.AddEffect accepted Freezing: %v", fb.Effects())
		}

		// Entity wearing leather helmet should be immune to effect.Freezing.
		zh, err := NewFromStructureNBT(map[string]any{
			"id":        "minecraft:zombie",
			"equipment": map[string]any{"head": map[string]any{"id": "minecraft:leather_helmet", "count": int32(1)}},
		}, world.EntitySpawnOpts{Position: mgl64.Vec3{4.5, 64, 0.5}, SpawnFinalized: true})
		if err != nil {
			t.Fatal(err)
		}
		zombie := tx.AddEntity(zh).(Living)
		zombie.AddEffect(effect.New(effect.Freezing, 1, 10*time.Second))
		if len(zombie.Effects()) != 0 {
			t.Fatalf("leather-armoured zombie should be immune to Freezing, got %v", zombie.Effects())
		}

		// Standing in powder snow should not trigger independent double-damage from effect.Freezing.
		tx.SetBlock(cube.Pos{10, 63, 0}, block.Stone{}, nil)
		tx.SetBlock(cube.Pos{10, 64, 0}, block.PowderSnow{}, nil)
		cow := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{10.5, 64, 0.5}})).(*Cow)
		cow.behaviour().ai.NoAI = true
		cow.AddEffect(effect.New(effect.Freezing, 1, 20*time.Second))
		startHP := cow.Health()
		for i := range 145 {
			cow.Tick(tx, int64(i+1))
		}
		if cow.Health() != startHP {
			t.Fatalf("effect.Freezing dealt damage while standing in powder snow: hp=%v/%v", cow.Health(), startHP)
		}
	})
}

func TestFrostbiteRangedGuardGoalAndRegistrations(t *testing.T) {
	t.Parallel()
	w := newFrostbiteTestWorld(t)

	<-w.Exec(func(tx *world.Tx) {
		fb := tx.AddEntity(NewFrostbite(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}})).(*Frostbite)
		target := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{10.5, 64, 0.5}})).(*Cow)
		mob := fb.state().ai.Mob(fb.Ent, fb)
		mob.SetTarget(target)

		// Empty-handed Frostbite must NOT do ranged attacks.
		if fb.state().shouldDoRangedAttack(mob) {
			t.Fatalf("empty-handed Frostbite should not do ranged attack")
		}
		// Non-ice_ball mainhand item must NOT do ranged attacks.
		fb.SetHeldItems(item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1), item.Stack{})
		if fb.state().shouldDoRangedAttack(mob) {
			t.Fatalf("sword-holding Frostbite should not do ranged attack")
		}
		// Holding ice_ball at valid range SHOULD do ranged attacks.
		fb.SetHeldItems(item.NewStack(item.IceBall{}, 1), item.Stack{})
		if !fb.state().shouldDoRangedAttack(mob) {
			t.Fatalf("ice_ball-holding Frostbite should do ranged attack at range 10")
		}

		// Nil target in CanContinueToUse must not panic.
		goal := &frostbiteRangedAttackGoal{state: fb.state(), attackRadius: frostbiteRangedMaxDist}
		fb.SetHeldItems(item.Stack{}, item.Stack{})
		if goal.CanContinueToUse(mob) {
			t.Fatalf("CanContinueToUse with nil target should return false")
		}

		// Registrations.
		if !monsterTypes["minecraft:frostbite"] || mobXPReward["minecraft:frostbite"] != 5 || !zombieClass["minecraft:frostbite"] {
			t.Fatalf("Frostbite missing from mob_loot maps")
		}
		if got := spawnEggBabyNBT(tx, fb, "minecraft:frostbite"); got == nil {
			t.Fatalf("spawnEggBabyNBT(minecraft:frostbite) returned nil")
		}
		if blockDangerous(block.PowderSnow{}, "minecraft:frostbite") {
			t.Fatalf("powder snow should not be dangerous to minecraft:frostbite")
		}
	})
}

func TestFrostbiteLootPickerNBTAttributesAndVillagerConversion(t *testing.T) {
	t.Parallel()
	w := newFrostbiteTestWorld(t)

	<-w.Exec(func(tx *world.Tx) {
		// lootPicker + drowning conversion check.
		var data world.EntityData
		frostbiteConfig{
			health:        15,
			healthSet:     true,
			baby:          true,
			canPickupLoot: true,
			attrs:         mobAttributes{"minecraft:max_health": {Base: 30}},
			head:          item.NewStack(item.Helmet{Tier: item.ArmourTierIron{}}, 1),
		}.Apply(&data)
		encoded := FrostbiteType.EncodeNBT(&data)
		for _, attr := range readNativeMobAttributes(encoded) {
			switch attr.Name {
			case "minecraft:health":
				if attr.Max != 30 {
					t.Fatalf("health attr Max = %v, want 30", attr.Max)
				}
			case "minecraft:movement":
				if attr.Max < attr.Current {
					t.Fatalf("movement attr Max (%v) < baby Current (%v)", attr.Max, attr.Current)
				}
			}
		}

		fbReal := tx.AddEntity(NewFrostbite(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}})).(*Frostbite)
		fbReal.state().setCanPickUpLoot(true)
		if !fbReal.state().canPickUpLoot() {
			t.Fatalf("lootPicker failed to persist canPickUpLoot")
		}
		fbReal.state().head = item.NewStack(item.Helmet{Tier: item.ArmourTierIron{}}, 1)
		if got := fbReal.experienceEquipment(); got != 1 {
			t.Fatalf("experienceEquipment = %d, want 1", got)
		}

		opts := world.EntitySpawnOpts{Position: fbReal.Position(), Rotation: fbReal.Rotation(), SpawnReason: "conversion", SpawnFinalized: true}
		converted := convertMob(tx, fbReal, opts.New(zombieType, hostileConfig{kind: zombieType.id}), conversion{keepEquipment: true, preserveCanPickUpLoot: true})
		z, ok := converted.(*Zombie)
		if !ok {
			t.Fatalf("expected converted *Zombie, got %T", converted)
		}
		if !z.Behaviour().(*hostileState).canPickUpLoot() {
			t.Fatalf("drowning conversion lost canPickUpLoot")
		}

		// Villager conversion on Hard difficulty.
		tx.World().SetDifficulty(world.DifficultyHard)
		fb2 := tx.AddEntity(NewFrostbite(world.EntitySpawnOpts{Position: mgl64.Vec3{5.5, 64, 0.5}})).(*Frostbite)
		villager := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{6.0, 64, 0.5}}.New(entityVillagerType, villagerBehaviourConfig{Profession: "minecraft:none", Type: "minecraft:plains", Level: 1, Finalized: true})).(*Villager)
		villager.Hurt(villager.MaxHealth(), AttackDamageSource{Attacker: fb2})
		fb2.state().convertVillager(tx, villager)
		foundZV := false
		for e := range tx.Entities() {
			if e.H().Type().EncodeEntity() == "minecraft:zombie_villager" {
				foundZV = true
				break
			}
		}
		if !foundZV {
			t.Fatalf("expected Frostbite to convert killed villager to zombie_villager on Hard")
		}
	})
}

func TestProjectileLiquidDragAndIceBallOwnerPersistence(t *testing.T) {
	t.Parallel()
	w := newFrostbiteTestWorld(t)

	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(cube.Pos{0, 70, 0}, block.Water{Still: true, Depth: 8}, nil)
		tx.SetBlock(cube.Pos{5, 70, 0}, block.Lava{Still: true, Depth: 8}, nil)

		waterBall := tx.AddEntity(NewIceBall(world.EntitySpawnOpts{
			Position: mgl64.Vec3{0.5, 70.5, 0.5},
			Velocity: mgl64.Vec3{1, 0, 0},
		}, nil)).(*Ent)
		waterBall.Tick(tx, 1)
		if !mgl64.FloatEqualThreshold(waterBall.Velocity()[0], 0.8, 1e-6) {
			t.Fatalf("water ice ball vel.X = %v, want 0.8", waterBall.Velocity()[0])
		}
		if !mgl64.FloatEqualThreshold(waterBall.Velocity()[1], -0.03, 1e-6) {
			t.Fatalf("water ice ball vel.Y = %v, want -0.03", waterBall.Velocity()[1])
		}

		lavaBall := tx.AddEntity(NewIceBall(world.EntitySpawnOpts{
			Position: mgl64.Vec3{5.5, 70.5, 0.5},
			Velocity: mgl64.Vec3{1, 0, 0},
		}, nil)).(*Ent)
		lavaBall.Tick(tx, 1)
		if !mgl64.FloatEqualThreshold(lavaBall.Velocity()[0], 0.5, 1e-6) {
			t.Fatalf("lava ice ball vel.X = %v, want 0.5", lavaBall.Velocity()[0])
		}

		// Owner NBT round-trip.
		owner := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{20.5, 64, 0.5}})).(*Cow)
		var src world.EntityData
		src.Data = ProjectileBehaviourConfig{Owner: owner.H(), Gravity: 0.03, Drag: 0.01}.New()
		encoded := IceBallType.EncodeNBT(&src)
		var dst world.EntityData
		IceBallType.DecodeNBT(encoded, &dst)
		pb := dst.Data.(*ProjectileBehaviour)
		resolved := pb.owner(tx)
		if resolved == nil || resolved.H() != owner.H() {
			t.Fatalf("restored IceBall owner = %v, want %v", resolved, owner)
		}
	})
}
