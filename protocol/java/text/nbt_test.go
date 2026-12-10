package javatext

import (
	"math/rand/v2"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/text"
)

func TestMarshalNBT(t *testing.T) {
	red := text.Style{Colour: text.Red}
	for _, tc := range []struct {
		name string
		t    text.Text
		want map[string]any
	}{
		{"zero", text.Text{}, map[string]any{"text": ""}},
		{"literal", text.Literal("a"), map[string]any{"text": "a"}},
		{"empty literal", text.Literal(""), map[string]any{"text": ""}},
		{"literal legacy codes kept", text.Literal("§cHello §lWorld"), map[string]any{"text": "§cHello §lWorld"}},
		{"styled", text.Literal("a").WithStyle(red), map[string]any{"text": "a", "color": "red"}},
		{"no content", text.Concat(text.Literal("a"), text.Literal("b")), map[string]any{
			"text":  "",
			"extra": []any{map[string]any{"text": "a"}, map[string]any{"text": "b"}},
		}},
		{"decorations", text.Literal("a").WithStyle(text.Style{On: text.AllDecorations}), map[string]any{
			"text": "a", "obfuscated": byte(1), "bold": byte(1), "strikethrough": byte(1), "underlined": byte(1), "italic": byte(1),
		}},
		{"decorations off", text.Literal("a").WithStyle(text.Style{On: text.Bold, Off: text.Italic | text.Underlined}), map[string]any{
			"text": "a", "bold": byte(1), "underlined": byte(0), "italic": byte(0),
		}},
		{"material", text.Literal("a").WithStyle(text.Style{Colour: text.Redstone}), map[string]any{"text": "a", "color": "#EE222C"}},
		{"rgb", text.Literal("a").WithStyle(text.Style{Colour: text.RGB(1, 0xAB, 0xFF)}), map[string]any{"text": "a", "color": "#01ABFF"}},
		{"translation", text.Translate("multiplayer.player.joined", "%s joined the game", text.Literal("Steve").WithStyle(red)), map[string]any{
			"translate": "multiplayer.player.joined",
			"fallback":  "%s joined the game",
			"with":      []any{map[string]any{"text": "Steve", "color": "red"}},
		}},
		{"translation without fallback", text.Translate("k", "").WithStyle(text.Style{On: text.Bold}).Append(text.Literal("x")), map[string]any{
			"translate": "k",
			"bold":      byte(1),
			"extra":     []any{map[string]any{"text": "x"}},
		}},
		{"translation with a zero argument", text.Translate("k", "", text.Text{}), map[string]any{
			"translate": "k",
			"with":      []any{map[string]any{"text": ""}},
		}},
		{"children", text.Literal("a").WithStyle(red).Append(text.Literal("b").WithStyle(text.Style{On: text.Bold})), map[string]any{
			"text":  "a",
			"color": "red",
			"extra": []any{map[string]any{"text": "b", "bold": byte(1)}},
		}},
		{"reset within", text.Literal("a").WithStyle(text.Style{Colour: text.Red, On: text.Bold | text.Italic}).Append(text.Literal("b").WithStyle(text.Style{Reset: true, On: text.Italic})), map[string]any{
			"text": "a", "color": "red", "bold": byte(1), "italic": byte(1),
			"extra": []any{map[string]any{"text": "b", "color": "white", "bold": byte(0), "italic": byte(1)}},
		}},
		{"reset with nothing inherited", text.Concat(text.Literal("a"), text.Literal("b").WithStyle(text.Style{Reset: true})), map[string]any{
			"text":  "",
			"extra": []any{map[string]any{"text": "a"}, map[string]any{"text": "b"}},
		}},
		{"reset of the outermost text", text.Literal("a").WithStyle(text.Style{Reset: true, Colour: text.Blue}), map[string]any{
			"text": "a", "color": "blue",
		}},
		{"legacy parsed", text.ParseLegacy("§cA§lB§r§9C"), map[string]any{
			"text": "",
			"extra": []any{
				map[string]any{"text": "A", "color": "red", "extra": []any{map[string]any{"text": "B", "bold": byte(1)}}},
				map[string]any{"text": "C", "color": "blue"},
			},
		}},
		{"invalid utf8", text.Literal("a\xff日本"), map[string]any{"text": "a\uFFFD日本"}},
	} {
		raw, err := MarshalNBT(tc.t)
		if err != nil {
			t.Fatalf("%s: MarshalNBT: %v", tc.name, err)
		}
		if len(raw) < 2 || raw[0] != 0x0a {
			t.Fatalf("%s: MarshalNBT header = %x, want root TAG_Compound 0x0a", tc.name, raw)
		}
		var got map[string]any
		if err := nbt.UnmarshalEncoding(raw, &got, nbt.NetworkBigEndian); err != nil {
			t.Fatalf("%s: UnmarshalEncoding: %v", tc.name, err)
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %#v, want %#v", tc.name, got, tc.want)
		}
	}
}

