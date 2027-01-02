package entity

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/potion"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

func (v *Villager) ensureVillagerOffers() error {
	b := v.behaviour()
	if b.offersGenerated {
		return nil
	}
	if b.profession == "" || b.profession == "minecraft:none" || b.profession == "minecraft:nitwit" || b.level < 1 || b.level > 5 {
		b.offersGenerated = true
		return nil
	}
	if v.tx == nil {
		return fmt.Errorf("villager trade generation requires an active world transaction")
	}
	start := len(b.offers)
	if err := v.addVillagerTradeLevel(b.level); err != nil {
		b.offers = b.offers[:start]
		return err
	}
	b.offersGenerated = true
	return nil
}

func (v *Villager) addVillagerTradeLevel(level int) error {
	b := v.behaviour()
	if level < 1 || level > 5 || b.profession == "" || b.profession == "minecraft:none" || b.profession == "minecraft:nitwit" {
		return nil
	}
	offers, err := appendTradeSetOffers(v.tradeContext(), fmt.Sprintf("%s/level_%d", b.profession, level), level-1, b.offers)
	if err != nil {
		return err
	}
	b.offers = offers
	return nil
}

// tradeContext carries what Java's villager trade loot context reads from the
// merchant: the world, the merchant entity, its origin and villager variant.
type tradeContext struct {
	tx      *world.Tx
	id      uuid.UUID
	pos     mgl64.Vec3
	variant string
}

func (v *Villager) tradeContext() tradeContext {
	return tradeContext{tx: v.tx, id: v.H().UUID(), pos: v.Position(), variant: v.Variant()}
}

// appendTradeSetOffers ports AbstractVillager.addOffersFromTradeSet: it rolls
// the set's number of offers from its trade tag and appends them to offers
// with the zero-based Bedrock trade tier.
func appendTradeSetOffers(ctx tradeContext, setName string, tier int, offers []MerchantOffer) ([]MerchantOffer, error) {
	assets := loadVillagerTradeAssets()
	set, ok := assets.TradeSets[setName]
	if !ok || set.Amount <= 0 {
		return offers, nil
	}
	tagName := strings.TrimPrefix(set.Trades, "#")
	if _, ok := assets.TradeTags[tagName]; !ok {
		return offers, nil
	}
	choices := villagerTagValues(assets.TradeTags, tagName, make(map[string]bool))
	if len(choices) == 0 {
		return offers, nil
	}
	random := vanilla.NewXoroshiroRandom(villagerTradeSeed(ctx, set.RandomSequence))
	for made := 0; made < set.Amount && len(choices) != 0; {
		index := int(random.NextInt(int32(len(choices))))
		tradeName := choices[index]
		definition, exists := assets.Trades[tradeName]
		offer, valid := MerchantOffer{}, false
		if exists {
			var err error
			offer, valid, err = makeMerchantOffer(ctx, definition, tier, assets, &random)
			if err != nil {
				return nil, err
			}
		}
		if valid {
			offers = append(offers, offer)
			made++
			if !set.AllowDuplicates {
				choices = append(choices[:index], choices[index+1:]...)
			}
		} else {
			choices = append(choices[:index], choices[index+1:]...)
		}
	}
	return offers, nil
}
func villagerTradeSeed(ctx tradeContext, sequence string) int64 {
	seed := uint64(ctx.tx.World().Seed())
	for _, value := range ctx.id {
		seed = (seed ^ uint64(value)) * 0x100000001b3
	}
	for _, value := range []byte(sequence) {
		seed = (seed ^ uint64(value)) * 0x100000001b3
	}
	seed ^= uint64(int64(math.Floor(ctx.pos[0]))) * 0x9e3779b97f4a7c15
	seed ^= uint64(int64(math.Floor(ctx.pos[2]))) * 0xc2b2ae3d27d4eb4f
	return int64(seed)
}

func makeMerchantOffer(ctx tradeContext, def villagerTrade, tier int, assets *villagerTradeAssets, random *vanilla.Random) (MerchantOffer, bool, error) {
	if !villagerTradePredicate(def.MerchantPredicate, ctx.variant) {
		return MerchantOffer{}, false, nil
	}
	output, err := villagerTradeOutputStack(def.Gives)
	if err != nil || output.Empty() {
		return MerchantOffer{}, false, nil
	}
	additionalCost := 0
	if len(def.GivenItemModifier) != 0 {
		var modifiers []map[string]any
		if err := json.Unmarshal(def.GivenItemModifier, &modifiers); err != nil {
			var modifier map[string]any
			if json.Unmarshal(def.GivenItemModifier, &modifier) != nil {
				return MerchantOffer{}, false, nil
			}
			modifiers = []map[string]any{modifier}
		}
		var valid bool
		for _, modifier := range modifiers {
			output, additionalCost, valid, err = applyVillagerItemModifier(ctx, output, additionalCost, modifier, assets, random)
			if err != nil {
				return MerchantOffer{}, false, err
			}
			if !valid {
				return MerchantOffer{}, false, nil
			}
		}
	}
	if output.Empty() {
		return MerchantOffer{}, false, nil
	}
	if def.DoubleTradeEnchants != "" && villagerOfferHasTaggedEnchantment(output, strings.TrimPrefix(def.DoubleTradeEnchants, "#"), assets) {
		additionalCost *= 2
	}
	input, valid := villagerTradeCostStack(def.Wants, additionalCost)
	if !valid {
		return MerchantOffer{}, false, nil
	}
	var secondary item.Stack
	if def.AdditionalWants != nil {
		secondary, valid = villagerTradeCostStack(*def.AdditionalWants, 0)
		if !valid {
			return MerchantOffer{}, false, nil
		}
	}
	maxUses, xp := 4, 1
	if def.MaxUses != nil {
		maxUses = *def.MaxUses
	}
	if def.XP != nil {
		xp = *def.XP
	}
	if maxUses < 1 {
		maxUses = 1
	}
	if xp < 0 {
		xp = 0
	}
	return MerchantOffer{Input: input, SecondaryInput: secondary, Output: output, MaxUses: maxUses, XP: xp,
		RewardXP: true, PriceMultiplier: max(0, def.ReputationDiscount), Tier: tier}, true, nil
}

