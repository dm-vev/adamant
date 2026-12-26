package menu

import (
	"fmt"

	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/event"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/world"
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
			t.returnUndropped(from, toDrop.Grow(-n))
		}
	})
	return nil
}

// returnUndropped restores leftover items refused by Owner.Drop back into from
// when compatible, then into the main inventory, recording every change in
// t.changes. Any remainder that fits nowhere is dropped as an item entity so
// items are never silently discarded.
func (t *Tx) returnUndropped(from Ref, leftover item.Stack) {
	if leftover.Empty() {
		return
	}
	leftover = t.mergeIntoSlot(from, leftover, false)
	if !leftover.Empty() && t.o.Inv.Main != nil {
		size := t.o.Inv.Main.Size()
		for pass := range 2 {
			emptyOnly := pass == 1
			if emptyOnly {
				leftover = t.mergeIntoSlot(from, leftover, true)
			}
			for idx := range size {
				if leftover.Empty() {
					return
				}
				slot := Slot{Inv: t.o.Inv.Main, Index: idx}
				ref := Ref{Slot: slot}
				if t.o.Name != nil {
					ref = t.named(slot, RoleInventory)
				}
				leftover = t.mergeIntoSlot(ref, leftover, emptyOnly)
			}
		}
	} else if !leftover.Empty() {
		leftover = t.mergeIntoSlot(from, leftover, true)
	}
	if !leftover.Empty() && t.o.Tx != nil && t.o.Owner != nil && t.o.Tx.World().EntityRegistry().Config().Item != nil {
		t.o.Tx.AddEntity(entity.NewItem(world.EntitySpawnOpts{Position: t.o.Owner.Position()}, leftover))
	}
}

func (t *Tx) mergeIntoSlot(ref Ref, leftover item.Stack, emptyOnly bool) item.Stack {
	if ref.Inv == nil || leftover.Empty() {
		return leftover
	}
	cur, err := ref.Inv.Item(ref.Index)
	if err != nil {
		return leftover
	}
	if cur.Empty() {
		if !emptyOnly {
			return leftover
		}
		put := min(leftover.Count(), leftover.MaxCount())
		if err := t.set(ref, leftover.Grow(put-leftover.Count())); err == nil {
			return leftover.Grow(-put)
		}
		return leftover
	}
	if emptyOnly || !cur.Comparable(leftover) || cur.Count() >= cur.MaxCount() {
		return leftover
	}
	put := min(leftover.Count(), cur.MaxCount()-cur.Count())
	if err := t.set(ref, cur.Grow(put)); err == nil {
		return leftover.Grow(-put)
	}
	return leftover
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
