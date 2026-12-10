package javadata

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
)

type blockFallbackRule struct {
	Target       string            `json:"target"`
	DefaultProps map[string]string `json:"default_props,omitempty"`
}

type fallbackTable struct {
	blocks     map[string]blockFallbackRule
	registries map[string]map[string]string
}

type fallbackFileJSON struct {
	Blocks     map[string]blockFallbackRule `json:"blocks"`
	Registries map[string]map[string]string `json:"registries"`
}

func loadFallbacks(dir string) (fallbackTable, error) {
	raw, err := dataFS.ReadFile(dir + "/fallbacks.json")
	if errors.Is(err, fs.ErrNotExist) {
		return fallbackTable{}, nil
	}
	if err != nil {
		return fallbackTable{}, fmt.Errorf("read %s/fallbacks.json: %w", dir, err)
	}
	var parsed fallbackFileJSON
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return fallbackTable{}, fmt.Errorf("decode %s/fallbacks.json: %w", dir, err)
	}
	return fallbackTable{blocks: parsed.Blocks, registries: parsed.Registries}, nil
}

// ResolveBlockState resolves a Java block identifier and optional property
// overrides into its network block state ID in this table, falling back to a
// compatible block in this protocol if needed. When falling back (or when a
// shared block omits newer properties/values), valid target properties from
// props are preserved, default_props are applied underneath, and unsupported
// properties or values are omitted cleanly.
func (t *Table) ResolveBlockState(name string, props map[string]string) (id int32, fallbackName string, fallbackUsed bool, ok bool) {
	norm := normalizeID(name)
	if bi, exists := t.blocks.byName[norm]; exists {
		if id, ok := t.BlockStateID(norm, props); ok {
			return id, norm, false, true
		}
		blk := &t.blocks.blocks[bi]
		filtered := filterBlockProps(t.blocks.propPool, blk, nil, props)
		id, ok := t.computeBlockStateID(blk, filtered)
		return id, norm, ok, ok
	}
	rule, hasRule := t.fallbacks.blocks[norm]
	if !hasRule {
		return 0, "", false, false
	}
	target := normalizeID(rule.Target)
	bi, exists := t.blocks.byName[target]
	if !exists {
		return 0, "", false, false
	}
	blk := &t.blocks.blocks[bi]
	filtered := filterBlockProps(t.blocks.propPool, blk, rule.DefaultProps, props)
	id, ok = t.computeBlockStateID(blk, filtered)
	if !ok {
		return 0, "", false, false
	}
	return id, target, true, true
}

func filterBlockProps(pool []blockPropDef, blk *blockDef, defaultProps, props map[string]string) map[string]string {
	if len(blk.props) == 0 || (len(defaultProps) == 0 && len(props) == 0) {
		return nil
	}
	var out map[string]string
	for _, pi := range blk.props {
		p := &pool[pi]
		val, ok := pickValidPropValue(p, props, defaultProps)
		if !ok {
			continue
		}
		if out == nil {
			out = make(map[string]string, len(blk.props))
		}
		out[p.name] = val
	}
	return out
}

func pickValidPropValue(p *blockPropDef, primary, fallback map[string]string) (string, bool) {
	if val, set := primary[p.name]; set {
		if _, ok := p.index[val]; ok {
			return val, true
		}
	}
	if val, set := fallback[p.name]; set {
		if _, ok := p.index[val]; ok {
			return val, true
		}
	}
	return "", false
}

// ResolveBlock resolves a block identifier in minecraft:block using this table
// or its configured fallback table.
func (t *Table) ResolveBlock(name string) (id int32, fallbackName string, fallbackUsed bool, ok bool) {
	norm := normalizeID(name)
	if id, ok := t.BlockID(norm); ok {
		return id, norm, false, true
	}
	rule, hasRule := t.fallbacks.blocks[norm]
	if !hasRule {
		return 0, "", false, false
	}
	target := normalizeID(rule.Target)
	id, ok = t.BlockID(target)
	if !ok {
		return 0, "", false, false
	}
	return id, target, true, true
}

// ResolveRegistry resolves an entry identifier in any built-in or synchronized
// registry in this table, falling back via the table's fallback mapping if needed.
func (t *Table) ResolveRegistry(registry, name string) (id int32, fallbackName string, fallbackUsed bool, ok bool) {
	reg := normalizeID(registry)
	norm := normalizeID(name)
	if id, ok := t.RegistryID(reg, norm); ok {
		return id, norm, false, true
	}
	var target string
	var hasRule bool
	if m := t.fallbacks.registries[reg]; m != nil {
		target, hasRule = m[norm]
	}
	if !hasRule && reg == "minecraft:block" {
		if br, ok := t.fallbacks.blocks[norm]; ok {
			target, hasRule = br.Target, true
		}
	}
	if !hasRule {
		return 0, "", false, false
	}
	target = normalizeID(target)
	id, ok = t.RegistryID(reg, target)
	if !ok {
		return 0, "", false, false
	}
	return id, target, true, true
}

// ResolveItem resolves a minecraft:item identifier in this table or via fallback.
func (t *Table) ResolveItem(name string) (int32, string, bool, bool) {
	return t.ResolveRegistry("minecraft:item", name)
}

// ResolveEntityType resolves a minecraft:entity_type identifier in this table or via fallback.
func (t *Table) ResolveEntityType(name string) (int32, string, bool, bool) {
	return t.ResolveRegistry("minecraft:entity_type", name)
}

// ResolveBiome resolves a minecraft:worldgen/biome identifier in this table or via fallback.
func (t *Table) ResolveBiome(name string) (int32, string, bool, bool) {
	return t.ResolveRegistry("minecraft:worldgen/biome", name)
}

// ResolveSoundEvent resolves a minecraft:sound_event identifier in this table or via fallback.
func (t *Table) ResolveSoundEvent(name string) (int32, string, bool, bool) {
	return t.ResolveRegistry("minecraft:sound_event", name)
}

// ResolveParticleType resolves a minecraft:particle_type identifier in this table or via fallback.
func (t *Table) ResolveParticleType(name string) (int32, string, bool, bool) {
	return t.ResolveRegistry("minecraft:particle_type", name)
}

// ResolveBlockEntityType resolves a minecraft:block_entity_type identifier in this table or via fallback.
func (t *Table) ResolveBlockEntityType(name string) (int32, string, bool, bool) {
	return t.ResolveRegistry("minecraft:block_entity_type", name)
}

// ResolveDataComponentType resolves a minecraft:data_component_type identifier in this table or via fallback.
func (t *Table) ResolveDataComponentType(name string) (int32, string, bool, bool) {
	return t.ResolveRegistry("minecraft:data_component_type", name)
}

// ResolveMobEffect resolves a minecraft:mob_effect identifier in this table or via fallback.
func (t *Table) ResolveMobEffect(name string) (int32, string, bool, bool) {
	return t.ResolveRegistry("minecraft:mob_effect", name)
}

// ResolveMenuType resolves a minecraft:menu identifier in this table or via fallback.
func (t *Table) ResolveMenuType(name string) (int32, string, bool, bool) {
	return t.ResolveRegistry("minecraft:menu", name)
}

// ResolveEnchantment resolves a minecraft:enchantment identifier in this table or via fallback.
func (t *Table) ResolveEnchantment(name string) (int32, string, bool, bool) {
	return t.ResolveRegistry("minecraft:enchantment", name)
}
