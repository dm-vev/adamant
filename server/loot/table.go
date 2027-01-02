package loot

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"strings"

	_ "github.com/dm-vev/adamant/server/item/enchantment"
)

//go:embed assets/minecraft/loot_table assets/minecraft/tags/item assets/minecraft/tags/enchantment assets/minecraft/enchantment_registry.json
var assets embed.FS

type table struct {
	Pools          []pool       `json:"pools"`
	RandomSequence string       `json:"random_sequence"`
	Modifier       modifierList `json:"modifier"`

	// Set only for builtin tables known to need no cycle tracking.
	standalone bool
}

type pool struct {
	Rolls      any          `json:"rolls"`
	BonusRolls any          `json:"bonus_rolls"`
	Entries    []entry      `json:"entries"`
	Condition  *condition   `json:"condition"`
	Conditions []condition  `json:"conditions"`
	Modifier   modifierList `json:"modifier"`
}

type entry struct {
	Type       string       `json:"type"`
	Name       string       `json:"name"`
	Value      any          `json:"value"`
	Inline     *table       `json:"-"`
	Weight     int          `json:"weight"`
	Quality    int          `json:"quality"`
	Children   []entry      `json:"children"`
	Entries    []entry      `json:"entries"`
	Entry      *entry       `json:"entry"`
	Condition  *condition   `json:"condition"`
	Conditions []condition  `json:"conditions"`
	Functions  []modifier   `json:"functions"`
	Modifier   modifierList `json:"modifier"`
	// Items is the item tag of a tag entry, and Expand reports whether it
	// is one entry for each of its items rather than one for all of them.
	Items  string `json:"items"`
	Expand bool   `json:"expand"`
}

func (e *entry) UnmarshalJSON(b []byte) error {
	type alias entry
	var decoded alias
	if err := json.Unmarshal(b, &decoded); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(b, &fields); err != nil {
		return err
	}
	if _, ok := fields["weight"]; !ok {
		decoded.Weight = 1
	}
	if raw, ok := fields["value"]; ok && len(raw) > 0 && raw[0] == '{' {
		var inline table
		if err := json.Unmarshal(raw, &inline); err != nil {
			return fmt.Errorf("decode inline loot table: %w", err)
		}
		decoded.Inline = &inline
	}
	*e = entry(decoded)
	return nil
}

type modifier struct {
	Type                     string          `json:"type"`
	Count                    any             `json:"count"`
	Min                      any             `json:"min"`
	Max                      any             `json:"max"`
	Add                      *bool           `json:"add"`
	Multiplier               any             `json:"multiplier"`
	Condition                *condition      `json:"condition"`
	Conditions               []condition     `json:"conditions"`
	Enchantments             map[string]any  `json:"enchantments"`
	Options                  any             `json:"options"`
	OnlyCompatible           *bool           `json:"only_compatible"`
	Enchantment              string          `json:"enchantment"`
	Formula                  string          `json:"formula"`
	Levels                   any             `json:"levels"`
	Damage                   any             `json:"damage"`
	Potion                   string          `json:"id"`
	Predicate                json.RawMessage `json:"predicate"`
	Components               map[string]any  `json:"components"`
	Name                     any             `json:"name"`
	Amplifier                any             `json:"amplifier"`
	Raw                      map[string]any  `json:"-"`
	randomEnchantmentOptions []string
}

type modifierList []modifier

func (m *modifierList) UnmarshalJSON(b []byte) error {
	if len(b) == 0 || string(b) == "null" {
		return nil
	}
	var list []modifier
	if b[0] == '[' {
		if err := json.Unmarshal(b, &list); err != nil {
			return err
		}
	} else {
		var one modifier
		if err := json.Unmarshal(b, &one); err != nil {
			return err
		}
		list = []modifier{one}
	}
	*m = list
	return nil
}

func (m *modifier) UnmarshalJSON(b []byte) error {
	type alias modifier
	var compiled alias
	if err := json.Unmarshal(b, &compiled); err != nil {
		return err
	}
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	*m = modifier(compiled)
	m.Raw = raw
	if m.Type == "minecraft:enchant_randomly" || m.Type == "minecraft:enchant_with_levels" {
		return m.resolveRandomEnchantmentOptions()
	}
	return nil
}

type condition struct {
	Type          string         `json:"type"`
	Condition     string         `json:"condition"`
	Chance        float64        `json:"chance"`
	Predicate     any            `json:"predicate"`
	Terms         []condition    `json:"terms"`
	Inverted      *condition     `json:"term"`
	Block         string         `json:"block"`
	Entity        string         `json:"entity"`
	PredicateType string         `json:"predicate_type"`
	Raw           map[string]any `json:"-"`
}

func (c *condition) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		return json.Unmarshal(b, &c.Condition)
	}
	type alias condition
	var compiled alias
	if err := json.Unmarshal(b, &compiled); err != nil {
		return err
	}
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	*c = condition(compiled)
	c.Raw = raw
	return nil
}

var tables map[string]table
var itemTags map[string]map[string]struct{}

// orderedItemTags lists the items of each item tag in the order of the tag.
var orderedItemTags map[string][]string
var enchantmentTags map[string]map[string]struct{}
var registeredEnchantments map[string]struct{}

func init() {
	if err := loadSourceEnchantments(); err != nil {
		panic(err)
	}
	var err error
	itemTags, err = loadItemTags()
	if err != nil {
		panic(err)
	}
	enchantmentTags, registeredEnchantments, err = loadEnchantmentTags()
	if err != nil {
		panic(err)
	}
	tables = make(map[string]table)
	err = fs.WalkDir(assets, "assets/minecraft/loot_table", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".json") {
			return err
		}
		b, err := assets.ReadFile(path)
		if err != nil {
			return err
		}
		t, err := decodeTable(b)
		if err != nil {
			return fmt.Errorf("decode builtin loot table %s: %w", path, err)
		}
		id := "minecraft:" + strings.TrimSuffix(strings.TrimPrefix(path, "assets/minecraft/loot_table/"), ".json")
		tables[id] = t
		return nil
	})
	if err != nil {
		panic(err)
	}
}

// decodeTable checks for references once when loading the immutable root table.
// Manually constructed tables keep cycle tracking enabled by default.
func decodeTable(data []byte) (table, error) {
	var t table
	if err := json.Unmarshal(data, &t); err != nil {
		return table{}, err
	}
	for i := range t.Pools {
		if referencesTable(t.Pools[i].Entries) {
			return t, nil
		}
	}
	t.standalone = true
	return t, nil
}

// referencesTable conservatively includes inline tables, which may in turn
// contain named references. Composite entries can use either child field.
func referencesTable(entries []entry) bool {
	for i := range entries {
		e := &entries[i]
		if e.Type == "minecraft:loot_table" || referencesTable(e.Children) || referencesTable(e.Entries) {
			return true
		}
	}
	return false
}

func normalize(s string) string {
	if !strings.Contains(s, ":") {
		return "minecraft:" + s
	}
	return s
}
