package structure

import (
	"math"
	"reflect"
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
)

func TestRuleProcessorMissingAndEmptyRules(t *testing.T) {
	for _, config := range []map[string]any{nil, {"rules": nil}, {"rules": []any{nil}}} {
		if _, err := compileRuleProcessor(config, ProcessorEnvironment{}); err == nil {
			t.Errorf("accepted malformed rules %v", config)
		}
	}
	input := Block{State: world.BlockState{Name: "minecraft:stone"}, NBT: map[string]any{"marker": 1}}
	for _, rules := range [][]any{nil, {}} {
		p, err := compileRuleProcessor(map[string]any{"rules": rules}, ProcessorEnvironment{})
		if err != nil {
			t.Fatal(err)
		}
		if got, keep, err := p.Process(ProcessContext{}, input); err != nil || !keep || !reflect.DeepEqual(got, input) {
			t.Fatalf("empty rules changed block: %+v, keep=%v, err=%v", got, keep, err)
		}
	}
}

func TestRuleProcessorLootDrawsAfterShortCircuit(t *testing.T) {
	random, settings := vanilla.NewLegacyRandom(17), vanilla.NewXoroshiroRandom(29)
	beforeRandom, beforeSettings := random.State(), settings.State()
	match := map[string]any{"predicate_type": "random_block_match", "block": "stone", "probability": 0.5}
	p, err := compileRuleProcessor(map[string]any{"rules": []any{
		map[string]any{
			"input_predicate":       map[string]any{"predicate_type": "any_of", "rules": []any{match, match, match}},
			"output_state":          "chest",
			"block_entity_modifier": map[string]any{"type": "append_loot", "loot_table": "test:loot"},
		},
		map[string]any{"output_state": "dirt"},
	}}, ProcessorEnvironment{Random: &random, SettingsRandom: &settings})
	if err != nil {
		t.Fatal(err)
	}
	in := Block{Pos: [3]int32{-3311, 73, 21}, State: world.BlockState{Name: "minecraft:stone"}, NBT: map[string]any{"marker": 1}}
	// At this position the legacy stream draws 0.90009 then 0.16235.
	// The second match skips the third draw, leaving the next long for loot.
	for range 2 {
		got, keep, err := p.Process(ProcessContext{Position: in.Pos}, in)
		if err != nil || !keep || got.State.Name != "minecraft:chest" {
			t.Fatalf("rule result = %+v, keep=%v, err=%v", got, keep, err)
		}
		if got.NBT["LootTableSeed"] != int64(-7267384246294561741) || got.NBT["LootTable"] != "test:loot" || got.NBT["marker"] != 1 {
			t.Fatalf("unexpected loot NBT %v", got.NBT)
		}
	}
	if len(in.NBT) != 1 || random.State() != beforeRandom || settings.State() != beforeSettings {
		t.Fatal("rule mutated the source NBT or advanced a supplied random stream")
	}
}

func TestProtectedBlocksQueryAfterGravity(t *testing.T) {
	specs := []ProcessorSpec{
		{Type: "gravity", Config: map[string]any{"heightmap": "OCEAN_FLOOR_WG", "offset": -1}},
		{Type: "protected_blocks", Config: map[string]any{"value": "#minecraft:features_cannot_replace"}},
	}
	env := ProcessorEnvironment{
		BaseHeight: func(_, _ int32, oceanFloor bool) int32 {
			if !oceanFloor {
				t.Fatal("expected ocean floor query")
			}
			return 50
		},
		BaseBlockName: func(x, y, z int32) string {
			if y != 51 || z != -1 {
				t.Fatalf("protected block query at wrong position %d %d %d", x, y, z)
			}
			if x == -16 {
				return "minecraft:bedrock"
			}
			return "minecraft:stone"
		},
		BaseBlock: func(_, _, _ int32) world.Block {
			t.Fatal("name lookup should take precedence")
			return nil
		},
	}
	processors, err := LoadProcessors(nil, specs, env)
	if err != nil {
		t.Fatal(err)
	}
	template := Template{Palettes: [][]Block{{
		{Pos: [3]int32{0, 2, 0}, State: world.BlockState{Name: "minecraft:dirt"}},
		{Pos: [3]int32{1, 2, 0}, State: world.BlockState{Name: "minecraft:dirt"}},
	}}}
	clip := Bounds{Min: [3]int32{-16, 0, -1}, Max: [3]int32{-1, 100, -1}}
	got, err := template.PlaceBlocks(0, [3]int32{-16, 70, -1}, None, NoMirror, clip, 0, processors...)
	if err != nil || len(got.Blocks) != 1 || got.Blocks[0].Pos != [3]int32{-15, 51, -1} {
		t.Fatalf("protected placement = %v, err=%v", got.Blocks, err)
	}
}

func TestProtectedBlocksWithoutNameLookup(t *testing.T) {
	config := map[string]any{"value": "minecraft:features_cannot_replace"}
	for _, tc := range []struct {
		base func(int32, int32, int32) world.Block
		keep bool
	}{
		{nil, true},
		{func(_, _, _ int32) world.Block { return block.Bedrock{} }, false},
		{func(_, _, _ int32) world.Block { return block.Air{} }, true},
	} {
		p, err := compileProtectedBlocks(config, ProcessorEnvironment{BaseBlock: tc.base})
		if err != nil {
			t.Fatal(err)
		}
		if _, keep, err := p.Process(ProcessContext{}, Block{}); err != nil || keep != tc.keep {
			t.Errorf("keep=%v err=%v, want keep=%v", keep, err, tc.keep)
		}
	}
}