func villagerTradeCostStack(cost villagerTradeCost, addition int) (item.Stack, bool) {
	count := cost.Count
	if count == 0 {
		count = 1
	}
	it, ok := worldItemForVillagerTrade(cost.ID)
	if !ok {
		return item.Stack{}, false
	}
	count = max(0, min(count+addition, item.NewStack(it, 1).MaxCount()))
	if count == 0 {
		return item.Stack{}, false
	}
	data := map[string]any{"id": cost.ID, "count": count}
	if cost.Components != nil {
		data["components"] = cost.Components
	}
	stack, err := item.StackFromStructureNBT(data)
	return stack, err == nil && !stack.Empty()
}

func villagerTradeOutputStack(data map[string]any) (item.Stack, error) {
	id := stringValue(data["id"])
	if id == "minecraft:tipped_arrow" {
		count := number(data["count"])
		if count < 1 {
			count = 1
		}
		return item.NewStack(item.Arrow{Tip: potion.Water()}, count), nil
	}
	return item.StackFromStructureNBT(data)
}
func worldItemForVillagerTrade(id string) (world.Item, bool) {
	return world.ItemByName(id, 0)
}

func villagerTradePredicate(predicate map[string]any, variant string) bool {
	if len(predicate) == 0 {
		return true
	}
	condition, _ := predicate["predicate"].(map[string]any)
	predicates, _ := condition["minecraft:predicates"].(map[string]any)
	wanted, exists := predicates["minecraft:villager/variant"]
	if !exists {
		return false
	}
	switch value := wanted.(type) {
	case string:
		return value == variant
	case []any:
		for _, item := range value {
			if item == variant {
				return true
			}
		}
	}
	return false
}

func applyVillagerItemModifier(ctx tradeContext, stack item.Stack, additionalCost int, modifier map[string]any, assets *villagerTradeAssets, random *vanilla.Random) (item.Stack, int, bool, error) {
	kind, _ := modifier["type"].(string)
	switch kind {
	case "minecraft:enchant_randomly":
		options, _ := modifier["options"].(string)
		candidates := villagerEnchantmentsForTag(strings.TrimPrefix(options, "#"), assets)
		if len(candidates) == 0 {
			return stack, additionalCost, false, nil
		}
		enchantment := candidates[random.NextInt(int32(len(candidates)))]
		if enchantment.MaxLevel() < 1 {
			return stack, additionalCost, false, nil
		}
		level := 1 + int(random.NextInt(int32(enchantment.MaxLevel())))
		stack = stack.WithEnchantments(item.NewEnchantment(enchantment, level))
		if boolValue(modifier["include_additional_cost_component"]) {
			additionalCost += 2 + int(random.NextInt(int32(5+level*10))) + 3*level
		}
		return stack, additionalCost, len(stack.Enchantments()) != 0, nil
	case "minecraft:enchant_with_levels":
		levels, _ := modifier["levels"].(map[string]any)
		minLevel, maxLevel := number(levels["min"]), number(levels["max"])
		if maxLevel < minLevel {
			return stack, additionalCost, false, nil
		}
		baseLevel := minLevel + int(random.NextInt(int32(maxLevel-minLevel+1)))
		stack, ok := enchantVillagerEquipment(stack, baseLevel, strings.TrimPrefix(stringValue(modifier["options"]), "#"), assets, random)
		if !ok {
			return stack, additionalCost, false, nil
		}
		if boolValue(modifier["include_additional_cost_component"]) && baseLevel > 0 {
			additionalCost += baseLevel
		}
		return stack, additionalCost, true, nil
	case "minecraft:exploration_map":
		mapStack, valid, err := villagerExplorationMap(ctx, stack, modifier)
		if err != nil {
			return stack, additionalCost, false, err
		}
		return mapStack, additionalCost, valid, nil
	case "minecraft:filtered":
		return stack, additionalCost, villagerItemFilter(stack, modifier["item_filter"]), nil
	case "minecraft:set_random_dyes":
		return villagerSetRandomDyes(stack, random), additionalCost, true, nil
	case "minecraft:set_stew_effect":
		return villagerSetStewEffect(modifier["effects"], random), additionalCost, true, nil
	case "minecraft:set_potion":
		return villagerSetPotion(stack, stringValue(modifier["id"])), additionalCost, true, nil
	case "minecraft:set_random_potion":
		tag := strings.TrimPrefix(stringValue(modifier["options"]), "#")
		options, ok := assets.PotionTags[tag]
		if !ok || len(options.Values) == 0 {
			return item.Stack{}, additionalCost, false, nil
		}
		potionID := options.Values[random.NextInt(int32(len(options.Values)))]
		return villagerSetPotion(stack, potionID), additionalCost, true, nil
	default:
		return stack, additionalCost, false, nil
	}
}
func number(value any) int {
	switch n := value.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int32:
		return int(n)
	}
	return 0
}
func stringValue(value any) string { text, _ := value.(string); return text }
func boolValue(value any) bool     { result, _ := value.(bool); return result }
