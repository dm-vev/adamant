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

func TestShieldBlockingSourcesAndFacingAndMace(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		r := clienttest.New()
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: r})).(*Player)
		p.data.Rot = cube.Rotation{-90, 0} // facing +x
		p.SetHeldItems(item.NewStack(item.Shield{}, 1), item.Stack{})
		p.sneaking = true

		// Non-blockable sources must NOT be blocked.
		for name, src := range map[string]world.DamageSource{
			"fire":      block.FireDamageSource{},
			"lava":      block.LavaDamageSource{},
			"lightning": entity.LightningDamageSource{},
			"cactus":    block.DamageSource{Block: block.Cactus{}},
		} {
			p.SetBlockingDelay(0)
			p.immuneUntilTick = 0
			hpBefore := p.Health()
			dealt, hurt := p.Hurt(2, src)
			if !hurt || dealt <= 0 || p.Health() >= hpBefore {
				t.Errorf("%s was unexpectedly blocked by shield (dealt=%v, hurt=%v)", name, dealt, hurt)
			}
		}

		// Projectile from behind must NOT be blocked.
		behindCow := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{-2.5, tickBenchmarkGround, 0.5}}))
		p.SetBlockingDelay(0)
		p.immuneUntilTick = 0
		if _, hurt := p.Hurt(4, entity.ProjectileDamageSource{Projectile: behindCow, Owner: behindCow}); !hurt {
			t.Error("projectile from behind was unexpectedly blocked")
		}

		// Explosion from behind must NOT be blocked.
		p.SetBlockingDelay(0)
		p.immuneUntilTick = 0
		expBehind := world.NewEntityExplosionSource(behindCow, 4)
		if _, hurt := p.Hurt(4, entity.ExplosionDamageSource{Source: expBehind}); !hurt {
			t.Error("explosion from behind was unexpectedly blocked")
		}

		// Projectile from front MUST be blocked.
		frontCow := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{2.5, tickBenchmarkGround, 0.5}}))
		p.SetBlockingDelay(0)
		p.immuneUntilTick = 0
		if dealt, hurt := p.Hurt(4, entity.ProjectileDamageSource{Projectile: frontCow, Owner: frontCow}); hurt || dealt != 0 {
			t.Errorf("projectile from front should be blocked, got dealt=%v hurt=%v", dealt, hurt)
		}

		// MaceSmashDamageSource from front MUST be blocked AND knock back attacker.
		p.SetBlockingDelay(0)
		p.immuneUntilTick = 0
		frontCow.(entity.Living).SetVelocity(mgl64.Vec3{})
		maceSrc := entity.MaceSmashDamageSource{
			AttackDamageSource: entity.AttackDamageSource{Attacker: frontCow},
			ArmourMultiplier:   0.5,
		}
		if dealt, hurt := p.Hurt(6, maceSrc); hurt || dealt != 0 {
			t.Errorf("mace smash from front should be blocked, got dealt=%v hurt=%v", dealt, hurt)
		}
		if frontCow.(entity.Living).Velocity().Len() == 0 {
			t.Error("mace smash attacker was not knocked back by shield block")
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

func TestInsideOfWaterUsesEyeYAndLiquidDepth(t *testing.T) {
	w := world.Config{Synchronous: true}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, 64, 0.5}
		r := clienttest.New()
		r.SetHandlingInput(true)
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: r})).(*Player)
		// Eye height is ~1.62, so eyes are at y = 65.62 (in block y=65).
		// Feet in water (y=64), air at eyes (y=65) -> NOT underwater.
		tx.SetLiquid(cube.Pos{0, 64, 0}, block.Water{Still: true, Depth: 8})
		if p.insideOfWater() {
			t.Fatal("feet in water with eyes in air should not be insideOfWater")
		}
		// Flowing shallow water at eye block (depth 4 -> height 4/9 ≈ 0.444, surface 65.444 < eyes 65.62) -> NOT underwater.
		tx.SetLiquid(cube.Pos{0, 65, 0}, block.Water{Still: true, Depth: 4})
		if p.insideOfWater() {
			t.Fatal("eyes at 65.62 above depth-4 water surface 65.444 should not be insideOfWater")
		}
		// Source water at eye block (depth 8 -> height 8/9 ≈ 0.889, surface 65.889 > eyes 65.62) -> underwater.
		tx.SetLiquid(cube.Pos{0, 65, 0}, block.Water{Still: true, Depth: 8})
		if !p.insideOfWater() {
			t.Fatal("eyes at 65.62 below depth-8 water surface 65.889 should be insideOfWater")
		}
		// Falling water at eye block (height 8/9 ≈ 0.889 > 0.62) -> underwater.
		tx.SetLiquid(cube.Pos{0, 65, 0}, block.Water{Still: true, Depth: 1, Falling: true})
		if !p.insideOfWater() {
			t.Fatal("eyes at 65.62 below falling water surface should be insideOfWater")
		}
		// Water at depth 1 with another water block above (height 1.0) -> underwater.
		tx.SetLiquid(cube.Pos{0, 65, 0}, block.Water{Still: true, Depth: 1})
		tx.SetLiquid(cube.Pos{0, 66, 0}, block.Water{Still: true, Depth: 8})
		if !p.insideOfWater() {
			t.Fatal("eyes inside water block with water above should be insideOfWater")
		}
	})
}

