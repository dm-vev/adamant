package player

import (
	"testing"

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

func TestClearCombatMemoryClearsImmunity(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival})).(*Player)
		p.immuneUntilTick = tx.CurrentTick() + 100000
		p.lastDamage = 99
		p.clearCombatMemory()
		if p.immuneUntilTick != 0 || p.lastDamage != 0 {
			t.Fatalf("clearCombatMemory left immuneUntilTick=%d lastDamage=%v, want 0, 0", p.immuneUntilTick, p.lastDamage)
		}
	})
}

func TestIsRestrictedMsgSelectorLeadingSlashSpace(t *testing.T) {
	for _, line := range []string{
		"/ msg @a[nbt={}] hi",
		"  /  tell @p hi",
		"/\tw @a hi",
		"/minecraft:msg @e hi",
		"msg \"@a[nbt={}]\" hi",
	} {
		if !isRestrictedMsgSelector(line) {
			t.Errorf("isRestrictedMsgSelector(%q) = false, want true", line)
		}
	}
	for _, line := range []string{
		"/ msg Steve hi",
		"/say @a hi",
		"/ msg",
	} {
		if isRestrictedMsgSelector(line) {
			t.Errorf("isRestrictedMsgSelector(%q) = true, want false", line)
		}
	}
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

func TestCloseMenuSkipsMismatchedWorldTx(t *testing.T) {
	w, _ := clientTestWorld(t)
	other, _ := clientTestWorld(t)
	r := clienttest.New()
	chest := cube.Pos{1, 100, 0}
	var otherTx *world.Tx
	<-other.Exec(func(tx *world.Tx) {
		tx.SetBlock(chest, block.NewChest(), nil)
		otherTx = tx
	})
	withClientPlayer(t, w, r, func(tx *world.Tx, p *Player) {
		tx.SetBlock(chest, block.NewChest(), nil)
		p.OpenBlockContainer(chest, tx)
		if p.Menu() == nil {
			t.Fatal("chest did not open")
		}
		// Closing with a tx from a different world must not touch otherTx's chest or panic.
		p.closeMenu(otherTx, false)
		if p.Menu() != nil || p.menuWorld != nil {
			t.Fatalf("expected menu cleared after closeMenu, menu=%v menuWorld=%v", p.Menu(), p.menuWorld)
		}
	})
}

func TestCheckMenuReachClosesOrphanedContainer(t *testing.T) {
	off := withPolicy(anticheat.Menu, func(p *anticheat.Policy) { p.Enabled = false })
	withBreaker(t, off, func(tx *world.Tx, p *Player, r *clienttest.Recorder, h *violationRecorder, tick func(int)) {
		chest := cube.Pos{1, 100, 0}
		tx.SetBlock(chest, block.NewChest(), nil)
		p.OpenBlockContainer(chest, tx)
		if p.Menu() == nil {
			t.Fatal("chest did not open")
		}
		// Break/replace the chest so the menu inventory is orphaned.
		tx.SetBlock(chest, block.Air{}, nil)
		tick(1)
		if p.Menu() != nil {
			t.Fatal("expected orphaned container menu to close even with anticheat Menu disabled")
		}
		// Also test replacing with a new chest (different inventory pointer).
		tx.SetBlock(chest, block.NewChest(), nil)
		p.OpenBlockContainer(chest, tx)
		tx.SetBlock(chest, block.NewChest(), nil)
		tick(1)
		if p.Menu() != nil {
			t.Fatal("expected replaced container menu to close")
		}
	})
}

func TestGroundWithinIgnoresMidAirWall(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, 100, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival})).(*Player)
		// Place a wall next to the player's torso (y=101), nothing at feet (y=99..100).
		tx.SetBlock(cube.Pos{1, 101, 0}, block.Stone{}, nil)
		if p.groundWithin(pos, 0.3, 0.1) {
			t.Fatal("mid-air wall at torso height must not satisfy groundWithin")
		}
		// A block right under feet must still satisfy groundWithin.
		tx.SetBlock(cube.Pos{0, 99, 0}, block.Stone{}, nil)
		if !p.groundWithin(pos, 0.0, 0.05) {
			t.Fatal("solid block below feet must satisfy groundWithin")
		}
	})
}

func TestEnvelopeNoDoubleSprintJumpBoost(t *testing.T) {
	rising := anticheat.State{
		Speed:        0.13,
		MaySprint:    true,
		Friction:     0.6,
		PrevFriction: 0.6,
		Ground:       false,
		PrevGround:   true,
		PrevVertical: 0.42,
		Rises:        true,
	}
	onGround := rising
	onGround.PrevVertical = 0
	diff := anticheat.HorizontalAllowance(onGround) - anticheat.HorizontalAllowance(rising)
	if diff < anticheat.SprintJumpBoost-1e-9 {
		t.Fatalf("expected PrevVertical > 0 not to grant SprintJumpBoost: diff=%v want>=%v", diff, anticheat.SprintJumpBoost)
	}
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
