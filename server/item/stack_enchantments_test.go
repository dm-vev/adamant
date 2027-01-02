package item_test

import (
	"testing"

	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
)

func TestStackUnbreakableAndForcedEnchantments(t *testing.T) {
	sword := item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1)
	unbreakable := sword.AsUnbreakable()
	if sword.Comparable(unbreakable) {
		t.Fatal("Comparable ignored unbreakable flag")
	}
	if !unbreakable.Comparable(sword.AsUnbreakable()) {
		t.Fatal("identical unbreakable stacks should be comparable")
	}

	// WithItem preserves forced enchantments and unbreakable even when damage >= new max durability.
	forced := item.NewStack(item.Sword{Tier: item.ToolTierDiamond}, 1).
		Damage(1000).
		AsUnbreakable().
		WithForcedEnchantments(item.NewEnchantment(enchantment.Protection, 2))
	iron := forced.WithItem(item.Sword{Tier: item.ToolTierIron})
	if !iron.Unbreakable() || iron.Empty() {
		t.Fatalf("WithItem lost unbreakable item: %v", iron)
	}
	if e, ok := iron.Enchantment(enchantment.Protection); !ok || e.Level() != 2 {
		t.Fatalf("WithItem dropped forced enchantment: %v", iron.Enchantments())
	}

	// ReadTag reads Unbreakable before Damage so high damage does not destroy an unbreakable item.
	tag := map[string]any{"Damage": int32(50000), "Unbreakable": uint8(1)}
	decoded := item.ReadTag(tag, item.NewStack(item.Pickaxe{Tier: item.ToolTierIron}, 1))
	if decoded.Empty() || !decoded.Unbreakable() {
		t.Fatalf("ReadTag destroyed unbreakable item: %v", decoded)
	}
}

func TestUnbreakingReduceNonPositiveLevel(t *testing.T) {
	pick := item.Pickaxe{Tier: item.ToolTierIron}
	for _, lvl := range []int{0, -1, -5} {
		if got := enchantment.Unbreaking.Reduce(pick, lvl, 10); got != 10 {
			t.Fatalf("Reduce(level=%d, amount=10) = %d, want 10", lvl, got)
		}
	}
}
