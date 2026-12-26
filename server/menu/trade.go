package menu

import (
	"fmt"
	"math"

	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/event"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/world"
)

// Trade makes offer index of the merchant of the menu times times, paid with
// the two trade inputs, and shows the client the offers as they are after it.
//
// Each trade needs the offer to have uses left and the inputs to pay the
// priced first cost and the second cost, the first input slot paying the
// first; the results of repeated trades must stack. The first input may not
// be locked.
func (t *Tx) Trade(index, times int) error {
	if err := t.refused(); err != nil {
		return err
	}
	if times < 1 {
		return fmt.Errorf("trade times must be at least 1, got %v", times)
	}
	tx, owner := t.o.Tx, t.o.Owner
	_, merchant, err := t.o.Menu.Merchant(tx)
	if err != nil {
		return err
	}

	inputA, _ := t.o.Inv.UI.Item(UITradeInputA)
	inputB, _ := t.o.Inv.UI.Item(UITradeInputB)
	if err := ensureUnlockedForCrafting(inputA); err != nil {
		return err
	}

	// Validate upfront before changing slots or deferring merchant state mutation.
	offer, err := t.validateTrade(merchant, index, times, inputA, inputB)
	if err != nil {
		return err
	}

	costA, costB := offer.CostA(), offer.SecondaryInput
	var output item.Stack
	for range times {
		inputA = inputA.Grow(-costA.Count())
		if !costB.Empty() {
			inputB = inputB.Grow(-costB.Count())
		}
		if output.Empty() {
			output = offer.Output
		} else {
			output = output.Grow(offer.Output.Count())
		}
	}
	for _, in := range [...]struct {
		slot  int
		stack item.Stack
	}{{UITradeInputA, inputA}, {UITradeInputB, inputB}} {
		if err := t.set(t.named(Slot{Inv: t.o.Inv.UI, Index: in.slot}, RoleTradeInput), in.stack); err != nil {
			return err
		}
	}
	if err := t.createResults(output); err != nil {
		return err
	}
	t.recordPendingTrade(index, times)
	t.deferCommit(func() {
		for range times {
			completed, err := merchant.CompleteMerchantTrade(tx, owner, index)
			if err != nil {
				t.notifyMerchantError("failed to complete merchant trade", err)
				return
			}
			if !completed {
				return
			}
		}
		if t.o.Viewer != nil {
			if updated, err := merchant.MerchantOffersFor(owner); err == nil {
				t.o.Viewer.ViewTrades(t.o.Menu, merchant, updated)
			}
		}
	})
	return nil
}

// TakeTrade makes offer index once, paid from the main inventory, and puts
// count items of its result in to.
//
// count must be the count of the result of the offer, which must have uses
// left, and the result must fit in to and be taken there
// (ErrSlotRefusesItem); both are checked before anything is paid. The items
// paid may not be locked, and the HandleTake handler of the main inventory
// for each slot paid and the HandlePlace handler of the inventory of to may
// cancel the trade. A failure to load the offers after the trade closes the
// menu.
func (t *Tx) TakeTrade(index, count int, to Ref) error {
	if err := t.refused(); err != nil {
		return err
	}
	tx, c := t.o.Tx, t.o.Owner
	_, merchant, err := t.o.Menu.Merchant(tx)
	if err != nil {
		return err
	}
	offers, err := merchant.MerchantOffersFor(c)
	if err != nil {
		t.notifyMerchantError("failed to load merchant offers for trade", err)
		return err
	}
	if index < 0 || index >= len(offers) {
		return fmt.Errorf("merchant offer %d is out of range", index)
	}
	offer := offers[index]
	if offer.Uses+t.pendingTradeUses[index] >= offer.MaxUses || offer.Input.Empty() || offer.Output.Empty() || count != offer.Output.Count() {
		return fmt.Errorf("merchant offer %d is unavailable", index)
	}

	main := t.o.Inv.Main
	originals := main.Slots()
	remaining, err := deductTradeInputs(originals, offer.CostA(), offer.SecondaryInput)
	if err != nil {
		return err
	}

	destInventory := to.Inv
	destination, err := t.Item(to.Slot)
	if err != nil {
		return err
	}
	if destInventory == main {
		slot := to.Index
		if slot < 0 || slot >= len(remaining) {
			return fmt.Errorf("trade destination slot is out of range")
		}
		destination = remaining[slot]
	}
	if !destination.Empty() && (!destination.Comparable(offer.Output) || destination.Count()+offer.Output.Count() > destination.MaxCount()) {
		return fmt.Errorf("merchant result does not fit in destination")
	}
	result := offer.Output
	if !destination.Empty() {
		result = destination.Grow(offer.Output.Count())
	}
	if err := ensureAccepts(to, result); err != nil {
		return err
	}

	context := event.C(inventory.Holder(c))
	for slot, after := range remaining {
		before := originals[slot]
		if before.Equal(after) {
			continue
		}
		taken := before.Grow(-after.Count())
		if err := ensureUnlockedForCrafting(taken); err != nil {
			return err
		}
		if err := call(context, slot, taken, main.Handler().HandleTake); err != nil {
			return err
		}
	}
	if err := call(context, to.Index, offer.Output, destInventory.Handler().HandlePlace); err != nil {
		return err
	}
	for slot, after := range remaining {
		if originals[slot].Equal(after) {
			continue
		}
		if err := t.set(t.named(Slot{Inv: main, Index: slot}, RoleInventory), after); err != nil {
			return err
		}
	}
	if err := t.set(to, result); err != nil {
		return err
	}
	t.recordPendingTrade(index, 1)
	t.deferCommit(func() {
		t.completeMerchantTrade(tx, c, merchant, index)
	})
	return nil
}

