package loot

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/dm-vev/adamant/server/internal/vanilla"
)

// installLootTable gives a synthetic table the same decoding and lookup path as a builtin.
func installLootTable(t *testing.T, id, data string) {
	t.Helper()
	tbl, err := decodeTable([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	key := normalize(id)
	if _, ok := tables[key]; ok {
		t.Fatalf("duplicate test table %s", key)
	}
	tables[key] = tbl
	t.Cleanup(func() { delete(tables, key) })
}

func TestTableReferenceTracking(t *testing.T) {
	for _, tc := range []struct {
		entry      string
		standalone bool
	}{
		{`{"type":"minecraft:item","name":"minecraft:stick"}`, true},
		{`{"type":"minecraft:group","children":[{"type":"minecraft:loot_table","value":"test/a"}]}`, false},
		{`{"type":"minecraft:sequence","entries":[{"type":"minecraft:loot_table","value":{"pools":[]}}]}`, false},
	} {
		tbl, err := decodeTable([]byte(`{"pools":[{"entries":[]},{"entries":[` + tc.entry + `]}]}`))
		if err != nil || tbl.standalone != tc.standalone {
			t.Errorf("entry %s: standalone = %t, %v, want %t", tc.entry, tbl.standalone, err, tc.standalone)
		}
	}
}

func TestLootTableDecodeAndLookupErrors(t *testing.T) {
	var e entry
	err := json.Unmarshal([]byte(`{"type":"minecraft:loot_table","value":{"pools":false}}`), &e)
	if err == nil || !strings.Contains(err.Error(), "decode inline loot table") {
		t.Fatalf("invalid inline table error = %v", err)
	}
	if _, err := Generate("test/unknown", 1, Context{}); err == nil {
		t.Fatal("unknown root table accepted")
	}
	installLootTable(t, "test/missing_ref", `{"pools":[{"rolls":1,"entries":[{"type":"minecraft:loot_table","value":"test/unknown"}]}]}`)
	if _, err := Generate("test/missing_ref", 1, Context{}); err == nil || !strings.Contains(err.Error(), "test/unknown") {
		t.Fatalf("missing reference error = %v", err)
	}
}

func TestGenerateRandomSequencePrecedence(t *testing.T) {
	const id = "test/sequence"
	installLootTable(t, id, `{"random_sequence":"minecraft:test/stream","pools":[{
		"rolls":1,"entries":[{"type":"minecraft:empty"},{"type":"minecraft:empty"}]
	}]}`)
	sequence, err := RandomSequence(id)
	if err != nil || sequence != "minecraft:test/stream" {
		t.Fatalf("sequence = %q, %v", sequence, err)
	}
	stream := vanilla.NewXoroshiroRandom(42)
	want := stream
	want.NextInt(2)
	calls := 0
	ctx := Context{RandomSequence: func(name string, seed int64) *vanilla.Random {
		calls++
		if name != sequence || seed != 0 {
			t.Fatalf("unexpected sequence request %q with seed %d", name, seed)
		}
		return &stream
	}}
	if _, err := Generate(id, 0, ctx); err != nil || calls != 1 || stream.State() != want.State() {
		t.Fatalf("sequence draw: calls=%d, err=%v", calls, err)
	}
	if _, err := Generate(id, 9, ctx); err != nil || calls != 1 || stream.State() != want.State() {
		t.Fatalf("explicit seed used sequence: calls=%d, err=%v", calls, err)
	}
	explicit := vanilla.NewLegacyRandom(9)
	explicitWant := explicit
	explicitWant.NextInt(2)
	ctx.Random = &explicit
	if _, err := Generate(id, 0, ctx); err != nil || calls != 1 || explicit.State() != explicitWant.State() {
		t.Fatalf("explicit random draw: sequence calls=%d, err=%v", calls, err)
	}
	ctx.Random = nil
	ctx.RandomSequence = func(string, int64) *vanilla.Random { return nil }
	if _, err := Generate(id, 0, ctx); err == nil {
		t.Fatal("nil sequence accepted")
	}
}

// Only package code can replace a table. A previously standalone table may
// become a reference after replacement, including under an inline table.
func TestCycleAfterTableReplacement(t *testing.T) {
	const root, leaf = "test/replacement_root", "test/replacement_leaf"
	installLootTable(t, leaf, `{"pools":[]}`)
	installLootTable(t, root, `{"pools":[{"rolls":1,"entries":[{
		"type":"minecraft:group","children":[{"type":"minecraft:loot_table","value":{
			"pools":[{"rolls":1,"entries":[{"type":"minecraft:loot_table","value":"test/replacement_leaf"}]}]
		}}]
	}]}]}`)
	if _, err := Generate(root, 1, Context{}); err != nil {
		t.Fatal(err)
	}
	ref := entry{Type: "minecraft:loot_table", Value: root, Weight: 1}
	tables[normalize(leaf)] = table{Pools: []pool{{Rolls: 1, Entries: []entry{ref}}}}
	for _, id := range []string{root, leaf} {
		// The first return to the root must fail, before another trip around the cycle.
		_, err := Generate(id, 1, Context{})
		if err == nil || err.Error() != "cyclic loot table reference \""+id+"\"" {
			t.Errorf("starting at %s: expected cycle at the root, got %v", id, err)
		}
	}
}

func TestGenerateSeedZero(t *testing.T) {
	stacks, err := Generate("minecraft:chests/simple_dungeon", 0, Context{})
	if err != nil {
		t.Fatalf("Generate with seed=0 failed: %v", err)
	}
	if len(stacks) == 0 {
		t.Fatal("Generate with seed=0 returned empty loot")
	}
}

func TestLootCycleAndDepthGuard(t *testing.T) {
	const name = "minecraft:test/cycle_a"
	tables[name] = table{Pools: []pool{{Rolls: 1, Entries: []entry{{Type: "minecraft:loot_table", Value: name, Weight: 1}}}}}
	t.Cleanup(func() { delete(tables, name) })

	if _, err := Generate(name, 1, Context{}); err == nil {
		t.Fatal("expected cycle error, got nil")
	}
}
