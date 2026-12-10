package session

import (
	"sync"
	"sync/atomic"
	"weak"

	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/player/debug"
	"github.com/dm-vev/adamant/server/player/hud"
	"github.com/dm-vev/adamant/server/player/input"
	"github.com/dm-vev/adamant/server/world"
)

type sessionExtras struct {
	mu               sync.Mutex
	inInventoryTx    atomic.Bool
	changingHeldSlot atomic.Bool
	swingingArm      atomic.Bool
	lastHealth       float64
	lastAbsorption   float64
	lastFood         int
	lastSaturation   float64
	lastXP           float32
	lastLevel        int32
	prevInputFlags   uint8
	menuSlotCount    int
	anvilName        string
	selectedTrade    int
	dragMode         int8
	dragSlots        []int16
	hiddenHud        map[hud.Element]bool
	hudUpdates       map[hud.Element]bool
	debugShapes      map[debug.Shape]struct{}
	inputLocks       map[input.Lock]bool
}

var (
	extrasMu  sync.Mutex
	extrasMap = map[weak.Pointer[Session]]*sessionExtras{}
)

func (s *Session) extras() *sessionExtras {
	wp := weak.Make(s)
	extrasMu.Lock()
	defer extrasMu.Unlock()
	ex := extrasMap[wp]
	if ex == nil {
		ex = &sessionExtras{
			lastHealth:     20,
			lastFood:       20,
			lastSaturation: 5,
			hiddenHud:      make(map[hud.Element]bool),
			hudUpdates:     make(map[hud.Element]bool),
			debugShapes:    make(map[debug.Shape]struct{}),
			inputLocks:     make(map[input.Lock]bool),
		}
		extrasMap[wp] = ex
	}
	return ex
}

func (s *Session) clearExtras() {
	wp := weak.Make(s)
	extrasMu.Lock()
	delete(extrasMap, wp)
	extrasMu.Unlock()
}

// ViewInventories binds the player's inventories and returns callbacks to reflect updates to the Java client.
func (s *Session) ViewInventories(_ *world.Tx, c Controllable, inv menu.Inventories, heldSlot *uint32) client.InventoryViews {
	s.inv, s.offHand, s.enderChest, s.ui, s.armour = inv.Main, inv.OffHand, inv.EnderChest, inv.UI, inv.Armour
	s.heldSlot.Store(heldSlot)
	ex := s.extras()
	return client.InventoryViews{
		Main: func(slot int, _, after item.Stack) {
			s.onMainSlotChange(ex, slot, after)
		},
		OffHand: func(_ int, _, after item.Stack) {
			if ex.inInventoryTx.Load() {
				return
			}
			s.sendPlayerSlot(45, after)
		},
		EnderChest: s.enderChestView(c, ex),
		UI: func(slot int, _, after item.Stack) {
			s.onUISlotChange(ex, slot, after)
		},
		Armour: func(slot int, _, after item.Stack) {
			if ex.inInventoryTx.Load() || slot < 0 || slot >= 4 {
				return
			}
			s.sendPlayerSlot(int16(5+slot), after)
		},
	}
}

func (s *Session) onMainSlotChange(ex *sessionExtras, slot int, after item.Stack) {
	if ex.inInventoryTx.Load() {
		return
	}
	if m := s.menu.Load(); m != nil && m.Kind() != menu.Lectern && m.Kind() != menu.Other {
		if menuSlot, ok := s.mainIndexToOpenMenuSlot(m, slot); ok {
			s.sendOpenMenuSlot(menuSlot, after)
			return
		}
	}
	if pSlot, ok := mainIndexToPlayerSlot(slot); ok {
		s.sendPlayerSlot(pSlot, after)
	}
}

func (s *Session) onUISlotChange(ex *sessionExtras, slot int, after item.Stack) {
	if ex.inInventoryTx.Load() {
		return
	}
	if slot == menu.UICursor {
		s.menuMu.Lock()
		s.cursorItem = after
		s.menuMu.Unlock()
		s.writePacket(&v777.PlayS2CSetCursorItemPacket{Contents: encodeItemStack(s.table(), after)})
		return
	}
	if m := s.menu.Load(); m != nil {
		if cid, mSlot, ok := s.uiIndexToOpenMenuSlot(m, slot); ok {
			s.writePacket(&v777.PlayS2CContainerSetSlotPacket{
				ContainerID: cid,
				StateID:     s.menuStateID.Add(1),
				Slot:        mSlot,
				Item:        encodeItemStack(s.table(), after),
			})
			return
		}
	}
	if pSlot, ok := uiIndexToPlayerSlot(slot); ok {
		s.sendPlayerSlot(pSlot, after)
	}
}

func (s *Session) enderChestView(c Controllable, ex *sessionExtras) inventory.SlotFunc {
	return func(slot int, _, after item.Stack) {
		m := s.menu.Load()
		if ex.inInventoryTx.Load() || m == nil || c == nil {
			return
		}
		pos := m.Pos()
		c.H().Do(func(tx *world.Tx, _ world.Entity) {
			cur := s.menu.Load()
			if cur == nil || cur.Pos() != pos {
				return
			}
			if _, ok := tx.Block(pos).(block.EnderChest); ok {
				s.ViewSlotChange(slot, after)
			}
		})
	}
}