func TestProcessorNilBaseBlock(t *testing.T) {
	for _, spec := range []ProcessorSpec{
		{Type: "protected_blocks", Config: map[string]any{"value": "#minecraft:features_cannot_replace"}},
		{Type: "lava_submerged_block"},
	} {
		for _, tc := range []struct {
			name string
			base world.Block
		}{
			{"nil", nil},
			{"typed_nil", (*block.Bedrock)(nil)},
		} {
			t.Run(spec.Type+"/"+tc.name, func(t *testing.T) {
				random, settings := vanilla.NewLegacyRandom(21), vanilla.NewXoroshiroRandom(32)
				before, beforeSettings := random.State(), settings.State()
				p, err := compileProcessor(spec, ProcessorEnvironment{
					BaseBlock: func(_, _, _ int32) world.Block { return tc.base },
					Random:    &random, SettingsRandom: &settings,
				})
				if err != nil {
					t.Fatal(err)
				}
				input := Block{Pos: [3]int32{-1, 45, 8}, State: world.BlockState{Name: "minecraft:air"}}
				got, keep, err := p.Process(ProcessContext{Position: input.Pos}, input)
				if err != nil || !keep || !reflect.DeepEqual(got, input) {
					t.Fatalf("missing block changed placement: %+v, keep=%v, err=%v", got, keep, err)
				}
				if random.State() != before || settings.State() != beforeSettings {
					t.Fatal("missing block consumed a random draw")
				}
			})
		}
	}
}

func TestCappedUniformLimitDrawOrder(t *testing.T) {
	// Java legacy seed 0. The following long detects extra draws, including
	// changes to rejection sampling for bounds that fit in a signed int.
	for _, tc := range []struct {
		name                   string
		minimum, maximum, want int
		next                   int64
	}{
		{"full_nonnegative", 0, math.MaxInt32, 1569741360, -3109364765729502342},
		{"largest_signed_width", 1, math.MaxInt32, 1569741361, -3109364765729502342},
		{"rejection", 0, 1 << 30, 516548029, -7261648964369397258},
		{"singleton", math.MaxInt32, math.MaxInt32, math.MaxInt32, -3109364765729502342},
		{"reversed", 3, 2, 3, -4962768465676381896},
		{"oversized_negative", -1, math.MaxInt32, -1, -4962768465676381896},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := vanilla.NewLegacyRandom(0)
			provider := map[string]any{
				"type": "minecraft:uniform", "min_inclusive": float64(tc.minimum), "max_inclusive": float64(tc.maximum),
			}
			got := cappedLimit(provider, &r)
			if next := r.NextLong(); got != tc.want || next != tc.next {
				t.Fatalf("limit and next draw = %d %d, want %d %d", got, next, tc.want, tc.next)
			}
		})
	}
}

func TestCappedGravityUsesOriginalIndicesBeforeClipping(t *testing.T) {
	// The first record is filtered out. The surviving records need their
	// original relative heights even after the cap shuffles their indices.
	palette := make([]Block, 6)
	for i := range palette {
		palette[i] = Block{Pos: [3]int32{int32(i), int32(i), 0}, State: world.BlockState{Name: "minecraft:stone"}}
	}
	palette[0].State.Name = "minecraft:air"
	template := Template{Palettes: [][]Block{palette}}
	random := vanilla.NewLegacyRandom(37)
	before := random.State()
	processors, err := LoadProcessors(nil, []ProcessorSpec{
		{Type: "block_ignore", Config: map[string]any{"blocks": []any{"minecraft:air"}}},
		{Type: "capped", Config: map[string]any{
			"limit":    map[string]any{"type": "minecraft:uniform", "min_inclusive": 1, "max_inclusive": 3},
			"delegate": map[string]any{"processor_type": "minecraft:gravity", "offset": -1},
		}},
	}, ProcessorEnvironment{
		WorldSeed: 17, Random: &random, SettingsRandom: &random,
		BaseHeight: func(_, _ int32, _ bool) int32 { return 81 },
	})
	if err != nil {
		t.Fatal(err)
	}

	// World seed 17 and this origin draw a limit of 3 and survivor indices
	// 1, 3, 4. The narrower clip must keep the same choices in the overlap.
	origin := [3]int32{-32, 60, 7}
	want := [][3]int32{{-31, 61, 7}, {-30, 82, 7}, {-29, 63, 7}, {-28, 84, 7}, {-27, 85, 7}}
	for _, start := range []int{0, 2} {
		clip := Bounds{Min: [3]int32{want[start][0], 0, 7}, Max: [3]int32{-27, 100, 7}}
		got, err := template.PlaceBlocks(0, origin, None, NoMirror, clip, 42, processors...)
		if err != nil || len(got.Blocks) != len(want)-start {
			t.Fatalf("clip %v: blocks = %v, err=%v", clip, got.Blocks, err)
		}
		for i, b := range got.Blocks {
			if b.Pos != want[start+i] {
				t.Errorf("clip %v block %d: got %v, want %v", clip, i, b.Pos, want[start+i])
			}
		}
	}
	if random.State() != before {
		t.Error("cap consumed a supplied random stream")
	}
}

func TestCappedNonPositiveLimits(t *testing.T) {
	input := []Block{{State: world.BlockState{Name: "minecraft:stone"}}}
	for _, limit := range []int{-1, 0} {
		p, err := compileCappedProcessor(map[string]any{
			"limit": limit, "delegate": map[string]any{"processor_type": "minecraft:blackstone_replace"},
		}, ProcessorEnvironment{})
		if err != nil {
			t.Fatal(err)
		}
		got, err := p.finalize(ProcessContext{}, input, []int{0}, input)
		if limit < 0 && err == nil {
			t.Error("negative limit was accepted")
		}
		if limit == 0 && (err != nil || len(got) != 1 || got[0].State.Name != "minecraft:stone") {
			t.Errorf("zero cap changed block: %v, err=%v", got, err)
		}
	}
}
