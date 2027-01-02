package loot

import (
	"fmt"
	"strings"

	"github.com/dm-vev/adamant/server/item"
)

func matchToolPredicate(raw any, c *Context) (bool, error) {
	if c.ToolStack.Empty() && c.Tool == nil {
		return false, nil
	}
	if raw == nil {
		return true, nil
	}
	var id string
	count := 1
	stack := c.ToolStack
	if !stack.Empty() {
		id, _ = stack.Item().EncodeItem()
		count = stack.Count()
	} else {
		id, _ = c.Tool.EncodeItem()
	}
	predicate, ok := raw.(map[string]any)
	if !ok {
		return false, fmt.Errorf("invalid item predicate %T", raw)
	}
	if items, ok := predicate["items"]; ok {
		matches := false
		switch value := items.(type) {
		case string:
			if strings.HasPrefix(value, "#") {
				matches = itemInTag(id, value[1:])
			} else {
				matches = normalize(id) == normalize(value)
			}
		case []any:
			for _, v := range value {
				name, ok := v.(string)
				if !ok {
					return false, fmt.Errorf("invalid item predicate item %T", v)
				}
				if strings.HasPrefix(name, "#") {
					matches = matches || itemInTag(id, name[1:])
				} else {
					matches = matches || normalize(id) == normalize(name)
				}
			}
		default:
			return false, fmt.Errorf("invalid item predicate items %T", items)
		}
		if !matches {
			return false, nil
		}
	}
	if countRange, ok := predicate["count"]; ok {
		matches, err := matchesIntRange(countRange, count)
		if err != nil {
			return false, err
		}
		if !matches {
			return false, nil
		}
	}
	if components, ok := predicate["components"]; ok {
		if stack.Empty() {
			return false, nil
		}
		match, err := matchItemComponents(components, stack)
		if err != nil || !match {
			return match, err
		}
	}
	return true, nil
}

func matchesIntRange(raw any, value int) (bool, error) {
	switch r := raw.(type) {
	case float64:
		return value == int(r), nil
	case map[string]any:
		if min, ok := r["min"]; ok {
			n, ok := min.(float64)
			if !ok {
				return false, fmt.Errorf("invalid integer range minimum %T", min)
			}
			if value < int(n) {
				return false, nil
			}
		}
		if max, ok := r["max"]; ok {
			n, ok := max.(float64)
			if !ok {
				return false, fmt.Errorf("invalid integer range maximum %T", max)
			}
			if value > int(n) {
				return false, nil
			}
		}
		return true, nil
	default:
		return false, fmt.Errorf("invalid integer range %T", raw)
	}
}

func matchItemComponents(raw any, stack item.Stack) (bool, error) {
	matchers, ok := raw.(map[string]any)
	if !ok {
		return false, fmt.Errorf("invalid item predicate component matchers %T", raw)
	}
	if exact, ok := matchers["components"]; ok {
		components, ok := exact.(map[string]any)
		if !ok {
			return false, fmt.Errorf("invalid exact item components %T", exact)
		}
		for id, value := range components {
			if id != "minecraft:enchantments" {
				return false, fmt.Errorf("unsupported exact item component %q", id)
			}
			required, ok := value.(map[string]any)
			if !ok {
				return false, fmt.Errorf("invalid exact enchantments component %T", value)
			}
			actual := stack.Enchantments()
			if len(actual) != len(required) {
				return false, nil
			}
			for enchantment, level := range required {
				want, ok := level.(float64)
				if !ok {
					return false, fmt.Errorf("invalid exact enchantment level %T", level)
				}
				if lootEnchantmentLevel(stack, enchantment) != int(want) {
					return false, nil
				}
			}
		}
	}
	if predicates, ok := matchers["predicates"]; ok {
		partial, ok := predicates.(map[string]any)
		if !ok {
			return false, fmt.Errorf("invalid partial item predicates %T", predicates)
		}
		for id, value := range partial {
			if id != "minecraft:enchantments" {
				return false, fmt.Errorf("unsupported item predicate component %q", id)
			}
			list, ok := value.([]any)
			if !ok {
				return false, fmt.Errorf("invalid enchantment subpredicate list %T", value)
			}
			for _, rawPredicate := range list {
				predicate, ok := rawPredicate.(map[string]any)
				if !ok {
					return false, fmt.Errorf("invalid enchantment subpredicate %T", rawPredicate)
				}
				matches, err := matchesEnchantmentSubpredicate(predicate, stack)
				if err != nil || !matches {
					return matches, err
				}
			}
		}
	}
	for key := range matchers {
		if key != "components" && key != "predicates" {
			return false, fmt.Errorf("unsupported item predicate matcher %q", key)
		}
	}
	return true, nil
}

func matchesEnchantmentSubpredicate(predicate map[string]any, stack item.Stack) (bool, error) {
	var allowed []string
	if raw, ok := predicate["enchantments"]; ok {
		switch value := raw.(type) {
		case string:
			allowed = []string{value}
		case []any:
			for _, v := range value {
				name, ok := v.(string)
				if !ok {
					return false, fmt.Errorf("invalid enchantment predicate item %T", v)
				}
				allowed = append(allowed, name)
			}
		default:
			return false, fmt.Errorf("invalid enchantment predicate item set %T", raw)
		}
	}
	var levelRange any
	if raw, ok := predicate["levels"]; ok {
		levelRange = raw
	}
	for key := range predicate {
		if key != "enchantments" && key != "levels" {
			return false, fmt.Errorf("unsupported enchantment subpredicate field %q", key)
		}
	}
	if len(allowed) == 0 && levelRange == nil {
		return len(stack.Enchantments()) != 0, nil
	}
	if len(allowed) == 0 {
		for _, enchantment := range stack.Enchantments() {
			match, err := matchesIntRange(levelRange, enchantment.Level())
			if err != nil {
				return false, err
			}
			if match {
				return true, nil
			}
		}
		return false, nil
	}
	for _, name := range allowed {
		tag := strings.HasPrefix(name, "#")
		var tagMembers map[string]struct{}
		if tag {
			var err error
			tagMembers, err = enchantmentTagMembers(strings.TrimPrefix(name, "#"))
			if err != nil {
				return false, err
			}
		} else if !enchantmentKnown(name) {
			return false, fmt.Errorf("unknown registered enchantment %q", name)
		}
		for _, enchanted := range stack.Enchantments() {
			id := item.CanonicalEnchantmentID(enchanted.Type())
			matches := false
			if tag {
				_, matches = tagMembers[id]
			} else {
				matches = normalize(name) == id
			}
			if !matches {
				continue
			}
			if levelRange == nil {
				return true, nil
			}
			matches, err := matchesIntRange(levelRange, enchanted.Level())
			if err != nil {
				return false, err
			}
			if matches {
				return true, nil
			}
		}
	}
	return false, nil
}
