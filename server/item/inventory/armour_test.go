package inventory

import (
	"math"
	"testing"

	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
)

type testAttackDamageSource struct{}

func (testAttackDamageSource) ReducedByArmour() bool     { return true }
func (testAttackDamageSource) ReducedByResistance() bool { return true }
func (testAttackDamageSource) Fire() bool                { return false }
func (testAttackDamageSource) IgnoreTotem() bool         { return false }

func TestArmourDamageReductionOrder(t *testing.T) {
	a := NewArmour(nil)
	prot4 := item.NewEnchantment(enchantment.Protection, 4)
	a.SetHelmet(item.NewStack(item.Helmet{Tier: item.ArmourTierIron{}}, 1).WithEnchantments(prot4))
	a.SetBoots(item.NewStack(item.Boots{Tier: item.ArmourTierIron{}}, 1).WithEnchantments(prot4))

	dmg := 8.0
	src := testAttackDamageSource{}

	// Full iron gives 15 defence and zero toughness. Two Protection IV pieces reduce damage by 32%.
	// Armour applies before enchantment protection.
	defence := 2.0 + 6.0 + 5.0 + 2.0
	a.SetChestplate(item.NewStack(item.Chestplate{Tier: item.ArmourTierIron{}}, 1))
	a.SetLeggings(item.NewStack(item.Leggings{Tier: item.ArmourTierIron{}}, 1))

	afterArmour := dmg - dmg*0.04*math.Max(defence*0.2, defence-dmg/2)
	afterProt := afterArmour - afterArmour*enchantment.ProtectionFactor(src, a.Helmet().Enchantments())*2
	wantReduction := dmg - afterProt

	got := a.DamageReduction(dmg, src)
	if math.Abs(got-wantReduction) > 1e-9 {
		t.Fatalf("DamageReduction(%v) = %.6f, want %.6f (armour before protection)", dmg, got, wantReduction)
	}

	// The chosen damage must distinguish the two application orders.
	wrongAfterProt := dmg * (1 - 0.32)
	wrongAfterArmour := wrongAfterProt - wrongAfterProt*0.04*math.Max(defence*0.2, defence-wrongAfterProt/2)
	wrongReduction := dmg - wrongAfterArmour
	if math.Abs(got-wrongReduction) < 1e-3 {
		t.Fatalf("expected new order (%.6f) to differ from old reversed order (%.6f)", got, wrongReduction)
	}
}
