package world

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// The Java block-state codec as data. propertyRules maps the properties of
// Java blocks to native palette properties and back, and blockRules names
// the native block of a Java state and the Java block of a native state.
//
// Forward, each Java property takes the first row that selects its block and
// property and does not pass; a property no row takes keeps its name if the
// native block has it, and is unsupported otherwise. Rows with set then fill
// native properties. In reverse, each native property takes the first row
// with back that selects its block and key; a key no row takes keeps its name
// unless it is namespaced. Rows with restore then fill the Java properties
// the forward direction consumed.

// stateSel selects blocks by name.
type stateSel func(name string) bool

// blocks selects the named vanilla blocks.
func blocks(names ...string) stateSel {
	qualified := make([]string, len(names))
	for i, name := range names {
		qualified[i] = "minecraft:" + name
	}
	return func(name string) bool { return slices.Contains(qualified, name) }
}

// blocksWithPrefix selects the vanilla blocks whose name starts with p.
func blocksWithPrefix(p string) stateSel {
	p = "minecraft:" + p
	return func(name string) bool { return strings.HasPrefix(name, p) }
}

// blocksWithSuffix selects the blocks whose name ends with one of suffixes.
func blocksWithSuffix(suffixes ...string) stateSel {
	return func(name string) bool {
		for _, s := range suffixes {
			if strings.HasSuffix(name, s) {
				return true
			}
		}
		return false
	}
}

// blocksContaining selects the blocks whose name contains s.
func blocksContaining(s string) stateSel {
	return func(name string) bool { return strings.Contains(name, s) }
}

// or selects the blocks either selects.
func (s stateSel) or(other stateSel) stateSel {
	return func(name string) bool { return s(name) || other(name) }
}

func (s stateSel) and(other stateSel) stateSel {
	return func(name string) bool { return s(name) && other(name) }
}

func not(s stateSel) stateSel { return func(name string) bool { return !s(name) } }

// blocksWhere selects blocks by a predicate.
func blocksWhere(f func(string) bool) stateSel { return f }

// ruleCtx is what a row sees of the state it maps. Forward, canonicalProps is the
// Java state and nativeProps the native block's default state; in reverse,
// nativeProps is the native state. out is the map being built.
type ruleCtx struct {
	canonical, native string
	// prop is the Java property and target the native one.
	prop, target   string
	canonicalProps map[string]any
	nativeProps    map[string]any
	out            map[string]any
}

// fail formats a row's message. {v} is the value, {q} the value quoted,
// {block} the Java block, {native} the native block, {prop} the Java property
// and {key} the native property.
func (c ruleCtx) fail(msg string, value any) error {
	r := strings.NewReplacer("{v}", fmt.Sprint(value), "{q}", fmt.Sprintf("%q", value),
		"{block}", c.canonical, "{native}", c.native, "{prop}", c.prop, "{key}", c.target)
	return errors.New("java state codec: " + r.Replace(msg))
}

// alreadyPacked reports whether a previous slot or face encoded the entire
// group. If the input also supplies the native key, its value in out may
// come from schema fallback, so the group must still be validated.
func (c ruleCtx) alreadyPacked() bool {
	return hasProperty(c.out, c.target) && !hasProperty(c.canonicalProps, c.target)
}

// ruleGate says whether a row needs its native property in the native block.
type ruleGate uint8

const (
	// gateNone maps to the native property whether the block has it or not.
	gateNone ruleGate = iota
	// gateBefore applies the row only when the native block has the property.
	gateBefore
	// gateAfter checks the value first, then applies the row only when the
	// native block has the property.
	gateAfter
)

// ruleSignal is what a forward row returns instead of a native value.
type ruleSignal uint8

const (
	// consumed drops the Java property: the native state does not keep it.
	consumed ruleSignal = iota + 1
	// passed leaves the property to the rows after.
	passed
)

// propertyRule is one row of propertyRules.
type propertyRule struct {
	// canonical and onNative select the row by Java and native block, both ways.
	canonical, onNative stateSel
	// when further restricts the row forward.
	when func(c ruleCtx) bool
	// prop is the Java property, matched by prefix when it ends in '*', or
	// props lists several.
	prop  string
	props []string
	// native is the native property, natives the candidates of which the
	// native block's first is taken, and nativePrefix+prop names it.
	native       string
	natives      []string
	nativePrefix string
	gate         ruleGate

	// do maps the Java value forward. It returns the native property when
	// it is not the row's, and the native value, consumed or passed.
	do func(c ruleCtx, value any) (string, any, error)
	// set fills native properties after the Java properties are mapped.
	set func(c ruleCtx) error

	// backKeys lists the native properties back reads, if not native.
	backKeys []string
	// back maps a native value to Java properties.
	back func(c ruleCtx, value any) error
	// restore fills Java properties after the native properties are mapped.
	restore func(c ruleCtx) error
}

