package menu_test

import (
	"testing"

	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

func TestDropReturnUndroppedRecordsChanges(t *testing.T) {
	inTx(t, func(tx *world.Tx) {
		o := &fakeOwner{mode: world.GameModeSurvival, refuseDrops: true}
		b, inv := ownerBatch(tx, nil, o)
		_ = inv.Main.SetItem(0, apples(5))
		if err := b.Drop(ref(inv.Main, 0, 7), 3); err != nil {
			t.Fatal(err)
		}
		b.Commit()
		if !slotOf(inv.Main, 0).Equal(apples(5)) {
			t.Fatalf("slot 0 = %v, want 5 apples", slotOf(inv.Main, 0))
		}
		changes := b.Changes()
		if len(changes) < 2 {
			t.Fatalf("expected drop and restore recorded in changes, got %d", len(changes))
		}
		last := changes[len(changes)-1]
		if last.Ref.Index != 0 || !last.After.Equal(apples(5)) {
			t.Fatalf("last change = (slot %d, %v), want (slot 0, 5 apples)", last.Ref.Index, last.After)
		}
	})
}

func TestDropReturnUndroppedMergesBeforeEmptySlots(t *testing.T) {
	inTx(t, func(tx *world.Tx) {
		o := &fakeOwner{mode: world.GameModeSurvival, refuseDrops: true}
		b, inv := ownerBatch(tx, nil, o)
		_ = inv.Main.SetItem(0, apples(3))
		_ = inv.Main.SetItem(2, apples(10))
		// Returned apples merge into slot 2 before any empty slot is used.
		if err := b.Drop(ref(inv.Main, 0, 10), 3); err != nil {
			t.Fatal(err)
		}
		b.Commit()
		if !slotOf(inv.Main, 2).Equal(apples(13)) {
			t.Fatalf("slot 2 = %v, want 13 apples (merged in pass 0)", slotOf(inv.Main, 2))
		}
		if !slotOf(inv.Main, 1).Empty() {
			t.Fatalf("slot 1 = %v, want empty (pass 0 must not fill empty slots)", slotOf(inv.Main, 1))
		}
		if !slotOf(inv.Main, 0).Empty() {
			t.Fatalf("slot 0 = %v, want empty after merging into slot 2", slotOf(inv.Main, 0))
		}

		// Without a matching stack, the original slot has priority.
		b, inv = ownerBatch(tx, nil, o)
		_ = inv.Main.SetItem(2, item.Stack{})
		_ = inv.Main.SetItem(5, apples(4))
		if err := b.Drop(ref(inv.Main, 5, 11), 4); err != nil {
			t.Fatal(err)
		}
		b.Commit()
		if !slotOf(inv.Main, 5).Equal(apples(4)) {
			t.Fatalf("slot 5 = %v, want 4 apples restored to origin slot", slotOf(inv.Main, 5))
		}
		if !slotOf(inv.Main, 0).Empty() {
			t.Fatalf("slot 0 = %v, want empty", slotOf(inv.Main, 0))
		}
	})
}
