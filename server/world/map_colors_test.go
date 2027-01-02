package world

import (
	"image/color"
	"testing"
)

type mapTestBlock struct {
	Block
	name  string
	props map[string]any
}

func (b mapTestBlock) EncodeBlock() (string, map[string]any) { return b.name, b.props }

func TestMapColorLookup(t *testing.T) {
	if len(mapColorsByBlock) != 921 {
		t.Fatalf("got %d block colour definitions, want 921", len(mapColorsByBlock))
	}
	for _, tc := range []struct {
		name  string
		props map[string]any
		want  byte
	}{
		{"acacia_log", map[string]any{"pillar_axis": "y"}, 15},
		{"acacia_log", map[string]any{"pillar_axis": "x"}, 11},
		{"magenta_banner", nil, 13},
		{"red_bed", map[string]any{"part": "foot"}, 28},
		{"red_bed", map[string]any{"part": "head"}, 8},
		{"wheat", map[string]any{"age": int32(5)}, 7},
		{"wheat", map[string]any{"age": "6"}, 18},
		{"yellow_candle", nil, 8},
		{"zombie_wall_head", nil, 0},
	} {
		b := &mapTestBlock{name: "minecraft:" + tc.name, props: tc.props}
		if got, ok := mapColorID(b); !ok || got != tc.want {
			t.Errorf("colour of %s %v = %d, %v, want %d", tc.name, tc.props, got, ok, tc.want)
		}
	}
	if _, ok := mapColorID(&mapTestBlock{name: "test:unknown"}); ok {
		t.Fatal("unknown block treated as transparent")
	}
}

func TestMapNativeColours(t *testing.T) {
	for _, packed := range []byte{0, 3, 248, 255} {
		if got := MapColourRGBA(packed); got != (color.RGBA{}) {
			t.Errorf("reserved pixel %d expanded to %v", packed, got)
		}
	}
	native := make([]byte, mapPixelCount*4)
	// The same RGB occurs with a different alpha at the very last pixel.
	copy(native, []byte{255, 0, 0, 255, 255, 0, 0, 0})
	copy(native[len(native)-4:], []byte{255, 0, 0, 1})
	got := mapColoursFromNative(native)
	if got[0] != 4<<2|2 || got[1] != 0 || got[len(got)-1] != got[0] {
		t.Fatalf("red, transparent red, and last pixel = %d, %d, %d", got[0], got[1], got[len(got)-1])
	}
}

func BenchmarkMapColorLookup(b *testing.B) {
	blocks := [...]Block{
		&mapTestBlock{name: "minecraft:stone"},
		&mapTestBlock{name: "minecraft:acacia_log", props: map[string]any{"pillar_axis": "x"}},
		&mapTestBlock{name: "minecraft:wheat", props: map[string]any{"age": int32(6)}},
		&mapTestBlock{name: "minecraft:air"},
	}
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		mapColorID(blocks[i&3])
		i++
	}
}
