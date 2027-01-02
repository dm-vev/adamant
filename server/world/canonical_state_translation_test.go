package world

import (
	"maps"
	"math"
	"strings"
	"testing"

	"github.com/dm-vev/adamant/server/internal/gamedata"
)

func TestCanonicalPackedProperties(t *testing.T) {
	t.Parallel()
	registry := NewBlockRegistry()
	registry.Finalize()
	for _, tc := range []struct {
		name, key string
		bits      []string
	}{
		{"chiseled_bookshelf", "books_stored", []string{"slot_0_occupied", "slot_1_occupied", "slot_2_occupied", "slot_3_occupied", "slot_4_occupied", "slot_5_occupied"}},
		{"glow_lichen", "multi_face_direction_bits", []string{"down", "up", "south", "west", "north", "east"}},
		{"vine", "vine_direction_bits", []string{"south", "west", "north", "east"}},
	} {
		name := "minecraft:" + tc.name
		for mask := range 1 << len(tc.bits) {
			properties := make(map[string]any)
			for bit, key := range tc.bits {
				properties[key] = mask&(1<<bit) != 0
			}
			native, err := ResolveState(registry, BlockState{Name: name, Properties: properties})
			if err != nil {
				t.Fatal(err)
			}
			_, palette, _ := registry.RuntimeIDToState(native.Block)
			if palette[tc.key] != int32(mask) {
				t.Fatalf("%s %v: %s = %v, want %d", name, properties, tc.key, palette[tc.key], mask)
			}
			// A retained source ID would hide a broken native decoder.
			native.StateID = 0
			back, err := CanonicalState(registry, native)
			if err != nil || back.Name != name {
				t.Fatalf("%s mask %d: got %+v, error %v", name, mask, back, err)
			}
			for key, want := range properties {
				if back.Properties[key] != want {
					t.Fatalf("%s mask %d: %s = %v, want %v", name, mask, key, back.Properties[key], want)
				}
			}
		}
	}
}

func TestCanonicalAlternatePropertyEncodings(t *testing.T) {
	t.Parallel()
	registry := NewBlockRegistry()
	registry.Finalize()
	for _, tc := range []struct {
		name, key string
		want      any
		values    []any
	}{
		{"wheat", "age", int32(5), []any{int(5), int16(5), int64(5), "5"}},
		{"repeater", "delay", int32(4), []any{int8(4), uint8(4), "4"}},
		{"lantern", "hanging", true, []any{uint8(1), "true"}},
		{"lantern", "hanging", false, []any{uint8(0), "false"}},
	} {
		name := "minecraft:" + tc.name
		want, err := ResolveState(registry, BlockState{Name: name, Properties: map[string]any{tc.key: tc.want}})
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range tc.values {
			got, err := ResolveState(registry, BlockState{Name: name, Properties: map[string]any{tc.key: v}})
			if err != nil || got != want {
				t.Fatalf("%s.%s=%T(%v): got %+v, error %v, want %+v", name, tc.key, v, v, got, err, want)
			}
			back, err := CanonicalState(registry, got)
			if err != nil || back.Properties[tc.key] != tc.want {
				t.Fatalf("%s.%s=%T(%v): got %+v, error %v", name, tc.key, v, v, back, err)
			}
		}
	}
}

