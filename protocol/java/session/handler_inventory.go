package session

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/recipe"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/world"
)

func (s *Session) handleBundleItemSelected(pk *v777.PlayC2SBundleItemSelectedPacket, _ *world.Tx, c Controllable) error {
	if c == nil || s.ui == nil || s.inv == nil {
		return nil
	}
	m := s.menu.Load()
	slot, ok := s.resolveClickSlot(m, int(pk.SlotIndex))
	if !ok || slot.Inv == nil {
		return nil
	}
	ex := s.extras()
	ex.inInventoryTx.Store(true)
	defer ex.inInventoryTx.Store(false)

	b := c.BeginMenu(s.nameMenuSlot)
	cur, err := b.Item(slot)
	if err != nil {
		b.Rollback()
		return nil
	}
	if _, isBundle := cur.Item().(item.Bundle); !isBundle {
		b.Rollback()
		return nil
	}
	ref := menu.Ref{Slot: slot, Name: s.nameMenuSlot(slot, 0)}
	if err := b.SelectBundleItem(ref, int(pk.SelectedItemIndex)); err != nil {
		b.Rollback()
		return nil
	}
	b.Commit()
	return nil
}

func (s *Session) handleSetCarriedItem(pk *v777.PlayC2SSetCarriedItemPacket, _ *world.Tx, c Controllable) error {
	if c == nil || pk.Slot < 0 || pk.Slot > 8 {
		return nil
	}
	ex := s.extras()
	ex.changingHeldSlot.Store(true)
	defer ex.changingHeldSlot.Store(false)
	_ = c.SetHeldSlot(int(pk.Slot))
	return nil
}

const maxAnvilNameChars = 50

func (s *Session) handleContainerClose(pk *v777.PlayC2SContainerClosePacket, _ *world.Tx, c Controllable) error {
	if c == nil {
		return nil
	}
	if pk.ContainerID == 0 || s.menu.Load() == nil {
		ex := s.extras()
		ex.mu.Lock()
		ex.dragSlots = nil
		ex.selectedStonecutter = 0
		ex.selectedLoom = -1
		ex.mu.Unlock()
		c.MoveItemsToInventory()
		return nil
	}
	if pk.ContainerID != s.currentMenuContainerID() {
		return nil
	}
	ex := s.extras()
	ex.mu.Lock()
	ex.dragSlots = nil
	ex.anvilName = ""
	ex.anvilNameSet = false
	ex.anvilNameUsed = false
	ex.selectedTrade = 0
	ex.selectedStonecutter = 0
	ex.selectedLoom = -1
	ex.mu.Unlock()
	c.CloseMenu(true)
	c.MoveItemsToInventory()
	return nil
}

