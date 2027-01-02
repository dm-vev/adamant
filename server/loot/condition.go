package loot

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

// testConditionList checks the singular condition before the list. A failure
// must skip later predicates, including any random draws they would make.
func testConditionList(first *condition, rest []condition, c *Context) (bool, error) {
	if first != nil {
		if ok, err := testCondition(*first, c); err != nil || !ok {
			return ok, err
		}
	}
	return testConditions(rest, c)
}

func testConditions(cs []condition, c *Context) (bool, error) {
	for _, x := range cs {
		ok, e := testCondition(x, c)
		if e != nil || !ok {
			return ok, e
		}
	}
	return true, nil
}

func testCondition(x condition, c *Context) (bool, error) {
	kind := x.Type
	if kind == "" {
		kind = x.Condition
	}
	switch kind {
	case "":
		return true, nil
	case "minecraft:survives_explosion":
		if c.ExplosionRadius <= 0 {
			return true, nil
		}
		return c.Random.NextFloat() <= float32(1/c.ExplosionRadius), nil
	case "minecraft:entity_properties":
		return testEntityPredicate(x, c)
	case "minecraft:damage_source_properties":
		return testDamageSourcePredicate(x, c)
	case "minecraft:random_chance_with_enchanted_bonus":
		// LootItemRandomChanceWithEnchantedBonusCondition: the attacker's
		// enchantment level selects the enchanted chance.
		enchantment, _ := x.Raw["enchantment"].(string)
		level := c.Looting
		if enchantment != "minecraft:looting" || level == 0 {
			level = lootEnchantmentLevel(c.ToolStack, enchantment)
		}
		chance, ok := x.Raw["unenchanted_chance"].(float64)
		if !ok {
			return false, fmt.Errorf("invalid unenchanted chance %T", x.Raw["unenchanted_chance"])
		}
		if level > 0 {
			v, err := levelBasedValue(x.Raw["enchanted_chance"], level)
			if err != nil {
				return false, err
			}
			chance = v
		}
		return c.Random.NextFloat() < float32(chance), nil
	case "minecraft:random_chance":
		return c.Random.NextFloat() < float32(x.Chance), nil
	case "minecraft:location_check":
		return testLocationCheck(x.Predicate, c)
	case "minecraft:killed_by_player":
		return c.PlayerKilled, nil
	case "minecraft:match_tool":
		return matchToolPredicate(x.Predicate, c)
	case "minecraft:all_of":
		return testConditions(x.Terms, c)
	case "minecraft:any_of":
		for _, t := range x.Terms {
			ok, e := testCondition(t, c)
			if e != nil {
				return false, e
			}
			if ok {
				return true, nil
			}
		}
		return false, nil
	case "minecraft:inverted":
		if x.Inverted == nil {
			return false, fmt.Errorf("loot inverted predicate missing term")
		}
		ok, e := testCondition(*x.Inverted, c)
		return !ok, e
	case "minecraft:table_bonus":
		// Java BonusLevelTableCondition: the tool's enchantment level indexes
		// the chance table, clamped to its last entry.
		enchantment, _ := x.Raw["enchantment"].(string)
		chances, ok := x.Raw["chances"].([]any)
		if !ok || len(chances) == 0 {
			return false, fmt.Errorf("loot table_bonus condition has no chances")
		}
		level := min(lootEnchantmentLevel(c.ToolStack, enchantment), len(chances)-1)
		chance, ok := chances[level].(float64)
		if !ok {
			return false, fmt.Errorf("invalid loot table_bonus chance %T", chances[level])
		}
		return c.Random.NextFloat() < float32(chance), nil
	case "minecraft:tool/can_silk_touch":
		return lootEnchantmentLevel(c.ToolStack, "minecraft:silk_touch") > 0, nil
	case "minecraft:tool/can_shear":
		_, ok := c.Tool.(item.Shears)
		if !ok && !c.ToolStack.Empty() {
			_, ok = c.ToolStack.Item().(item.Shears)
		}
		return ok, nil
	case "minecraft:match_block":
		return testMatchBlock(x.Raw, c)
	default:
		return false, fmt.Errorf("unsupported loot condition %q", kind)
	}
}

// testMatchBlock ports MatchBlock: the block of the context is one of the
// listed blocks or tag and its Java state properties match the exact values
// or ranges given.
func testMatchBlock(raw map[string]any, c *Context) (bool, error) {
	name := c.Block
	properties := map[string]any{}
	if c.BlockState != nil {
		state, err := world.CanonicalStateOf(c.BlockState)
		if err != nil {
			return false, err
		}
		name, properties = state.Name, state.Properties
	}
	if name == "" {
		return false, nil
	}
	if blocks, ok := raw["blocks"]; ok {
		matched, err := blockInSet(blocks, name)
		if err != nil || !matched {
			return false, err
		}
	}
	wanted, _ := raw["state"].(map[string]any)
	for key, want := range wanted {
		have, ok := properties[key]
		if !ok {
			return false, nil
		}
		value := fmt.Sprint(have)
		switch w := want.(type) {
		case string:
			if value != w {
				return false, nil
			}
		case map[string]any:
			n, err := strconv.Atoi(value)
			if err != nil {
				return false, nil
			}
			if lo, ok := w["min"].(string); ok {
				if bound, err := strconv.Atoi(lo); err != nil || n < bound {
					return false, nil
				}
			}
			if hi, ok := w["max"].(string); ok {
				if bound, err := strconv.Atoi(hi); err != nil || n > bound {
					return false, nil
				}
			}
		default:
			return false, fmt.Errorf("invalid match_block state value %T", want)
		}
	}
	return true, nil
}

