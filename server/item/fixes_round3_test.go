package item

import "testing"

func TestFixesRound3TridentAndMaceRepairableBy(t *testing.T) {
	var tr any = Trident{}
	if _, ok := tr.(Repairable); ok {
		t.Fatal("Trident should not implement Repairable (prevents anvil combine path)")
	}
	m := Mace{}
	if !m.RepairableBy(NewStack(BreezeRod{}, 1)) {
		t.Fatal("Mace should be repairable by breeze rod")
	}
	if m.RepairableBy(NewStack(Mace{}, 1)) {
		t.Fatal("Mace should not report RepairableBy(Mace{})")
	}
}
