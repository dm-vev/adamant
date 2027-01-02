package entity

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"image/color"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/potion"
	"github.com/dm-vev/adamant/server/world"
)

//go:embed villager_trades.json
var villagerTradeJSON []byte

type villagerTradeAssets struct {
	TradeSets       map[string]villagerTradeSet `json:"trade_sets"`
	TradeTags       map[string]villagerTradeTag `json:"trade_tags"`
	Trades          map[string]villagerTrade    `json:"trades"`
	EnchantmentTags map[string]villagerTradeTag `json:"enchantment_tags"`
	PotionTags      map[string]villagerTradeTag `json:"potion_tags"`
}
type villagerTradeSet struct {
	Amount          int    `json:"amount"`
	AllowDuplicates bool   `json:"allow_duplicates"`
	RandomSequence  string `json:"random_sequence"`
	Trades          string `json:"trades"`
}
type villagerTradeTag struct {
	Values []string `json:"values"`
}
type villagerTradeCost struct {
	ID         string         `json:"id"`
	Count      int            `json:"count"`
	Components map[string]any `json:"components"`
}
type villagerTrade struct {
	Wants               villagerTradeCost  `json:"wants"`
	AdditionalWants     *villagerTradeCost `json:"additional_wants"`
	Gives               map[string]any     `json:"gives"`
	MaxUses             *int               `json:"max_uses"`
	XP                  *int               `json:"xp"`
	ReputationDiscount  float32            `json:"reputation_discount"`
	MerchantPredicate   map[string]any     `json:"merchant_predicate"`
	GivenItemModifier   json.RawMessage    `json:"given_item_modifier"`
	DoubleTradeEnchants string             `json:"double_trade_price_enchantments"`
}

var (
	villagerTradeAssetsOnce sync.Once
	villagerTrades          villagerTradeAssets
)

func loadVillagerTradeAssets() *villagerTradeAssets {
	villagerTradeAssetsOnce.Do(func() {
		if err := json.Unmarshal(villagerTradeJSON, &villagerTrades); err != nil {
			panic(fmt.Errorf("decode embedded villager trade assets: %w", err))
		}
	})
	return &villagerTrades
}

func villagerTagValues(tags map[string]villagerTradeTag, name string, visiting map[string]bool) []string {
	if visiting[name] {
		return nil
	}
	tag, ok := tags[name]
	if !ok {
		return nil
	}
	visiting[name] = true
	values := make([]string, 0, len(tag.Values))
	for _, value := range tag.Values {
		if strings.HasPrefix(value, "#") {
			values = append(values, villagerTagValues(tags, strings.TrimPrefix(value, "#"), visiting)...)
			continue
		}
		values = append(values, value)
	}
	delete(visiting, name)
	return values
}

func villagerExplorationMap(ctx tradeContext, stack item.Stack, modifier map[string]any) (item.Stack, bool, error) {
	tx := ctx.tx
	mapItem, ok := stack.Item().(item.FilledMap)
	if !ok {
		return stack, false, nil
	}
	if tx == nil {
		return stack, false, fmt.Errorf("villager exploration map requires an active world transaction")
	}
	destination := strings.TrimPrefix(stringValue(modifier["destination"]), "#")
	if destination == "" {
		return stack, false, fmt.Errorf("villager exploration map has no destination structure tag")
	}
	decorationName := stringValue(modifier["decoration"])
	if decorationName == "" {
		decorationName = "minecraft:woodland_mansion"
	}
	decoration, ok := world.MapDecorationTypeFromName(decorationName)
	if !ok {
		return stack, false, fmt.Errorf("villager exploration map has unsupported decoration %q", decorationName)
	}
	zoom := 2
	if _, exists := modifier["zoom"]; exists {
		zoom = number(modifier["zoom"])
	}
	if zoom < 0 || zoom > 4 {
		return stack, false, fmt.Errorf("villager exploration map zoom %d is outside Java's range", zoom)
	}
	searchRadius := 50
	if _, exists := modifier["search_radius"]; exists {
		searchRadius = number(modifier["search_radius"])
	}
	skipExisting := true
	if configured, exists := modifier["skip_existing_chunks"].(bool); exists {
		skipExisting = configured
	}
	data, found, err := tx.CreateExplorationMap(cube.PosFromVec3(ctx.pos), destination, decoration, uint8(zoom), searchRadius, skipExisting)
	if err != nil || !found {
		return stack, false, err
	}
	mapItem.NativeID, mapItem.HasNativeID = data.ID, true
	mapItem.CanonicalID, mapItem.HasCanonicalID = data.CanonicalID, data.HasCanonicalID
	return stack.WithItem(mapItem), true, nil
}

