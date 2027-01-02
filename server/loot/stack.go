package loot

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

func makeStack(e entry, c *Context) (item.Stack, error) {
	id := e.Name
	if id == "" {
		id, _ = e.Value.(string)
	}
	if id == "" {
		return item.Stack{}, fmt.Errorf("loot item entry has no name")
	}
	// Handlers read the decoded modifiers. Only the combined case needs a
	// new slice, since appending to either template could overwrite its tail.
	mods := e.Functions
	if len(mods) == 0 {
		mods = e.Modifier
	} else if len(e.Modifier) != 0 {
		mods = slices.Concat(mods, e.Modifier)
	}
	var components map[string]any
	if len(mods) != 0 {
		components = make(map[string]any)
	}
	return applyModifiers(id, 1, components, mods, c)
}

// applyModifiers runs loot functions on an item given by its Java id, count
// and components, and returns the native stack they leave.
func applyModifiers(id string, count int, components map[string]any, mods []modifier, c *Context) (item.Stack, error) {
	it := lootItem{id: id, count: count, components: components}
	for i := range mods {
		m := &mods[i]
		ok, err := testConditionList(m.Condition, m.Conditions, c)
		if err != nil {
			return item.Stack{}, err
		}
		if !ok {
			continue
		}
		f, ok := lootFunctions[m.Type]
		if !ok {
			return item.Stack{}, fmt.Errorf("unsupported loot modifier %q", m.Type)
		}
		// set_components can install the template's block_state map by
		// reference. copy_state writes properties into that map in place.
		if m.Type == "minecraft:copy_state" && c.BlockState != nil {
			if state, ok := it.components["minecraft:block_state"].(map[string]any); ok {
				it.components["minecraft:block_state"] = maps.Clone(state)
			}
		}
		if it, err = f(it, m, c); err != nil {
			return item.Stack{}, err
		}
		if it.dropped {
			return item.Stack{}, nil
		}
	}
	return it.make(c)
}

// lootFiltered ports FilteredFunction for its use after exploration maps:
// the on_pass or on_fail function runs depending on the item filter, and the
// discard function removes the item.
func lootFiltered(stack item.Stack, raw map[string]any) (item.Stack, error) {
	filter, _ := raw["item_filter"].(map[string]any)
	pass := true
	if predicates, ok := filter["predicates"].(map[string]any); ok {
		for key := range predicates {
			switch key {
			case "minecraft:map_id":
				m, isMap := stack.Item().(item.FilledMap)
				pass = pass && isMap && (m.HasNativeID || m.HasCanonicalID)
			default:
				return item.Stack{}, fmt.Errorf("filtered item predicate %q is unsupported", key)
			}
		}
	}
	branch := "on_fail"
	if pass {
		branch = "on_pass"
	}
	function, ok := raw[branch].(map[string]any)
	if !ok {
		return stack, nil
	}
	if kind, _ := function["type"].(string); kind != "minecraft:discard" {
		return item.Stack{}, fmt.Errorf("filtered function %q is unsupported", kind)
	}
	return item.Stack{}, nil
}

// lootStewEffect ports SetStewEffectFunction: one of the listed effects with
// its duration in seconds, or nil if none are listed.
func lootStewEffect(m modifier, c *Context) (*item.StewType, error) {
	effects, _ := m.Raw["effects"].([]any)
	if len(effects) == 0 {
		return nil, nil
	}
	entry, _ := effects[c.Random.NextInt(int32(len(effects)))].(map[string]any)
	id, _ := entry["type"].(string)
	stew, ok := item.StewTypeFromEffect(id)
	if !ok {
		return nil, fmt.Errorf("set_stew_effect references unsupported effect %q", id)
	}
	seconds, err := integerNumber(entry["duration"], c)
	if err != nil {
		return nil, err
	}
	if seconds > 0 {
		stew = stew.WithDuration(time.Duration(seconds) * time.Second)
	}
	return &stew, nil
}

