package loot

import (
	"testing"

	"github.com/dm-vev/adamant/server/internal/vanilla"
)

func TestConditionShortCircuit(t *testing.T) {
	roll := condition{Type: "minecraft:random_chance", Chance: 1}
	no := condition{Condition: "minecraft:killed_by_player"}
	bad := condition{Type: "test:unsupported"}
	for _, tc := range []struct {
		kind  string
		terms []condition
		want  bool
	}{
		{"minecraft:all_of", nil, true},
		{"minecraft:any_of", nil, false},
		{"minecraft:all_of", []condition{no, roll, bad}, false},
		{"minecraft:any_of", []condition{{Type: "minecraft:inverted", Inverted: &no}, roll, bad}, true},
	} {
		r := vanilla.NewLegacyRandom(12)
		before := r.State()
		got, err := testCondition(condition{Type: tc.kind, Terms: tc.terms}, &Context{Random: &r})
		if err != nil || got != tc.want || r.State() != before {
			t.Fatalf("%s (%d terms) = %t, %v, want %t without a draw", tc.kind, len(tc.terms), got, err, tc.want)
		}
	}
	if _, err := testCondition(condition{Type: "minecraft:any_of", Terms: []condition{no, bad}}, &Context{}); err == nil {
		t.Fatal("error in a reached term was lost")
	}
}

func TestSkippedPoolEntryAndModifier(t *testing.T) {
	const id = "test/conditions"
	installLootTable(t, id, `{"pools":[
		{"condition":"minecraft:killed_by_player","conditions":["test:unsupported"],
		 "rolls":{"type":"test:unsupported"},"entries":[]},
		{"rolls":1,"entries":[
			{"type":"minecraft:item","name":"minecraft:apple","condition":"minecraft:killed_by_player",
			 "conditions":[{"type":"minecraft:random_chance","chance":1}]},
			{"type":"minecraft:item","name":"minecraft:stick",
			 "modifier":{"type":"test:unsupported","condition":"minecraft:killed_by_player","conditions":["test:unsupported"]}}
		]}
	]}`)
	r := vanilla.NewLegacyRandom(3)
	before := r.State()
	out, err := Generate(id, 0, Context{Random: &r})
	if err != nil || len(out) != 1 || r.State() != before {
		t.Fatalf("skipped conditions gave %v, %v, want one stack without a draw", out, err)
	}
	if name, _ := out[0].Item().EncodeItem(); name != "minecraft:stick" {
		t.Fatalf("selected %s, want stick", name)
	}
}
