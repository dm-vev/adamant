package player

import (
	"math"
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client/clienttest"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/player/anticheat"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestWeaponAttackSpeeds(t *testing.T) {
	cases := []struct {
		name string
		item item.Stack
		want float64
	}{
		{"fist", item.Stack{}, 4.0},
		{"apple", item.NewStack(item.Apple{}, 1), 4.0},
		{"iron sword", item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1), 1.6},
		{"trident", item.NewStack(item.Trident{}, 1), 1.1},
		{"mace", item.NewStack(item.Mace{}, 1), 0.6},
		{"pickaxe", item.NewStack(item.Pickaxe{Tier: item.ToolTierDiamond}, 1), 1.2},
		{"shovel", item.NewStack(item.Shovel{Tier: item.ToolTierIron}, 1), 1.0},
		{"wood axe", item.NewStack(item.Axe{Tier: item.ToolTierWood}, 1), 0.8},
		{"stone axe", item.NewStack(item.Axe{Tier: item.ToolTierStone}, 1), 0.8},
		{"iron axe", item.NewStack(item.Axe{Tier: item.ToolTierIron}, 1), 0.9},
		{"diamond axe", item.NewStack(item.Axe{Tier: item.ToolTierDiamond}, 1), 1.0},
		{"netherite axe", item.NewStack(item.Axe{Tier: item.ToolTierNetherite}, 1), 1.0},
		{"wood hoe", item.NewStack(item.Hoe{Tier: item.ToolTierWood}, 1), 1.0},
		{"gold hoe", item.NewStack(item.Hoe{Tier: item.ToolTierGold}, 1), 1.0},
		{"stone hoe", item.NewStack(item.Hoe{Tier: item.ToolTierStone}, 1), 2.0},
		{"iron hoe", item.NewStack(item.Hoe{Tier: item.ToolTierIron}, 1), 3.0},
		{"diamond hoe", item.NewStack(item.Hoe{Tier: item.ToolTierDiamond}, 1), 4.0},
		{"netherite hoe", item.NewStack(item.Hoe{Tier: item.ToolTierNetherite}, 1), 4.0},
	}
	for _, c := range cases {
		if got := weaponAttackSpeed(c.item); got != c.want {
			t.Errorf("weaponAttackSpeed(%s) = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestAttackStrengthScalingAndStrengthWeaknessFlat(t *testing.T) {
	sword := item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1).WithEnchantments(item.NewEnchantment(enchantment.Sharpness, 3))
	// Half charge: 6 ticks on sword (delay 12.5) -> strength = 6.5/12.5 = 0.52.
	var halfDealt, fullDealt float64
	withAttacker(t, anticheat.Default(), 2.5, func(tx *world.Tx, p *Player, cow world.Entity, _ *violationRecorder) {
		p.SetHeldItems(sword, item.Stack{})
		for range 6 {
			p.tickAttackStrength()
		}
		p.onGround = true
		p.AttackEntity(cow)
		halfDealt = 10 - cow.(entity.Living).Health()
	})
	withAttacker(t, anticheat.Default(), 2.5, func(tx *world.Tx, p *Player, cow world.Entity, _ *violationRecorder) {
		p.SetHeldItems(sword, item.Stack{})
		for range 13 {
			p.tickAttackStrength()
		}
		p.onGround = true
		p.AttackEntity(cow)
		fullDealt = 10 - cow.(entity.Living).Health()
	})
	s := 5.5 / 12.5
	wantHalf := sword.AttackDamage()*(0.2+s*s*0.8) + enchantment.Sharpness.Addend(3)*s
	if math.Abs(halfDealt-wantHalf) > 1e-6 {
		t.Fatalf("half-charged sword dealt %.6f, want %.6f (full was %.6f)", halfDealt, wantHalf, fullDealt)
	}

	// Strength II (+6) and Weakness II (-8) on iron sword (7 dmg) -> max(0, 7+6-8) = 5.
	withAttacker(t, anticheat.Default(), 2.5, func(tx *world.Tx, p *Player, cow world.Entity, _ *violationRecorder) {
		plain := item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1)
		p.SetHeldItems(plain, item.Stack{})
		p.AddEffect(effect.New(effect.Strength, 2, time.Minute))
		p.AddEffect(effect.New(effect.Weakness, 2, time.Minute))
		for range 13 {
			p.tickAttackStrength()
		}
		p.onGround = true
		p.AttackEntity(cow)
		got := 10 - cow.(entity.Living).Health()
		if math.Abs(got-5.0) > 1e-6 {
			t.Fatalf("Strength II + Weakness II iron sword dealt %.6f, want 5.0", got)
		}
	})

	// Weakness I (-4) with fist (1 dmg) clamps to 0.
	withAttacker(t, anticheat.Default(), 2.5, func(tx *world.Tx, p *Player, cow world.Entity, _ *violationRecorder) {
		p.SetHeldItems(item.Stack{}, item.Stack{})
		p.AddEffect(effect.New(effect.Weakness, 1, time.Minute))
		for range 10 {
			p.tickAttackStrength()
		}
		p.onGround = true
		p.AttackEntity(cow)
		got := 10 - cow.(entity.Living).Health()
		if got != 0 {
			t.Fatalf("Weakness I fist dealt %.6f, want 0", got)
		}
	})
}

func TestCanCriticalAttackGates(t *testing.T) {
	w := world.Config{Synchronous: true}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, 64, 0.5}
		r := clienttest.New()
		r.SetHandlingInput(true)
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: r})).(*Player)
		p.fallDistance = 1.5
		p.onGround = false
		if !p.canCriticalAttack(0.95) {
			t.Fatal("expected crit when falling off ground with strength > 0.9")
		}
		if p.canCriticalAttack(0.9) {
			t.Fatal("expected no crit when strength <= 0.9")
		}
		p.onGround = true
		if p.canCriticalAttack(1.0) {
			t.Fatal("expected no crit on ground")
		}
		p.onGround = false
		tx.SetBlock(cube.Pos{0, 64, 0}, block.Ladder{Facing: cube.North}, nil)
		if p.canCriticalAttack(1.0) {
			t.Fatal("expected no crit on climbable")
		}
		tx.SetBlock(cube.Pos{0, 64, 0}, block.Air{}, nil)
		tx.SetLiquid(cube.Pos{0, 64, 0}, block.Water{Still: true, Depth: 8})
		if p.canCriticalAttack(1.0) {
			t.Fatal("expected no crit in water")
		}
	})
}

