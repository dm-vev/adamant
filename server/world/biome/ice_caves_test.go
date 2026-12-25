package biome

import (
	"image/color"
	"slices"
	"testing"

	"github.com/dm-vev/adamant/server/world"
)

func TestIceCavesRegistered(t *testing.T) {
	byID, ok := world.BiomeByID(196)
	if !ok {
		t.Fatal("expected ice_caves to be registered under ID 196")
	}
	byName, ok := world.BiomeByName("ice_caves")
	if !ok {
		t.Fatal("expected ice_caves to be registered under name \"ice_caves\"")
	}
	if byID.String() != "ice_caves" || byName.EncodeBiome() != 196 {
		t.Fatalf("unexpected lookup results: byID=(%s,%d) byName=(%s,%d)",
			byID.String(), byID.EncodeBiome(), byName.String(), byName.EncodeBiome())
	}
	if !world.VanillaBiome(196) {
		t.Fatal("expected biome ID 196 to be classified as a vanilla biome")
	}
}

func TestIceCavesProperties(t *testing.T) {
	var b world.Biome = IceCaves{}

	if got := b.Temperature(); got != 0 {
		t.Fatalf("Temperature() = %v, want 0", got)
	}
	if got := b.Rainfall(); got != 0 {
		t.Fatalf("Rainfall() = %v, want 0", got)
	}
	if got := b.Depth(); got != 0.1 {
		t.Fatalf("Depth() = %v, want 0.1", got)
	}
	if got := b.Scale(); got != 0.2 {
		t.Fatalf("Scale() = %v, want 0.2", got)
	}
	wantWater := color.RGBA{R: 0x60, G: 0xb7, B: 0xff, A: 0xa6}
	if got := b.WaterColour(); got != wantWater {
		t.Fatalf("WaterColour() = %#v, want %#v", got, wantWater)
	}
	if b.HasPrecipitation() {
		t.Fatal("HasPrecipitation() = true, want false (matches BDS 1.26.71.1 rain=false)")
	}
	wantTags := []string{
		"caves",
		"frozen",
		"hosted_ores",
		"ice_caves",
		"intrusive_deposits",
		"monster",
		"no_dirt",
		"no_glow_lichen",
		"no_granite",
		"overworld",
		"spawns_cold_variant_farm_animals",
		"spawns_cold_variant_frogs",
	}
	if got := b.Tags(); !slices.Equal(got, wantTags) {
		t.Fatalf("Tags() = %v, want %v", got, wantTags)
	}
}
