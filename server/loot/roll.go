package loot

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

const maxLootDepth = 64

// rollCount evaluates providers only after the pool passes its conditions.
// Both top-level and referenced tables round the luck bonus down, even when negative.
func (p *pool) rollCount(c *Context) (int, error) {
	if pass, err := testConditionList(p.Condition, p.Conditions, c); err != nil || !pass {
		return 0, err
	}
	rolls, err := integerNumber(p.Rolls, c)
	if err != nil {
		return 0, err
	}
	bonus, err := number(p.BonusRolls, c)
	if err != nil {
		return 0, err
	}
	// Check the Java int bound before converting, so an extreme bonus cannot
	// wrap the sum into a very large positive loop count.
	n := float64(rolls) + math.Floor(bonus*c.Luck)
	if math.IsNaN(n) || n <= 0 || len(p.Entries) == 0 {
		return 0, nil
	}
	if n > math.MaxInt32 {
		return 0, fmt.Errorf("loot pool roll count overflows int32")
	}
	return int(n), nil
}

// choose evaluates each condition once in source order. Keep only a reference
// to each eligible entry, with one contiguous range for an expanded tag.
func choose(es []entry, c *Context) ([]entry, error) {
	type option struct {
		entry        *entry
		members      []string
		weight, span int32
	}
	// A single entry is the common case, including children of alternatives.
	opts := make([]option, 0, 1)
	if len(es) > cap(opts) {
		opts = make([]option, 0, len(es))
	}
	var total int32
	for i := range es {
		e := &es[i]
		ok, err := testConditionList(e.Condition, e.Conditions, c)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		w := clampInt32NonNeg(float64(e.Weight) + float64(e.Quality)*c.Luck)
		if w == 0 {
			continue
		}
		var members []string
		count := 1
		if e.Type == "minecraft:tag" && e.Expand {
			members, err = e.tagMembers()
			if err != nil {
				return nil, err
			}
			count = len(members)
			if count == 0 {
				continue
			}
		}
		if count > int((math.MaxInt32-total)/w) {
			return nil, fmt.Errorf("loot entry weight sum overflows int32")
		}
		span := w * int32(count)
		opts = append(opts, option{entry: e, members: members, weight: w, span: span})
		total += span
	}
	if len(opts) == 0 {
		return nil, nil
	}
	// A single eligible item consumes no selection draw. A tag with several
	// members still needs one draw, even if it is the only eligible entry.
	var draw int32
	if len(opts) > 1 || len(opts[0].members) > 1 {
		draw = c.Random.NextInt(total)
	}
	for draw >= opts[0].span {
		draw -= opts[0].span
		opts = opts[1:]
	}
	pick := opts[0]
	if len(pick.members) != 0 {
		return expand(pick.entry.itemOfTag(pick.members[draw/pick.weight]), c)
	}
	return expand(*pick.entry, c)
}

func expand(e entry, c *Context) ([]entry, error) {
	if c.depth >= maxLootDepth {
		return nil, fmt.Errorf("loot table recursion depth limit exceeded")
	}
	children := e.Children
	if len(children) == 0 {
		children = e.Entries
	}
	switch e.Type {
	case "minecraft:item", "minecraft:block":
		return []entry{e}, nil
	case "minecraft:empty":
		return nil, nil
	case "minecraft:tag":
		// A tag entry not expanded yields one of each item of the tag.
		members, err := e.tagMembers()
		if err != nil {
			return nil, err
		}
		out := make([]entry, 0, len(members))
		for _, id := range members {
			out = append(out, e.itemOfTag(id))
		}
		return out, nil
	case "minecraft:loot_table":
		return expandLootTableEntry(e, c)
	case "minecraft:alternatives":
		c.depth++
		defer func() { c.depth-- }()
		for i := range children {
			x, err := choose(children[i:i+1], c)
			if err != nil {
				return nil, err
			}
			if len(x) > 0 {
				return x, nil
			}
		}
		return nil, nil
	case "minecraft:sequence":
		c.depth++
		defer func() { c.depth-- }()
		var out []entry
		for i := range children {
			x, err := choose(children[i:i+1], c)
			if err != nil {
				return nil, err
			}
			if len(x) == 0 {
				return out, nil
			}
			out = append(out, x...)
		}
		return out, nil
	case "minecraft:group":
		c.depth++
		defer func() { c.depth-- }()
		var out []entry
		for i := range children {
			x, err := choose(children[i:i+1], c)
			if err != nil {
				return nil, err
			}
			out = append(out, x...)
		}
		return out, nil
	case "minecraft:dynamic":
		return nil, fmt.Errorf("dynamic loot entry %q requires block entity context", e.Value)
	default:
		return nil, fmt.Errorf("unsupported loot entry type %q", e.Type)
	}
}

func expandLootTableEntry(e entry, c *Context) ([]entry, error) {
	var nested table
	var key string
	if e.Inline != nil {
		nested = *e.Inline
	} else {
		id, ok := e.Value.(string)
		if !ok || id == "" {
			id = e.Name
		}
		if id == "" {
			return nil, fmt.Errorf("loot table entry has invalid value %T", e.Value)
		}
		key = normalize(id)
		if c.visiting[key] {
			return nil, fmt.Errorf("cyclic loot table reference %q", id)
		}
		var exists bool
		nested, exists = tables[key]
		if !exists {
			return nil, fmt.Errorf("loot table entry references missing table %q", id)
		}
	}
	c.depth++
	defer func() { c.depth-- }()
	if key != "" {
		if c.visiting == nil {
			c.visiting = make(map[string]bool)
		}
		c.visiting[key] = true
		defer delete(c.visiting, key)
	}
	var out []entry
	for i := range nested.Pools {
		p := &nested.Pools[i]
		n, err := p.rollCount(c)
		if err != nil {
			return nil, err
		}
		for range n {
			x, err := choose(p.Entries, c)
			if err != nil {
				return nil, err
			}
			out = append(out, withModifiers(x, p.Modifier)...)
		}
	}
	// The nested table's functions, then the reference's own, apply to
	// every item the nested table yields.
	return withModifiers(out, nested.Modifier, e.Functions, e.Modifier), nil
}

// tagMembers returns the items of the item tag of a tag entry in the order
// of the tag.
func (e entry) tagMembers() ([]string, error) {
	tag := e.Items
	if tag == "" {
		tag = e.Name
	}
	members, ok := orderedItemTags[normalize(strings.TrimPrefix(tag, "#"))]
	if !ok {
		return nil, fmt.Errorf("tag loot entry references missing item tag %q", tag)
	}
	return members, nil
}

// itemOfTag returns the item entry a tag entry is for one item of its tag,
// with the functions of the tag entry.
func (e entry) itemOfTag(id string) entry {
	e.Type, e.Name, e.Items, e.Expand = "minecraft:item", id, "", false
	return e
}

// withModifiers returns copies of entries whose items also go through the
// functions passed, in order, after their own.
func withModifiers(entries []entry, extra ...[]modifier) []entry {
	n := 0
	for _, mods := range extra {
		n += len(mods)
	}
	if n == 0 {
		return entries
	}
	out := make([]entry, len(entries))
	for i, e := range entries {
		e.Modifier = slices.Concat(append([][]modifier{e.Modifier}, extra...)...)
		out[i] = e
	}
	return out
}