func TestCritDoesNotMultiplyEnchantments(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival})).(*Player)
		cow := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{2.5, tickBenchmarkGround, 0.5}})).(entity.Living)
		sword := item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1).WithEnchantments(item.NewEnchantment(enchantment.Sharpness, 5))
		dmg, _ := p.attackDamage(sword, cow, maceSmash{}, true, 1.0)
		want := sword.AttackDamage()*1.5 + enchantment.Sharpness.Addend(5)
		if math.Abs(dmg-want) > 1e-6 {
			t.Fatalf("crit Sharpness V sword dmg = %.6f, want %.6f (base*1.5 + enchant)", dmg, want)
		}
	})
}

func TestKnockbackHeightSprintBonusAndItemHurtEnemyOnImmune(t *testing.T) {
	// Knockback enchantment must not raise vertical height, and sprint hit adds +0.5 force, slows attacker, stops sprint.
	w, _ := clientTestWorld(t)
	r := clienttest.New()
	withCheckedPlayer(t, w, r, anticheat.Default(), mgl64.Vec3{0.5, 100, 0.5}, func(tx *world.Tx, p *Player) {
		cow := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{2.5, 100, 0.5}}))
		p.data.Rot = cube.Rotation{-90, 0}
		r.SetHandlingInput(true)
		kbSword := item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1).WithEnchantments(item.NewEnchantment(enchantment.Knockback, 2))
		p.SetHeldItems(kbSword, item.Stack{})
		for range 13 {
			p.tickAttackStrength()
		}
		p.onGround = true
		p.StartSprinting()
		p.data.Vel = mgl64.Vec3{1, 0, 0}
		r.Reset()
		p.AttackEntity(cow)
		v := cow.(entity.Living).Velocity()
		// Height must not receive the horizontal Knockback II bonus (1.0).
		if v[1] > 0.3608+1e-4 {
			t.Fatalf("knockback vertical velocity = %.4f, want <= 0.3608 (no KB bonus added to height)", v[1])
		}
		if p.Sprinting() {
			t.Fatal("attacker should stop sprinting after sprint-hit")
		}
		sawSlowdown := false
		for _, c := range r.Calls() {
			if c.Method == "ViewEntityVelocity" {
				if vel, ok := c.Args[1].(mgl64.Vec3); ok && math.Abs(vel[0]-0.6) <= 1e-6 {
					sawSlowdown = true
				}
			}
		}
		if !sawSlowdown {
			t.Fatalf("expected attacker horizontal velocity slowdown to 0.6, calls=%+v", r.Calls())
		}
		// Horizontal knockback force should be base 0.45 + KB2 (1.0) + sprint (0.5) = 1.95.
		if math.Abs(v[0]-1.95) > 1e-4 {
			t.Fatalf("knockback horizontal velocity = %.4f, want 1.95", v[0])
		}

		// Attack again immediately with weaker hit (cow is immune) -> durability must NOT drop.
		heldBefore, _ := p.HeldItems()
		durBefore := heldBefore.Durability()
		p.AttackEntity(cow)
		heldAfter, _ := p.HeldItems()
		if heldAfter.Durability() != durBefore {
			t.Fatalf("weapon durability dropped on non-vulnerable hit: %d -> %d", durBefore, heldAfter.Durability())
		}
	})

	// Also assert exact vertical knockback height against a Player target (always receives height).
	withAttacker(t, anticheat.Default(), 2.5, func(tx *world.Tx, p *Player, _ world.Entity, _ *violationRecorder) {
		r2 := clienttest.New()
		r2.SetHandlingInput(true)
		targetPos := mgl64.Vec3{2.5, 100, 0.5}
		victim := tx.AddEntity(world.EntitySpawnOpts{Position: targetPos}.New(Type, Config{Position: targetPos, GameMode: world.GameModeSurvival, Client: r2})).(*Player)
		kbSword := item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1).WithEnchantments(item.NewEnchantment(enchantment.Knockback, 2))
		p.SetHeldItems(kbSword, item.Stack{})
		for range 13 {
			p.tickAttackStrength()
		}
		p.onGround = true
		r2.Reset()
		p.AttackEntity(victim)
		sawHeight := false
		for _, c := range r2.Calls() {
			if c.Method == "ViewEntityVelocity" {
				if vel, ok := c.Args[1].(mgl64.Vec3); ok && math.Abs(vel[1]-0.3608) <= 1e-4 {
					sawHeight = true
				}
			}
		}
		if !sawHeight {
			t.Fatalf("expected KB2 vertical velocity 0.3608 on player target, calls=%+v", r2.Calls())
		}
	})
}

