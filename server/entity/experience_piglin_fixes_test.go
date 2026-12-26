package entity

import (
	"math"
	"testing"

	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestExperienceSetLevelOverflowAndDecReset(t *testing.T) {
	m := NewExperienceManager()
	m.SetProgress(0.37)
	if m.dec == 0 {
		t.Fatalf("expected non-zero dec after SetProgress(0.37)")
	}
	m.SetLevel(10)
	if m.dec != 0 {
		t.Fatalf("SetLevel did not reset dec: got %v, want 0", m.dec)
	}

	// Guard against int64 overflow at large levels up to MaxInt32.
	for _, lvl := range []int{1_000_000, 1_431_655_766, math.MaxInt32} {
		m2 := NewExperienceManager()
		m2.SetProgress(0.9)
		m2.SetLevel(lvl)
		if m2.Experience() < 0 {
			t.Fatalf("SetLevel(%d) overflowed Experience() to negative: %d", lvl, m2.Experience())
		}
		if m2.dec != 0 {
			t.Fatalf("SetLevel(%d) did not reset dec: %v", lvl, m2.dec)
		}
	}
	if got := experienceForLevels(math.MaxInt32); got != math.MaxInt {
		t.Fatalf("experienceForLevels(MaxInt32) = %d, want MaxInt (%d)", got, math.MaxInt)
	}
}

func TestExperienceAddOverflowClampsToMaxInt(t *testing.T) {
	m := NewExperienceManager()
	m.Add(math.MaxInt - 10)
	m.Add(100)
	if m.Experience() != math.MaxInt {
		t.Fatalf("Add overflow: experience=%d, want MaxInt (%d)", m.Experience(), math.MaxInt)
	}
	if m.dec != 0 {
		t.Fatalf("Add overflow: dec=%v, want 0", m.dec)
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
