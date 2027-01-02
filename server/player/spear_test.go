package player

import (
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client/clienttest"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

func TestPiercingWeaponDoesNotAbortOnCloseEntity(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival})).(*Player)
		p.data.Rot = cube.Rotation{-90, 18} // aim downward through both cows' hitboxes
		p.SetHeldItems(item.NewStack(item.Spear{Tier: item.ToolTierIron}, 1), item.Stack{})
		closeCow := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{1.5, tickBenchmarkGround, 0.5}})).(entity.Living)
		farCow := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{3.5, tickBenchmarkGround, 0.5}})).(entity.Living)
		closeHP, farHP := closeCow.Health(), farCow.Health()
		p.attackPiercingWeapon(item.Spear{Tier: item.ToolTierIron}.PiercingWeaponInfo())
		if closeCow.Health() != closeHP {
			t.Fatalf("close cow (<1.875) should be skipped, hp %v -> %v", closeHP, closeCow.Health())
		}
		if farCow.Health() >= farHP {
			t.Fatalf("far cow behind close cow was not pierced: hp %v -> %v", farHP, farCow.Health())
		}
	})
}

func TestPiercingWeaponHitsCowAtTwoBlocks(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival})).(*Player)
		p.data.Rot = cube.Rotation{-90, 0} // facing +x
		p.SetHeldItems(item.NewStack(item.Spear{Tier: item.ToolTierIron}, 1), item.Stack{})
		cow := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{2.5, tickBenchmarkGround + 0.5, 0.5}})).(entity.Living)
		startHP := cow.Health()
		p.attackPiercingWeapon(item.Spear{Tier: item.ToolTierIron}.PiercingWeaponInfo())
		if cow.Health() >= startHP {
			t.Fatalf("piercing weapon failed to hit cow at 2.0 blocks: hp %v -> %v", startHP, cow.Health())
		}
	})
}

func TestAttackPiercingWeaponClampsBeforeSharpness(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival})).(*Player)
		p.data.Rot = cube.Rotation{-90, 0} // facing +x
		// Place a cow within piercing reach (> 1.875 blocks away) at eye level (cow height is 1.4).
		cow := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{3.5, tickBenchmarkGround + 0.5, 0.5}})).(*entity.Cow)
		startHP := cow.Health()
		// Wooden spear (low base damage) + Sharpness V + Weakness II (would be negative without clamping before Sharpness).
		spear := item.NewStack(item.Spear{Tier: item.ToolTierWood}, 1).WithEnchantments(item.NewEnchantment(enchantment.Sharpness, 5))
		p.SetHeldItems(spear, item.Stack{})
		p.AddEffect(effect.New(effect.Weakness, 2, 1000))
		p.attackPiercingWeapon(item.PiercingWeaponInfo{DealsKnockback: false, Dismount: false})
		dealt := startHP - cow.Health()
		want := enchantment.Sharpness.Addend(5)
		if dealt < want-1e-4 {
			t.Fatalf("piercing weapon damage with Weakness+Sharpness V = %v, want at least %v (clamped before Sharpness)", dealt, want)
		}
	})
}