func TestThornsIncludesSpearMaceWindCharge(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival})).(*Player)
		p.Armour().SetChestplate(item.NewStack(item.Chestplate{Tier: item.ArmourTierIron{}}, 1).WithEnchantments(item.NewEnchantment(enchantment.Thorns, 30)))

		cases := []struct {
			name string
			src  func(world.Entity) world.DamageSource
		}{
			{"spear", func(a world.Entity) world.DamageSource {
				return entity.SpearDamageSource{AttackDamageSource: entity.AttackDamageSource{Attacker: a}}
			}},
			{"mace", func(a world.Entity) world.DamageSource {
				return entity.MaceSmashDamageSource{AttackDamageSource: entity.AttackDamageSource{Attacker: a}, ArmourMultiplier: 0.5}
			}},
			{"wind charge", func(a world.Entity) world.DamageSource {
				return entity.WindChargeDamageSource{Owner: a}
			}},
		}
		for _, tc := range cases {
			attacker := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{2.5, tickBenchmarkGround, 0.5}})).(entity.Living)
			before := attacker.Health()
			p.hurtArmor(2, tc.src(attacker))
			if attacker.Health() >= before {
				t.Errorf("Thorns did not damage %s attacker (hp %v -> %v)", tc.name, before, attacker.Health())
			}
		}
	})
}
