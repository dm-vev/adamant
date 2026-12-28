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
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

type cancelXPHandler struct{ NopHandler }

func (cancelXPHandler) HandleExperienceGain(ctx *Context, _ *int) { ctx.Cancel() }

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

func TestEscalatingHitDoesNotResetImmunityTick(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival})).(*Player)
		startTick := tx.CurrentTick()
		if _, hurt := p.Hurt(5, entity.AttackDamageSource{}); !hurt {
			t.Fatal("first hit did not hurt")
		}
		wantUntil := startTick + 10
		if p.immuneUntilTick != wantUntil {
			t.Fatalf("initial immuneUntilTick = %d, want %d", p.immuneUntilTick, wantUntil)
		}
		// Advance 4 ticks and deal an escalating hit.
		tx.World()
		p.immuneUntilTick = startTick + 10
		if _, hurt := p.Hurt(8, entity.AttackDamageSource{}); !hurt {
			t.Fatal("escalating hit did not hurt")
		}
		if p.immuneUntilTick != wantUntil || p.lastDamage != 8 {
			t.Fatalf("escalating hit changed immunity: until=%d (want %d) lastDamage=%v (want 8)", p.immuneUntilTick, wantUntil, p.lastDamage)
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

func TestAllayOffHandDupeAndLockBypasses(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		r := clienttest.New()
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: r})).(*Player)

		// Allay empty main-hand + offhand item must never duplicate the offhand item.
		allayEnt := tx.AddEntity(entity.NewAllay(world.EntitySpawnOpts{Position: mgl64.Vec3{1.5, tickBenchmarkGround, 0.5}}))
		p.SetHeldItems(item.Stack{}, item.NewStack(item.Arrow{}, 1))
		if _, off := p.HeldItems(); off.Empty() {
			t.Fatal("test setup failed: off-hand arrow was rejected")
		}
		if !p.UseItemOnEntity(allayEnt) {
			t.Fatal("UseItemOnEntity(allay) returned false for unlocked off-hand item")
		}
		allayHeld, _ := allayEnt.(interface {
			HeldItems() (item.Stack, item.Stack)
		}).HeldItems()
		if _, off := p.HeldItems(); !off.Empty() && !allayHeld.Empty() {
			t.Fatalf("allay off-hand dupe: off-hand holds %v AND allay holds %v", off, allayHeld)
		}

		// Locked off-hand item must be refused on allay.
		allay2 := tx.AddEntity(entity.NewAllay(world.EntitySpawnOpts{Position: mgl64.Vec3{1.5, tickBenchmarkGround, 1.5}}))
		locked := item.NewStack(item.Arrow{}, 1).WithLockMode(item.LockInInventory)
		p.SetHeldItems(item.Stack{}, locked)
		if _, off := p.HeldItems(); !off.Locked() {
			t.Fatal("test setup failed: locked off-hand arrow was not stored")
		}
		if p.UseItemOnEntity(allay2) {
			m, o := p.HeldItems()
			t.Fatalf("UseItemOnEntity(allay) allowed locked off-hand item: type=%q main=%v(locked=%v) off=%v(locked=%v)", allay2.H().Type().EncodeEntity(), m, m.Locked(), o, o.Locked())
		}

		// Locked main-hand item must be refused on piglin & mount.
		piglin := tx.AddEntity(entity.NewPiglin(world.EntitySpawnOpts{Position: mgl64.Vec3{1.5, tickBenchmarkGround, -0.5}}))
		p.SetHeldItems(item.NewStack(item.GoldIngot{}, 1).WithLockMode(item.LockInSlot), item.Stack{})
		if p.UseItemOnEntity(piglin) {
			t.Fatal("UseItemOnEntity(piglin) allowed locked item")
		}

		// Locked item must be refused on Shelf/ItemFrame/DecoratedPot/Jukebox/Lectern/ChiseledBookshelf.
		lockedBook := item.NewStack(item.WrittenBook{}, 1).WithLockMode(item.LockInInventory)
		for _, b := range []world.Block{
			block.Shelf{}, block.ItemFrame{}, block.DecoratedPot{}, block.Jukebox{}, block.Lectern{}, block.ChiseledBookshelf{},
		} {
			if !p.refuseLockedBlockUse(b, lockedBook) {
				t.Errorf("refuseLockedBlockUse(%T, locked) = false, want true", b)
			}
		}

		// Powered shelf must be refused when hotbar has a locked item.
		p.SetHeldItems(item.Stack{}, item.Stack{})
		_ = p.Inventory().SetItem(8, item.NewStack(item.Apple{}, 1).WithLockMode(item.LockInSlot))
		if !p.refuseLockedBlockUse(block.Shelf{Powered: true}, item.Stack{}) {
			t.Error("powered shelf allowed swap while hotbar slot 8 is locked")
		}

		// Bundle containing a locked item must cancel use instead of dropping it.
		b := item.Bundle{}
		bundleStack := b.WithContents(item.NewStack(b, 1), item.BundleContents{Items: []item.Stack{lockedBook}, Selected: 0})
		if !bundleHasLockedItem(b, bundleStack) {
			t.Fatal("bundleHasLockedItem did not detect locked item inside bundle")
		}

		// CurseOfBinding must not be bypassed via SwapHeldWithArmour.
		cursed := item.NewStack(item.Elytra{}, 1).WithEnchantments(item.NewEnchantment(enchantment.CurseOfBinding, 1))
		p.Armour().SetChestplate(cursed)
		p.SetHeldItems(item.NewStack(item.Chestplate{Tier: item.ArmourTierIron{}}, 1), item.Stack{})
		p.useContext().SwapHeldWithArmour(1)
		if _, bound := p.Armour().Chestplate().Enchantment(enchantment.CurseOfBinding); !bound {
			t.Fatal("SwapHeldWithArmour bypassed CurseOfBinding")
		}
	})
}

