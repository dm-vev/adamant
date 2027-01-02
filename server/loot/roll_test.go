package loot

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
)

func TestPoolRollsWithFractionalLuck(t *testing.T) {
	const id = "test/bonus_rolls"
	installLootTable(t, id, `{"pools":[
		{"rolls":5,"entries":[]},
		{"rolls":2.9,"bonus_rolls":1.5,"entries":[{"type":"minecraft:item","name":"minecraft:stick"}]},
		{"rolls":1,"entries":[{"type":"minecraft:loot_table","value":{"pools":[
			{"rolls":2.9,"bonus_rolls":1.5,"entries":[{"type":"minecraft:item","name":"minecraft:apple"}]}
		]}}]}
	]}`)
	for _, tc := range []struct {
		luck    float64
		perPool int
	}{{-2, 0}, {-0.25, 1}, {0, 2}, {0.5, 2}, {1, 3}, {1.5, 4}} {
		stacks, err := Generate(id, 42, Context{Luck: tc.luck})
		if err != nil || len(stacks) != 2*tc.perPool {
			t.Fatalf("luck %g: got %d stacks, %v, want %d", tc.luck, len(stacks), err, 2*tc.perPool)
		}
		for i, s := range stacks {
			want := "minecraft:stick"
			if i >= tc.perPool {
				want = "minecraft:apple"
			}
			if name, _ := s.Item().EncodeItem(); name != want {
				t.Fatalf("luck %g, stack %d = %s, want %s", tc.luck, i, name, want)
			}
		}
	}
}

func TestRollCountBounds(t *testing.T) {
	p := pool{Rolls: math.MaxInt32, BonusRolls: 1, Entries: []entry{{Type: "minecraft:empty", Weight: 1}}}
	if n, err := p.rollCount(&Context{}); err != nil || n != math.MaxInt32 {
		t.Fatalf("maximum roll count = %d, %v", n, err)
	}
	if _, err := p.rollCount(&Context{Luck: 1}); err == nil {
		t.Fatal("roll count overflow accepted")
	}
	p.Rolls = -1
	if n, err := p.rollCount(&Context{Luck: -math.MaxFloat64}); err != nil || n != 0 {
		t.Fatalf("negative roll count wrapped to %d, %v", n, err)
	}
	p.Rolls = math.MaxFloat64
	if _, err := p.rollCount(&Context{}); err == nil {
		t.Fatal("unrepresentable roll count accepted")
	}
	p.Rolls = map[string]any{"type": "minecraft:uniform", "min": 0, "max": math.MaxInt32}
	if _, err := p.rollCount(&Context{}); err == nil {
		t.Fatal("oversized inclusive range accepted")
	}
}

func TestChooseWeightBoundaries(t *testing.T) {
	var es []entry
	if err := json.Unmarshal([]byte(`[
		{"type":"minecraft:item","name":"zero","weight":0},
		{"type":"minecraft:item","name":"negative","weight":-2,"quality":1},
		{"type":"minecraft:item","name":"default"},
		{"type":"minecraft:item","name":"fraction","weight":1,"quality":-1}
	]`), &es); err != nil {
		t.Fatal(err)
	}
	r := vanilla.NewLegacyRandom(91)
	before := r.State()
	ctx := &Context{Random: &r, Luck: 0.5}
	for _, empty := range [][]entry{nil, es[:2]} {
		if got, err := choose(empty, ctx); err != nil || got != nil {
			t.Fatalf("ineligible entries gave %v, %v", got, err)
		}
	}
	got, err := choose(es, ctx)
	if err != nil || len(got) != 1 || got[0].Name != "default" {
		t.Fatalf("single eligible entry = %v, %v", got, err)
	}
	if r.State() != before {
		t.Fatal("empty or single choice consumed a selection draw")
	}
	for _, tc := range []struct {
		input float64
		want  int32
	}{{math.NaN(), 0}, {math.Inf(-1), 0}, {1.99, 1}, {math.MaxFloat64, math.MaxInt32}, {math.Inf(1), math.MaxInt32}} {
		if n := clampInt32NonNeg(tc.input); n != tc.want {
			t.Errorf("weight %g = %d, want %d", tc.input, n, tc.want)
		}
	}
}

