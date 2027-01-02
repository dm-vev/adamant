package entity

import (
	"math"
	"testing"

	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestBreachScalesMobArmourReduction(t *testing.T) {
	t.Parallel()
	var gear mobGear
	gear.items[slotChest] = item.NewStack(item.Chestplate{Tier: item.ArmourTierDiamond{}}, 1)
	gear.items[slotLegs] = item.NewStack(item.Leggings{Tier: item.ArmourTierDiamond{}}, 1)
	normal := mobArmourAbsorb(&gear, 0, 20, AttackDamageSource{})
	breached := mobArmourAbsorb(&gear, 0, 20, MaceSmashDamageSource{ArmourMultiplier: 0.4})
	if !(breached > normal) {
		t.Fatalf("Breach should increase damage past mob armour: normal=%v breached=%v", normal, breached)
	}
	normalBody := damageAfterArmour(20, AttackDamageSource{}, 10, 0)
	breachedBody := damageAfterArmour(20, MaceSmashDamageSource{ArmourMultiplier: 0.4}, 10, 0)
	if math.Abs((20-breachedBody)-(20-normalBody)*0.4) > 1e-4 {
		t.Fatalf("damageAfterArmour Breach scaling wrong: normal=%v breached=%v", normalBody, breachedBody)
	}
}

func TestPiglinHurtAbsorbsArmourAndProtection(t *testing.T) {
	w := world.Config{Synchronous: true}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		piglin := tx.AddEntity(NewPiglin(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}})).(*Piglin)
		s := piglin.p()
		prot4 := item.NewEnchantment(enchantment.Protection, 4)
		// Full iron armour = 15 defence, 0 toughness; 2x Protection IV = factor 0.32.
		s.armor[0] = item.NewStack(item.Helmet{Tier: item.ArmourTierIron{}}, 1).WithEnchantments(prot4)
		s.armor[1] = item.NewStack(item.Chestplate{Tier: item.ArmourTierIron{}}, 1)
		s.armor[2] = item.NewStack(item.Leggings{Tier: item.ArmourTierIron{}}, 1)
		s.armor[3] = item.NewStack(item.Boots{Tier: item.ArmourTierIron{}}, 1).WithEnchantments(prot4)

		raw := 10.0
		src := AttackDamageSource{}
		// Armour first: 15 - 10/2 = 10 -> 10 * (1 - 10/25) = 6.0.
		// Protection second: 6.0 * (1 - 0.32) = 4.08.
		want := 6.0 * (1 - 0.32)
		got, hurt := piglin.Hurt(raw, src)
		if !hurt {
			t.Fatal("expected piglin to be hurt")
		}
		if math.Abs(got-want) > 1e-6 {
			t.Fatalf("Piglin.Hurt(%v) dealt %.6f, want %.6f", raw, got, want)
		}
		if math.Abs(piglin.Health()-(piglin.MaxHealth()-want)) > 1e-6 {
			t.Fatalf("Piglin health = %.6f, want %.6f", piglin.Health(), piglin.MaxHealth()-want)
		}
	})
}

func TestArmadilloHurtClampsNegative(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	<-w.Exec(func(tx *world.Tx) {
		a := tx.AddEntity(NewArmadillo(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}})).(*Armadillo)
		attacker := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{1.5, 65, 0.5}})).(*Cow)
		b := a.behaviour()
		b.rollUp(b.ai.Mob(a.Ent, a))
		before := a.Health()

		dmg, ok := a.Hurt(0.5, AttackDamageSource{Attacker: attacker})
		if ok || dmg != 0 {
			t.Fatalf("scared armadillo Hurt(0.5) = (%v, %v), want (0, false)", dmg, ok)
		}
		if a.Health() != before {
			t.Fatalf("health changed from %v to %v on clamped zero damage", before, a.Health())
		}
		if b.ai.lastHurt < 0 {
			t.Fatalf("negative lastHurt stored: %v", b.ai.lastHurt)
		}
	})
}

func TestMaceSmashKnockbackRespectsPvpFalse(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		if err := tx.World().SetGameRule("pvp", false); err != nil {
			t.Fatalf("SetGameRule: %v", err)
		}
		attacker := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}})).(*Cow)
		target := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{1.5, 64, 0.5}})).(*Cow)
		// With PvP disabled, mace knockback still applies to mobs.
		MaceSmashKnockback(tx, attacker, target, 10)
	})
}