func TestMoveItemsToInventoryPreservesCancelledDrop(t *testing.T) {
	w, _ := clientTestWorld(t)
	withClientPlayer(t, w, nil, func(tx *world.Tx, p *Player) {
		p.Handle(cancelItemDropHandler{})
		for i := range p.Inventory().Size() {
			_ = p.Inventory().SetItem(i, item.NewStack(block.Cobblestone{}, 64))
		}
		diamond := item.NewStack(item.Diamond{}, 3)
		_ = p.ui.SetItem(0, diamond)
		p.MoveItemsToInventory()
		got, _ := p.ui.Item(0)
		if !got.Equal(diamond) || got.Count() != 3 {
			t.Fatalf("cancelled drop lost UI item: got %v, want 3 diamonds", got)
		}
	})
}

func TestCloseMenuClearsMenuWorldAndPortalClosesMenu(t *testing.T) {
	w, _ := clientTestWorld(t)
	r := clienttest.New()
	withClientPlayer(t, w, r, func(tx *world.Tx, p *Player) {
		chest := cube.Pos{1, 100, 0}
		tx.SetBlock(chest, block.NewChest(), nil)
		p.OpenBlockContainer(chest, tx)
		if p.Menu() == nil || p.menuWorld == nil {
			t.Fatal("expected open menu and menuWorld")
		}
		p.TravelThroughPortal(tx, world.Nether)
		if p.Menu() != nil || p.menuWorld != nil {
			t.Fatalf("portal travel left menu=%v menuWorld=%v", p.Menu(), p.menuWorld)
		}
	})
}

