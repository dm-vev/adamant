package player

import (
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client/clienttest"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestJavaShieldBlockingMainAndOffHand(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		p.data.Rot = cube.Rotation{-90, 0} // facing +x
		attacker := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{2.5, tickBenchmarkGround, 0.5}}))

		// Main-hand shield active via UseItem (Java style, not sneaking).
		p.SetHeldItems(item.NewStack(item.Shield{}, 1), item.Stack{})
		p.UseItem()
		if holding, using := p.Blocking(); !holding || !using {
			t.Fatalf("main-hand UseItem shield Blocking() = (%v, %v), want (true, true)", holding, using)
		}
		if dealt, hurt := p.Hurt(4, entity.AttackDamageSource{Attacker: attacker}); hurt || dealt != 0 {
			t.Fatalf("main-hand UseItem shield did not block: dealt=%v hurt=%v", dealt, hurt)
		}
		p.ReleaseItem()

		// Off-hand shield active via UseItem with empty main hand.
		p.SetBlockingDelay(0)
		p.SetHeldItems(item.Stack{}, item.NewStack(item.Shield{}, 1))
		p.UseItem()
		if holding, using := p.Blocking(); !holding || !using {
			t.Fatalf("off-hand UseItem shield Blocking() = (%v, %v), want (true, true)", holding, using)
		}
		p.Tick(tx, tx.CurrentTick()+1)
		if holding, using := p.Blocking(); !holding || !using {
			t.Fatalf("off-hand UseItem shield cancelled after tick: (%v, %v)", holding, using)
		}
		if dealt, hurt := p.Hurt(4, entity.AttackDamageSource{Attacker: attacker}); hurt || dealt != 0 {
			t.Fatalf("off-hand UseItem shield did not block: dealt=%v hurt=%v", dealt, hurt)
		}
		p.ReleaseItem()

		// Off-hand shield with player using a bow in main hand must NOT block.
		p.SetBlockingDelay(0)
		p.SetHeldItems(item.NewStack(item.Bow{}, 1), item.NewStack(item.Shield{}, 1))
		_ = p.Inventory().SetItem(1, item.NewStack(item.Arrow{}, 1))
		p.sneaking = true
		p.UseItem()
		if holding, using := p.Blocking(); !holding || using {
			t.Fatalf("using bow with off-hand shield Blocking() = (%v, %v), want (true, false)", holding, using)
		}
	})
}

func TestShieldPitchAndPreArmourDurabilityAndCombatMemoryExpiry(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		p.data.Rot = cube.Rotation{-90, 89} // facing +x, looking nearly straight down
		p.Armour().SetHelmet(item.NewStack(item.Helmet{Tier: item.ArmourTierDiamond{}}, 1))
		p.Armour().SetChestplate(item.NewStack(item.Chestplate{Tier: item.ArmourTierDiamond{}}, 1))
		p.Armour().SetLeggings(item.NewStack(item.Leggings{Tier: item.ArmourTierDiamond{}}, 1))
		p.Armour().SetBoots(item.NewStack(item.Boots{Tier: item.ArmourTierDiamond{}}, 1))
		shield := item.NewStack(item.Shield{}, 1)
		p.SetHeldItems(shield, item.Stack{})
		p.sneaking = true

		front := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{2.5, tickBenchmarkGround, 0.5}}))
		if dealt, hurt := p.Hurt(10, entity.AttackDamageSource{Attacker: front}); hurt || dealt != 0 {
			t.Fatalf("steep pitch shield block failed: dealt=%v hurt=%v", dealt, hurt)
		}
		heldAfter, _ := p.HeldItems()
		if lost := shield.Durability() - heldAfter.Durability(); lost != 10 {
			t.Fatalf("shield durability loss with diamond armour = %d, want 10 (pre-armour raw damage)", lost)
		}

		// Combat memory expires and clears handle references.
		p.lastHurtBy, p.lastHurtByTick = front.H(), 0
		p.lastDamageSource, p.lastDamageTick = entity.AttackDamageSource{Attacker: front}, 0
		p.expireCombatMemory(101)
		if p.lastHurtBy != nil || p.lastDamageSource != nil {
			t.Fatalf("expired combat memory not cleared: lastHurtBy=%v lastDamageSource=%v", p.lastHurtBy, p.lastDamageSource)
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

func TestShieldStaysRaisedAfterDamageAndSwordOffHand(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		p.data.Rot = cube.Rotation{-90, 0} // facing +x
		attacker := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{2.5, tickBenchmarkGround, 0.5}}))

		// Off-hand shield with sword in main hand.
		sword := item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1)
		shield := item.NewStack(item.Shield{}, 1)
		p.SetHeldItems(sword, shield)
		p.UseItem()
		if holding, using := p.Blocking(); !holding || !using {
			t.Fatalf("off-hand shield with sword Blocking() = (%v, %v), want (true, true)", holding, using)
		}
		// Repeated UseItem keeps off-hand shield raised.
		p.UseItem()
		if !p.usingItem || !p.usingOffHand {
			t.Fatalf("repeated UseItem dropped off-hand shield: usingItem=%v usingOffHand=%v", p.usingItem, p.usingOffHand)
		}
		// Hit >= 3 damage updates usingStack and keeps shield raised on next tick.
		if dealt, hurt := p.Hurt(4, entity.AttackDamageSource{Attacker: attacker}); hurt || dealt != 0 {
			t.Fatalf("off-hand shield did not block: dealt=%v hurt=%v", dealt, hurt)
		}
		p.SetBlockingDelay(0)
		p.Tick(tx, tx.CurrentTick()+1)
		if holding, using := p.Blocking(); !holding || !using {
			t.Fatalf("shield dropped after taking durability damage: (%v, %v)", holding, using)
		}
		// Breaking shield cancels item use.
		_, off := p.HeldItems()
		almostBroken := off.Damage(off.Durability() - 1)
		p.SetHeldItems(sword, almostBroken)
		p.usingStack = almostBroken
		p.Hurt(5, entity.AttackDamageSource{Attacker: attacker})
		if p.usingItem {
			t.Fatal("expected broken shield to cancel item use")
		}
	})
}

func TestSwingArmDoesNotOverwriteLongerBlockingDelay(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		p.SetBlockingDelay(5 * time.Second)
		p.SwingArm()
		if got := p.BlockingDelay(); got < 4*time.Second {
			t.Fatalf("SwingArm overwrote axe shield disable delay: got %v, want 5s", got)
		}
		// Shorter delay is still raised to SwingArm's 300ms.
		p.SetBlockingDelay(0)
		p.SwingArm()
		if got := p.BlockingDelay(); got != 300*time.Millisecond {
			t.Fatalf("SwingArm blocking delay = %v, want 300ms", got)
		}
	})
}

func TestUnloadedBowAllowsOffHandShield(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		p.SetHeldItems(item.NewStack(item.Bow{}, 1), item.NewStack(item.Shield{}, 1))
		p.UseItem()
		if holding, using := p.Blocking(); !holding || !using {
			t.Fatalf("unloaded bow blocked off-hand shield use: Blocking()=(%v, %v)", holding, using)
		}
	})
}