func TestPunchAirWithSpearStabsAndResetsStrength(t *testing.T) {
	w, viewer := clientTestWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, 100, 0.5}
		r := clienttest.New()
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: r})).(*Player)
		p.data.Rot = cube.Rotation{-90, 0} // facing +x
		p.SetHeldItems(item.NewStack(item.Spear{Tier: item.ToolTierIron}, 1), item.Stack{})
		cow := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{3.5, 100.5, 0.5}})).(entity.Living)
		startHP := cow.Health()
		p.attackStrengthTicks = 10

		viewer.Reset()
		r.Reset()
		p.PunchAir()

		if cow.Health() >= startHP {
			t.Fatalf("PunchAir with spear did not damage target: hp %v -> %v", startHP, cow.Health())
		}
		if cow.Velocity().Len() == 0 {
			t.Fatal("PunchAir with spear did not apply knockback to target")
		}
		if p.attackStrengthTicks != 0 {
			t.Fatalf("PunchAir with spear did not reset attackStrengthTicks: got %d, want 0", p.attackStrengthTicks)
		}
		sawAttackSound, sawSpearAttack, sawSpearHit := false, false, false
		for _, c := range viewer.CallsTo("ViewSound") {
			switch s := c.Args[1].(type) {
			case sound.Attack:
				sawAttackSound = true
			case sound.Custom:
				if s.Name == "item.spear.attack" {
					sawSpearAttack = true
				}
				if s.Name == "item.spear.hit" {
					sawSpearHit = true
				}
			}
		}
		if sawAttackSound {
			t.Fatal("PunchAir with spear fell through to generic sound.Attack")
		}
		if !sawSpearAttack || !sawSpearHit {
			t.Fatalf("expected spear attack and hit sounds broadcast, got attack=%v hit=%v", sawSpearAttack, sawSpearHit)
		}

		// Spectator mode must not stab entities.
		p.SetGameMode(world.GameModeSpectator)
		hpAfterHit := cow.Health()
		p.PunchAir()
		if cow.Health() != hpAfterHit {
			t.Fatalf("Spectator PunchAir with spear damaged target: hp %v -> %v", hpAfterHit, cow.Health())
		}
	})
}

func TestKineticSpearHitBroadcastsSoundToWorld(t *testing.T) {
	w, viewer := clientTestWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, 100, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		p.data.Rot = cube.Rotation{-90, 0} // facing +x
		p.data.Vel = mgl64.Vec3{1.0, 0, 0} // fast charge
		spear := item.NewStack(item.Spear{Tier: item.ToolTierIron}, 1)
		p.SetHeldItems(spear, item.Stack{})
		tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{3.5, 100.5, 0.5}}))

		p.startItemUse(spear)
		p.usingTicks = 40
		viewer.Reset()
		p.tryKineticWeapon(spear.Item().(item.KineticWeapon))

		sawHit := false
		for _, c := range viewer.CallsTo("ViewSound") {
			if s, ok := c.Args[1].(sound.Custom); ok && s.Name == "item.spear.hit" {
				sawHit = true
			}
		}
		if !sawHit {
			t.Fatalf("kinetic spear hit did not broadcast item.spear.hit to nearby viewers: calls=%+v", viewer.CallsTo("ViewSound"))
		}
	})
}

func TestKineticSpearHitsAfterRotationOnlyMoveAndWhileRiding(t *testing.T) {
	t.Run("rotationOnlyAndIdleTick", func(t *testing.T) {
		w := tickBenchmarkWorld(t)
		<-w.Exec(func(tx *world.Tx) {
			pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
			p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
			p.bindTx(tx)
			p.data.Rot = cube.Rotation{-90, 0} // facing +x
			spear := item.NewStack(item.Spear{Tier: item.ToolTierIron}, 1)
			p.SetHeldItems(spear, item.Stack{})

			// Player charges forward, then sends a rotation-only move (deltaPos=0).
			p.Move(mgl64.Vec3{1.0, 0, 0}, 0, 0)
			p.Move(mgl64.Vec3{}, 1, 0)
			p.data.Rot = cube.Rotation{-90, 0}
			cow := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{4.0, tickBenchmarkGround + 0.5, 0.5}})).(entity.Living)
			startHP := cow.Health()

			p.startItemUse(spear)
			p.usingTicks = 40
			p.tryKineticWeapon(spear.Item().(item.KineticWeapon))
			if cow.Health() >= startHP {
				t.Fatalf("kinetic spear failed to hit after rotation-only move: hp %v -> %v", startHP, cow.Health())
			}

			// Even if p.data.Vel is cleared on the next tick, lastMoveVel covers within 2 ticks.
			p.data.Vel = mgl64.Vec3{}
			p.kineticRecent = map[*world.EntityHandle]int64{}
			cow2 := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{4.0, tickBenchmarkGround + 0.5, 0.5}})).(entity.Living)
			hp2 := cow2.Health()
			p.tryKineticWeapon(spear.Item().(item.KineticWeapon))
			if cow2.Health() >= hp2 {
				t.Fatalf("kinetic spear failed to hit using lastMoveVel: hp %v -> %v", hp2, cow2.Health())
			}
		})
	})

	t.Run("whileRiding", func(t *testing.T) {
		w := tickBenchmarkWorld(t)
		<-w.Exec(func(tx *world.Tx) {
			pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
			p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
			p.bindTx(tx)
			p.data.Rot = cube.Rotation{-90, 0} // facing +x
			p.data.Vel = mgl64.Vec3{}          // player's own velocity is zero
			mount := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: pos})).(entity.Living)
			mount.SetVelocity(mgl64.Vec3{1.0, 0, 0})
			p.SetRiding(mount.H())

			spear := item.NewStack(item.Spear{Tier: item.ToolTierIron}, 1)
			p.SetHeldItems(spear, item.Stack{})
			target := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{3.5, tickBenchmarkGround + 0.5, 0.5}})).(entity.Living)
			startHP := target.Health()

			p.startItemUse(spear)
			p.usingTicks = 40
			p.tryKineticWeapon(spear.Item().(item.KineticWeapon))
			if target.Health() >= startHP {
				t.Fatalf("kinetic spear while riding moving entity did not hit target: hp %v -> %v", startHP, target.Health())
			}
			if mount.Velocity()[0] != 1.0 {
				t.Fatalf("kinetic hit altered mount velocity: got %v, want x=1.0", mount.Velocity())
			}
		})
	})
}