func TestDestroyBlockChecksReachBeforeRefuseAndExemptBound(t *testing.T) {
	off := withPolicy(anticheat.BlockReach, func(p *anticheat.Policy) { p.Enabled = false })
	withBreaker(t, off, func(tx *world.Tx, p *Player, r *clienttest.Recorder, h *violationRecorder, tick func(int)) {
		far := cube.Pos{100000, 100, 100000}
		if p.canReachBlock(far) {
			t.Fatal("exempt/disabled BlockReach allowed reaching 100k blocks away")
		}
		p.DestroyBlock(far)
		if h.count(anticheat.BreakTime) != 0 {
			t.Fatalf("DestroyBlock reached refuseDestroy for unreachable block: %+v", h.violations)
		}
	})
}

func TestExecuteCommandBlocksNonOpMsgSelectors(t *testing.T) {
	w, _ := clientTestWorld(t)
	r := clienttest.New()
	withClientPlayer(t, w, r, func(tx *world.Tx, p *Player) {
		for _, line := range []string{"/msg @a hi", "/tell @e[nbt={}] hi", "/w @p hi", "/minecraft:msg @r hi"} {
			r.Reset()
			p.ExecuteCommand(line)
			if len(r.CallsTo("SendCommandOutput")) == 0 {
				t.Errorf("expected selector refusal output for %q", line)
			}
		}
	})
}

func TestCollectExperienceNoInfiniteMendingLoop(t *testing.T) {
	w, _ := clientTestWorld(t)
	withClientPlayer(t, w, nil, func(tx *world.Tx, p *Player) {
		p.Handle(cancelXPHandler{})
		damaged := item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1).
			WithEnchantments(item.NewEnchantment(enchantment.Mending, 1)).
			Damage(50)
		p.SetHeldItems(damaged, item.Stack{})
		if !p.CollectExperience(10) {
			t.Fatal("CollectExperience returned false after mending even though AddExperience returned 0 (infinite loop dupe)")
		}
		heldAfter, _ := p.HeldItems()
		if heldAfter.Durability() <= damaged.Durability() {
			t.Fatalf("expected item to be mended: %d -> %d", damaged.Durability(), heldAfter.Durability())
		}
	})
}

func TestTrackedMapObjectsSkipsNonCarriersAndVanishPearls(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival})).(*Player)
		if objs := p.trackedMapObjects(1, nil); len(objs) != 0 {
			t.Fatalf("trackedMapObjects returned %d objects for non-carrier, want 0", len(objs))
		}
		tx.World().SetGameRule("ender_pearls_vanish_on_death", true)
		pearl := tx.AddEntity(entity.NewEnderPearl(world.EntitySpawnOpts{Position: pos}, p))
		p.vanishEnderPearls()
		if !pearl.H().Closed() {
			t.Fatal("vanishEnderPearls did not close player's pearl")
		}
	})
}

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