func TestVoidThresholdTotemReturnAndMendNonPositive(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		minY := float64(tx.Range()[0])
		pos := mgl64.Vec3{0.5, minY - 10, 0.5}
		r := clienttest.New()
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: r})).(*Player)
		hp := p.Health()
		p.checkBelowWorld()
		if p.Health() != hp {
			t.Fatalf("player took void damage at minY-10 (%v < %v): health %v -> %v", pos[1], minY, hp, p.Health())
		}
		p.data.Pos[1] = minY - 65
		p.checkBelowWorld()
		if p.Health() >= hp {
			t.Fatalf("player did not take void damage at minY-65")
		}

		// Totem should return (totalDamage, true).
		p.immuneUntilTick = 0
		p.SetHeldItems(item.Stack{}, item.NewStack(item.Totem{}, 1))
		dealt, hurt := p.Hurt(30, entity.AttackDamageSource{})
		if !hurt || dealt != 30 {
			t.Fatalf("totem save returned (%v, %v), want (30, true)", dealt, hurt)
		}

		// mendItems must return early on xp <= 0 without altering item durability.
		damaged := item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1).
			WithEnchantments(item.NewEnchantment(enchantment.Mending, 1)).
			Damage(50)
		p.SetHeldItems(damaged, item.Stack{})
		if got := p.mendItems(0); got != 0 {
			t.Fatalf("mendItems(0) = %d, want 0", got)
		}
		if got := p.mendItems(-10); got != -10 {
			t.Fatalf("mendItems(-10) = %d, want -10", got)
		}
		if held, _ := p.HeldItems(); held.Durability() != damaged.Durability() {
			t.Fatalf("mendItems(<=0) modified durability: %d -> %d", damaged.Durability(), held.Durability())
		}
	})
}

func TestHurtImmunityUsesGameTicks(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival})).(*Player)
		startTick := tx.CurrentTick()
		if dealt, hurt := p.Hurt(5, entity.AttackDamageSource{}); !hurt || dealt != 5 {
			t.Fatalf("first hit = (%v, %v), want (5, true)", dealt, hurt)
		}
		if p.immuneUntilTick != startTick+10 {
			t.Fatalf("immuneUntilTick = %d, want %d", p.immuneUntilTick, startTick+10)
		}
		// Second weaker hit at the same tick is blocked by tick-based i-frames.
		if dealt, hurt := p.Hurt(5, entity.AttackDamageSource{}); hurt || dealt != 0 {
			t.Fatalf("second equal hit on same tick = (%v, %v), want (0, false)", dealt, hurt)
		}
	})
}
