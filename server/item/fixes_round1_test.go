package item

import "testing"

func TestPersistentDurableDamageClampsToOne(t *testing.T) {
	elytra := NewStack(Elytra{}, 1)
	damaged := elytra.Damage(elytra.MaxDurability() + 50)
	if damaged.Durability() != 1 {
		t.Fatalf("broken persistent elytra durability = %d, want 1", damaged.Durability())
	}
	if damaged.damage != elytra.MaxDurability()-1 {
		t.Fatalf("broken persistent elytra damage = %d, want %d", damaged.damage, elytra.MaxDurability()-1)
	}
}

func TestNBTInt16Widened(t *testing.T) {
	cases := []struct {
		name string
		val  any
		want int16
	}{
		{"int16", int16(17), 17},
		{"int32", int32(23), 23},
		{"int8", int8(5), 5},
		{"uint8", uint8(9), 9},
		{"string", "bad", 0},
	}
	for _, tc := range cases {
		if got := nbtInt16(map[string]any{"k": tc.val}, "k"); got != tc.want {
			t.Errorf("%s: nbtInt16(%#v) = %d, want %d", tc.name, tc.val, got, tc.want)
		}
	}
}

func TestStackFromStructureNBTNameOrder(t *testing.T) {
	data := map[string]any{
		"id":    "minecraft:iron_sword",
		"count": int32(1),
		"components": map[string]any{
			"minecraft:item_name":   map[string]any{"text": "Default Item Name"},
			"minecraft:custom_name": map[string]any{"text": "Custom Anvil Name"},
		},
	}
	for range 20 {
		s, err := StackFromStructureNBT(data)
		if err != nil {
			t.Fatal(err)
		}
		if s.CustomName() != "Custom Anvil Name" {
			t.Fatalf("custom name = %q, want %q", s.CustomName(), "Custom Anvil Name")
		}
	}
}