func TestTurtleHelmetOnlyReappliesBelowNineSeconds(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		r := clienttest.New()
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: r})).(*Player)
		p.Armour().SetHelmet(item.NewStack(item.TurtleShell{}, 1))
		p.tickSwimming()
		r.Reset()
		p.effects.Tick(p, tx)
		p.tickSwimming()
		if len(r.CallsTo("SendEffectModification")) != 0 {
			t.Fatalf("turtle helmet reapplied Water Breathing above 9s: %+v", r.CallsTo("SendEffectModification"))
		}
		p.RemoveEffect(effect.WaterBreathing)
		p.AddEffect(effect.New(effect.WaterBreathing, 1, time.Second*8).WithoutParticles())
		r.Reset()
		p.tickSwimming()
		if len(r.CallsTo("SendEffectModification")) == 0 {
			t.Fatal("turtle helmet did not refresh Water Breathing below 9s")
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

func TestEffectExpirationNotifiesClient(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		r := clienttest.New()
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: r})).(*Player)
		p.AddEffect(effect.New(effect.Speed, 1, 50*time.Millisecond))
		r.Reset()
		// Tick twice: first tick decrements remaining duration from 1 tick to 0; second tick expires it.
		p.Tick(tx, tx.CurrentTick()+1)
		p.Tick(tx, tx.CurrentTick()+2)
		calls := r.CallsTo("SendEffectRemoval")
		if len(calls) != 1 {
			t.Fatalf("expected 1 SendEffectRemoval call on natural expiration, got %d (%+v)", len(calls), calls)
		}
		if calls[0].Args[0] != effect.Speed {
			t.Fatalf("SendEffectRemoval got %v, want %v", calls[0].Args[0], effect.Speed)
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

func TestTeleportClearsLastMoveVel(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		p.bindTx(tx)
		p.data.Rot = cube.Rotation{-90, 0} // facing +x
		spear := item.NewStack(item.Spear{Tier: item.ToolTierIron}, 1)
		p.SetHeldItems(spear, item.Stack{})

		p.Move(mgl64.Vec3{1.0, 0, 0}, 0, 0)
		if p.lastMoveVel.ApproxEqual(mgl64.Vec3{}) {
			t.Fatal("expected lastMoveVel to be populated after Move")
		}
		dest := mgl64.Vec3{10.5, tickBenchmarkGround, 0.5}
		p.teleport(dest)
		if !p.lastMoveVel.ApproxEqual(mgl64.Vec3{}) || p.lastMoveTick != 0 {
			t.Fatalf("teleport did not clear lastMoveVel/lastMoveTick: vel=%v tick=%d", p.lastMoveVel, p.lastMoveTick)
		}
		if kv := p.kineticVelocity(); !kv.ApproxEqual(mgl64.Vec3{}) {
			t.Fatalf("kineticVelocity() after teleport = %v, want zero", kv)
		}

		target := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: dest.Add(mgl64.Vec3{3.0, 0.5, 0})})).(entity.Living)
		startHP := target.Health()
		p.startItemUse(spear)
		p.usingTicks = 40
		p.tryKineticWeapon(spear.Item().(item.KineticWeapon))
		if target.Health() != startHP {
			t.Fatalf("kinetic spear hit target using stale pre-teleport velocity: hp %v -> %v", startHP, target.Health())
		}
	})
}

func TestClipMoveAgainstSourceBoundsDelta(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival})).(*Player)
		for _, delta := range []mgl64.Vec3{
			{1e9, 0, 0},
			{0, -1e9, 0},
			{0, 0, 16.1},
			{math.NaN(), 0, 0},
			{math.Inf(1), 0, 0},
		} {
			if got := p.clipMoveAgainstSource(tx, pos, delta); got != (mgl64.Vec3{}) {
				t.Errorf("clipMoveAgainstSource(%v) = %v, want zero", delta, got)
			}
		}
	})
}