func (s *Session) handleContainerSlotStateChanged(pk *v777.PlayC2SContainerSlotStateChangedPacket, _ *world.Tx, c Controllable) error {
	if c == nil || c.Dead() {
		return nil
	}
	m := s.menu.Load()
	if m == nil || m.Kind() != menu.Crafter || pk.ContainerID <= 0 || pk.ContainerID != s.currentMenuContainerID() {
		return nil
	}
	_ = c.SetCrafterSlotDisabled(m.Pos(), int(pk.SlotID), !pk.NewState)
	return nil
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	count := 0
	for i := 0; i < len(s); {
		if count == maxRunes {
			return strings.Clone(s[:i])
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
		count++
	}
	return s
}

func (s *Session) handleRenameItem(pk *v777.PlayC2SRenameItemPacket, _ *world.Tx, _ Controllable) error {
	m := s.menu.Load()
	if m == nil || m.Kind() != menu.Anvil || !utf8.ValidString(pk.Name) {
		return nil
	}
	name := truncateRunes(pk.Name, maxAnvilNameChars)
	ex := s.extras()
	ex.mu.Lock()
	ex.anvilName = name
	ex.anvilNameSet = true
	ex.mu.Unlock()
	preview, _ := s.previewMenuResult(m)
	s.sendOpenMenuSlot(2, preview)
	return nil
}

func (s *Session) handleSelectTrade(pk *v777.PlayC2SSelectTradePacket, tx *world.Tx, c Controllable) error {
	m := s.menu.Load()
	if m == nil || m.Kind() != menu.Merchant || pk.Item < 0 {
		return nil
	}
	selected := int(pk.Item)
	ex := s.extras()
	ex.mu.Lock()
	ex.selectedTrade = selected
	offers := ex.merchantOffers
	ex.mu.Unlock()
	if c == nil || s.ui == nil || s.inv == nil {
		return nil
	}
	if tx != nil && c.H() != nil {
		if _, merchant, err := m.Merchant(tx); err == nil {
			if live, err := merchant.MerchantOffersFor(c); err == nil {
				offers = live
				ex.mu.Lock()
				ex.merchantOffers = slices.Clone(live)
				ex.mu.Unlock()
			}
		}
	}
	ex.inInventoryTx.Store(true)
	defer ex.inInventoryTx.Store(false)

	b := c.BeginMenu(s.nameMenuSlot)
	s.tryMoveTradeItems(b, offers, selected)
	b.Commit()
	s.ResyncInventory()
	return nil
}

func (s *Session) tryMoveTradeItems(b *menu.Tx, offers []entity.MerchantOffer, selected int) {
	invTargets := make([]menu.Slot, 36)
	for i := range 36 {
		invTargets[i] = menu.Slot{Inv: s.inv, Index: i}
	}
	for _, uiSlot := range [2]int{menu.UITradeInputA, menu.UITradeInputB} {
		srcSlot := menu.Slot{Inv: s.ui, Index: uiSlot}
		st, err := b.Item(srcSlot)
		if err != nil || st.Empty() {
			continue
		}
		_ = s.moveStackToTargets(b, menu.Ref{Slot: srcSlot, Name: s.nameMenuSlot(srcSlot, 0)}, st, invTargets)
	}
	if selected < 0 || selected >= len(offers) {
		return
	}
	o := offers[selected]
	if (o.MaxUses > 0 && o.Uses >= o.MaxUses) || o.Input.Empty() || o.Output.Empty() {
		return
	}
	s.fillTradeInputSlot(b, menu.UITradeInputA, o.CostA())
	if !o.SecondaryInput.Empty() {
		s.fillTradeInputSlot(b, menu.UITradeInputB, o.SecondaryInput)
	} else {
		// If returning UITradeInputB failed because the inventory was full,
		// retry once after filling UITradeInputA may have freed a slot.
		bSlot := menu.Slot{Inv: s.ui, Index: menu.UITradeInputB}
		if leftover, err := b.Item(bSlot); err == nil && !leftover.Empty() {
			_ = s.moveStackToTargets(b, menu.Ref{Slot: bSlot, Name: s.nameMenuSlot(bSlot, 0)}, leftover, invTargets)
		}
	}
}

func (s *Session) fillTradeInputSlot(b *menu.Tx, uiSlot int, cost item.Stack) {
	if cost.Empty() || s.ui == nil || s.inv == nil {
		return
	}
	dstSlot := menu.Slot{Inv: s.ui, Index: uiSlot}
	dstRef := menu.Ref{Slot: dstSlot, Name: s.nameMenuSlot(dstSlot, 0)}
	cur, err := b.Item(dstSlot)
	if err != nil {
		return
	}
	if !cur.Empty() && !cur.Comparable(cost) {
		return
	}
	maxFill := cost.MaxCount()
	filled := cur.Count()
	for i := range 36 {
		if filled >= maxFill {
			break
		}
		srcSlot := menu.Slot{Inv: s.inv, Index: i}
		st, err := b.Item(srcSlot)
		if err != nil || st.Empty() || !st.Comparable(cost) {
			continue
		}
		if !cur.Empty() && !st.Comparable(cur) {
			continue
		}
		take := min(st.Count(), maxFill-filled)
		if take <= 0 {
			continue
		}
		srcRef := menu.Ref{Slot: srcSlot, Name: s.nameMenuSlot(srcSlot, 0)}
		if err := b.Move(srcRef, dstRef, take); err == nil {
			filled += take
			cur, _ = b.Item(dstSlot)
		}
	}
}

func (s *Session) handleSetBeacon(pk *v777.PlayC2SSetBeaconPacket, _ *world.Tx, c Controllable) error {
	if c == nil || c.Dead() {
		return nil
	}
	m := s.menu.Load()
	if m == nil || m.Kind() != menu.Beacon {
		return nil
	}
	primary, ok := beaconEffectFromOptional(s.table(), pk.Primary)
	if !ok {
		return nil
	}
	secondary, _ := beaconEffectFromOptional(s.table(), pk.Secondary)
	ex := s.extras()
	ex.inInventoryTx.Store(true)
	defer ex.inInventoryTx.Store(false)

	b := c.BeginMenu(s.nameMenuSlot)
	if err := b.PayBeacon(primary, secondary); err != nil {
		b.Rollback()
		s.ResyncInventory()
		return nil
	}
	b.Commit()
	s.ResyncInventory()
	return nil
}

func beaconEffectFromOptional(data *javadata.Table, optID interface{ Value() (int32, bool) }) (effect.LastingType, bool) {
	if data == nil {
		data = javadata.Latest()
	}
	id, ok := optID.Value()
	if !ok {
		return nil, false
	}
	name, ok := data.MobEffectName(id)
	if !ok {
		return nil, false
	}
	t, ok := effect.ByName(name)
	if !ok {
		return nil, false
	}
	lt, ok := t.(effect.LastingType)
	return lt, ok
}

func (s *Session) handleContainerButtonClick(pk *v777.PlayC2SContainerButtonClickPacket, tx *world.Tx, c Controllable) error {
	if c == nil || c.Dead() {
		return nil
	}
	m := s.menu.Load()
	if m == nil || pk.ContainerID <= 0 || pk.ContainerID != s.currentMenuContainerID() {
		return nil
	}
	switch m.Kind() {
	case menu.Enchantment:
		ex := s.extras()
		ex.inInventoryTx.Store(true)
		defer ex.inInventoryTx.Store(false)
		b := c.BeginMenu(s.nameMenuSlot)
		if err := b.Enchant(int(pk.ButtonID)); err != nil {
			b.Rollback()
			s.ResyncInventory()
			return nil
		}
		resSlot := menu.Slot{Inv: s.ui, Index: menu.UIResult}
		inSlot := menu.Slot{Inv: s.ui, Index: menu.UIEnchantingInput}
		if res, err := b.Item(resSlot); err == nil && !res.Empty() {
			if err := b.Move(
				menu.Ref{Slot: resSlot, Name: s.nameMenuSlot(resSlot, menu.RoleResult)},
				menu.Ref{Slot: inSlot, Name: s.nameMenuSlot(inSlot, menu.RoleEnchantingInput)},
				res.Count(),
			); err != nil {
				b.Rollback()
				s.ResyncInventory()
				return nil
			}
		}
		b.Commit()
		s.ViewEnchantmentOptions([3]menu.EnchantmentOption{})
		s.ResyncInventory()
	case menu.Lectern:
		return s.handleLecternButtonClick(pk, m, tx, c)
	case menu.Stonecutter:
		if pk.ButtonID < 0 {
			return nil
		}
		ex := s.extras()
		ex.mu.Lock()
		ex.selectedStonecutter = int(pk.ButtonID)
		ex.mu.Unlock()
		s.ResyncInventory()
	case menu.Loom:
		patterns := loomSelectablePatterns(s.table(), s.ui)
		if pk.ButtonID >= 0 && int(pk.ButtonID) < len(patterns) {
			ex := s.extras()
			ex.mu.Lock()
			ex.selectedLoom = int(pk.ButtonID)
			ex.mu.Unlock()
			s.writePacket(&v777.PlayS2CContainerSetDataPacket{
				ContainerID: pk.ContainerID,
				IDField:     0,
				Value:       int16(pk.ButtonID),
			})
			s.ResyncInventory()
		}
	}
	return nil
}

func (s *Session) handleLecternButtonClick(pk *v777.PlayC2SContainerButtonClickPacket, m *menu.Menu, tx *world.Tx, c Controllable) error {
	if tx == nil {
		return nil
	}
	l, ok := tx.Block(m.Pos()).(block.Lectern)
	if !ok || l.Book.Empty() {
		return nil
	}
	var page int
	switch {
	case pk.ButtonID == 1:
		page = l.Page - 1
	case pk.ButtonID == 2:
		page = l.Page + 1
	case pk.ButtonID == 3:
		if err := c.TakeLecternBook(m.Pos()); err != nil {
			return nil
		}
		c.CloseMenu(false)
		return nil
	case pk.ButtonID >= 100:
		page = int(pk.ButtonID) - 100
	default:
		return nil
	}
	if page < 0 {
		return nil
	}
	if err := c.TurnLecternPage(m.Pos(), page); err == nil {
		if updated, ok := tx.Block(m.Pos()).(block.Lectern); ok {
			s.writePacket(&v777.PlayS2CContainerSetDataPacket{
				ContainerID: pk.ContainerID,
				IDField:     0,
				Value:       int16(updated.Page),
			})
		}
	}
	return nil
}

func (s *Session) handleSetCreativeModeSlot(pk *v777.PlayC2SSetCreativeModeSlotPacket, _ *world.Tx, c Controllable) error {
	if c == nil || c.Dead() || !c.GameMode().CreativeInventory() {
		return nil
	}
	if isForbiddenCreativeWireItem(s.table(), pk.Item) {
		if pk.SlotNum >= 0 && pk.SlotNum < 46 {
			if dst, ok := s.playerContainerToMenuSlot(int(pk.SlotNum)); ok && dst.Inv != nil {
				s.sendPlayerSlot(pk.SlotNum, slotItemOrEmpty(dst.Inv, dst.Index))
			}
		}
		s.writePacket(&v777.PlayS2CSetCursorItemPacket{Contents: v777.ItemStack{}})
		return nil
	}
	wanted := decodeItemStack(s.table(), pk.Item)
	if pk.SlotNum < 0 {
		if !wanted.Empty() && s.creativeDropLimit.allow(time.Now(), 16, 32) {
			c.Drop(wanted)
		}
		return nil
	}
	if pk.SlotNum >= 46 {
		s.ResyncInventory()
		return nil
	}
	dst, ok := s.playerContainerToMenuSlot(int(pk.SlotNum))
	if !ok || dst.Inv == nil || s.ui == nil {
		return nil
	}
	ex := s.extras()
	ex.inInventoryTx.Store(true)
	defer ex.inInventoryTx.Store(false)

	b := c.BeginMenu(s.nameMenuSlot)
	if err := s.applyCreativeSlot(b, pk.SlotNum, dst, pk.Item, wanted); err != nil {
		b.Rollback()
		s.ResyncInventory()
		return nil
	}
	if pk.SlotNum >= 5 && pk.SlotNum <= 8 {
		ex.lastSelfEquipNano.Store(time.Now().UnixNano())
	}
	b.Commit()
	if !wanted.Empty() {
		s.sendPlayerSlot(pk.SlotNum, slotItemOrEmpty(dst.Inv, dst.Index))
	}
	return nil
}

func (s *Session) applyCreativeSlot(b *menu.Tx, slotNum int16, dst menu.Slot, wire v777.ItemStack, wanted item.Stack) error {
	dstRef := menu.Ref{Slot: dst, Name: s.nameMenuSlot(dst, 0)}
	if cur, err := b.Item(dst); err == nil && !cur.Empty() {
		if !wanted.Empty() && cur.Equal(wanted) {
			s.rememberCreativeSlot(slotNum, wire, wanted)
			return nil
		}
		if err := b.Destroy(dstRef, cur.Count()); err != nil {
			return err
		}
	}
	if wanted.Empty() {
		s.rememberCreativeSlot(slotNum, v777.ItemStack{}, item.Stack{})
		return nil
	}
	resSlot := menu.Slot{Inv: s.ui, Index: menu.UIResult}
	resRef := menu.Ref{Slot: resSlot, Name: s.nameMenuSlot(resSlot, menu.RoleResult)}
	if prevRes, err := b.Item(resSlot); err == nil && !prevRes.Empty() {
		if err := b.Destroy(resRef, prevRes.Count()); err != nil {
			return err
		}
	}
	if err := b.CreateCreativeStack(wanted); err != nil {
		return err
	}
	created, err := b.Item(resSlot)
	if err != nil || created.Empty() {
		return fmt.Errorf("missing creative output")
	}
	takeCount := min(wanted.Count(), created.Count())
	if takeCount > 0 {
		if err := b.Move(resRef, dstRef, takeCount); err != nil {
			return err
		}
	}
	if rem, err := b.Item(resSlot); err == nil && !rem.Empty() {
		_ = b.Destroy(resRef, rem.Count())
	}
	s.rememberCreativeSlot(slotNum, wire, wanted)
	return nil
}

func (s *Session) currentMenuContainerID() int32 {
	s.menuMu.Lock()
	cid := s.menuContainerID
	s.menuMu.Unlock()
	return cid
}

func (s *Session) handleContainerClick(pk *v777.PlayC2SContainerClickPacket, tx *world.Tx, c Controllable) error {
	if c == nil || c.Dead() || s.ui == nil || s.inv == nil {
		return nil
	}
	m := s.menu.Load()
	if pk.ContainerID == 0 {
		m = nil
	} else if m == nil || pk.ContainerID != s.currentMenuContainerID() {
		s.ResyncInventory()
		return nil
	}
	ex := s.extras()
	ex.inInventoryTx.Store(true)
	defer ex.inInventoryTx.Store(false)

	ex.mu.Lock()
	ex.anvilNameUsed = false
	ex.mu.Unlock()

	var prevLoomPat item.Stack
	if m != nil && m.Kind() == menu.Loom {
		prevLoomPat = slotItemOrEmpty(s.ui, menu.UILoomPattern)
	}

	b := c.BeginMenu(s.nameMenuSlot)
	err := s.applyContainerClick(&b, tx, pk, m, c)
	if err != nil {
		b.Rollback()
		ex.mu.Lock()
		ex.anvilNameUsed = false
		ex.mu.Unlock()
		s.ResyncInventory()
		return nil
	}
	if m == nil && isArmorOrOffhandClick(pk) {
		ex.lastSelfEquipNano.Store(time.Now().UnixNano())
	}
	b.Commit()
	ex.mu.Lock()
	if ex.anvilNameUsed {
		ex.anvilName = ""
		ex.anvilNameSet = false
		ex.anvilNameUsed = false
	}
	ex.mu.Unlock()
	if m != nil && m.Kind() == menu.Enchantment && !isEnchantableInput(slotItemOrEmpty(s.ui, menu.UIEnchantingInput)) {
		s.ViewEnchantmentOptions([3]menu.EnchantmentOption{})
	}
	if m != nil && m.Kind() == menu.Loom {
		curLoomPat := slotItemOrEmpty(s.ui, menu.UILoomPattern)
		same := prevLoomPat.Empty() == curLoomPat.Empty() && (prevLoomPat.Empty() || prevLoomPat.Comparable(curLoomPat))
		if !same {
			sel := -1
			if !curLoomPat.Empty() {
				if patterns := loomSelectablePatterns(s.table(), s.ui); len(patterns) == 1 {
					sel = 0
				}
			}
			ex.mu.Lock()
			ex.selectedLoom = sel
			ex.mu.Unlock()
			s.writePacket(&v777.PlayS2CContainerSetDataPacket{
				ContainerID: s.currentMenuContainerID(),
				IDField:     0,
				Value:       int16(sel),
			})
		}
	}
	s.ResyncInventory()
	return nil
}

func (s *Session) applyContainerClick(bPtr **menu.Tx, tx *world.Tx, pk *v777.PlayC2SContainerClickPacket, m *menu.Menu, c Controllable) error {
	b := *bPtr
	cursorSlot := menu.Slot{Inv: s.ui, Index: menu.UICursor}
	cursorRef := menu.Ref{Slot: cursorSlot, Name: s.nameMenuSlot(cursorSlot, 0)}

	if pk.ContainerIn == v777.ContainerInputQuickCraft {
		return s.applyQuickCraftClick(b, pk, m, cursorRef)
	}
	if pk.SlotNum == -999 || pk.SlotNum == -1 {
		return s.applyOutsideClick(b, pk, cursorRef)
	}
	if m != nil && ((m.Kind() == menu.Crafter && pk.SlotNum == 45) || m.Kind() == menu.Lectern) {
		return nil
	}
	targetSlot, ok := s.resolveClickSlot(m, int(pk.SlotNum))
	if !ok || targetSlot.Inv == nil {
		return fmt.Errorf("invalid container slot %d", pk.SlotNum)
	}
	targetRef := menu.Ref{Slot: targetSlot, Name: s.nameMenuSlot(targetSlot, 0)}

	switch pk.ContainerIn {
	case v777.ContainerInputPickup:
		return s.applyPickupClick(b, pk.ButtonNum, m, c, targetRef, cursorRef)
	case v777.ContainerInputQuickMove:
		return s.applyQuickMoveClick(bPtr, tx, m, c, int(pk.SlotNum), targetRef)
	case v777.ContainerInputSwap:
		return s.applySwapClick(b, pk.ButtonNum, targetRef)
	case v777.ContainerInputClone:
		return s.applyCloneClick(b, c, targetRef, cursorRef)
	case v777.ContainerInputThrow:
		return s.applyThrowClick(b, m, c, pk.ButtonNum, targetRef)
	case v777.ContainerInputPickupAll:
		return s.applyPickupAllClick(b, m, cursorRef)
	default:
		return fmt.Errorf("unsupported container input %d", pk.ContainerIn)
	}
}

func (s *Session) applyCloneClick(b *menu.Tx, c Controllable, targetRef, cursorRef menu.Ref) error {
	if c == nil || !c.GameMode().CreativeInventory() {
		return nil
	}
	cursorStack, err := b.Item(cursorRef.Slot)
	if err != nil || !cursorStack.Empty() {
		return nil
	}
	targetStack, err := b.Item(targetRef.Slot)
	if err != nil || targetStack.Empty() {
		return nil
	}
	maxCount := targetStack.MaxCount()
	if maxCount <= 0 {
		maxCount = targetStack.Count()
	}
	cloned := targetStack.Grow(maxCount - targetStack.Count())

	resSlot := menu.Slot{Inv: s.ui, Index: menu.UIResult}
	resRef := menu.Ref{Slot: resSlot, Name: s.nameMenuSlot(resSlot, menu.RoleResult)}
	if prevRes, err := b.Item(resSlot); err == nil && !prevRes.Empty() {
		if err := b.Destroy(resRef, prevRes.Count()); err != nil {
			return err
		}
	}
	if err := b.CreateCreativeStack(cloned); err != nil {
		return err
	}
	created, err := b.Item(resSlot)
	if err != nil || created.Empty() {
		return nil
	}
	if err := b.Move(resRef, cursorRef, created.Count()); err != nil {
		return err
	}
	if rem, err := b.Item(resSlot); err == nil && !rem.Empty() {
		_ = b.Destroy(resRef, rem.Count())
	}
	return nil
}

func (s *Session) applyOutsideClick(b *menu.Tx, pk *v777.PlayC2SContainerClickPacket, cursorRef menu.Ref) error {
	if pk.ContainerIn != v777.ContainerInputPickup {
		return nil
	}
	cur, err := b.Item(cursorRef.Slot)
	if err != nil || cur.Empty() {
		return nil
	}
	count := cur.Count()
	if pk.ButtonNum == 1 {
		count = 1
	}
	return b.Drop(cursorRef, count)
}

func (s *Session) applyPickupClick(b *menu.Tx, btn int8, m *menu.Menu, c Controllable, targetRef, cursorRef menu.Ref) error {
	if targetRef.Inv == s.ui && targetRef.Index == menu.UIResult {
		return s.applyResultPickup(b, m, c, targetRef, cursorRef)
	}
	targetStack, err := b.Item(targetRef.Slot)
	if err != nil {
		return err
	}
	cursorStack, err := b.Item(cursorRef.Slot)
	if err != nil {
		return err
	}
	if handled, err := s.applyBundlePickupClick(b, btn, targetStack, cursorStack, targetRef, cursorRef); handled {
		return err
	}
	if btn == 1 {
		if cursorStack.Empty() && !targetStack.Empty() {
			return b.Move(targetRef, cursorRef, (targetStack.Count()+1)/2)
		}
		if !cursorStack.Empty() {
			if targetStack.Empty() || (cursorStack.Comparable(targetStack) && targetStack.Count() < targetStack.MaxCount()) {
				return b.Move(cursorRef, targetRef, 1)
			}
			return b.Swap(cursorRef, targetRef)
		}
		return nil
	}
	if cursorStack.Empty() {
		if targetStack.Empty() {
			return nil
		}
		return b.Move(targetRef, cursorRef, targetStack.Count())
	}
	if targetStack.Empty() {
		return b.Move(cursorRef, targetRef, cursorStack.Count())
	}
	if cursorStack.Comparable(targetStack) {
		space := targetStack.MaxCount() - targetStack.Count()
		if space > 0 {
			return b.Move(cursorRef, targetRef, min(cursorStack.Count(), space))
		}
		return nil
	}
	return b.Swap(cursorRef, targetRef)
}

func isArmorOrOffhandClick(pk *v777.PlayC2SContainerClickPacket) bool {
	if (pk.SlotNum >= 5 && pk.SlotNum <= 8) || pk.SlotNum == 45 {
		return true
	}
	if pk.ContainerIn == v777.ContainerInputSwap && pk.ButtonNum == 40 {
		return true
	}
	return pk.ContainerIn == v777.ContainerInputQuickMove && pk.SlotNum >= 9 && pk.SlotNum <= 44
}

func (s *Session) applyBundlePickupClick(b *menu.Tx, btn int8, targetStack, cursorStack item.Stack, targetRef, cursorRef menu.Ref) (bool, error) {
	targetBundle, targetIsBundle := targetStack.Item().(item.Bundle)
	cursorBundle, cursorIsBundle := cursorStack.Item().(item.Bundle)
	if !targetIsBundle && !cursorIsBundle {
		return false, nil
	}
	targetHasItems := targetIsBundle && len(targetBundle.Contents(targetStack).Items) > 0
	cursorHasItems := cursorIsBundle && len(cursorBundle.Contents(cursorStack).Items) > 0
	if btn == 1 {
		if cursorStack.Empty() && targetIsBundle {
			if targetHasItems {
				return true, b.ExtractFromBundle(targetRef, cursorRef)
			}
			return true, b.Move(targetRef, cursorRef, 1)
		}
		if cursorIsBundle && targetStack.Empty() {
			if cursorHasItems {
				return true, b.ExtractFromBundle(cursorRef, targetRef)
			}
			return true, b.Move(cursorRef, targetRef, 1)
		}
		if cursorIsBundle && !targetStack.Empty() {
			if cursorHasItems {
				return true, b.ExtractFromBundle(cursorRef, targetRef)
			}
			return true, nil
		}
		// Vanilla BundleItem.overrideOtherStackedOnMe returns false for right-click
		// with a non-empty non-bundle cursor, letting applyPickupClick swap slots.
		return false, nil
	}
	if !cursorStack.Empty() && targetIsBundle {
		return true, b.Move(cursorRef, targetRef, cursorStack.Count())
	}
	if cursorIsBundle && !targetStack.Empty() {
		return true, b.Move(targetRef, cursorRef, targetStack.Count())
	}
	return false, nil
}

func (s *Session) applyResultPickup(b *menu.Tx, m *menu.Menu, c Controllable, targetRef, cursorRef menu.Ref) error {
	cursorStack, err := b.Item(cursorRef.Slot)
	if err != nil {
		return err
	}
	if err := s.prepareMenuResult(b, m, c); err != nil {
		return err
	}
	targetStack, err := b.Item(targetRef.Slot)
	if err != nil || targetStack.Empty() {
		return err
	}
	if !cursorStack.Empty() && (!cursorStack.Comparable(targetStack) || cursorStack.Count()+targetStack.Count() > cursorStack.MaxCount()) {
		return fmt.Errorf("crafted result does not fit into cursor")
	}
	if err := b.Move(targetRef, cursorRef, targetStack.Count()); err != nil {
		return err
	}
	_, err = s.drainRemainingCraftResults(b, targetRef)
	return err
}

func (s *Session) materializePrimaryResult(b *menu.Tx) error {
	resSlot := menu.Slot{Inv: s.ui, Index: menu.UIResult}
	if res, err := b.Item(resSlot); err == nil && !res.Empty() {
		return nil
	}
	if err := b.TakeResult(0); err != nil {
		return err
	}
	if res, err := b.Item(resSlot); err != nil || res.Empty() {
		return fmt.Errorf("missing crafted result")
	}
	return nil
}

func (s *Session) drainRemainingCraftResults(b *menu.Tx, resRef menu.Ref) (int, error) {
	invTargets := s.playerInvReversed()
	drained := 0
	for i := 1; b.TakeResult(i) == nil; i++ {
		drained++
		extra, err := b.Item(resRef.Slot)
		if err != nil || extra.Empty() {
			continue
		}
		if len(invTargets) > 0 {
			if err := s.moveStackToTargets(b, resRef, extra, invTargets); err != nil {
				return drained, err
			}
		}
		if rem, err := b.Item(resRef.Slot); err == nil && !rem.Empty() {
			if err := b.Drop(resRef, rem.Count()); err != nil {
				return drained, err
			}
		}
	}
	return drained, nil
}

func (s *Session) prepareMenuResult(b *menu.Tx, m *menu.Menu, _ Controllable) error {
	if res, err := b.Item(menu.Slot{Inv: s.ui, Index: menu.UIResult}); err == nil && !res.Empty() {
		return nil
	}
	if m == nil || m.Kind() == menu.Crafting {
		offset, size := m.Grid()
		r, isDyn, _, ok := matchCraftingGrid(s.ui, offset, size, s.blockRegistry())
		if !ok {
			return fmt.Errorf("no matching crafting recipe")
		}
		if isDyn {
			if err := b.CraftDynamic(1); err != nil {
				return err
			}
		} else {
			if err := b.Craft(r, 1); err != nil {
				return err
			}
		}
		return s.materializePrimaryResult(b)
	}
	switch m.Kind() {
	case menu.Anvil:
		ex := s.extras()
		ex.mu.Lock()
		name := ex.anvilName
		nameSet := ex.anvilNameSet
		ex.mu.Unlock()
		var rename *string
		if nameSet && name != slotItemOrEmpty(s.ui, menu.UIAnvilInput).CustomName() {
			rename = &name
		}
		if err := b.Repair(rename); err != nil {
			return err
		}
		ex.mu.Lock()
		ex.anvilNameUsed = true
		ex.mu.Unlock()
		return nil
	case menu.Cartography:
		r, _, ok := matchCartographyRecipe(s.ui)
		if !ok {
			return fmt.Errorf("no matching cartography recipe")
		}
		mc, err := b.BeginMultiCraft(r, 1)
		if err != nil {
			return err
		}
		for _, in := range mc.Inputs() {
			if err := mc.Consume(in, 1); err != nil {
				return err
			}
		}
		if err := mc.Finish(nil); err != nil {
			return err
		}
		return s.materializePrimaryResult(b)
	case menu.Grindstone:
		return b.Grind()
	case menu.Stonecutter:
		ex := s.extras()
		ex.mu.Lock()
		sel := ex.selectedStonecutter
		ex.mu.Unlock()
		if r, _, ok := matchStonecutterRecipe(s.ui, sel); ok {
			return b.Cut(r, 1)
		}
	case menu.Smithing:
		if r, _, ok := matchSmithingRecipe(s.ui); ok {
			return b.Smith(r)
		}
	case menu.Loom:
		ex := s.extras()
		ex.mu.Lock()
		sel := ex.selectedLoom
		ex.mu.Unlock()
		if pat, _, ok := matchLoomPreview(s.table(), s.ui, sel); ok {
			return b.Weave(pat, 1)
		}
		return fmt.Errorf("no matching loom pattern")
	case menu.Merchant:
		ex := s.extras()
		ex.mu.Lock()
		sel := ex.selectedTrade
		ex.mu.Unlock()
		if matched, _, ok := s.matchMerchantTrade(m); ok {
			ex.mu.Lock()
			ex.selectedTrade = matched
			ex.mu.Unlock()
			sel = matched
		}
		return b.Trade(sel, 1)
	}
	return nil
}

func (s *Session) resolveMenuCraftAction(m *menu.Menu, c Controllable) (preview item.Stack, hasPreview bool, craft func(*menu.Tx) error) {
	if m == nil || m.Kind() == menu.Crafting {
		offset, size := m.Grid()
		r, isDyn, p, ok := matchCraftingGrid(s.ui, offset, size, s.blockRegistry())
		if !ok {
			return item.Stack{}, false, func(*menu.Tx) error { return fmt.Errorf("no matching crafting recipe") }
		}
		if isDyn {
			return p, true, func(b *menu.Tx) error { return b.CraftDynamic(1) }
		}
		return p, true, func(b *menu.Tx) error { return b.Craft(r, 1) }
	}
	switch m.Kind() {
	case menu.Cartography:
		if r, p, ok := matchCartographyRecipe(s.ui); ok {
			return p, true, func(b *menu.Tx) error {
				mc, err := b.BeginMultiCraft(r, 1)
				if err != nil {
					return err
				}
				for _, in := range mc.Inputs() {
					if err := mc.Consume(in, 1); err != nil {
						return err
					}
				}
				return mc.Finish(nil)
			}
		}
		return item.Stack{}, false, func(*menu.Tx) error { return fmt.Errorf("no matching cartography recipe") }
	case menu.Stonecutter:
		ex := s.extras()
		ex.mu.Lock()
		sel := ex.selectedStonecutter
		ex.mu.Unlock()
		if r, p, ok := matchStonecutterRecipe(s.ui, sel); ok {
			return p, true, func(b *menu.Tx) error { return b.Cut(r, 1) }
		}
		return item.Stack{}, false, func(*menu.Tx) error { return fmt.Errorf("no matching stonecutter recipe") }
	case menu.Smithing:
		if r, p, ok := matchSmithingRecipe(s.ui); ok {
			return p, true, func(b *menu.Tx) error { return b.Smith(r) }
		}
		return item.Stack{}, false, func(*menu.Tx) error { return fmt.Errorf("no matching smithing recipe") }
	case menu.Loom:
		ex := s.extras()
		ex.mu.Lock()
		sel := ex.selectedLoom
		ex.mu.Unlock()
		if pat, p, ok := matchLoomPreview(s.table(), s.ui, sel); ok {
			return p, true, func(b *menu.Tx) error { return b.Weave(pat, 1) }
		}
		return item.Stack{}, false, func(*menu.Tx) error { return fmt.Errorf("no matching loom pattern") }
	case menu.Merchant:
		if idx, p, ok := s.matchMerchantTrade(m); ok {
			return p, true, func(b *menu.Tx) error { return b.Trade(idx, 1) }
		}
		return item.Stack{}, false, func(*menu.Tx) error { return fmt.Errorf("no matching merchant trade") }
	default:
		return item.Stack{}, false, func(b *menu.Tx) error { return s.prepareMenuResult(b, m, c) }
	}
}

func (s *Session) applyQuickMoveClick(bPtr **menu.Tx, tx *world.Tx, m *menu.Menu, c Controllable, clickSlot int, srcRef menu.Ref) error {
	if srcRef.Inv == s.ui && srcRef.Index == menu.UIResult {
		return s.applyResultQuickMove(bPtr, tx, m, c, clickSlot)
	}
	b := *bPtr
	srcStack, err := b.Item(srcRef.Slot)
	if err != nil || srcStack.Empty() {
		return nil
	}
	return s.moveStackToTargets(b, srcRef, srcStack, s.quickMoveTargetsForStack(b, tx, m, clickSlot, srcStack))
}

func (s *Session) beginContinuationMenu(c Controllable) *menu.Tx {
	prev := s.handlingInput.Swap(false)
	defer s.handlingInput.Store(prev)
	return c.BeginMenu(s.nameMenuSlot)
}

func (s *Session) applyResultQuickMove(bPtr **menu.Tx, tx *world.Tx, m *menu.Menu, c Controllable, resultClickSlot int) error {
	resSlot := menu.Slot{Inv: s.ui, Index: menu.UIResult}
	resRef := menu.Ref{Slot: resSlot, Name: s.nameMenuSlot(resSlot, menu.RoleResult)}
	preview, hasPreview, craft := s.resolveMenuCraftAction(m, c)
	targets := s.quickMoveTargetsForStack(*bPtr, tx, m, resultClickSlot, preview)
	for crafted := range 64 {
		b := *bPtr
		if crafted > 0 {
			// Bedrock's menu.Tx.createResults enforces one craft per batch, so
			// commit each completed craft and open a fresh batch for the next.
			// Pause handlingInput so continuation batches within the same
			// shift-click packet count as a single menu request.
			b.Commit()
			b = s.beginContinuationMenu(c)
			*bPtr = b
		}
		existing, _ := b.Item(resSlot)
		mutatedThisIter := false
		if existing.Empty() {
			if hasPreview && !s.canFitEntireStack(b, preview, targets) {
				break
			}
			beforeChanges := len(b.Changes())
			if err := craft(b); err != nil {
				if crafted == 0 || len(b.Changes()) > beforeChanges {
					return err
				}
				break
			}
			if err := s.materializePrimaryResult(b); err != nil {
				return err
			}
			mutatedThisIter = len(b.Changes()) > beforeChanges
		}
		res, err := b.Item(resSlot)
		if err != nil || res.Empty() {
			break
		}
		if !s.canFitEntireStack(b, res, targets) {
			if crafted == 0 || mutatedThisIter {
				return fmt.Errorf("insufficient inventory space for crafted result")
			}
			break
		}
		if err := s.moveStackToTargets(b, resRef, res, targets); err != nil {
			return err
		}
		if rem, _ := b.Item(resSlot); !rem.Empty() {
			if crafted == 0 || mutatedThisIter {
				return fmt.Errorf("insufficient inventory space for crafted result")
			}
			break
		}
		drained, err := s.drainRemainingCraftResults(b, resRef)
		if err != nil {
			return err
		}
		if drained > 0 || !hasPreview {
			break
		}
	}
	return nil
}

func (s *Session) canFitEntireStack(b *menu.Tx, st item.Stack, targets []menu.Slot) bool {
	rem := st.Count()
	for _, dstSlot := range targets {
		dstStack, err := b.Item(dstSlot)
		if err != nil {
			continue
		}
		if dstStack.Empty() {
			rem -= st.MaxCount()
		} else if st.Comparable(dstStack) {
			rem -= dstStack.MaxCount() - dstStack.Count()
		}
		if rem <= 0 {
			return true
		}
	}
	return false
}

func (s *Session) moveStackToTargets(b *menu.Tx, srcRef menu.Ref, srcStack item.Stack, targets []menu.Slot) error {
	rem := srcStack.Count()
	for _, dstSlot := range targets {
		if rem <= 0 {
			break
		}
		if s.isSingleItemUISlot(dstSlot) {
			continue
		}
		dstStack, err := b.Item(dstSlot)
		if err != nil || dstStack.Empty() || !srcStack.Comparable(dstStack) {
			continue
		}
		add := min(rem, dstStack.MaxCount()-dstStack.Count())
		if add > 0 {
			if err := b.Move(srcRef, menu.Ref{Slot: dstSlot}, add); err == nil {
				rem -= add
			}
		}
	}
	for _, dstSlot := range targets {
		if rem <= 0 {
			break
		}
		dstStack, err := b.Item(dstSlot)
		if err != nil || !dstStack.Empty() {
			continue
		}
		want := rem
		if s.isSingleItemUISlot(dstSlot) {
			want = 1
		}
		dstRef := menu.Ref{Slot: dstSlot}
		if err := b.Move(srcRef, dstRef, want); err == nil {
			rem -= want
		} else if want > 1 {
			if err := b.Move(srcRef, dstRef, 1); err == nil {
				rem--
			}
		}
	}
	return nil
}

func (s *Session) isSingleItemUISlot(sl menu.Slot) bool {
	return s.ui != nil && sl.Inv == s.ui && (sl.Index == menu.UIBeaconPayment || sl.Index == menu.UIEnchantingInput)
}

func (s *Session) playerInvForward() []menu.Slot {
	if s.inv == nil {
		return nil
	}
	out := make([]menu.Slot, 0, 36)
	for i := 9; i < 36; i++ {
		out = append(out, menu.Slot{Inv: s.inv, Index: i})
	}
	for i := 0; i < 9; i++ {
		out = append(out, menu.Slot{Inv: s.inv, Index: i})
	}
	return out
}

func (s *Session) playerInvReversed() []menu.Slot {
	if s.inv == nil {
		return nil
	}
	out := make([]menu.Slot, 0, 36)
	for i := 8; i >= 0; i-- {
		out = append(out, menu.Slot{Inv: s.inv, Index: i})
	}
	for i := 35; i >= 9; i-- {
		out = append(out, menu.Slot{Inv: s.inv, Index: i})
	}
	return out
}

func (s *Session) playerMainOrHotbarSwap(inHotbar bool) []menu.Slot {
	if s.inv == nil {
		return nil
	}
	if inHotbar {
		out := make([]menu.Slot, 0, 27)
		for i := 9; i < 36; i++ {
			out = append(out, menu.Slot{Inv: s.inv, Index: i})
		}
		return out
	}
	out := make([]menu.Slot, 0, 9)
	for i := 0; i < 9; i++ {
		out = append(out, menu.Slot{Inv: s.inv, Index: i})
	}
	return out
}

func (s *Session) quickMoveTargets(m *menu.Menu, clickSlot int) []menu.Slot {
	return s.quickMoveTargetsForStack(nil, nil, m, clickSlot, item.Stack{})
}

func (s *Session) quickMoveTargetsForStack(b *menu.Tx, tx *world.Tx, m *menu.Menu, clickSlot int, srcStack item.Stack) []menu.Slot {
	if m == nil {
		return s.playerQuickMoveTargets(b, clickSlot, srcStack)
	}
	menuSlots := menuSlotCountOf(m)
	switch m.Kind() {
	case menu.Crafting:
		if clickSlot == 0 {
			return s.playerInvReversed()
		}
		if clickSlot < menuSlots {
			return s.playerInvForward()
		}
		return s.playerMainOrHotbarSwap(clickSlot >= menuSlots+27)
	case menu.Furnace, menu.BlastFurnace, menu.Smoker:
		return s.furnaceQuickMoveTargets(m, clickSlot, menuSlots, srcStack)
	case menu.BrewingStand:
		return s.brewingQuickMoveTargets(m, clickSlot, menuSlots, srcStack)
	case menu.Enchantment:
		return s.enchantQuickMoveTargets(b, m, clickSlot, menuSlots, srcStack)
	case menu.Crafter:
		return s.crafterQuickMoveTargets(tx, m, clickSlot, menuSlots)
	case menu.Anvil, menu.Grindstone, menu.Stonecutter, menu.Loom, menu.Smithing, menu.Cartography, menu.Beacon, menu.Merchant:
		return s.stationQuickMoveTargets(m, clickSlot, menuSlots, srcStack)
	default:
		return s.genericQuickMoveTargets(m, clickSlot, menuSlots)
	}
}

func (s *Session) playerQuickMoveTargets(b *menu.Tx, clickSlot int, srcStack item.Stack) []menu.Slot {
	if clickSlot == 0 {
		return s.playerInvReversed()
	}
	if (clickSlot >= 1 && clickSlot <= 8) || clickSlot == 45 {
		return s.playerInvForward()
	}
	inHotbar := clickSlot >= 36 && clickSlot <= 44
	if !srcStack.Empty() {
		if armourSlot, ok := armourSlotForItem(srcStack.Item()); ok && b != nil && s.armour != nil && s.armour.Inventory() != nil {
			dst := menu.Slot{Inv: s.armour.Inventory(), Index: armourSlot}
			if slotIsEmpty(b, dst) {
				return []menu.Slot{dst}
			}
		} else if _, isShield := srcStack.Item().(item.Shield); isShield && b != nil && s.offHand != nil {
			dst := menu.Slot{Inv: s.offHand, Index: 0}
			if slotIsEmpty(b, dst) {
				return []menu.Slot{dst}
			}
		}
	}
	return s.playerMainOrHotbarSwap(inHotbar)
}

func (s *Session) furnaceQuickMoveTargets(m *menu.Menu, clickSlot, menuSlots int, srcStack item.Stack) []menu.Slot {
	if clickSlot == 2 {
		return s.playerInvReversed()
	}
	if clickSlot < menuSlots {
		return s.playerInvForward()
	}
	if !srcStack.Empty() {
		cookKind := item.Smelting
		switch m.Kind() {
		case menu.BlastFurnace:
			cookKind = item.Blasting
		case menu.Smoker:
			cookKind = item.Smoking
		}
		if _, ok := item.CookingRecipeFor(cookKind, srcStack.Item()); ok {
			return s.singleMenuSlot(m, 0)
		}
		if item.CookingBurnTime(srcStack.Item(), false) > 0 {
			return s.singleMenuSlot(m, 1)
		}
	}
	return s.playerMainOrHotbarSwap(clickSlot >= menuSlots+27)
}

func (s *Session) brewingQuickMoveTargets(m *menu.Menu, clickSlot, menuSlots int, srcStack item.Stack) []menu.Slot {
	if clickSlot >= 0 && clickSlot <= 2 {
		return s.playerInvReversed()
	}
	if clickSlot < menuSlots {
		return s.playerInvForward()
	}
	if !srcStack.Empty() {
		if _, ok := srcStack.Item().(item.BlazePowder); ok {
			return s.singleMenuSlot(m, 4)
		}
		if recipe.ValidBrewingReagent(srcStack.Item()) {
			return s.singleMenuSlot(m, 3)
		}
		if isBrewingBottle(srcStack.Item()) {
			return s.menuSlotsSlice(m, 0, 1, 2)
		}
	}
	return s.playerMainOrHotbarSwap(clickSlot >= menuSlots+27)
}

func (s *Session) enchantQuickMoveTargets(b *menu.Tx, m *menu.Menu, clickSlot, menuSlots int, srcStack item.Stack) []menu.Slot {
	if clickSlot < menuSlots {
		return s.playerInvForward()
	}
	if !srcStack.Empty() {
		if _, ok := srcStack.Item().(item.LapisLazuli); ok {
			return s.singleMenuSlot(m, 1)
		}
		if dst, ok := s.openMenuSlotToGameSlot(m, 0); ok && (b == nil || slotIsEmpty(b, dst)) {
			return []menu.Slot{dst}
		}
	}
	return s.playerMainOrHotbarSwap(clickSlot >= menuSlots+27)
}

func (s *Session) crafterQuickMoveTargets(tx *world.Tx, m *menu.Menu, clickSlot, menuSlots int) []menu.Slot {
	if clickSlot < menuSlots {
		return s.playerInvForward()
	}
	var disabled uint16
	if tx != nil {
		if cr, ok := tx.Block(m.Pos()).(block.Crafter); ok {
			disabled = cr.DisabledSlots
		}
	}
	var out []menu.Slot
	for i := range menuSlots {
		if disabled&(1<<i) != 0 {
			continue
		}
		if sl, ok := s.openMenuSlotToGameSlot(m, i); ok {
			out = append(out, sl)
		}
	}
	return out
}

func (s *Session) stationQuickMoveTargets(m *menu.Menu, clickSlot, menuSlots int, srcStack item.Stack) []menu.Slot {
	if clickSlot < menuSlots {
		if m.Kind() != menu.Beacon && clickSlot == menuSlots-1 {
			return s.playerInvReversed()
		}
		return s.playerInvForward()
	}
	inHotbar := clickSlot >= menuSlots+27
	if srcStack.Empty() {
		return s.playerMainOrHotbarSwap(inHotbar)
	}
	switch m.Kind() {
	case menu.Anvil:
		return s.menuSlotsSlice(m, 0, 1)
	case menu.Grindstone:
		if isGrindstoneItem(srcStack) {
			return s.menuSlotsSlice(m, 0, 1)
		}
	case menu.Stonecutter:
		if isStonecutterInput(srcStack) {
			return s.singleMenuSlot(m, 0)
		}
	case menu.Loom:
		switch srcStack.Item().(type) {
		case block.Banner:
			return s.singleMenuSlot(m, 0)
		case item.Dye:
			return s.singleMenuSlot(m, 1)
		case item.BannerPattern:
			return s.singleMenuSlot(m, 2)
		}
	case menu.Smithing:
		if slot, ok := smithingSlotForItem(srcStack); ok {
			return s.singleMenuSlot(m, slot)
		}
	case menu.Cartography:
		switch srcStack.Item().(type) {
		case item.FilledMap:
			return s.singleMenuSlot(m, 0)
		case item.Paper, item.EmptyMap, block.GlassPane:
			return s.singleMenuSlot(m, 1)
		}
	case menu.Beacon:
		if bp, ok := srcStack.Item().(item.BeaconPayment); ok && bp.PayableForBeacon() {
			return s.singleMenuSlot(m, 0)
		}
	}
	return s.playerMainOrHotbarSwap(inHotbar)
}

func (s *Session) genericQuickMoveTargets(m *menu.Menu, clickSlot, menuSlots int) []menu.Slot {
	if clickSlot < menuSlots {
		return s.playerInvReversed()
	}
	out := make([]menu.Slot, 0, menuSlots)
	for i := range menuSlots {
		if sl, ok := s.openMenuSlotToGameSlot(m, i); ok {
			if sl.Inv == s.ui && sl.Index == menu.UIResult {
				continue
			}
			out = append(out, sl)
		}
	}
	return out
}

func (s *Session) singleMenuSlot(m *menu.Menu, slot int) []menu.Slot {
	if sl, ok := s.openMenuSlotToGameSlot(m, slot); ok {
		return []menu.Slot{sl}
	}
	return nil
}

func (s *Session) menuSlotsSlice(m *menu.Menu, slots ...int) []menu.Slot {
	out := make([]menu.Slot, 0, len(slots))
	for _, slot := range slots {
		if sl, ok := s.openMenuSlotToGameSlot(m, slot); ok {
			out = append(out, sl)
		}
	}
	return out
}

func slotIsEmpty(b *menu.Tx, sl menu.Slot) bool {
	cur, err := b.Item(sl)
	return err == nil && cur.Empty()
}

func armourSlotForItem(it world.Item) (int, bool) {
	if it == nil {
		return 0, false
	}
	if h, ok := it.(item.HelmetType); ok && h.Helmet() {
		return 0, true
	}
	if c, ok := it.(item.ChestplateType); ok && c.Chestplate() {
		return 1, true
	}
	if l, ok := it.(item.LeggingsType); ok && l.Leggings() {
		return 2, true
	}
	if b, ok := it.(item.BootsType); ok && b.Boots() {
		return 3, true
	}
	return 0, false
}

func isBrewingBottle(it world.Item) bool {
	switch it.(type) {
	case item.Potion, item.SplashPotion, item.LingeringPotion, item.GlassBottle:
		return true
	}
	return false
}

func isGrindstoneItem(st item.Stack) bool {
	if _, dur := st.Item().(item.Durable); dur {
		return true
	}
	if len(st.Enchantments()) > 0 {
		return true
	}
	_, isBook := st.Item().(item.EnchantedBook)
	return isBook
}

func isStonecutterInput(st item.Stack) bool {
	for _, r := range recipesForBlock("stonecutter") {
		inputs := r.Input()
		if len(inputs) == 1 && recipeInputMatches(st, inputs[0], false) {
			return true
		}
	}
	return false
}

func smithingSlotForItem(st item.Stack) (int, bool) {
	if _, ok := st.Item().(item.SmithingTemplate); ok {
		return 0, true
	}
	for _, r := range recipesForBlock("smithing_table") {
		exp := r.Input()
		if len(exp) != 3 {
			continue
		}
		if recipeInputMatches(st, exp[2], false) {
			return 0, true
		}
		if recipeInputMatches(st, exp[0], false) {
			return 1, true
		}
		if recipeInputMatches(st, exp[1], false) {
			return 2, true
		}
	}
	return 0, false
}

func (s *Session) applySwapClick(b *menu.Tx, btn int8, srcRef menu.Ref) error {
	if srcRef.Inv == s.ui && srcRef.Index == menu.UIResult {
		return nil
	}
	var dst menu.Slot
	switch {
	case btn >= 0 && btn <= 8:
		dst = menu.Slot{Inv: s.inv, Index: int(btn)}
	case btn == 40:
		dst = menu.Slot{Inv: s.offHand, Index: 0}
	default:
		return nil
	}
	if dst.Inv == nil {
		return nil
	}
	return b.Swap(srcRef, menu.Ref{Slot: dst})
}

func (s *Session) applyThrowClick(b *menu.Tx, m *menu.Menu, c Controllable, btn int8, srcRef menu.Ref) error {
	isResult := srcRef.Inv == s.ui && srcRef.Index == menu.UIResult
	if isResult {
		if err := s.prepareMenuResult(b, m, c); err != nil {
			return err
		}
	}
	st, err := b.Item(srcRef.Slot)
	if err != nil || st.Empty() {
		return nil
	}
	count := 1
	if isResult || btn != 0 {
		count = st.Count()
	}
	if err := b.Drop(srcRef, count); err != nil {
		return err
	}
	if isResult {
		_, err := s.drainRemainingCraftResults(b, srcRef)
		return err
	}
	return nil
}

func (s *Session) applyPickupAllClick(b *menu.Tx, m *menu.Menu, cursorRef menu.Ref) error {
	cursor, err := b.Item(cursorRef.Slot)
	if err != nil || cursor.Empty() {
		return nil
	}
	space := cursor.MaxCount() - cursor.Count()
	if space <= 0 {
		return nil
	}
	totalSlots := 46
	if m != nil {
		totalSlots = menuSlotCountOf(m) + 36
	}
	for slot := range totalSlots {
		if space <= 0 {
			break
		}
		sl, ok := s.resolveClickSlot(m, slot)
		if !ok || sl.Inv == nil || (sl.Inv == s.ui && sl.Index == menu.UIResult) {
			continue
		}
		st, err := b.Item(sl)
		if err != nil || st.Empty() || !cursor.Comparable(st) {
			continue
		}
		take := min(space, st.Count())
		if take > 0 && b.Move(menu.Ref{Slot: sl}, cursorRef, take) == nil {
			space -= take
		}
	}
	return nil
}

func (s *Session) applyQuickCraftClick(b *menu.Tx, pk *v777.PlayC2SContainerClickPacket, m *menu.Menu, cursorRef menu.Ref) error {
	ex := s.extras()
	mode := pk.ButtonNum & 0x03
	dragType := (pk.ButtonNum >> 2) & 0x03
	totalSlots := 46
	if m != nil {
		totalSlots = menuSlotCountOf(m) + 36
	}
	switch mode {
	case 0:
		ex.mu.Lock()
		ex.dragMode = dragType
		ex.dragSlots = ex.dragSlots[:0]
		ex.mu.Unlock()
	case 1:
		if pk.SlotNum < 0 || int(pk.SlotNum) >= totalSlots {
			return nil
		}
		if dst, ok := s.resolveClickSlot(m, int(pk.SlotNum)); !ok || (dst.Inv == s.ui && dst.Index == menu.UIResult) {
			return nil
		}
		ex.mu.Lock()
		if len(ex.dragSlots) < 128 && !slices.Contains(ex.dragSlots, pk.SlotNum) {
			ex.dragSlots = append(ex.dragSlots, pk.SlotNum)
		}
		ex.mu.Unlock()
	case 2:
		ex.mu.Lock()
		slots := slices.Clone(ex.dragSlots)
		dt := ex.dragMode
		ex.dragSlots = nil
		ex.mu.Unlock()
		if len(slots) == 0 {
			return nil
		}
		cur, err := b.Item(cursorRef.Slot)
		if err != nil || cur.Empty() {
			return nil
		}
		perSlot := cur.Count() / len(slots)
		if dt == 1 {
			perSlot = 1
		}
		if perSlot <= 0 {
			return nil
		}
		for _, num := range slots {
			dst, ok := s.resolveClickSlot(m, int(num))
			if !ok || dst.Inv == nil || (dst.Inv == s.ui && dst.Index == menu.UIResult) {
				continue
			}
			existing, _ := b.Item(dst)
			if existing.Empty() {
				_ = b.Move(cursorRef, menu.Ref{Slot: dst}, perSlot)
			} else if cur.Comparable(existing) {
				add := min(perSlot, existing.MaxCount()-existing.Count())
				if add > 0 {
					_ = b.Move(cursorRef, menu.Ref{Slot: dst}, add)
				}
			}
		}
	}
	return nil
}

func (s *Session) resolveClickSlot(m *menu.Menu, slot int) (menu.Slot, bool) {
	if m == nil {
		return s.playerContainerToMenuSlot(slot)
	}
	return s.openMenuSlotToGameSlot(m, slot)
}

func (s *Session) nameMenuSlot(sl menu.Slot, _ menu.Role) menu.Name {
	return menu.Name(sl.Index)
}
