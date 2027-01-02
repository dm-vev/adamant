package loot

import (
	"fmt"

	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// Context supplies the source properties used by loot predicates and functions.
// Zero-valued fields are valid, and Random may be supplied by a gameplay caller.
type Context struct {
	Random           *vanilla.Random
	Tool             world.Item
	ToolStack        item.Stack
	Luck             float64
	Looting          int
	PlayerKilled     bool
	EnchantmentLevel int
	ExplosionRadius  float64
	Block            string
	Entity           string
	OpenWater        bool
	Player           world.Entity
	Origin           mgl64.Vec3
	ThisEntity       world.Entity
	SourceEntity     world.Entity
	EntityProperties map[string]any
	// DirectEntity is the entity that directly dealt the killing damage, such
	// as a projectile; SourceEntity is the one responsible for it.
	DirectEntity world.Entity
	// DamageTags holds the damage type tags of Damage, e.g.
	// "minecraft:is_projectile".
	DamageTags       map[string]bool
	EntityNBT        map[string]any
	SourceEntityType string
	Contents         []item.Stack
	Tx               *world.Tx
	BlockState       world.Block
	Damage           world.DamageSource
	RandomSequence   func(sequence string, seed int64) *vanilla.Random
	Biome            string
	// depth and visiting guard against cyclic table/entry references.
	depth    int
	visiting map[string]bool
}

// Generate rolls a builtin Java loot table using its native loot operators.
// Unsupported tables/operators are errors; output is never silently discarded.
func Generate(id string, seed int64, ctx Context) ([]item.Stack, error) {
	key := normalize(id)
	t, ok := tables[key]
	if !ok {
		return nil, fmt.Errorf("unknown Java loot table %q", id)
	}
	if ctx.Random == nil {
		if seed == 0 && ctx.RandomSequence != nil && t.RandomSequence != "" {
			ctx.Random = ctx.RandomSequence(t.RandomSequence, seed)
		} else {
			r := vanilla.NewLegacyRandom(seed)
			ctx.Random = &r
		}
	}
	if ctx.Random == nil {
		return nil, fmt.Errorf("loot table %q random sequence %q returned nil", id, t.RandomSequence)
	}
	ctx.depth = 0
	ctx.visiting = nil
	if !t.standalone {
		ctx.visiting = map[string]bool{key: true}
	}
	var out []item.Stack
	for i := range t.Pools {
		p := &t.Pools[i]
		n, err := p.rollCount(&ctx)
		if err != nil {
			return nil, err
		}
		for range n {
			selected, err := choose(p.Entries, &ctx)
			if err != nil {
				return nil, err
			}
			// LootPool and LootTable decorate every item with their own
			// functions after the entry's.
			for _, e := range withModifiers(selected, p.Modifier, t.Modifier) {
				s, err := makeStack(e, &ctx)
				if err != nil {
					return nil, err
				}
				if !s.Empty() {
					out = append(out, s)
				}
			}
		}
	}
	return out, nil
}

// RandomSequence returns the builtin random-sequence identifier for a loot table.
func RandomSequence(id string) (string, error) {
	t, ok := tables[normalize(id)]
	if !ok {
		return "", fmt.Errorf("unknown Java loot table %q", id)
	}
	if t.RandomSequence == "" {
		return "", fmt.Errorf("loot table %q has no random sequence", id)
	}
	return t.RandomSequence, nil
}