func (s *Session) sendPlayerSlot(slot int16, st item.Stack) {
	s.writePacket(&v777.PlayS2CContainerSetSlotPacket{
		ContainerID: 0,
		StateID:     s.menuStateID.Add(1),
		Slot:        slot,
		Item:        encodeItemStack(s.table(), st),
	})
}

func (s *Session) sendOpenMenuSlot(slot int16, st item.Stack) {
	s.menuMu.Lock()
	cid := s.menuContainerID
	s.menuMu.Unlock()
	if cid <= 0 {
		return
	}
	s.writePacket(&v777.PlayS2CContainerSetSlotPacket{
		ContainerID: cid,
		StateID:     s.menuStateID.Add(1),
		Slot:        slot,
		Item:        encodeItemStack(s.table(), st),
	})
}

// ViewSlotChange notifies the client of a slot update inside the currently open menu.
func (s *Session) ViewSlotChange(slot int, newItem item.Stack) {
	if s.menu.Load() == nil || s.extras().inInventoryTx.Load() {
		return
	}
	s.sendOpenMenuSlot(int16(slot), newItem)
}

// SendHeldSlot sends the selected hotbar slot 0..8 to the Java client.
func (s *Session) SendHeldSlot(slot int, _ Controllable, force bool) {
	if !force && s.extras().changingHeldSlot.Load() {
		return
	}
	if slot < 0 || slot > 8 {
		slot = 0
	}
	s.writePacket(&v777.PlayS2CSetHeldSlotPacket{Slot: int32(slot)})
}

// ResyncInventory resends the full player container (and any open menu container) plus cursor.
func (s *Session) ResyncInventory() {
	data := s.table()
	items := make([]v777.ItemStack, 46)
	if s.ui != nil {
		items[0] = encodeItemStack(data, slotItemOrEmpty(s.ui, menu.UIResult))
		for i := range 4 {
			items[1+i] = encodeItemStack(data, slotItemOrEmpty(s.ui, menu.UICraftingSmall+i))
		}
	}
	if s.armour != nil {
		if aInv := s.armour.Inventory(); aInv != nil {
			for i := range 4 {
				items[5+i] = encodeItemStack(data, slotItemOrEmpty(aInv, i))
			}
		}
	}
	if s.inv != nil {
		for i := range 27 {
			items[9+i] = encodeItemStack(data, slotItemOrEmpty(s.inv, 9+i))
		}
		for i := range 9 {
			items[36+i] = encodeItemStack(data, slotItemOrEmpty(s.inv, i))
		}
	}
	if s.offHand != nil {
		items[45] = encodeItemStack(data, slotItemOrEmpty(s.offHand, 0))
	}
	s.writePacket(&v777.PlayS2CContainerSetContentPacket{
		ContainerID: 0,
		StateID:     s.menuStateID.Add(1),
		Items:       items,
		CarriedItem: encodeItemStack(data, s.currentCursor()),
	})
	if m := s.menu.Load(); m != nil {
		s.sendMenuContent(m)
	}
}

func (s *Session) currentCursor() item.Stack {
	if s.ui != nil {
		return slotItemOrEmpty(s.ui, menu.UICursor)
	}
	s.menuMu.Lock()
	defer s.menuMu.Unlock()
	return s.cursorItem
}

func slotItemOrEmpty(inv *inventory.Inventory, slot int) item.Stack {
	if inv == nil || slot < 0 || slot >= inv.Size() {
		return item.Stack{}
	}
	st, err := inv.Item(slot)
	if err != nil {
		return item.Stack{}
	}
	return st
}

func mainIndexToPlayerSlot(idx int) (int16, bool) {
	switch {
	case idx >= 0 && idx < 9:
		return int16(36 + idx), true
	case idx >= 9 && idx < 36:
		return int16(idx), true
	}
	return 0, false
}

func uiIndexToPlayerSlot(idx int) (int16, bool) {
	switch {
	case idx == menu.UIResult:
		return 0, true
	case idx >= menu.UICraftingSmall && idx < menu.UICraftingSmall+4:
		return int16(1 + (idx - menu.UICraftingSmall)), true
	}
	return 0, false
}

func (s *Session) playerContainerToMenuSlot(slot int) (menu.Slot, bool) {
	switch {
	case slot == 0:
		return menu.Slot{Inv: s.ui, Index: menu.UIResult}, s.ui != nil
	case slot >= 1 && slot <= 4:
		return menu.Slot{Inv: s.ui, Index: menu.UICraftingSmall + (slot - 1)}, s.ui != nil
	case slot >= 5 && slot <= 8:
		if s.armour == nil {
			return menu.Slot{}, false
		}
		return menu.Slot{Inv: s.armour.Inventory(), Index: slot - 5}, s.armour.Inventory() != nil
	case slot >= 9 && slot <= 35:
		return menu.Slot{Inv: s.inv, Index: slot}, s.inv != nil
	case slot >= 36 && slot <= 44:
		return menu.Slot{Inv: s.inv, Index: slot - 36}, s.inv != nil
	case slot == 45:
		return menu.Slot{Inv: s.offHand, Index: 0}, s.offHand != nil
	}
	return menu.Slot{}, false
}
