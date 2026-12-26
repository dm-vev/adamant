package bedrockdata_test

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/dm-vev/adamant/internal/testfixture"
	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/protocol/bedrock/internal/bedrockdata"
)

// The oracles of testdata/vNNNN are what BDS of each protocol sends, taken
// by scripts/bedrock-data.sh, and the block palette of each, from Geyser.
// The binary embeds none of them: tests hold the data of vNNNN, and later
// what the session sends, to them.
var (
	oraclesFrom  = flag.String("oracles-from", "", "write testdata/vNNNN/{creative,crafting}.json from the dumps scripts/bedrock-data.sh wrote to DIR/vNNNN")
	palettesFrom = flag.String("palettes-from", "", "write testdata/vNNNN/palette.nbt from Geyser's block_palette.26_50.nbt, .26_60.nbt and .26_70.nbt in DIR")
)

// geyserPalettes names the palette files of Geyser by protocol.
var geyserPalettes = map[int32]string{
	2168: "block_palette.26_40.nbt",
	2169: "block_palette.26_40.nbt",
	2193: "block_palette.26_50.nbt",
	2225: "block_palette.26_60.nbt",
	2259: "block_palette.26_70.nbt",
}

// TestWriteOracles writes the oracles from the dumps and palettes the
// flags name, through testfixture; it does nothing without them.
func TestWriteOracles(t *testing.T) {
	if *oraclesFrom == "" && *palettesFrom == "" {
		t.Skip("neither -oracles-from nor -palettes-from is set")
	}
	for _, p := range bedrockdata.Protocols() {
		dir := filepath.Join("testdata", fmt.Sprintf("v%d", p))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if *oraclesFrom != "" {
			if _, err := os.Stat(filepath.Join(*oraclesFrom, fmt.Sprintf("v%d", p))); err == nil {
				for _, name := range []string{"creative.json", "crafting.json"} {
					b, err := os.ReadFile(filepath.Join(*oraclesFrom, fmt.Sprintf("v%d", p), name))
					if err != nil {
						t.Fatal(err)
					}
					if err := testfixture.Write(filepath.Join(dir, name), b); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
		if *palettesFrom != "" {
			palPath := filepath.Join(*palettesFrom, geyserPalettes[p])
			if _, err := os.Stat(palPath); err == nil {
				f, err := os.Open(palPath)
				if err != nil {
					t.Fatal(err)
				}
				r, err := gzip.NewReader(f)
				if err != nil {
					t.Fatal(err)
				}
				b, err := io.ReadAll(r)
				_ = f.Close()
				if err != nil {
					t.Fatal(err)
				}
				if err := testfixture.Write(filepath.Join(dir, "palette.nbt"), b); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}

// state is a block state as a palette holds it: a name and its properties,
// as one string that compares.
type state string

func formatStateValue(v any) string {
	switch x := v.(type) {
	case uint8:
		return fmt.Sprintf("byte:%d", x)
	case int8:
		return fmt.Sprintf("byte:%d", uint8(x))
	case int32:
		return fmt.Sprintf("int:%d", x)
	case bool:
		if x {
			return "byte:1"
		}
		return "byte:0"
	case string:
		return "str:" + x
	default:
		return fmt.Sprintf("%T:%v", v, v)
	}
}

func stateOf(name string, props map[string]any) state {
	keys := make([]string, 0, len(props))
	for k := range props {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(name)
	for _, k := range keys {
		fmt.Fprintf(&b, " %s=%s", k, formatStateValue(props[k]))
	}
	return state(b.String())
}

func (s state) name() string { n, _, _ := strings.Cut(string(s), " "); return n }

// palette reads the oracle palette of a protocol: Geyser's, big-endian NBT
// of the blocks of its order.
func palette(t *testing.T, p int32) []state {
	t.Helper()
	b, err := testfixture.Read(filepath.Join("testdata", fmt.Sprintf("v%d", p), "palette.nbt"))
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]any
	if err := nbt.UnmarshalEncoding(b, &root, nbt.BigEndian); err != nil {
		t.Fatal(err)
	}
	blocks, _ := root["blocks"].([]any)
	out := make([]state, len(blocks))
	for i, s := range blocks {
		block, _ := s.(map[string]any)
		name, _ := block["name"].(string)
		states, _ := block["states"].(map[string]any)
		out[i] = stateOf(name, states)
	}
	return out
}

// gameStates reads the block states of the game, server/world's
// block_states.nbt.
func gameStates(t *testing.T) []state {
	t.Helper()
	b, err := os.ReadFile("../../../../server/world/block_states.nbt")
	if err != nil {
		t.Fatal(err)
	}
	dec := nbt.NewDecoder(bytes.NewReader(b))
	var out []state
	for {
		var s struct {
			Name    string         `nbt:"name"`
			States  map[string]any `nbt:"states"`
			Version int32          `nbt:"version"`
		}
		if err := dec.Decode(&s); err != nil {
			break
		}
		out = append(out, stateOf(s.Name, s.States))
	}
	return out
}

// TestGameBlocksAre2259 holds the block states of the game to those of
// 1.26.70, the palette of protocol 2259, but for the chalkboard of
// Education Edition, of 4 states in the game and 16 in BDS, which the game
// never places.
func TestGameBlocksAre2259(t *testing.T) {
	if bedrockdata.GameBlocks != 2259 {
		t.Fatalf("the game holds the blocks of %d", bedrockdata.GameBlocks)
	}
	game, want := gameStates(t), palette(t, 2259)
	if len(game) < 25000 || len(want) < 25000 {
		t.Fatalf("%d states of the game, %d of 2259", len(game), len(want))
	}
	in := func(l []state) map[state]bool {
		m := make(map[state]bool, len(l))
		for _, s := range l {
			m[s] = true
		}
		return m
	}
	g, w := in(game), in(want)
	for s := range w {
		if !g[s] && s.name() != "minecraft:chalkboard" {
			t.Errorf("the game has no state %s of 2259", s)
		}
	}
	for s := range g {
		if !w[s] && s.name() != "minecraft:chalkboard" {
			t.Errorf("2259 has no state %s of the game", s)
		}
	}
}

// upgradeSchema is the part of a schema of pmmp's BedrockBlockUpgradeSchema
// blocks.json holds: properties added with their values.
type upgradeSchema struct {
	AddedProperties map[string]map[string]map[string]any `json:"addedProperties"`
}

// TestSchema0361TurnsStatesOf2193Into2225 applies v2225/blocks.json, pmmp's
// 0361_1.26.50_to_1.26.60, to every state of 2193's palette: each becomes
// a state of 2225's. What 2225 has past them are the connection states of
// redstone wire, fire and chorus plants and the three blocks it adds.
func TestSchema0361TurnsStatesOf2193Into2225(t *testing.T) {
	b, err := os.ReadFile("v2225/blocks.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema upgradeSchema
	if err := json.Unmarshal(b, &schema); err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(func(yield func(string) bool) {
		for k := range schema.AddedProperties {
			if !yield(k) {
				return
			}
		}
	}); strings.Join(got, " ") != "minecraft:chorus_plant minecraft:fire minecraft:redstone_wire" {
		t.Fatalf("the schema adds properties to %v", got)
	}
	newer := map[state]bool{}
	for _, s := range palette(t, 2225) {
		newer[s] = true
	}
	reached := map[state]bool{}
	for _, s := range palette(t, 2193) {
		up := upgrade(t, s, schema)
		if !newer[up] {
			t.Errorf("%s of 2193 is %s, no state of 2225", s, up)
		}
		reached[up] = true
	}
	added := map[string]int{}
	for s := range newer {
		if !reached[s] {
			added[s.name()]++
		}
	}
	want := map[string]int{
		"minecraft:redstone_wire": 1296 - 16, "minecraft:fire": 512 - 16, "minecraft:chorus_plant": 64 - 1,
		"minecraft:disc_press": 4, "minecraft:ice_crystal": 6, "minecraft:icicle": 20,
	}
	if fmt.Sprint(added) != fmt.Sprint(want) {
		t.Errorf("2225 adds the states %v, want %v", added, want)
	}
}

// upgrade applies the added properties of a schema to a state of a palette.
func upgrade(t *testing.T, s state, schema upgradeSchema) state {
	t.Helper()
	add, ok := schema.AddedProperties[s.name()]
	if !ok {
		return s
	}
	extra := make([]string, 0, len(add))
	for k, v := range add {
		var val any
		for kind, x := range v {
			switch kind {
			case "byte":
				val = uint8(x.(float64))
			case "string":
				val = x.(string)
			default:
				t.Fatalf("a value of kind %s", kind)
			}
		}
		extra = append(extra, fmt.Sprintf("%s=%s", k, formatStateValue(val)))
	}
	parts := slices.Concat(strings.Fields(string(s))[1:], extra)
	sort.Strings(parts)
	return state(strings.Join(append([]string{s.name()}, parts...), " "))
}

// TestProtocolsOfBDS checks the data of 2225 against that of 2193: the 4
// items 1.26.60 adds, the 82 whose runtime IDs it moves up by one, the ice
// ball BDS lists among its entities, the same biomes and block
// definitions.
func TestProtocolsOfBDS(t *testing.T) {
	if got := bedrockdata.Protocols(); fmt.Sprint(got) != "[2168 2169 2193 2225 2259]" {
		t.Fatalf("protocols %v", got)
	}
	for _, p := range []int32{2168, 2169} {
		v, ok := bedrockdata.VanillaOf(p)
		if !ok || len(v.Items()) != 1976 || len(v.Blocks()) != 0 || len(v.Entities) != 136 || len(v.Biomes) != 88 {
			t.Fatalf("%d: ok=%v items=%d blocks=%d entities=%d biomes=%d", p, ok, len(v.Items()), len(v.Blocks()), len(v.Entities), len(v.Biomes))
		}
	}
	a, _ := bedrockdata.VanillaOf(2193)
	b, ok := bedrockdata.VanillaOf(2225)
	if !ok || len(b.Items()) != 2080 || len(b.Blocks()) != 98 {
		t.Fatalf("2225: %v, %d items, %d blocks", ok, len(b.Items()), len(b.Blocks()))
	}
	var added []string
	shifted := 0
	for name, it := range b.Items() {
		old, ok := a.Items()[name]
		switch {
		case !ok:
			added = append(added, name)
		case old.RuntimeID != it.RuntimeID:
			if it.RuntimeID != old.RuntimeID+1 || old.RuntimeID < 791 {
				t.Errorf("%s: %d in 2193, %d in 2225", name, old.RuntimeID, it.RuntimeID)
			}
			shifted++
		}
	}
	slices.Sort(added)
	if strings.Join(added, " ") != "minecraft:disc_press minecraft:frostbite_spawn_egg minecraft:ice_crystal minecraft:icicle" || shifted != 82 {
		t.Errorf("2225 adds %v and moves %d items", added, shifted)
	}
	if fmt.Sprint(b.Blocks()) != fmt.Sprint(a.Blocks()) {
		t.Error("the block definitions of 2225 differ from 2193's")
	}
	if !slices.Equal(a.Biomes, b.Biomes) || len(a.Biomes) != 89 {
		t.Errorf("biomes: %d of 2193, %d of 2225", len(a.Biomes), len(b.Biomes))
	}
	extra := slices.DeleteFunc(slices.Clone(b.Entities), func(e string) bool { return slices.Contains(a.Entities, e) })
	if len(a.Entities) != 137 || fmt.Sprint(extra) != "[minecraft:ice_ball]" {
		t.Errorf("%d entities of 2193; 2225 adds %v", len(a.Entities), extra)
	}
}

// auxName matches an input of a recipe of 1.26.61 that names its item with
// its aux value too, "1 minecraft:acacia_planks:0:0", which 1.26.52 names
// "1 minecraft:acacia_planks:0".
var auxName = regexp.MustCompile(`^(\d+ \S+):(\d+):(\d+)$`)

// TestRecipesAndCreativeOfBDS compares what BDS of each protocol sends
// beside its item registry: the same creative inventory by name, and the
// same recipes but for two arrows tipped with potions 1.26.60 adds, once
// the names of their inputs are alike: BDS 1.26.61 names the item of a
// default descriptor with its aux value.
func TestRecipesAndCreativeOfBDS(t *testing.T) {
	read := func(p int32, name string) []byte {
		b, err := testfixture.Read(filepath.Join("testdata", fmt.Sprintf("v%d", p), name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	if !bytes.Equal(read(2193, "creative.json"), read(2225, "creative.json")) {
		t.Error("the creative inventories differ")
	}
	type recipe struct {
		Kind, ID, Block string
		Input, Output   []string
	}
	recipes := func(p int32) map[string]bool {
		var l []recipe
		if err := json.Unmarshal(read(p, "crafting.json"), &l); err != nil {
			t.Fatal(err)
		}
		out := make(map[string]bool, len(l))
		for _, r := range l {
			for i, in := range r.Input {
				if m := auxName.FindStringSubmatch(in); m != nil && m[2] == m[3] {
					r.Input[i] = m[1] + ":" + m[3]
				}
			}
			out[fmt.Sprint(r)] = true
		}
		return out
	}
	a, b := recipes(2193), recipes(2225)
	var added []string
	for r := range b {
		if !a[r] {
			added = append(added, r)
		}
	}
	for r := range a {
		if !b[r] {
			t.Errorf("2225 lacks %s", r)
		}
	}
	slices.Sort(added)
	if len(a) < 4900 || len(added) != 2 || !strings.Contains(added[0], "weapon_arrow_recipe_47") || !strings.Contains(added[1], "weapon_arrow_recipe_48") {
		t.Errorf("%d recipes of 2193; 2225 adds %d: %.300v", len(a), len(added), added)
	}
}

// parseState returns the name and properties of a state of a palette, as
// stateOf wrote them, preserving each property's NBT value type.
func parseState(s state) (string, map[string]any) {
	parts := strings.Fields(string(s))
	props := make(map[string]any, len(parts)-1)
	for _, p := range parts[1:] {
		k, v, _ := strings.Cut(p, "=")
		kind, raw, ok := strings.Cut(v, ":")
		if !ok {
			props[k] = v
			continue
		}
		switch kind {
		case "byte":
			var n uint8
			_, _ = fmt.Sscanf(raw, "%d", &n)
			props[k] = n
		case "int":
			var n int32
			_, _ = fmt.Sscanf(raw, "%d", &n)
			props[k] = n
		case "str":
			props[k] = raw
		default:
			props[k] = v
		}
	}
	return parts[0], props
}

// TestMapStateTo2193 maps every state of the game to 2193: each is a state
// of 2193's palette. The states of redstone wire, fire and chorus plants
// lose their connections, and the three blocks 2193 lacks become their
// fallbacks. GameState takes each back to the state of the game it names:
// the one connected to no side, or the fallback itself.
func TestMapStateTo2193(t *testing.T) {
	if bedrockdata.NamesBlocksAsTheGame(2193) || bedrockdata.NamesBlocksAsTheGame(2225) || !bedrockdata.NamesBlocksAsTheGame(2259) {
		t.Fatal("the protocols that name blocks as the game does are not 2259 alone")
	}
	older := map[state]bool{}
	for _, s := range palette(t, 2193) {
		older[s] = true
	}
	game := map[state]bool{}
	for _, s := range gameStates(t) {
		game[s] = true
	}
	changed, canonical := map[string]int{}, map[string]int{}
	for s := range game {
		name, props := parseState(s)
		outName, out := bedrockdata.MapState(2193, name, props)
		down := stateOf(outName, out)
		if !older[down] && name != "minecraft:chalkboard" {
			t.Errorf("%s is %s in 2193, no state of its palette", s, down)
		}
		if down == s {
			continue
		}
		changed[name]++
		backName, back := bedrockdata.GameState(2193, outName, out)
		switch b := stateOf(backName, back); {
		case !game[b]:
			t.Errorf("%s of 2193 is %s of the game, no state of it", down, b)
		case b == s:
			canonical[name]++
		}
	}
	for _, req := range []string{"minecraft:chorus_plant", "minecraft:fire", "minecraft:redstone_wire", "minecraft:ice_crystal", "minecraft:icicle", "minecraft:brittle_ice", "minecraft:powered_repeater", "minecraft:unpowered_repeater", "minecraft:scaffolding"} {
		if changed[req] == 0 {
			t.Errorf("expected %s to change mapping in 2193", req)
		}
	}
	if fmt.Sprint(canonical) != "map[minecraft:chorus_plant:1 minecraft:fire:16 minecraft:powered_repeater:16 minecraft:redstone_wire:16 minecraft:scaffolding:16 minecraft:unpowered_repeater:16]" {
		t.Errorf("the states of the game 2193 names back: %v", canonical)
	}
}

// TestBlockStepDownTo2193 takes every state of 2225's palette back through
// the step: each is a state of 2193's palette, the three blocks 2193 lacks
// through their fallbacks.
func TestBlockStepDownTo2193(t *testing.T) {
	step, ok := bedrockdata.BlockStepOf(2225)
	if _, first := bedrockdata.BlockStepOf(2168); !ok || first {
		t.Fatal("2225 has no step, or 2168 has one")
	}
	older := map[state]bool{}
	for _, s := range palette(t, 2193) {
		older[s] = true
	}
	fallen := map[string]bool{}
	for _, s := range palette(t, 2225) {
		name, props := parseState(s)
		outName, out := step.Down(name, props)
		if _, ok := step.Fallbacks[name]; ok {
			fallen[name] = true
		}
		if down := stateOf(outName, out); !older[down] {
			t.Errorf("%s of 2225 is %s, no state of 2193", s, down)
		}
	}
	if fmt.Sprint(fallen) != "map[minecraft:disc_press:true minecraft:ice_crystal:true minecraft:icicle:true]" {
		t.Errorf("fallbacks taken for %v", fallen)
	}
}

// TestMapStateTo2168And2169 maps every state of the game through both
// block steps (2225->2193->2169/2168): every mapped state is a valid state
// of the 26.40 palette, and GameState maps every state back to a valid state
// of the game.
func TestMapStateTo2168And2169(t *testing.T) {
	for _, p := range []int32{2168, 2169} {
		if bedrockdata.NamesBlocksAsTheGame(p) {
			t.Fatalf("%d should not name blocks as the game does", p)
		}
		older := map[state]bool{}
		for _, s := range palette(t, p) {
			older[s] = true
		}
		game := map[state]bool{}
		for _, s := range gameStates(t) {
			game[s] = true
		}
		for s := range game {
			name, props := parseState(s)
			outName, out := bedrockdata.MapState(p, name, props)
			down := stateOf(outName, out)
			if !older[down] && name != "minecraft:chalkboard" {
				t.Errorf("%d: %s maps to %s, no state of 26.40 palette", p, s, down)
			}
			backName, back := bedrockdata.GameState(p, outName, out)
			if b := stateOf(backName, back); !game[b] && name != "minecraft:chalkboard" {
				t.Errorf("%d: %s maps back to %s, no state of the game", p, down, b)
			}
		}
	}
}

func TestMapStateTo2259(t *testing.T) {
	if !bedrockdata.NamesBlocksAsTheGame(2259) || bedrockdata.NamesBlocksAsTheGame(2225) {
		t.Fatal("2259 should name blocks as the game does and 2225 should step down from it")
	}
	if fb, lacks := bedrockdata.BlockFallback(2225, "minecraft:brittle_ice"); !lacks || fb != "minecraft:ice" {
		t.Fatalf("BlockFallback(2225, minecraft:brittle_ice) = (%q, %v)", fb, lacks)
	}
	v, ok := bedrockdata.VanillaOf(2259)
	if !ok || len(v.Items()) != 2109 || len(v.Blocks()) != 125 || len(v.Entities) != 139 || len(v.Biomes) != 90 {
		t.Fatalf("2259 vanilla: ok=%v items=%d blocks=%d entities=%d biomes=%d", ok, len(v.Items()), len(v.Blocks()), len(v.Entities), len(v.Biomes))
	}
	older := map[state]bool{}
	for _, s := range palette(t, 2225) {
		older[s] = true
	}
	game := map[state]bool{}
	for _, s := range gameStates(t) {
		game[s] = true
	}
	for s := range game {
		name, props := parseState(s)
		outName, out := bedrockdata.MapState(2225, name, props)
		down := stateOf(outName, out)
		if !older[down] && name != "minecraft:chalkboard" {
			t.Errorf("2225: %s maps to %s, no state of 26.60 palette", s, down)
		}
		backName, back := bedrockdata.GameState(2225, outName, out)
		if b := stateOf(backName, back); !game[b] && name != "minecraft:chalkboard" {
			t.Errorf("2225: %s maps back to %s, no state of the game", down, b)
		}
	}
}