// nbtLooks decodes how a component v read from NetworkBigEndian NBT looks
// within a parent component of style s.
func nbtLooks(t *testing.T, looks []look, v any, s jsonStyle) []look {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("component %#v is %T, want map[string]any", v, v)
	}
	if c, ok := m["color"].(string); ok {
		if rgb, ok := javaPalette[c]; ok {
			s.rgb = rgb
		} else if n, err := strconv.ParseUint(strings.TrimPrefix(c, "#"), 16, 32); err == nil && strings.HasPrefix(c, "#") {
			s.rgb = uint32(n)
		} else {
			t.Fatalf("colour %q", c)
		}
	}
	for _, d := range decorations {
		if b, ok := m[d.key].(byte); ok {
			if b != 0 {
				s.decorations |= d.d
			} else {
				s.decorations &^= d.d
			}
		}
	}
	if key, ok := m["translate"].(string); ok {
		l := look{rgb: s.rgb, decorations: s.decorations, key: key}
		l.fallback, _ = m["fallback"].(string)
		with, _ := m["with"].([]any)
		for _, a := range with {
			l.args = append(l.args, nbtLooks(t, nil, a, s))
		}
		looks = append(looks, l)
	} else {
		lit, ok := m["text"].(string)
		if !ok {
			t.Fatalf("component without text: %v", m)
		}
		looks = addLook(looks, look{rgb: s.rgb, decorations: s.decorations, text: lit})
	}
	extra, _ := m["extra"].([]any)
	for _, e := range extra {
		looks = nbtLooks(t, looks, e, s)
	}
	return looks
}

// TestLooksTheSameNBT checks that random texts look in their NetworkBigEndian
// NBT, decoded and read with Java Edition style inheritance, the same as in
// server/text and JSON.
func TestLooksTheSameNBT(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	for range 20000 {
		tr := randomText(r, 4)
		raw, err := MarshalNBT(tr)
		if err != nil {
			t.Fatalf("MarshalNBT(%#v): %v", tr, err)
		}
		var v any
		if err := nbt.UnmarshalEncoding(raw, &v, nbt.NetworkBigEndian); err != nil {
			t.Fatalf("UnmarshalEncoding(%#v): %v", tr, err)
		}
		want := modelLooks(nil, tr, text.Style{})
		got := nbtLooks(t, nil, v, jsonStyle{rgb: 0xFFFFFF})
		if !slices.EqualFunc(got, want, equalLook) {
			t.Fatalf("NBT(%#v) = %#v\nlooks %+v\nwant %+v", tr, v, got, want)
		}
	}
}

func BenchmarkMarshalNBT(b *testing.B) {
	m := text.Colourf("<grey>[<aqua>%v</aqua>]</grey> <white>%v</white>", "Steve", "Hello, world!")
	b.ReportAllocs()
	for b.Loop() {
		if _, err := MarshalNBT(m); err != nil {
			b.Fatal(err)
		}
	}
}
