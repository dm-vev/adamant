package item_test

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/potion"
	"github.com/dm-vev/adamant/server/world"
)

func TestStackFromCanonicalNBTResolvesRenamedItems(t *testing.T) {
	is := func(want world.Item) func(world.Item) bool {
		return func(got world.Item) bool { return got == want }
	}
	cases := []struct {
		data  map[string]any
		check func(world.Item) bool
	}{
		{map[string]any{"id": "minecraft:cobweb"}, is(block.Web{})},
		{map[string]any{"id": "minecraft:lily_pad"}, is(block.LilyPad{})},
		{map[string]any{"id": "minecraft:sweet_berries"}, is(block.SweetBerries{})},
		{map[string]any{"id": "minecraft:map"}, is(item.EmptyMap{})},
		{map[string]any{"id": "minecraft:red_bed"}, func(got world.Item) bool {
			bed, ok := got.(block.Bed)
			return ok && bed.Colour == item.ColourRed()
		}},
		{map[string]any{"id": "minecraft:light_gray_banner"}, func(got world.Item) bool {
			banner, ok := got.(block.Banner)
			return ok && banner.Colour == item.ColourLightGrey()
		}},
		{map[string]any{"id": "minecraft:tipped_arrow", "components": map[string]any{"minecraft:potion_contents": map[string]any{"potion": "minecraft:strong_poison"}}}, is(item.Arrow{Tip: potion.StrongPoison()})},
		{map[string]any{"id": "minecraft:splash_potion", "components": map[string]any{"minecraft:potion_contents": "minecraft:long_slow_falling"}}, is(item.SplashPotion{Type: potion.LongSlowFalling()})},
	}
	for _, c := range cases {
		got, err := item.StackFromStructureNBT(c.data)
		if err != nil {
			t.Fatalf("%v: %v", c.data["id"], err)
		}
		if !c.check(got.Item()) {
			t.Fatalf("%v decoded to %#v", c.data["id"], got.Item())
		}
	}
}

func TestCanonicalItemStonecutterResolvesToStonecutterBlock(t *testing.T) {
	got, ok := item.CanonicalItem("minecraft:stonecutter")
	if !ok {
		t.Fatal("minecraft:stonecutter resolved to no item")
	}
	if _, isStonecutter := got.(block.Stonecutter); !isStonecutter {
		t.Fatalf("minecraft:stonecutter resolved to %#v, want block.Stonecutter", got)
	}
	if name, _ := got.EncodeItem(); name != "minecraft:stonecutter_block" {
		t.Fatalf("minecraft:stonecutter encoded to %q, want %q", name, "minecraft:stonecutter_block")
	}
}

func TestCanonicalItemSpectralArrowUnresolved(t *testing.T) {
	if got, ok := item.CanonicalItem("minecraft:spectral_arrow"); ok || got != nil {
		t.Fatalf("minecraft:spectral_arrow resolved to (%#v, %v), want (nil, false)", got, ok)
	}
	if s, err := item.StackFromStructureNBT(map[string]any{"id": "minecraft:spectral_arrow"}); err == nil || !s.Empty() {
		t.Fatalf("StackFromStructureNBT(minecraft:spectral_arrow) = (%v, %v), want empty stack and error", s, err)
	}
}