func TestCanonicalNumericPaletteValues(t *testing.T) {
	t.Parallel()
	registry := NewBlockRegistry()
	registry.Finalize()
	for _, tc := range []struct {
		block, property, nativeKey string
		value, want                int32
	}{
		{"wheat", "age", "growth", 5, 5},
		{"farmland", "moisture", "moisturized_amount", 6, 6},
		{"redstone_wire", "power", "redstone_signal", 12, 12},
		{"repeater", "delay", "repeater_delay", 4, 3},
		{"oak_sign", "rotation", "ground_sign_direction", 13, 13},
	} {
		for _, value := range []any{int8(tc.value), uint8(tc.value)} {
			source := BlockState{Name: "minecraft:" + tc.block, Properties: map[string]any{tc.property: value}}
			native, err := ResolveState(registry, source)
			if err != nil {
				t.Fatal(err)
			}
			// Inspect the palette before a retained source ID can restore the input.
			_, props, ok := registry.RuntimeIDToState(native.Block)
			if !ok || props[tc.nativeKey] != tc.want {
				t.Errorf("%s.%s=%T(%v): %s=%v, want %d", tc.block, tc.property, value, value, tc.nativeKey, props[tc.nativeKey], tc.want)
			}
		}
	}
	for _, value := range []any{int64(math.MinInt32) - 1, int64(math.MaxInt32) + 1, uint32(math.MaxUint32)} {
		if _, err := ResolveState(registry, BlockState{Name: "minecraft:wheat", Properties: map[string]any{"age": value}}); err == nil {
			t.Errorf("accepted out-of-range wheat age %v", value)
		}
	}
}

func TestCanonicalNumericSchema(t *testing.T) {
	for _, tc := range []struct {
		value, wantByte, wantInt any
	}{
		{true, uint8(1), int32(1)},
		{false, uint8(0), int32(0)},
		{"true", uint8(1), int32(1)},
		{"false", uint8(0), int32(0)},
		{int8(5), uint8(5), int32(5)},
		{uint8(255), uint8(255), int32(255)},
		{"12", uint8(12), int32(12)},
		// Values outside the schema range must stay unconverted.
		{int8(-1), int8(-1), int32(-1)},
		{int16(256), int16(256), int32(256)},
		{int64(math.MinInt32), int64(math.MinInt32), int32(math.MinInt32)},
		{int64(math.MaxInt32), int64(math.MaxInt32), int32(math.MaxInt32)},
		{int64(math.MinInt32) - 1, int64(math.MinInt32) - 1, int64(math.MinInt32) - 1},
		{uint32(math.MaxInt32) + 1, uint32(math.MaxInt32) + 1, uint32(math.MaxInt32) + 1},
	} {
		if got := valueForSchema(tc.value, uint8(0)); got != tc.wantByte {
			t.Errorf("uint8 schema, %T(%v): got %T(%v), want %T(%v)", tc.value, tc.value, got, got, tc.wantByte, tc.wantByte)
		}
		if got := valueForSchema(tc.value, int32(0)); got != tc.wantInt {
			t.Errorf("int32 schema, %T(%v): got %T(%v), want %T(%v)", tc.value, tc.value, got, got, tc.wantInt, tc.wantInt)
		}
	}
}

// TestCanonicalNumericEncodings samples one non-boolean integer per block
// and property. Compare the actual layers independently of retained metadata.
func TestCanonicalNumericEncodings(t *testing.T) {
	t.Parallel()
	registry := NewBlockRegistry()
	registry.Finalize()
	type property struct{ block, key string }
	seen := map[property]bool{}
	mismatches := 0
	for id := uint32(1); id <= gamedata.BlockStateCount(); id++ {
		name, props, _ := gamedata.BlockStateFromID(id)
		for key, value := range props {
			n, ok := value.(int32)
			p := property{name, key}
			if !ok || n <= 1 || n > math.MaxInt8 || seen[p] {
				continue
			}
			seen[p] = true
			want, err := ResolveState(registry, BlockState{Name: name, Properties: props})
			if err != nil {
				t.Fatal(err)
			}
			for _, alternate := range []any{uint8(n), int8(n), int16(n)} {
				input := maps.Clone(props)
				input[key] = alternate
				got, err := ResolveState(registry, BlockState{Name: name, Properties: input})
				if err != nil || got.Block != want.Block || got.Liquid != want.Liquid {
					t.Errorf("%s.%s=%T(%v): got %+v, error %v, want layers %+v", name, key, alternate, alternate, got, err, want)
					mismatches++
					break
				}
			}
		}
	}
	t.Logf("%d numeric block/property combinations sampled, %d mismatches", len(seen), mismatches)
}