// lootExplorationMap ports ExplorationMapFunction: a map, empty or one of
// Java's named map items, becomes a map to the nearest structure of the
// destination tag around the loot origin, and stays unmapped if there is
// none.
func lootExplorationMap(stack item.Stack, raw map[string]any, c *Context) (item.Stack, error) {
	var target item.FilledMap
	switch m := stack.Item().(type) {
	case item.FilledMap:
		target = m
	case item.EmptyMap:
	default:
		return stack, nil
	}
	if c.Tx == nil {
		return stack, nil
	}
	destination, _ := raw["destination"].(string)
	if destination == "" {
		destination = "minecraft:on_treasure_maps"
	}
	decorationName, _ := raw["decoration"].(string)
	if decorationName == "" {
		decorationName = "minecraft:mansion"
	}
	decoration, ok := world.MapDecorationTypeFromName(decorationName)
	if !ok {
		return item.Stack{}, fmt.Errorf("exploration_map has unsupported decoration %q", decorationName)
	}
	zoom, searchRadius, skipKnown := 2.0, 50.0, true
	if v, ok := raw["zoom"].(float64); ok {
		zoom = v
	}
	if v, ok := raw["search_radius"].(float64); ok {
		searchRadius = v
	}
	if v, ok := raw["skip_existing_chunks"].(bool); ok {
		skipKnown = v
	}
	data, found, err := c.Tx.CreateExplorationMap(cube.PosFromVec3(c.Origin), destination, decoration, uint8(zoom), int(searchRadius), skipKnown)
	if errors.Is(err, world.ErrMapDataUnavailable) {
		// A world without map storage cannot hold the map, as if no
		// structure were found.
		return stack, nil
	}
	if err != nil || !found {
		return stack, err
	}
	target.NativeID, target.HasNativeID, target.CanonicalID, target.HasCanonicalID = data.ID, true, data.CanonicalID, data.HasCanonicalID
	return stack.WithItem(target), nil
}

func lootEnchantmentLevel(stack item.Stack, id string) int {
	want := normalize(id)
	for _, e := range stack.Enchantments() {
		if item.CanonicalEnchantmentID(e.Type()) == want {
			return e.Level()
		}
	}
	return 0
}

func registeredEnchantmentType(id string) (item.EnchantmentType, bool) {
	want := normalize(id)
	for _, enchantment := range item.Enchantments() {
		if item.CanonicalEnchantmentID(enchantment) == want {
			return enchantment, true
		}
	}
	return nil, false
}

func applyBonus(count int, m modifier, c *Context) int {
	level := lootEnchantmentLevel(c.ToolStack, m.Enchantment)
	params, _ := m.Raw["parameters"].(map[string]any)
	switch m.Formula {
	case "minecraft:ore_drops":
		if level <= 0 {
			return count
		}
		bound := clampInt32Bound(int64(level) + 2)
		return count * (max(0, int(c.Random.NextInt(bound))-1) + 1)
	case "minecraft:uniform_bonus_count":
		if level <= 0 {
			return count
		}
		bonusSrc := m.Multiplier
		if params != nil {
			if v, ok := params["bonusMultiplier"]; ok {
				bonusSrc = v
			}
		}
		bonus, _ := number(bonusSrc, c)
		span := float64(level)*bonus + 1
		if math.IsNaN(span) || math.IsInf(span, 0) || span <= 1 {
			return count
		}
		bound := clampInt32Bound(int64(span))
		return count + int(c.Random.NextInt(bound))
	case "minecraft:binomial_with_bonus_count":
		probSrc := m.Multiplier
		extra := 0
		if params != nil {
			if v, ok := params["probability"]; ok {
				probSrc = v
			}
			if v, ok := params["extra"]; ok {
				extra, _ = integerNumber(v, c)
			}
		}
		probability, _ := number(probSrc, c)
		trials := max(0, extra+level)
		for range trials {
			if c.Random.NextFloat() < float32(probability) {
				count++
			}
		}
		return count
	}
	return count
}
