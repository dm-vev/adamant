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

	// Full iron = 15 defence, 0 toughness. Protection IV x2 = EPF 8 -> factor 0.32.
	// Armour MUST apply first, then ProtectionFactor.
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

	// Sanity check that the old reversed order would have produced a different number.
	wrongAfterProt := dmg * (1 - 0.32)
	wrongAfterArmour := wrongAfterProt - wrongAfterProt*0.04*math.Max(defence*0.2, defence-wrongAfterProt/2)
	wrongReduction := dmg - wrongAfterArmour
	if math.Abs(got-wrongReduction) < 1e-3 {
		t.Fatalf("expected new order (%.6f) to differ from old reversed order (%.6f)", got, wrongReduction)
	}
}

func TestInventoryAddItemRespectsValidator(t *testing.T) {
	inv := New(3, nil)
	// Reject slot 0 for diamonds, allow slots 1 and 2.
	inv.SlotValidatorFunc(func(s item.Stack, slot int) bool {
		if slot == 0 {
			if _, ok := s.Item().(item.Diamond); ok {
				return false
			}
		}
		return true
	})

	// Seed slot 0 directly via internal slice to test the merge loop skips invalid slots.
	inv.slots[0] = item.NewStack(item.Diamond{}, 10)
	n, err := inv.AddItem(item.NewStack(item.Diamond{}, 5))
	if err != nil || n != 5 {
		t.Fatalf("AddItem(diamond x5) = (%d, %v), want (5, nil)", n, err)
	}
	if s0, _ := inv.Item(0); s0.Count() != 10 {
		t.Fatalf("slot 0 was merged despite validator rejection: got count %d, want 10", s0.Count())
	}
	if s1, _ := inv.Item(1); s1.Count() != 5 {
		t.Fatalf("slot 1 = %v, want 5 diamonds", s1)
	}

	// Test empty-slot loop skips invalid slots too.
	inv2 := New(2, nil)
	inv2.SlotValidatorFunc(func(s item.Stack, slot int) bool {
		return slot == 1 || s.Empty()
	})
	n, err = inv2.AddItem(item.NewStack(item.Apple{}, 3))
	if err != nil || n != 3 {
		t.Fatalf("AddItem(apple x3) = (%d, %v), want (3, nil)", n, err)
	}
	if s0, _ := inv2.Item(0); !s0.Empty() {
		t.Fatalf("slot 0 should stay empty due to validator, got %v", s0)
	}
	if s1, _ := inv2.Item(1); s1.Count() != 3 {
		t.Fatalf("slot 1 should hold 3 apples, got %v", s1)
	}
}

func TestInventorySwapRespectsValidator(t *testing.T) {
	a := NewArmour(nil)
	// Manually put a non-armour item into slot 1 is disallowed; test with custom validator.
	inv := New(2, nil)
	inv.SlotValidatorFunc(func(s item.Stack, slot int) bool {
		if slot == 1 {
			_, ok := s.Item().(item.Diamond)
			return ok || s.Empty()
		}
		return true
	})
	_ = inv.SetItem(0, item.NewStack(item.Apple{}, 4))
	_ = inv.SetItem(1, item.NewStack(item.Diamond{}, 2))

	// Swapping would put apple into slot 1 (invalid) and diamond into slot 0 (valid).
	// Neither slot must be mutated.
	if err := inv.Swap(0, 1); err != nil {
		t.Fatalf("Swap returned unexpected error: %v", err)
	}
	s0, _ := inv.Item(0)
	s1, _ := inv.Item(1)
	if _, ok := s0.Item().(item.Apple); !ok || s0.Count() != 4 {
		t.Fatalf("slot 0 mutated on rejected swap: got %v, want 4 apples", s0)
	}
	if _, ok := s1.Item().(item.Diamond); !ok || s1.Count() != 2 {
		t.Fatalf("slot 1 mutated on rejected swap: got %v, want 2 diamonds", s1)
	}

	// Verify armour inventory swap also preserves both slots.
	helmet := item.NewStack(item.Helmet{Tier: item.ArmourTierIron{}}, 1)
	boots := item.NewStack(item.Boots{Tier: item.ArmourTierIron{}}, 1)
	a.SetHelmet(helmet)
	a.SetBoots(boots)
	_ = a.Inventory().Swap(0, 3)
	if _, ok := a.Helmet().Item().(item.Helmet); !ok {
		t.Fatalf("helmet slot mutated on rejected swap: %v", a.Helmet())
	}
	if _, ok := a.Boots().Item().(item.Boots); !ok {
		t.Fatalf("boots slot mutated on rejected swap: %v", a.Boots())
	}
}

func TestRemoveItemFuncNonPositiveCount(t *testing.T) {
	inv := New(2, nil)
	_ = inv.SetItem(0, item.NewStack(item.Apple{}, 5))
	for _, n := range []int{0, -1, -100} {
		if err := inv.RemoveItemFunc(n, func(item.Stack) bool { return true }); err != nil {
			t.Fatalf("RemoveItemFunc(%d) returned error: %v", n, err)
		}
		got, _ := inv.Item(0)
		if got.Count() != 5 {
			t.Fatalf("RemoveItemFunc(%d) mutated slot 0 count to %d, want 5", n, got.Count())
		}
	}
}