func (t *Tx) completeMerchantTrade(tx *world.Tx, c Owner, merchant entity.Merchant, index int) {
	completed, err := merchant.CompleteMerchantTrade(tx, c, index)
	if err != nil {
		t.notifyMerchantError("failed to complete merchant trade", err)
		return
	}
	if !completed {
		return
	}
	updatedOffers, err := merchant.MerchantOffersFor(c)
	if err != nil {
		t.notifyMerchantError("failed to reload merchant offers", err)
		c.CloseMenu(false)
		return
	}
	if t.o.Viewer != nil {
		t.o.Viewer.ViewTrades(t.o.Menu, merchant, updatedOffers)
	}
}

// recordPendingTrade records deferred uses for merchant offer index within
// this batch so subsequent trades cannot exceed MaxUses before Commit.
func (t *Tx) recordPendingTrade(index, times int) {
	if t.pendingTradeUses == nil {
		t.pendingTradeUses = make(map[int]int)
	}
	t.pendingTradeUses[index] += times
}

// validateTrade checks upfront that merchant offer index can be performed
// times times with inputA and inputB before mutating merchant state.
func (t *Tx) validateTrade(merchant entity.Merchant, index, times int, inputA, inputB item.Stack) (entity.MerchantOffer, error) {
	initialOffers, err := merchant.MerchantOffersFor(t.o.Owner)
	if err != nil {
		t.notifyMerchantError("failed to load merchant offers for trade", err)
		return entity.MerchantOffer{}, err
	}
	if index < 0 || index >= len(initialOffers) {
		return entity.MerchantOffer{}, fmt.Errorf("merchant offer %d is out of range", index)
	}
	first := initialOffers[index]
	used := first.Uses + t.pendingTradeUses[index]
	if used >= first.MaxUses || first.Input.Empty() || first.Output.Empty() {
		return entity.MerchantOffer{}, fmt.Errorf("merchant offer %d is unavailable", index)
	}
	if first.MaxUses-used < times {
		return entity.MerchantOffer{}, fmt.Errorf("merchant offer %d does not have %d uses left", index, times)
	}
	firstCostA, firstCostB := first.CostA(), first.SecondaryInput
	if firstCostA.Count() > 0 && times > math.MaxInt/firstCostA.Count() {
		return entity.MerchantOffer{}, fmt.Errorf("merchant offer %d cost overflows int", index)
	}
	if firstCostB.Count() > 0 && times > math.MaxInt/firstCostB.Count() {
		return entity.MerchantOffer{}, fmt.Errorf("merchant offer %d secondary cost overflows int", index)
	}
	if first.Output.Count() > 0 && times > math.MaxInt/first.Output.Count() {
		return entity.MerchantOffer{}, fmt.Errorf("merchant offer %d output overflows int", index)
	}
	if !merchantPays(inputA, firstCostA) || !merchantPays(inputB, firstCostB) ||
		inputA.Count() < firstCostA.Count()*times ||
		(!firstCostB.Empty() && inputB.Count() < firstCostB.Count()*times) {
		return entity.MerchantOffer{}, fmt.Errorf("merchant offer %d: inputs %v and %v do not pay %d times %v and %v", index, inputA, inputB, times, firstCostA, firstCostB)
	}
	if first.Output.Count()*times > first.Output.MaxCount() {
		return entity.MerchantOffer{}, fmt.Errorf("merchant offer %d: repeated results do not stack", index)
	}
	if !firstCostB.Empty() {
		if err := ensureUnlockedForCrafting(inputB); err != nil {
			return entity.MerchantOffer{}, err
		}
	}
	return first, nil
}

// deductTradeInputs returns a copy of originals with costA and costB removed,
// or an error if the inventory lacks either cost.
func deductTradeInputs(originals []item.Stack, costA, costB item.Stack) ([]item.Stack, error) {
	remaining := append([]item.Stack(nil), originals...)
	for _, cost := range [2]item.Stack{costA, costB} {
		if cost.Empty() {
			continue
		}
		needed := cost.Count()
		for slot, stack := range remaining {
			if stack.Empty() || !stack.Comparable(cost) {
				continue
			}
			removed := min(needed, stack.Count())
			remaining[slot] = stack.Grow(-removed)
			needed -= removed
			if needed == 0 {
				break
			}
		}
		if needed != 0 {
			return nil, fmt.Errorf("merchant trade inputs are missing")
		}
	}
	return remaining, nil
}

// merchantPays reports if the stack in an input slot pays a cost: an empty
// cost needs nothing, otherwise the same item at least as many times.
func merchantPays(input, cost item.Stack) bool {
	if cost.Empty() {
		return true
	}
	return !input.Empty() && input.Comparable(cost) && input.Count() >= cost.Count()
}

// notifyMerchantError logs an error of the merchant of a trade and tells the
// player that its offers are unavailable.
func (t *Tx) notifyMerchantError(message string, err error) {
	if t.o.Log != nil {
		t.o.Log.Error(message, "err", err)
	}
	if t.o.Owner != nil {
		t.o.Owner.Message("Merchant offers are temporarily unavailable.")
	}
}
