package menu

import (
	"fmt"

	"github.com/dm-vev/adamant/server/event"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
)

// Drop drops count items of a slot in front of the player, as Player.Drop
// does, after the HandleDrop handler of the inventory. The slot keeps what
// the player did not drop, which the handlers of the player may cancel. It
// refuses a stack cursed with binding in an armour slot and a locked item,
// as Move does.
func (t *Tx) Drop(from Ref, count int) error {
	if err := t.refused(); err != nil {
		return err
	}
	if count < 1 {
		return fmt.Errorf("drop count must be at least 1, got %v", count)
	}
	i, err := t.Item(from.Slot)
	if err != nil {
		return err
	}
	if err := t.ensureBindingAllowsRemoval(i, from.Slot, Slot{}); err != nil {
		return err
	}
	if err := t.ensureUnlockedForInventoryRemoval(i, from.Slot); err != nil {
		return err
	}
	if i.Count() < count {
		return fmt.Errorf("client attempted to drop %v items, but only %v present", count, i.Count())
	}

	if err := call(event.C(inventory.Holder(t.o.Owner)), from.Index, i.Grow(count-i.Count()), from.Inv.Handler().HandleDrop); err != nil {
		return err
	}

	toDrop := i.Grow(count - i.Count())
	if err := t.set(from, i.Grow(-count)); err != nil {
		return err
	}
	t.deferCommit(func() {
		n := t.o.Owner.Drop(toDrop)
		if n < toDrop.Count() {
			t.returnUndropped(from.Slot, toDrop.Grow(-n))
		}
	})
	return nil
}

// returnUndropped restores leftover items refused by Owner.Drop back into slot
// when compatible, or into the main inventory otherwise.
func (t *Tx) returnUndropped(slot Slot, leftover item.Stack) {
	if leftover.Empty() {
		return
	}
	if slot.Inv != nil {
		if cur, err := slot.Inv.Item(slot.Index); err == nil {
			if cur.Empty() {
				if err := slot.Inv.SetItem(slot.Index, leftover); err == nil {
					return
				}
			} else if cur.Comparable(leftover) && cur.Count()+leftover.Count() <= cur.MaxCount() {
				if err := slot.Inv.SetItem(slot.Index, cur.Grow(leftover.Count())); err == nil {
					return
				}
			}
		}
	}
	if t.o.Inv.Main != nil {
		_, _ = t.o.Inv.Main.AddItem(leftover)
	}
}

// Destroy removes count items of a slot. Only a player in a game mode with
// the creative inventory may, and not a locked item.
func (t *Tx) Destroy(from Ref, count int) error {
	if err := t.refused(); err != nil {
		return err
	}
	if count < 1 {
		return fmt.Errorf("destroy count must be at least 1, got %v", count)
	}
	if !t.o.Owner.GameMode().CreativeInventory() {
		return fmt.Errorf("can only destroy items in gamemode creative/spectator")
	}
	i, err := t.Item(from.Slot)
	if err != nil {
		return err
	}
	if err := t.ensureUnlockedForInventoryRemoval(i, from.Slot); err != nil {
		return err
	}
	if i.Count() < count {
		return fmt.Errorf("client attempted to destroy %v items, but only %v present", count, i.Count())
	}

	if err := t.set(from, i.Grow(-count)); err != nil {
		return err
	}
	return nil
}

// Touch sets a slot to what it holds, so that it counts as changed: a tool
// that wore while mining.
func (t *Tx) Touch(r Ref) error {
	if err := t.refused(); err != nil {
		return err
	}
	i, _ := t.Item(r.Slot)
	if err := t.set(r, i); err != nil {
		return err
	}
	return nil
}