func TestKineticSpearBreakCancelsUseAndStopsLoop(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		p.data.Rot = cube.Rotation{-90, 0} // facing +x
		p.data.Vel = mgl64.Vec3{1.0, 0, 0} // fast charge
		c1 := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{3.5, tickBenchmarkGround + 0.5, 0.5}})).(entity.Living)
		c2 := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{4.8, tickBenchmarkGround + 0.5, 0.5}})).(entity.Living)

		spear := item.NewStack(item.Spear{Tier: item.ToolTierWood}, 1)
		almostBroken := spear.Damage(spear.Durability() - 1)
		p.SetHeldItems(almostBroken, item.Stack{})
		p.startItemUse(almostBroken)
		p.usingTicks = 40
		p.tryKineticWeapon(spear.Item().(item.KineticWeapon))
		if p.usingItem {
			t.Fatal("expected broken kinetic spear to cancel item use")
		}
		if held, _ := p.HeldItems(); !held.Empty() {
			t.Fatalf("expected kinetic spear to break, got %v", held)
		}
		c1Hit := c1.Health() < c1.MaxHealth()
		c2Hit := c2.Health() < c2.MaxHealth()
		if c1Hit == c2Hit {
			t.Fatalf("expected exactly one target hit before spear broke: c1=%v/%v c2=%v/%v", c1.Health(), c1.MaxHealth(), c2.Health(), c2.MaxHealth())
		}
	})
}

func TestKineticCooldownAfterConditions(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		p.kineticRecent = make(map[*world.EntityHandle]int64)
		target := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: pos.Add(mgl64.Vec3{2, 0, 0})})).(entity.Living)
		spear := item.Spear{Tier: item.ToolTierIron}
		info := spear.KineticWeaponInfo()
		// Zero speed: no dismount/knockback/damage should trigger, so cooldown must NOT be recorded.
		p.applyKineticHit(spear, info, target, 0, 0, mgl64.Vec3{1, 0, 0}, 42)
		if _, recorded := p.kineticRecent[target.H()]; recorded {
			t.Fatal("kineticRecent recorded cooldown even though no kinetic condition matched")
		}
	})
}

type attackCallbackHandler struct {
	NopHandler
	onAttack func(ctx *Context, e world.Entity)
}

func (h attackCallbackHandler) HandleAttackEntity(ctx *Context, e world.Entity, _, _ *float64, _ *bool) {
	if h.onAttack != nil {
		h.onAttack(ctx, e)
	}
}

