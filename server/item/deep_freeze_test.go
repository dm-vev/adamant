package item_test

import (
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/potion"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
)

func TestDeepFreezePotions(t *testing.T) {
	cases := []struct {
		id       string
		p        potion.Potion
		duration time.Duration
	}{
		{"minecraft:freezing", potion.Freezing(), 45 * time.Second},
		{"minecraft:long_freezing", potion.LongFreezing(), 90 * time.Second},
	}
	for _, c := range cases {
		p, ok := potion.FromID(c.id)
		if !ok || p != c.p || p.ID() != c.id {
			t.Fatalf("FromID(%q) = %v (%v), ID() = %q", c.id, p, ok, p.ID())
		}
		effs := c.p.Effects()
		if len(effs) != 1 || effs[0].Type() != effect.Freezing || effs[0].Duration() != c.duration {
			t.Fatalf("%s effects = %v, want [Freezing %v]", c.id, effs, c.duration)
		}
		if _, ok := world.ItemByName("minecraft:potion", int16(c.p.Uint8())); !ok {
			t.Fatalf("potion item %s (meta %d) is not registered", c.id, c.p.Uint8())
		}
	}
}

func TestMusicDiscFlurryAndIceBall(t *testing.T) {
	discIt, ok := world.ItemByName("minecraft:music_disc_flurry", 0)
	if !ok {
		t.Fatal("minecraft:music_disc_flurry is not registered")
	}
	disc, ok := discIt.(item.MusicDisc)
	if !ok || disc.DiscType != sound.DiscFlurry() {
		t.Fatalf("minecraft:music_disc_flurry = %T (%v), want item.MusicDisc{DiscFlurry}", discIt, discIt)
	}
	if disc.MaxCount() != 1 || disc.DiscType.DisplayName() != "Flurry" || disc.DiscType.Author() != "Hyper Potions" {
		t.Fatalf("unexpected DiscFlurry metadata: max=%d name=%q author=%q", disc.MaxCount(), disc.DiscType.DisplayName(), disc.DiscType.Author())
	}

	iceIt, ok := world.ItemByName("minecraft:ice_ball", 0)
	if !ok {
		t.Fatal("minecraft:ice_ball is not registered")
	}
	ice, ok := iceIt.(item.IceBall)
	if !ok {
		t.Fatalf("minecraft:ice_ball = %T, want item.IceBall", iceIt)
	}
	if ice.MaxCount() != 16 {
		t.Fatalf("IceBall.MaxCount() = %d, want 16", ice.MaxCount())
	}
	prev := item.IceBallProjectile
	item.IceBallProjectile = nil
	t.Cleanup(func() { item.IceBallProjectile = prev })
	ctx := &item.UseContext{}
	if ice.Use(nil, nil, ctx) || ctx.CountSub != 0 {
		t.Fatalf("IceBall.Use with nil hook should return false without consuming item")
	}
}
