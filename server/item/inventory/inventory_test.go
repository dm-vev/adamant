package inventory

import (
	"testing"

	"github.com/dm-vev/adamant/server/item"
)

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

	// An existing stack in a disallowed slot must be skipped during merging.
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

	// The validator also applies to empty slots.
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
	// Restrict slot 1 to diamonds.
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

	// Swapping would place an apple into the restricted slot.
	// A rejected swap leaves both slots unchanged.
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

	// Armour slots follow the same rule.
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