func TestWeaponHardening(t *testing.T) {
	t.Run("piercingWeaknessZeroDamage", func(t *testing.T) {
		w, viewer := clientTestWorld(t)
		<-w.Exec(func(tx *world.Tx) {
			pos := mgl64.Vec3{0.5, 100, 0.5}
			p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
			p.data.Rot = cube.Rotation{-90, 0}
			spear := item.NewStack(item.Spear{Tier: item.ToolTierIron}, 1)
			p.SetHeldItems(spear, item.Stack{})
			p.AddEffect(effect.New(effect.Weakness, 2, time.Minute))
			cow := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{3.0, 100.5, 0.5}})).(entity.Living)
			startHP := cow.Health()
			viewer.Reset()

			p.attackPiercingWeapon(spear.Item().(item.PiercingWeapon).PiercingWeaponInfo())

			if cow.Health() != startHP {
				t.Fatalf("weakness II piercing attack hurt cow: %v -> %v", startHP, cow.Health())
			}
			if cow.Velocity().Len() != 0 {
				t.Fatalf("weakness II piercing attack knocked back cow: %v", cow.Velocity())
			}
			heldAfter, _ := p.HeldItems()
			if heldAfter.Durability() != spear.Durability() {
				t.Fatalf("weakness II piercing attack damaged spear: %d -> %d", spear.Durability(), heldAfter.Durability())
			}
			for _, c := range viewer.CallsTo("ViewSound") {
				if s, ok := c.Args[1].(sound.Custom); ok && s.Name == "item.spear.hit" {
					t.Fatal("weakness II piercing attack played item.spear.hit")
				}
			}
		})
	})

	t.Run("piercingSwappedWeaponNotDamagedAndStopsLoop", func(t *testing.T) {
		w := tickBenchmarkWorld(t)
		<-w.Exec(func(tx *world.Tx) {
			pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
			p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
			p.data.Rot = cube.Rotation{-90, 0}
			spear := item.NewStack(item.Spear{Tier: item.ToolTierIron}, 1).WithEnchantments(item.NewEnchantment(enchantment.Lunge, 1))
			sword := item.NewStack(item.Sword{Tier: item.ToolTierDiamond}, 1)
			p.SetHeldItems(spear, item.Stack{})
			near := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{2.5, tickBenchmarkGround + 0.5, 0.5}})).(entity.Living)
			far := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{4.0, tickBenchmarkGround + 0.5, 0.5}})).(entity.Living)
			farHP := far.Health()
			p.Handle(attackCallbackHandler{onAttack: func(*Context, world.Entity) {
				p.SetHeldItems(sword, item.Stack{})
			}})

			p.attackPiercingWeapon(spear.Item().(item.PiercingWeapon).PiercingWeaponInfo())

			if near.Health() == near.MaxHealth() {
				t.Fatal("expected first target to be hit")
			}
			if far.Health() != farHP {
				t.Fatalf("expected second target to be skipped after weapon swap: hp %v -> %v", farHP, far.Health())
			}
			heldAfter, _ := p.HeldItems()
			if heldAfter.Durability() != sword.Durability() {
				t.Fatalf("swapped sword took durability damage: %d -> %d", sword.Durability(), heldAfter.Durability())
			}
			if p.Velocity().Len() != 0 {
				t.Fatalf("expected lunge to be skipped after weapon swap, got vel=%v", p.Velocity())
			}
		})
	})

	t.Run("piercingBrokenSpearSkipsLunge", func(t *testing.T) {
		w, viewer := clientTestWorld(t)
		<-w.Exec(func(tx *world.Tx) {
			pos := mgl64.Vec3{0.5, 100, 0.5}
			p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
			p.data.Rot = cube.Rotation{-90, 0}
			spear := item.NewStack(item.Spear{Tier: item.ToolTierIron}, 1).
				WithEnchantments(item.NewEnchantment(enchantment.Lunge, 1))
			spear = spear.Damage(spear.MaxDurability() - 1)
			p.SetHeldItems(spear, item.Stack{})
			tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{3.0, 100.5, 0.5}}))
			viewer.Reset()

			p.attackPiercingWeapon(spear.Item().(item.PiercingWeapon).PiercingWeaponInfo())

			if held, _ := p.HeldItems(); !held.Empty() {
				t.Fatalf("expected spear to break, still held: %v", held)
			}
			if p.Velocity().Len() != 0 {
				t.Fatalf("broken spear still applied lunge velocity: %v", p.Velocity())
			}
			for _, c := range viewer.CallsTo("ViewSound") {
				if s, ok := c.Args[1].(sound.Custom); ok && len(s.Name) >= 16 && s.Name[:16] == "item.spear.lunge" {
					t.Fatalf("broken spear still played lunge sound: %s", s.Name)
				}
			}
		})
	})

	t.Run("piercingStopsWhenAttackerDies", func(t *testing.T) {
		w := tickBenchmarkWorld(t)
		<-w.Exec(func(tx *world.Tx) {
			pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
			p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, Health: 1, MaxHealth: 20, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
			p.data.Rot = cube.Rotation{-90, 0}
			spear := item.NewStack(item.Spear{Tier: item.ToolTierIron}, 1)
			p.SetHeldItems(spear, item.Stack{})
			_ = tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{2.5, tickBenchmarkGround + 0.5, 0.5}})).(entity.Living)
			far := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{4.0, tickBenchmarkGround + 0.5, 0.5}})).(entity.Living)
			farHP := far.Health()
			p.Handle(attackCallbackHandler{onAttack: func(*Context, world.Entity) {
				p.kill(entity.VoidDamageSource{})
			}})

			p.attackPiercingWeapon(spear.Item().(item.PiercingWeapon).PiercingWeaponInfo())

			if far.Health() != farHP {
				t.Fatalf("dead attacker still hit second target: hp %v -> %v", farHP, far.Health())
			}
		})
	})

	t.Run("kineticSwappedWeaponNotDamagedAndStopsLoop", func(t *testing.T) {
		w := tickBenchmarkWorld(t)
		<-w.Exec(func(tx *world.Tx) {
			pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
			p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
			p.bindTx(tx)
			p.data.Rot = cube.Rotation{-90, 0}
			p.data.Vel = mgl64.Vec3{1.0, 0, 0}
			spear := item.NewStack(item.Spear{Tier: item.ToolTierIron}, 1)
			sword := item.NewStack(item.Sword{Tier: item.ToolTierDiamond}, 1)
			p.SetHeldItems(spear, item.Stack{})
			_ = tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{2.5, tickBenchmarkGround + 0.5, 0.5}})).(entity.Living)
			far := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{4.0, tickBenchmarkGround + 0.5, 0.5}})).(entity.Living)
			farHP := far.Health()
			p.Handle(attackCallbackHandler{onAttack: func(*Context, world.Entity) {
				p.SetHeldItems(sword, item.Stack{})
			}})

			p.startItemUse(spear)
			p.usingTicks = 40
			p.tryKineticWeapon(spear.Item().(item.KineticWeapon))

			if far.Health() != farHP {
				t.Fatalf("kinetic spear hit second target after weapon swap: hp %v -> %v", farHP, far.Health())
			}
			heldAfter, _ := p.HeldItems()
			if heldAfter.Durability() != sword.Durability() {
				t.Fatalf("kinetic spear damaged swapped sword: %d -> %d", sword.Durability(), heldAfter.Durability())
			}
			if p.usingItem {
				t.Fatal("expected item use to be cancelled after weapon swap")
			}
		})
	})

	t.Run("kineticStopsWhenAttackerDies", func(t *testing.T) {
		w := tickBenchmarkWorld(t)
		<-w.Exec(func(tx *world.Tx) {
			pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
			p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
			p.bindTx(tx)
			p.data.Rot = cube.Rotation{-90, 0}
			p.data.Vel = mgl64.Vec3{1.0, 0, 0}
			spear := item.NewStack(item.Spear{Tier: item.ToolTierIron}, 1)
			p.SetHeldItems(spear, item.Stack{})
			_ = tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{2.5, tickBenchmarkGround + 0.5, 0.5}})).(entity.Living)
			far := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{4.0, tickBenchmarkGround + 0.5, 0.5}})).(entity.Living)
			farHP := far.Health()
			p.Handle(attackCallbackHandler{onAttack: func(*Context, world.Entity) {
				p.kill(entity.VoidDamageSource{})
			}})

			p.startItemUse(spear)
			p.usingTicks = 40
			p.tryKineticWeapon(spear.Item().(item.KineticWeapon))

			if far.Health() != farHP {
				t.Fatalf("dead kinetic attacker hit second target: hp %v -> %v", farHP, far.Health())
			}
		})
	})
}