func TestElytraStartGlidingSameTickGuard(t *testing.T) {
	w := tickBenchmarkWorld(t)
	var h *world.EntityHandle
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		h = p.H()
		p.Armour().SetChestplate(item.NewStack(item.Elytra{}, 1))
		p.onGround = true
		p.StartGliding()
		if !p.Gliding() {
			t.Fatal("expected player to start gliding")
		}
		// Same tick before Move clears onGround: tickFallFlying must NOT cancel gliding.
		p.tickFallFlying()
		if !p.Gliding() {
			t.Fatal("tickFallFlying stopped gliding on the same tick StartGliding was called")
		}
	})
	w.AdvanceTick()
	<-w.Exec(func(tx *world.Tx) {
		e, ok := h.Entity(tx)
		if !ok {
			t.Fatal("player disappeared")
		}
		p := e.(*Player)
		if p.Gliding() {
			t.Fatal("expected tickFallFlying on the next tick to stop gliding while still on ground")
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

func TestInstantEffectsDoNotSendClientEffectAndLastingEffectsExpire(t *testing.T) {
	instantDamageCases := []struct {
		name string
		eff  effect.Effect
		want float64
	}{
		{"InstantDamage1", effect.NewInstant(effect.InstantDamage, 1), 6},
		{"InstantDamage2", effect.NewInstant(effect.InstantDamage, 2), 12},
		{"InstantDamage1PotencyHalf", effect.NewInstantWithPotency(effect.InstantDamage, 1, 0.5), 3},
		{"InstantDamage2PotencyHalf", effect.NewInstantWithPotency(effect.InstantDamage, 2, 0.5), 6},
	}
	for _, tc := range instantDamageCases {
		t.Run(tc.name, func(t *testing.T) {
			w := tickBenchmarkWorld(t)
			<-w.Exec(func(tx *world.Tx) {
				pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
				r := clienttest.New()
				p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: r})).(*Player)
				startHP := p.Health()
				r.Reset()

				p.AddEffect(tc.eff)

				if got := startHP - p.Health(); got != tc.want {
					t.Fatalf("%s damage = %v, want %v (hp %v -> %v)", tc.name, got, tc.want, startHP, p.Health())
				}
				if effs := p.Effects(); len(effs) != 0 {
					t.Fatalf("%s stored in p.Effects(): %+v", tc.name, effs)
				}
				if calls := r.CallsTo("SendEffect"); len(calls) != 0 {
					t.Fatalf("%s sent SendEffect: %+v", tc.name, calls)
				}
				if calls := r.CallsTo("SendEffectModification"); len(calls) != 0 {
					t.Fatalf("%s sent SendEffectModification: %+v", tc.name, calls)
				}
			})
		})
	}

	instantHealthCases := []struct {
		name string
		eff  effect.Effect
		want float64
	}{
		{"InstantHealth1", effect.NewInstant(effect.InstantHealth, 1), 4},
		{"InstantHealth2", effect.NewInstant(effect.InstantHealth, 2), 8},
	}
	for _, tc := range instantHealthCases {
		t.Run(tc.name, func(t *testing.T) {
			w := tickBenchmarkWorld(t)
			<-w.Exec(func(tx *world.Tx) {
				pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
				r := clienttest.New()
				p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: r})).(*Player)
				p.Hurt(12, StarvationDamageSource{})
				startHP := p.Health()
				r.Reset()

				p.AddEffect(tc.eff)

				if got := p.Health() - startHP; got != tc.want {
					t.Fatalf("%s heal = %v, want %v (hp %v -> %v)", tc.name, got, tc.want, startHP, p.Health())
				}
				if effs := p.Effects(); len(effs) != 0 {
					t.Fatalf("%s stored in p.Effects(): %+v", tc.name, effs)
				}
				if calls := r.CallsTo("SendEffect"); len(calls) != 0 {
					t.Fatalf("%s sent SendEffect: %+v", tc.name, calls)
				}
				if calls := r.CallsTo("SendEffectModification"); len(calls) != 0 {
					t.Fatalf("%s sent SendEffectModification: %+v", tc.name, calls)
				}
			})
		})
	}

	lastingCases := []struct {
		name string
		typ  effect.LastingType
	}{
		{"Poison", effect.Poison},
		{"Saturation", effect.Saturation},
		{"Speed", effect.Speed},
	}
	for _, tc := range lastingCases {
		t.Run("Lasting_"+tc.name, func(t *testing.T) {
			w := tickBenchmarkWorld(t)
			<-w.Exec(func(tx *world.Tx) {
				pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
				r := clienttest.New()
				p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: r})).(*Player)
				r.Reset()

				p.AddEffect(effect.New(tc.typ, 1, 50*time.Millisecond))
				if calls := r.CallsTo("SendEffect"); len(calls) != 1 {
					t.Fatalf("%s expected 1 SendEffect, got %d (%+v)", tc.name, len(calls), calls)
				}
				r.Reset()

				p.Tick(tx, tx.CurrentTick()+1)
				p.Tick(tx, tx.CurrentTick()+2)
				calls := r.CallsTo("SendEffectRemoval")
				if len(calls) != 1 || calls[0].Args[0] != tc.typ {
					t.Fatalf("%s expected 1 SendEffectRemoval(%v), got %+v", tc.name, tc.typ, calls)
				}
			})
		})
	}
}