func TestExpandedTagWeightAndDrawOrder(t *testing.T) {
	tag := entry{Type: "minecraft:tag", Items: "#minecraft:arrows", Expand: true, Weight: 1, Quality: 3}
	apple := entry{Type: "minecraft:item", Name: "minecraft:apple", Weight: 1}
	// At luck 0.5 each arrow has floor(1 + 3*0.5) = 2 slots.
	slots := []string{"minecraft:arrow", "minecraft:arrow", "minecraft:tipped_arrow", "minecraft:tipped_arrow", "minecraft:spectral_arrow", "minecraft:spectral_arrow"}
	for _, es := range [][]entry{{tag}, {apple, tag, apple}} {
		want := slots
		if len(es) > 1 {
			want = append(append([]string{apple.Name}, slots...), apple.Name)
		}
		r := vanilla.NewXoroshiroRandom(9)
		ref := r
		for i := range 64 {
			name := want[ref.NextInt(int32(len(want)))]
			got, err := choose(es, &Context{Random: &r, Luck: 0.5})
			if err != nil || len(got) != 1 || got[0].Name != name || r.State() != ref.State() {
				t.Fatalf("draw %d: got %v, %v, want %s and exactly one draw", i, got, err, name)
			}
		}
	}
	tag.Weight = math.MaxInt32 / 3
	r := vanilla.NewLegacyRandom(4)
	if _, err := choose([]entry{tag, apple}, &Context{Random: &r}); err != nil {
		t.Fatalf("sum exactly MaxInt32 rejected: %v", err)
	}
	if _, err := choose([]entry{apple, apple, tag}, &Context{}); err == nil {
		t.Fatal("expanded tag weight overflow accepted")
	}
}

func TestTableReferencePathAndDepth(t *testing.T) {
	installLootTable(t, "test/a", `{"pools":[{"rolls":1,"entries":[{"type":"minecraft:loot_table","value":"test/b"}]}]}`)
	installLootTable(t, "test/b", `{"pools":[{"rolls":1,"entries":[{"type":"minecraft:loot_table","name":"minecraft:test/a"}]}]}`)
	if _, err := Generate("test/a", 1, Context{}); err == nil || !strings.Contains(err.Error(), "cyclic") {
		t.Fatalf("indirect cycle error = %v", err)
	}
	installLootTable(t, "test/leaf", `{"pools":[{"rolls":1,"entries":[{"type":"minecraft:item","name":"minecraft:stick"}]}]}`)
	installLootTable(t, "test/siblings", `{"pools":[{"rolls":2,"entries":[{"type":"minecraft:loot_table","value":"test/leaf"}]}]}`)
	if out, err := Generate("test/siblings", 1, Context{}); err != nil || len(out) != 2 {
		t.Fatalf("repeated reference = %v, %v", out, err)
	}

	ctx := &Context{}
	e := entry{Type: "minecraft:item", Name: "minecraft:stick", Weight: 1}
	for range maxLootDepth - 1 {
		e = entry{Type: "minecraft:group", Weight: 1, Children: []entry{e}}
	}
	if out, err := expand(e, ctx); err != nil || len(out) != 1 || ctx.depth != 0 {
		t.Fatalf("last legal depth: len=%d, err=%v, restored depth=%d", len(out), err, ctx.depth)
	}
	tooDeep := entry{Type: "minecraft:group", Children: []entry{e}}
	if _, err := expand(tooDeep, ctx); err == nil || !strings.Contains(err.Error(), "depth") || ctx.depth != 0 {
		t.Fatalf("over depth: err=%v, restored depth=%d", err, ctx.depth)
	}
}

func TestSequenceKeepsPrecedingEntries(t *testing.T) {
	r := vanilla.NewLegacyRandom(1)
	c := &Context{Random: &r}

	seq := entry{
		Type: "minecraft:sequence",
		Children: []entry{
			{Type: "minecraft:item", Name: "minecraft:diamond", Weight: 1},
			{Type: "minecraft:empty", Weight: 1},
			{Type: "minecraft:item", Name: "minecraft:emerald", Weight: 1},
		},
	}
	got, err := expand(seq, c)
	if err != nil {
		t.Fatalf("expand sequence failed: %v", err)
	}
	if len(got) != 1 || got[0].Name != "minecraft:diamond" {
		t.Fatalf("sequence returned %#v, want [minecraft:diamond]", got)
	}
}

func TestLootWeightAndBonusOverflowGuard(t *testing.T) {
	r := vanilla.NewLegacyRandom(1)
	_, err := choose([]entry{
		{Type: "minecraft:item", Name: "minecraft:apple", Weight: math.MaxInt32},
		{Type: "minecraft:item", Name: "minecraft:stick", Weight: math.MaxInt32},
	}, &Context{Random: &r})
	if err == nil {
		t.Fatal("expected weight sum overflow error")
	}

	tool := item.NewStack(item.Pickaxe{Tier: item.ToolTierDiamond}, 1).
		WithForcedEnchantments(item.NewEnchantment(enchantment.Fortune, math.MaxInt32))
	got := applyBonus(1, modifier{Formula: "minecraft:ore_drops", Enchantment: "minecraft:fortune"}, &Context{Random: &r, ToolStack: tool})
	if got < 1 {
		t.Fatalf("applyBonus overflow returned %d", got)
	}
}