func villagerItemFilter(stack item.Stack, raw any) bool {
	filter, _ := raw.(map[string]any)
	if items, ok := filter["items"].(string); ok {
		name, _ := stack.Item().EncodeItem()
		if items != name {
			return false
		}
	}
	predicates, _ := filter["predicates"].(map[string]any)
	for name := range predicates {
		switch name {
		case "minecraft:enchantments", "minecraft:stored_enchantments":
			if len(stack.Enchantments()) == 0 {
				return false
			}
		case "minecraft:dyed_color":
			if !villagerStackHasDye(stack) {
				return false
			}
		case "minecraft:map_id":
			mapItem, ok := stack.Item().(item.FilledMap)
			if !ok || !mapItem.HasCanonicalID {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func villagerSetRandomDyes(stack item.Stack, random *vanilla.Random) item.Stack {
	colors := item.Colours()
	count := 1
	for range 2 {
		if random.NextFloat() < .75 {
			count++
		}
	}
	r, g, b, intensity := 0, 0, 0, 0
	for range count {
		c := colors[random.NextInt(int32(len(colors)))].RGBA()
		r += int(c.R)
		g += int(c.G)
		b += int(c.B)
		intensity += max(int(c.R), int(c.G), int(c.B))
	}
	r /= count
	g /= count
	b /= count
	intensity /= count
	maxChannel := max(r, g, b)
	if maxChannel == 0 {
		return stack
	}
	colour := color.RGBA{R: uint8(r * intensity / maxChannel), G: uint8(g * intensity / maxChannel), B: uint8(b * intensity / maxChannel), A: 0xff}
	switch current := stack.Item().(type) {
	case item.Helmet:
		if _, ok := current.Tier.(item.ArmourTierLeather); ok {
			current.Tier = item.ArmourTierLeather{Colour: colour}
			return stack.WithItem(current)
		}
	case item.Chestplate:
		if _, ok := current.Tier.(item.ArmourTierLeather); ok {
			current.Tier = item.ArmourTierLeather{Colour: colour}
			return stack.WithItem(current)
		}
	case item.Leggings:
		if _, ok := current.Tier.(item.ArmourTierLeather); ok {
			current.Tier = item.ArmourTierLeather{Colour: colour}
			return stack.WithItem(current)
		}
	case item.Boots:
		if _, ok := current.Tier.(item.ArmourTierLeather); ok {
			current.Tier = item.ArmourTierLeather{Colour: colour}
			return stack.WithItem(current)
		}
	case item.LeatherHorseArmour:
		components := map[string]any{}
		if raw, ok := stack.Value("java_components_json"); ok {
			if encoded, ok := raw.(string); ok {
				_ = json.Unmarshal([]byte(encoded), &components)
			}
		}
		components["minecraft:dyed_color"] = map[string]any{"rgb": int32(colour.R)<<16 | int32(colour.G)<<8 | int32(colour.B), "show_in_tooltip": true}
		if encoded, err := json.Marshal(components); err == nil {
			return stack.WithValue("java_components_json", string(encoded))
		}
	}
	return stack
}

func villagerStackHasDye(stack item.Stack) bool {
	if raw, ok := stack.Value("java_components_json"); ok {
		if encoded, ok := raw.(string); ok {
			var components map[string]any
			if json.Unmarshal([]byte(encoded), &components) == nil {
				if _, exists := components["minecraft:dyed_color"]; exists {
					return true
				}
			}
		}
	}
	switch current := stack.Item().(type) {
	case item.Helmet:
		_, ok := current.Tier.(item.ArmourTierLeather)
		return ok
	case item.Chestplate:
		_, ok := current.Tier.(item.ArmourTierLeather)
		return ok
	case item.Leggings:
		_, ok := current.Tier.(item.ArmourTierLeather)
		return ok
	case item.Boots:
		_, ok := current.Tier.(item.ArmourTierLeather)
		return ok
	case item.LeatherHorseArmour:
		return false
	default:
		return false
	}
}

func villagerSetStewEffect(effects any, random *vanilla.Random) item.Stack {
	name := ""
	var duration time.Duration
	if list, ok := effects.([]any); ok && len(list) > 0 {
		row, _ := list[random.NextInt(int32(len(list)))].(map[string]any)
		name = stringValue(row["type"])
		duration = time.Duration(number(row["duration"])) * time.Second
	}
	stew, ok := item.StewTypeFromEffect(name)
	if !ok {
		return item.Stack{}
	}
	if duration > 0 {
		stew = stew.WithDuration(duration)
	}
	return item.NewSuspiciousStewStack(stew)
}

func villagerSetPotion(stack item.Stack, id string) item.Stack {
	value, ok := potion.FromID(id)
	if !ok {
		return item.Stack{}
	}
	switch stack.Item().(type) {
	case item.Potion:
		return stack.WithItem(item.Potion{Type: value})
	case item.Arrow:
		return stack.WithItem(item.Arrow{Tip: value})
	default:
		return item.Stack{}
	}
}

func enchantVillagerEquipment(stack item.Stack, level int, tag string, assets *villagerTradeAssets, random *vanilla.Random) (item.Stack, bool) {
	value, ok := stack.Item().(item.Enchantable)
	if !ok || value.EnchantmentValue() <= 0 {
		return stack, false
	}
	level += 1 + int(random.NextInt(int32(value.EnchantmentValue()/4+1))) + int(random.NextInt(int32(value.EnchantmentValue()/4+1)))
	span := (random.NextFloat() + random.NextFloat() - 1) * .15
	level = max(1, int(math.Floor(float64(level)+float64(level)*float64(span)+.5)))
	candidates := villagerEnchantmentsForTag(tag, assets)
	type choice struct {
		enchant       item.EnchantmentType
		level, weight int
	}
	available := make([]choice, 0, len(candidates))
	for _, enchant := range candidates {
		// EnchantmentHelper.getAvailableEnchantmentResults keeps the primary items of an enchantment, or any item for a book.
		if !item.IsPrimaryItem(enchant, stack.Item()) {
			continue
		}
		for enchantLevel := enchant.MaxLevel(); enchantLevel >= 1; enchantLevel-- {
			minCost, maxCost := enchant.Cost(enchantLevel)
			if level >= minCost && level <= maxCost {
				available = append(available, choice{enchant, enchantLevel, villagerEnchantmentWeight(enchant)})
				break
			}
		}
	}
	selected := make([]item.Enchantment, 0, 2)
	pickWeighted := func() choice {
		weight := 0
		for _, candidate := range available {
			weight += candidate.weight
		}
		pick := int(random.NextInt(int32(weight)))
		for _, candidate := range available {
			pick -= candidate.weight
			if pick < 0 {
				return candidate
			}
		}
		return available[len(available)-1]
	}
	if len(available) != 0 {
		chosen := pickWeighted()
		selected = append(selected, item.NewEnchantment(chosen.enchant, chosen.level))
		// Java rolls before it drops the incompatible enchantments, and
		// halves the cost after each further pick.
		for random.NextInt(50) <= int32(level) {
			remaining := available[:0]
			for _, candidate := range available {
				if chosen.enchant.CompatibleWithEnchantment(candidate.enchant) && candidate.enchant.CompatibleWithEnchantment(chosen.enchant) {
					remaining = append(remaining, candidate)
				}
			}
			available = remaining
			if len(available) == 0 {
				break
			}
			chosen = pickWeighted()
			selected = append(selected, item.NewEnchantment(chosen.enchant, chosen.level))
			level /= 2
		}
	}
	if len(selected) == 0 {
		return stack, false
	}
	return stack.WithEnchantments(selected...), true
}
func villagerEnchantmentWeight(enchant item.EnchantmentType) int {
	switch enchant.Rarity().Name() {
	case "Common":
		return 10
	case "Uncommon":
		return 5
	case "Rare":
		return 2
	case "Very Rare":
		return 1
	default:
		return 1
	}
}

func villagerEnchantmentsForTag(tag string, assets *villagerTradeAssets) []item.EnchantmentType {
	if tag == "" {
		return item.Enchantments()
	}
	values := villagerTagValues(assets.EnchantmentTags, tag, make(map[string]bool))
	allowed := make(map[string]struct{}, len(values))
	for _, name := range values {
		allowed[name] = struct{}{}
	}
	result := make([]item.EnchantmentType, 0, len(allowed))
	for _, enchant := range item.Enchantments() {
		if _, ok := allowed["minecraft:"+strings.ToLower(strings.ReplaceAll(enchant.Name(), " ", "_"))]; ok {
			result = append(result, enchant)
		}
	}
	return result
}

func villagerOfferHasTaggedEnchantment(stack item.Stack, tag string, assets *villagerTradeAssets) bool {
	allowed := make(map[string]struct{})
	for _, name := range villagerTagValues(assets.EnchantmentTags, tag, make(map[string]bool)) {
		allowed[name] = struct{}{}
	}
	for _, enchant := range stack.Enchantments() {
		if _, ok := allowed["minecraft:"+strings.ToLower(strings.ReplaceAll(enchant.Type().Name(), " ", "_"))]; ok {
			return true
		}
	}
	return false
}
