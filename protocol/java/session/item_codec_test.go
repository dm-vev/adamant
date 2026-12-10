package session

import (
	"bytes"
	"image/color"
	"slices"
	"testing"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/item/potion"
	_ "github.com/dm-vev/adamant/server/world"
)

func roundTripWireStack(t *testing.T, st item.Stack) item.Stack {
	t.Helper()
	wire := encodeItemStack(st)
	pk := &v777.PlayC2SSetCreativeModeSlotPacket{SlotNum: 36, Item: wire}
	var w java.Writer
	pk.Encode(&w)
	if w.Err() != nil {
		t.Fatalf("encode wire stack %v: %v", st, w.Err())
	}
	r := java.NewReader(w.B)
	var out v777.PlayC2SSetCreativeModeSlotPacket
	out.Decode(r)
	if r.Err() != nil {
		t.Fatalf("decode wire stack %v: %v", st, r.Err())
	}
	return decodeItemStack(out.Item)
}

func TestItemCodecEmpty(t *testing.T) {
	wire := encodeItemStack(item.Stack{})
	if wire.Count != 0 {
		t.Fatalf("expected empty wire count 0, got %d", wire.Count)
	}
	if !decodeItemStack(wire).Empty() {
		t.Fatalf("expected empty decoded stack")
	}
}

func TestItemCodecMetadataAndComponentsRoundTrip(t *testing.T) {
	sword := item.NewStack(item.Sword{Tier: item.ToolTierDiamond}, 1).
		WithCustomName("Excalibur").
		WithLore("First Line", "Second Line").
		WithDurability(500).
		WithEnchantments(item.NewEnchantment(enchantment.Sharpness, 5), item.NewEnchantment(enchantment.Unbreaking, 3)).
		AsUnbreakable()

	got := roundTripWireStack(t, sword)
	if got.Count() != 1 {
		t.Fatalf("count = %d, want 1", got.Count())
	}
	if got.CustomName() != "Excalibur" {
		t.Fatalf("custom name = %q, want Excalibur", got.CustomName())
	}
	if !slices.Equal(got.Lore(), []string{"First Line", "Second Line"}) {
		t.Fatalf("lore = %#v", got.Lore())
	}
	if !got.Unbreakable() {
		t.Fatalf("expected unbreakable flag")
	}
	if got.Durability() != 500 {
		t.Fatalf("durability = %d, want 500", got.Durability())
	}
	if sharp, ok := got.Enchantment(enchantment.Sharpness); !ok || sharp.Level() != 5 {
		t.Fatalf("sharpness = %v, %v", sharp, ok)
	}
}

func TestItemCodecBookLeatherTrimAndPotions(t *testing.T) {
	book := item.NewStack(item.EnchantedBook{}, 1).
		WithForcedEnchantments(item.NewEnchantment(enchantment.Mending, 1))
	gotBook := roundTripWireStack(t, book)
	if m, ok := gotBook.Enchantment(enchantment.Mending); !ok || m.Level() != 1 {
		t.Fatalf("enchanted book mending = %v, %v", m, ok)
	}

	dyed := color.RGBA{R: 0x33, G: 0x66, B: 0x99, A: 0xff}
	helm := item.NewStack(item.Helmet{
		Tier: item.ArmourTierLeather{Colour: dyed},
		Trim: item.ArmourTrim{Material: item.Diamond{}, Template: item.TemplateSilence()},
	}, 1)
	gotHelm := roundTripWireStack(t, helm)
	decodedHelm, ok := gotHelm.Item().(item.Helmet)
	if !ok {
		t.Fatalf("expected helmet, got %T", gotHelm.Item())
	}
	leather, ok := decodedHelm.Tier.(item.ArmourTierLeather)
	if !ok || leather.Colour != dyed {
		t.Fatalf("leather colour = %+v, want %+v", decodedHelm.Tier, dyed)
	}
	if decodedHelm.Trim.Zero() || decodedHelm.Trim.Material.TrimMaterial() != "diamond" || decodedHelm.Trim.Template != item.TemplateSilence() {
		t.Fatalf("trim = %+v", decodedHelm.Trim)
	}

	pot := item.NewStack(item.SplashPotion{Type: potion.StrongSwiftness()}, 1)
	gotPot := roundTripWireStack(t, pot)
	if sp, ok := gotPot.Item().(item.SplashPotion); !ok || sp.Type != potion.StrongSwiftness() {
		t.Fatalf("splash potion = %#v, %v", gotPot.Item(), ok)
	}

	tipped := item.NewStack(item.Arrow{Tip: potion.Poison()}, 16)
	gotArrow := roundTripWireStack(t, tipped)
	if ar, ok := gotArrow.Item().(item.Arrow); !ok || ar.Tip != potion.Poison() || gotArrow.Count() != 16 {
		t.Fatalf("tipped arrow = %#v count=%d", gotArrow.Item(), gotArrow.Count())
	}

	// Ensure S2C ContainerSetSlot wire encoding succeeds without errors too.
	wire := encodeItemStack(helm)
	var s2c java.Writer
	(&v777.PlayS2CContainerSetSlotPacket{ContainerID: 0, StateID: 1, Slot: 5, Item: wire}).Encode(&s2c)
	if s2c.Err() != nil || bytes.Equal(s2c.B, nil) {
		t.Fatalf("S2C ContainerSetSlot encode err=%v", s2c.Err())
	}
}