func (r *propertyRule) selects(c ruleCtx) bool {
	return (r.canonical == nil || r.canonical(c.canonical)) && (r.onNative == nil || r.onNative(c.native))
}

// matchesProp reports whether the row maps the Java property key forward.
func (r *propertyRule) matchesProp(key string) bool {
	if p, ok := strings.CutSuffix(r.prop, "*"); ok {
		return strings.HasPrefix(key, p)
	}
	return r.prop == key || slices.Contains(r.props, key)
}

// lacks reports whether the native block lacks a property.
func lacks(key string) func(ruleCtx) bool {
	return func(c ruleCtx) bool {
		_, ok := c.nativeProps[key]
		return !ok
	}
}

var (
	// forwardRules lists by Java property the rows that map it, in order.
	forwardRules map[string][]*propertyRule
	// forwardPrefixRules are the rows matching Java properties by prefix.
	forwardPrefixRules []*propertyRule
	// setRules, backRules (by native property), backPrefixRules and
	// restoreRules list the rows of each phase, in order.
	setRules, backPrefixRules, restoreRules []*propertyRule
	backRules                               map[string][]*propertyRule
)

func init() {
	forwardRules = map[string][]*propertyRule{}
	backRules = map[string][]*propertyRule{}
	for i := range propertyRules {
		r := &propertyRules[i]
		if r.do != nil {
			if strings.HasSuffix(r.prop, "*") {
				forwardPrefixRules = append(forwardPrefixRules, r)
			} else if r.prop != "" {
				forwardRules[r.prop] = nil
			}
			for _, key := range r.props {
				forwardRules[key] = nil
			}
		}
		if r.set != nil {
			setRules = append(setRules, r)
		}
		if r.restore != nil {
			restoreRules = append(restoreRules, r)
		}
		if r.back == nil {
			continue
		}
		switch {
		case r.backKeys != nil:
			for _, key := range r.backKeys {
				backRules[key] = append(backRules[key], r)
			}
		case r.native != "":
			backRules[r.native] = append(backRules[r.native], r)
		case r.nativePrefix != "":
			backPrefixRules = append(backPrefixRules, r)
		default:
			panic(fmt.Sprintf("java state rule %d has back but no native property", i))
		}
	}
	// Build each literal's list in table order, including matching prefix
	// rows. Bind native side keys once, leaving the reverse rows unchanged.
	for key := range forwardRules {
		for i := range propertyRules {
			r := &propertyRules[i]
			if r.do == nil || !r.matchesProp(key) {
				continue
			}
			if r.nativePrefix != "" {
				bound := *r
				bound.native = r.nativePrefix + key
				bound.nativePrefix = ""
				r = &bound
			}
			forwardRules[key] = append(forwardRules[key], r)
		}
	}
}

// forward maps one Java property by the first row that takes it.
func (c ruleCtx) forward(key string, value any) (string, any, error) {
	c.prop = key
	rules, literal := forwardRules[key]
	if !literal {
		rules = forwardPrefixRules
	}
	for _, r := range rules {
		if !literal && !r.matchesProp(key) || !r.selects(c) || r.when != nil && !r.when(c) {
			continue
		}
		c.target = r.native
		switch {
		case r.natives != nil:
			if c.target = firstNativeProperty(c.nativeProps, r.natives); c.target == "" {
				continue
			}
		case r.nativePrefix != "":
			c.target = r.nativePrefix + key
		}
		if r.gate == gateBefore && !hasProperty(c.nativeProps, c.target) {
			continue
		}
		target, mapped, err := r.do(c, value)
		if err != nil {
			return "", nil, err
		}
		if mapped == passed {
			continue
		}
		if target == "" {
			target = c.target
		}
		if r.gate == gateAfter && mapped != consumed && !hasProperty(c.nativeProps, target) {
			continue
		}
		return target, mapped, nil
	}
	if schemaValue, ok := c.nativeProps[key]; ok {
		return key, valueForSchema(value, schemaValue), nil
	}
	return "", nil, nil
}

func firstNativeProperty(schema map[string]any, candidates []string) string {
	for _, candidate := range candidates {
		if _, ok := schema[candidate]; ok {
			return candidate
		}
	}
	return ""
}

func hasProperty(props map[string]any, key string) bool {
	_, ok := props[key]
	return ok
}

// reverse maps one native property by the first row that takes it.
func (c ruleCtx) reverse(key string, value any) error {
	c.target = key
	for _, r := range backRules[key] {
		if r.selects(c) {
			c.prop = r.prop
			return r.back(c, value)
		}
	}
	for _, r := range backPrefixRules {
		if side, ok := strings.CutPrefix(key, r.nativePrefix); ok && r.selects(c) {
			c.prop = side
			return r.back(c, value)
		}
	}
	if strings.HasPrefix(key, "minecraft:") {
		// Namespaced native metadata is never discarded silently: each key
		// needs a row.
		return fmt.Errorf("java state codec: unhandled native property %q=%v on %s", key, value, c.native)
	}
	c.out[key] = value
	return nil
}
