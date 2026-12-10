package session

import (
	"bytes"
	"image/color"
	"slices"
	"testing"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/item/potion"
	_ "github.com/dm-vev/adamant/server/world"
)

func roundTripWireStack(t *testing.T, st item.Stack) item.Stack {
	t.Helper()
	wire := encodeItemStack(nil, st)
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
	return decodeItemStack(nil, out.Item)
}

func TestItemCodecEmpty(t *testing.T) {
	wire := encodeItemStack(nil, item.Stack{})
	if wire.Count != 0 {
		t.Fatalf("expected empty wire count 0, got %d", wire.Count)
	}
	if !decodeItemStack(nil, wire).Empty() {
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
	wire := encodeItemStack(nil, helm)
	var s2c java.Writer
	(&v777.PlayS2CContainerSetSlotPacket{ContainerID: 0, StateID: 1, Slot: 5, Item: wire}).Encode(&s2c)
	if s2c.Err() != nil || bytes.Equal(s2c.B, nil) {
		t.Fatalf("S2C ContainerSetSlot encode err=%v", s2c.Err())
	}
}

func TestItemCodecMultiProtocolComponentShiftsAndFallbacks(t *testing.T) {
	t775, _ := javadata.ForProtocol(775)
	t776, _ := javadata.ForProtocol(776)
	t777, _ := javadata.ForProtocol(777)

	book := item.NewStack(item.EnchantedBook{}, 1).
		WithForcedEnchantments(item.NewEnchantment(enchantment.Sharpness, 5))
	dyed := color.RGBA{R: 0x11, G: 0x22, B: 0x33, A: 0xff}
	helm := item.NewStack(item.Helmet{
		Tier: item.ArmourTierLeather{Colour: dyed},
		Trim: item.ArmourTrim{Material: item.Diamond{}, Template: item.TemplateSilence()},
	}, 1)
	pot := item.NewStack(item.Potion{Type: potion.StrongSwiftness()}, 1)
	filledMap := item.NewStack(item.FilledMap{CanonicalID: 7, HasCanonicalID: true}, 1)

	for _, tbl := range []*javadata.Table{t775, t776, t777} {
		wantStored, _ := tbl.DataComponentTypeID("minecraft:stored_enchantments")
		wantDyed, _ := tbl.DataComponentTypeID("minecraft:dyed_color")
		wantTrim, _ := tbl.DataComponentTypeID("minecraft:trim")
		wantPotion, _ := tbl.DataComponentTypeID("minecraft:potion_contents")
		wantMap, _ := tbl.DataComponentTypeID("minecraft:map_id")

		wireBook := encodeItemStack(tbl, book)
		if len(wireBook.Patch.Added) != 1 || wireBook.Patch.Added[0].TypeID != wantStored {
			t.Fatalf("proto %d stored_enchantments = %+v, want TypeID=%d", tbl.Protocol(), wireBook.Patch.Added, wantStored)
		}
		// Ensure wire encoding + decoding works on shifted 775/776 components.
		var w java.Writer
		(&v777.PlayS2CContainerSetSlotPacket{Slot: 0, Item: wireBook}).Encode(&w)
		if w.Err() != nil {
			t.Fatalf("proto %d encode book packet: %v", tbl.Protocol(), w.Err())
		}
		if decoded := decodeItemStack(tbl, wireBook); decoded.Empty() {
			t.Fatalf("proto %d decoded empty book", tbl.Protocol())
		} else if sh, ok := decoded.Enchantment(enchantment.Sharpness); !ok || sh.Level() != 5 {
			t.Fatalf("proto %d decoded sharpness = %v, %v", tbl.Protocol(), sh, ok)
		}

		wireHelm := encodeItemStack(tbl, helm)
		var gotDyed, gotTrim bool
		for _, c := range wireHelm.Patch.Added {
			if c.TypeID == wantDyed {
				gotDyed = true
			}
			if c.TypeID == wantTrim {
				gotTrim = true
			}
		}
		if !gotDyed || !gotTrim {
			t.Fatalf("proto %d helm missing dyed(%d)=%v or trim(%d)=%v", tbl.Protocol(), wantDyed, gotDyed, wantTrim, gotTrim)
		}
		decodedHelm := decodeItemStack(tbl, wireHelm)
		if h, ok := decodedHelm.Item().(item.Helmet); !ok || h.Trim.Zero() {
			t.Fatalf("proto %d decoded helm = %#v", tbl.Protocol(), decodedHelm.Item())
		}

		wirePot := encodeItemStack(tbl, pot)
		if len(wirePot.Patch.Added) != 1 || wirePot.Patch.Added[0].TypeID != wantPotion {
			t.Fatalf("proto %d potion = %+v, want TypeID=%d", tbl.Protocol(), wirePot.Patch.Added, wantPotion)
		}
		if dp := decodeItemStack(tbl, wirePot); dp.Empty() {
			t.Fatalf("proto %d decoded empty potion", tbl.Protocol())
		}

		wireMap := encodeItemStack(tbl, filledMap)
		if len(wireMap.Patch.Added) != 1 || wireMap.Patch.Added[0].TypeID != wantMap {
			t.Fatalf("proto %d map_id = %+v, want TypeID=%d", tbl.Protocol(), wireMap.Patch.Added, wantMap)
		}
	}

	// Lossless fallback display name without mutating the underlying server item.Stack.
	poplarPlanks := item.NewStack(block.Planks{Wood: block.PoplarWood()}, 8)
	whiteCushion := item.NewStack(item.Cushion{Colour: item.ColourWhite()}, 2)
	for _, tc := range []struct {
		st        item.Stack
		wantLabel string
	}{
		{poplarPlanks, "Poplar Planks"},
		{whiteCushion, "White Cushion"},
	} {
		wire775 := encodeItemStack(t775, tc.st)
		wantID, _, fallbackUsed, ok := t775.ResolveItem(javaItemName(tc.st.Item()))
		if !ok || !fallbackUsed || wire775.ItemID != wantID {
			t.Fatalf("775 ResolveItem(%s) = (%d, %v, %v), wire=%+v", tc.wantLabel, wantID, fallbackUsed, ok, wire775)
		}
		if tc.st.CustomName() != "" {
			t.Fatalf("server stack was mutated: %q", tc.st.CustomName())
		}
		customNameID, _ := t775.DataComponentTypeID("minecraft:custom_name")
		if len(wire775.Patch.Added) != 1 || wire775.Patch.Added[0].TypeID != customNameID {
			t.Fatalf("775 fallback %s patch = %+v, want custom_name", tc.wantLabel, wire775.Patch.Added)
		}
		nbtMap, ok := wire775.Patch.Added[0].Value.(map[string]any)
		if !ok || nbtMap["text"] != tc.wantLabel || nbtMap["italic"] != false {
			t.Fatalf("775 fallback %s custom_name NBT = %#v", tc.wantLabel, wire775.Patch.Added[0].Value)
		}

		// Native 777 gets true item with no injected custom_name.
		wire777 := encodeItemStack(t777, tc.st)
		want777ID, _ := t777.ItemID(javaItemName(tc.st.Item()))
		if wire777.ItemID != want777ID || len(wire777.Patch.Added) != 0 {
			t.Fatalf("777 wire %+v, want ItemID=%d no components", wire777, want777ID)
		}
	}

	// Pre-existing player CustomName is preserved on fallback instead of overwritten.
	renamed := poplarPlanks.WithCustomName("§aSacred Wood")
	wireRenamed := encodeItemStack(t775, renamed)
	if len(wireRenamed.Patch.Added) != 1 || nbtComponentToLegacy(wireRenamed.Patch.Added[0].Value) != "§aSacred Wood" {
		t.Fatalf("775 renamed fallback = %+v", wireRenamed.Patch.Added)
	}
}
