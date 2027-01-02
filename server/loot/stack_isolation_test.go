package loot

import (
	"testing"

	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

func TestCopyStateLeavesTableComponentsUnchanged(t *testing.T) {
	const id = "test/copy_state"
	installLootTable(t, id, `{"pools":[{"rolls":1,"entries":[{
		"type":"minecraft:item","name":"minecraft:bee_nest",
		"modifier":[
			{"type":"minecraft:set_components","components":{"minecraft:block_state":{"honey_level":"1"}}},
			{"type":"minecraft:copy_state","properties":["honey_level"]}
		]
	}]}]}`)
	world.DefaultBlockRegistry.Finalize()
	nest, ok := world.BlockByName("minecraft:bee_nest", map[string]any{"direction": int32(0), "honey_level": int32(5)})
	if !ok {
		t.Fatal("missing bee nest state")
	}
	for _, tc := range []struct {
		block world.Block
		want  string
	}{{nest, "5"}, {nil, "1"}} {
		stacks, err := Generate(id, 1, Context{BlockState: tc.block})
		if err != nil || len(stacks) != 1 {
			t.Fatalf("generate bee nest = %v, %v", stacks, err)
		}
		data, err := item.StackToStructureNBT(stacks[0])
		if err != nil {
			t.Fatal(err)
		}
		components, _ := data["components"].(map[string]any)
		state, _ := components["minecraft:block_state"].(map[string]any)
		if state["honey_level"] != tc.want {
			t.Fatalf("honey_level = %v, want %s", state["honey_level"], tc.want)
		}
	}
}

func TestGeneratedStacksDoNotShareRecipes(t *testing.T) {
	const id = "test/recipes"
	installLootTable(t, id, `{"pools":[{"rolls":2,"entries":[{
		"type":"minecraft:item","name":"minecraft:knowledge_book",
		"modifier":{"type":"minecraft:set_components","components":{"minecraft:recipes":["minecraft:stick"]}}
	}]}]}`)
	generate := func() []item.Stack {
		t.Helper()
		out, err := Generate(id, 17, Context{})
		if err != nil || len(out) != 2 {
			t.Fatalf("generate knowledge books = %v, %v", out, err)
		}
		return out
	}
	recipes := func(s item.Stack) []string {
		t.Helper()
		book, ok := s.Item().(item.KnowledgeBook)
		if !ok || len(book.Recipes) != 1 {
			t.Fatalf("expected a book with one recipe, got %v", s)
		}
		return book.Recipes
	}
	out := generate()
	recipes(out[0])[0] = "minecraft:diamond"
	out[0] = item.Stack{}
	if got := recipes(out[1])[0]; got != "minecraft:stick" {
		t.Errorf("sibling recipe = %s", got)
	}
	if got := recipes(generate()[0])[0]; got != "minecraft:stick" {
		t.Errorf("regenerated recipe = %s", got)
	}
}

func TestNestedModifierOrder(t *testing.T) {
	// The entry sets 3 then adds 1. Its pool adds 2, then its table caps
	// the count at 5. The reference and outer pool add 8 and 16 before
	// the final table cap of 28.
	const id = "test/modifier_order"
	installLootTable(t, id, `{
		"modifier":{"type":"minecraft:limit_count","max":28},
		"pools":[{"rolls":1,"modifier":{"type":"minecraft:set_count","add":true,"count":16},"entries":[{
			"type":"minecraft:loot_table",
			"modifier":{"type":"minecraft:set_count","add":true,"count":8},
			"value":{
				"modifier":{"type":"minecraft:limit_count","max":5},
				"pools":[{"rolls":1,"modifier":{"type":"minecraft:set_count","add":true,"count":2},"entries":[{
					"type":"minecraft:item","name":"minecraft:stick",
					"functions":[{"type":"minecraft:set_count","count":3}],
					"modifier":{"type":"minecraft:set_count","add":true,"count":1}
				}]}]
			}
		}]}]
	}`)
	for range 2 {
		out, err := Generate(id, 1, Context{})
		if err != nil || len(out) != 1 || out[0].Count() != 28 {
			t.Fatalf("got %v, %v, want one stack of 28 sticks", out, err)
		}
	}
}