func TestCanonicalAliasDefaultsAndMapOwnership(t *testing.T) {
	t.Parallel()
	registry := NewBlockRegistry().(*BasicBlockRegistry)
	registry.Finalize()
	for _, tc := range []struct {
		name, native, projected string
		input, complete         map[string]any
	}{
		{"dark_oak_sign", "darkoak_standing_sign", "dark_oak_sign",
			map[string]any{"rotation": int32(9)}, map[string]any{"rotation": int32(9), "waterlogged": false}},
		{"dark_oak_wall_sign", "wall_sign", "oak_wall_sign",
			map[string]any{"facing": "west"}, map[string]any{"facing": "west", "waterlogged": false}},
		{"shulker_box", "undyed_shulker_box", "undyed_shulker_box",
			map[string]any{"facing": "west"}, map[string]any{"facing": "west"}},
	} {
		input := maps.Clone(tc.input)
		state, err := ResolveState(registry, BlockState{Name: tc.name, Properties: input})
		if err != nil || !maps.Equal(input, tc.input) {
			t.Fatalf("%s: input after resolve %v, error %v", tc.name, input, err)
		}
		name, props, _ := registry.RuntimeIDToStateView(state.Block)
		if name != "minecraft:"+tc.native || (state.StateID != 0) != (tc.projected != tc.name) {
			t.Fatalf("%s: unexpected projection %s%v, retained ID %d", tc.name, name, props, state.StateID)
		}
		before := maps.Clone(props)
		bare := state
		bare.StateID = 0
		projected, err := reverseNativeState(registry, bare)
		if err != nil || projected.Name != "minecraft:"+tc.projected {
			t.Fatalf("%s: native layers returned %+v, error %v", tc.name, projected, err)
		}
		projected.Properties["extra"] = true
		clear(input)
		for range 2 {
			back, err := CanonicalState(registry, state)
			if err != nil || back.Name != "minecraft:"+tc.name || !maps.Equal(back.Properties, tc.complete) {
				t.Fatalf("%s: got %+v, error %v, want %v", tc.name, back, err, tc.complete)
			}
			clear(back.Properties)
		}
		_, after, _ := registry.RuntimeIDToStateView(state.Block)
		if !maps.Equal(before, after) {
			t.Fatalf("%s: palette mutated from %v to %v", tc.name, before, after)
		}
	}
}

func TestCanonicalUnknownAndInvalidProperties(t *testing.T) {
	t.Parallel()
	registry := NewBlockRegistry()
	registry.Finalize()
	for _, tc := range []struct {
		name, key string
		value     any
	}{
		{"oak_log", "unknown", true},
		{"stone", "waterlogged", false}, // Consumed by a rule, still invalid for stone.
		{"chiseled_bookshelf", "slot_6_occupied", true},
		{"chiseled_bookshelf", "slot_x_occupied", true},
		{"chiseled_bookshelf", "slot_4_occupied", "invalid"},
		{"brewing_stand", "has_bottle_3", true},
		{"glow_lichen", "east", "invalid"},
		{"vine", "south", "invalid"},
		{"red_mushroom_block", "up", "invalid"},
		{"shulker_box", "extra", true},
	} {
		name := "minecraft:" + tc.name
		if _, err := ResolveState(registry, BlockState{Name: name}); err != nil {
			t.Fatal(err)
		}
		props := map[string]any{tc.key: tc.value}
		if got, err := ResolveState(registry, BlockState{Name: name, Properties: props}); err == nil {
			t.Errorf("%s%v unexpectedly resolved to %+v", name, props, got)
		}
		if len(props) != 1 || props[tc.key] != tc.value {
			t.Errorf("%s: invalid input was modified: %v", name, props)
		}
	}
	const name = "minecraft:stone"
	if _, err := canonicalProperties(name, name, map[string]any{"minecraft:unknown": true}); err == nil || !strings.Contains(err.Error(), "minecraft:unknown") {
		t.Fatalf("unhandled native metadata: %v", err)
	}
}
