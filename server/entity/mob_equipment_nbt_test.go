package entity

import (
	"reflect"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

func TestWanderingTraderNBTRoundTrip(t *testing.T) {
	payment := item.NewStack(item.Emerald{}, 2)
	want := wanderingTraderConfig{
		DespawnDelay: 1234, WanderTarget: cube.Pos{-12, 64, 27}, HasWanderTarget: true,
		OffersGenerated: true, Offers: []MerchantOffer{
			{Input: payment, Output: item.NewStack(item.Bucket{}, 1), Uses: 3, MaxUses: 3},
			{Input: payment, Output: item.NewStack(item.Bread{}, 5), Uses: 1, MaxUses: 6},
		},
	}
	after, _ := roundTripComplexMobNBT(t, entityWanderingTraderType, &world.EntityData{Data: want.New()})
	got := after.Data.(*wanderingTraderBehaviour)
	if got.despawnDelay != want.DespawnDelay || !got.hasWanderTarget || got.wanderTarget != want.WanderTarget {
		t.Errorf("restored delay %d, target %v (present %t)", got.despawnDelay, got.wanderTarget, got.hasWanderTarget)
	}
	if !got.offersGenerated || len(got.offers) != len(want.Offers) {
		t.Fatalf("restored %d offers (generated %t)", len(got.offers), got.offersGenerated)
	}
	for i, offer := range got.offers {
		w := want.Offers[i]
		if !offer.Input.Equal(w.Input) || !offer.Output.Equal(w.Output) || offer.Uses != w.Uses || offer.MaxUses != w.MaxUses {
			t.Errorf("offer %d changed after reload", i)
		}
	}
	if outputs := matchingOfferOutputs(payment, got.offers); len(outputs) != 1 || !outputs[0].Equal(want.Offers[1].Output) {
		t.Error("the trader should display only the unexhausted offer after reload")
	}
}

func TestMobEquipmentNativeLists(t *testing.T) {
	g := mobGear{pickUpLoot: true}
	g.items[slotMainhand] = item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1)
	g.items[slotHead] = item.NewStack(item.Helmet{Tier: item.ArmourTierIron{}}, 1)
	slot := int32(3)
	for _, tc := range []struct {
		name  string
		chest []nativeMobItem
	}{
		{"Absent", nil},
		{"Empty", []nativeMobItem{}},
		{"Occupied", []nativeMobItem{{Name: "minecraft:apple", Count: 2, Slot: &slot}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Old saves may have extra hand entries or a short armour list.
			old := nativeMobItem{Name: "minecraft:stick", Count: 1, Raw: map[string]any{"custom": int32(7)}}
			previous := encodeNativeMobEquipment(nativeMobEquipment{
				Mainhand: []nativeMobItem{old, old}, Offhand: []nativeMobItem{old},
				Armor: []nativeMobItem{old}, ChestItems: tc.chest,
			})
			out := map[string]any{"other": int32(42)}
			g.encodeGear(previous, out)
			empty := nativeMobItemFromStack(item.Stack{})
			want := encodeNativeMobEquipment(nativeMobEquipment{
				Mainhand:   []nativeMobItem{hostileNativeStack(g.items[slotMainhand], old)},
				Offhand:    []nativeMobItem{empty},
				Armor:      []nativeMobItem{hostileNativeStack(g.items[slotHead], old), empty, empty, empty},
				ChestItems: tc.chest,
			})
			want["CanPickUpLoot"], want["other"] = byte(1), int32(42)
			if !reflect.DeepEqual(out, want) {
				t.Errorf("encoded equipment = %#v, want %#v", out, want)
			}
		})
	}
}

func equippedMobGear() mobGear {
	g := mobGear{pickUpLoot: true}
	g.items[slotMainhand] = item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1)
	g.items[slotOffhand] = item.NewStack(item.Shield{}, 1)
	for slot := slotFeet; slot <= slotHead; slot++ {
		g.items[slot] = item.NewStack(defaultArmour(slot, 4), 1)
	}
	g.setDropChance(slotChest, 2)
	return g
}

func TestMobEquipmentNBTRoundTrip(t *testing.T) {
	want := equippedMobGear()
	want.setDropChance(slotMainhand, .25)
	want.setDropChance(slotOffhand, 0)
	var before world.EntityData
	zombifiedPiglinConfig{gear: want}.Apply(&before)
	after, _ := roundTripComplexMobNBT(t, zombifiedPiglinType{}, &before)
	got := after.Data.(*zombifiedPiglinState).mobGear
	if got.pickUpLoot != want.pickUpLoot {
		t.Error("loot pickup changed after reload")
	}
	for slot, name := range equipmentSlotNames {
		if !got.items[slot].Equal(want.items[slot]) {
			t.Errorf("%s after reload = %v, want %v", name, got.items[slot], want.items[slot])
		}
		if got.dropChance(slot) != want.dropChance(slot) {
			t.Errorf("%s drop chance = %g, want %g", name, got.dropChance(slot), want.dropChance(slot))
		}
	}
}

// BenchmarkMobEquipment saves and loads all six slots with existing native
// item data and a non-default drop chance.
func BenchmarkMobEquipment(b *testing.B) {
	g := equippedMobGear()
	previous := map[string]any{}
	previous["adamant:state"] = g.encodeGear(nil, previous)
	b.Run("Encode", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			out := map[string]any{}
			out["adamant:state"] = g.encodeGear(previous, out)
		}
	})
	b.Run("Decode", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			decodeGear(previous)
		}
	})
}

func TestEncodeNativeMobItemsDamageInt16(t *testing.T) {
	t.Parallel()
	slot := int32(2)
	encoded := encodeNativeMobItems([]nativeMobItem{
		{Name: "minecraft:potion", Count: 1, Damage: 17, WasPickedUp: 0, Slot: &slot},
		{Name: "minecraft:custom", Count: 1, Damage: 40000, WasPickedUp: 1},
	}, "ChestItems")
	first := encoded[0].(map[string]any)
	dmg, ok := first["Damage"].(int16)
	if !ok || dmg != 17 {
		t.Fatalf("Damage = %#v (%T), want int16(17)", first["Damage"], first["Damage"])
	}
	second := encoded[1].(map[string]any)
	dmg32, ok := second["Damage"].(int32)
	if !ok || dmg32 != 40000 {
		t.Fatalf("out-of-range Damage = %#v (%T), want int32(40000)", second["Damage"], second["Damage"])
	}
}