// blockInSet reports whether the Java block is in a holder set: one block, a
// list of blocks or a #tag.
func blockInSet(set any, name string) (bool, error) {
	switch s := set.(type) {
	case string:
		if tag, ok := strings.CutPrefix(s, "#"); ok {
			return gamedata.BlockTagContains(tag, name)
		}
		return normalize(s) == normalize(name), nil
	case []any:
		for _, entry := range s {
			if id, ok := entry.(string); ok && normalize(id) == normalize(name) {
				return true, nil
			}
		}
		return false, nil
	}
	return false, fmt.Errorf("invalid block set %T", set)
}

func testLocationCheck(raw any, c *Context) (bool, error) {
	predicate, ok := raw.(map[string]any)
	if !ok {
		return false, fmt.Errorf("invalid loot location predicate %T", raw)
	}
	biomes, ok := predicate["biomes"]
	if !ok || c.Biome == "" {
		return false, nil
	}
	match := func(value any) (bool, error) {
		name, ok := value.(string)
		if !ok {
			return false, fmt.Errorf("invalid loot biome predicate %T", value)
		}
		if strings.HasPrefix(name, "#") {
			return false, fmt.Errorf("unsupported loot biome tag %q", name)
		}
		return normalize(name) == normalize(c.Biome), nil
	}
	switch values := biomes.(type) {
	case string:
		return match(values)
	case []any:
		for _, value := range values {
			matched, err := match(value)
			if err != nil || matched {
				return matched, err
			}
		}
		return false, nil
	default:
		return false, fmt.Errorf("invalid loot biome predicate %T", biomes)
	}
}

func testEntityPredicate(x condition, c *Context) (bool, error) {
	predicate, ok := x.Predicate.(map[string]any)
	if !ok {
		return false, fmt.Errorf("invalid entity predicate %T", x.Predicate)
	}
	if e := entityFor(x.Entity, c); e != nil {
		return matchEntity(e, predicate, c)
	}
	// Callers without a live entity describe it by type and properties.
	entityPresent := false
	switch x.Entity {
	case "this":
		entityPresent = c.Entity != "" || c.EntityProperties != nil || c.EntityNBT != nil
	case "attacker", "direct_attacker":
		entityPresent = c.SourceEntityType != ""
	}
	if !entityPresent {
		return false, nil
	}
	for key, want := range predicate {
		switch key {
		case "minecraft:type_specific":
			m, ok := want.(map[string]any)
			if !ok {
				return false, fmt.Errorf("invalid type-specific entity predicate %T", want)
			}
			fishing, ok := m["minecraft:fishing_hook"]
			if !ok {
				return false, fmt.Errorf("unsupported type-specific entity predicate")
			}
			actual := c.SourceEntityType
			if x.Entity == "this" && c.Entity != "" {
				actual = c.Entity
			}
			if actual == "" {
				return false, fmt.Errorf("fishing-hook entity predicate requires entity type context")
			}
			if normalize(actual) != "minecraft:fishing_hook" {
				return false, nil
			}
			f, ok := fishing.(map[string]any)
			if !ok {
				return false, fmt.Errorf("invalid fishing-hook predicate %T", fishing)
			}
			open, ok := f["in_open_water"]
			if !ok {
				return false, fmt.Errorf("unsupported fishing-hook predicate")
			}
			expected, ok := open.(bool)
			if !ok {
				return false, fmt.Errorf("invalid fishing-hook open-water value %T", open)
			}
			if c.OpenWater != expected {
				return false, nil
			}
		case "minecraft:entity_type":
			name, ok := want.(string)
			if !ok {
				return false, fmt.Errorf("unsupported entity type predicate %T", want)
			}
			actual := c.SourceEntityType
			if x.Entity == "this" && c.Entity != "" {
				actual = c.Entity
			}
			if actual == "" {
				return false, fmt.Errorf("entity type predicate requires entity type context")
			}
			if strings.HasPrefix(name, "#") {
				if in, err := gamedata.EntityTypeTagContains(name[1:], normalize(actual)); err != nil || !in {
					return false, err
				}
			} else if normalize(actual) != normalize(name) {
				return false, nil
			}
		default:
			if c.EntityProperties == nil {
				return false, fmt.Errorf("entity predicate %q requires properties not provided by loot context", key)
			}
			actual, ok := c.EntityProperties[key]
			if !ok || !equalJSON(want, actual) {
				return false, nil
			}
		}
	}
	return true, nil
}

func equalJSON(a, b any) bool {
	switch av := a.(type) {
	case map[string]any:
		bv, ok := b.(map[string]any)
		if !ok || len(av) != len(bv) {
			return false
		}
		for k, v := range av {
			w, ok := bv[k]
			if !ok || !equalJSON(v, w) {
				return false
			}
		}
		return true
	case []any:
		bv, ok := b.([]any)
		if !ok || len(av) != len(bv) {
			return false
		}
		for i, v := range av {
			if !equalJSON(v, bv[i]) {
				return false
			}
		}
		return true
	default:
		return fmt.Sprint(a) == fmt.Sprint(b)
	}
}
