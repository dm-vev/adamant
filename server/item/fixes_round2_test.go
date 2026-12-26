package item

import "testing"

func TestWithDurabilityPersistentElytra(t *testing.T) {
	elytra := NewStack(Elytra{}, 1)
	for _, d := range []int{0, -1, -100} {
		got := elytra.WithDurability(d)
		if got.Empty() {
			t.Fatalf("Elytra.WithDurability(%d) broke persistent item", d)
		}
		if _, ok := got.Item().(Elytra); !ok {
			t.Fatalf("Elytra.WithDurability(%d) changed item to %T", d, got.Item())
		}
		if got.Durability() != 1 {
			t.Fatalf("Elytra.WithDurability(%d).Durability() = %d, want 1", d, got.Durability())
		}
	}
}
