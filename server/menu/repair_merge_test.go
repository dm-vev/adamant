package menu

import (
	"testing"

	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

type asymmetricEnchant struct {
	name          string
	rejectPartner item.EnchantmentType
}

func (e asymmetricEnchant) Name() string                      { return e.name }
func (asymmetricEnchant) MaxLevel() int                       { return 5 }
func (asymmetricEnchant) Cost(level int) (int, int)           { return level, level + 1 }
func (asymmetricEnchant) Rarity() item.EnchantmentRarity      { return item.EnchantmentRarityCommon }
func (asymmetricEnchant) CompatibleWithItem(world.Item) bool  { return true }
func (e asymmetricEnchant) CompatibleWithEnchantment(t item.EnchantmentType) bool {
	return t != e.rejectPartner
}

func TestMergeEnchantmentsChecksMutualCompatibility(t *testing.T) {
	// existing rejects incoming, while incoming claims to accept existing.
	incoming := asymmetricEnchant{name: "incoming"}
	existing := asymmetricEnchant{name: "existing", rejectPartner: incoming}
	input := item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1).WithForcedEnchantments(item.NewEnchantment(existing, 1))
	material := item.NewStack(item.EnchantedBook{}, 1).WithForcedEnchantments(item.NewEnchantment(incoming, 1))

	_, hasCompatible, hasIncompatible, cost := mergeEnchantments(input, material, input, 0, true, false)
	if hasCompatible || !hasIncompatible || cost != 1 {
		t.Fatalf("mergeEnchantments = (compat=%v, incompat=%v, cost=%d), want (false, true, 1)", hasCompatible, hasIncompatible, cost)
	}
}
