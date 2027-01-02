package session

import (
	"slices"
	"sync"
	"sync/atomic"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/codec"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/player/debug"
	"github.com/dm-vev/adamant/server/player/hud"
	"github.com/dm-vev/adamant/server/player/input"
	"github.com/dm-vev/adamant/server/world"
)

type pendingPassenger struct {
	rider    *world.EntityHandle
	linkType entity.LinkType
}

type creativeSlotEntry struct {
	wire  v777.ItemStack
	stack item.Stack
}

type sessionExtras struct {
	mu                   sync.Mutex
	inInventoryTx        atomic.Bool
	changingHeldSlot     atomic.Bool
	swingingArm          atomic.Bool
	placingBlock         atomic.Bool
	selfEquipping        atomic.Bool
	showingCredits       atomic.Bool
	seenCredits          atomic.Bool
	lastSelfEquipNano    atomic.Int64
	lastHealth           float64
	lastAbsorption       float64
	lastFood             int
	lastSaturation       float64
	foodSent             bool
	lastXP               float32
	lastLevel            int32
	armorAttrsSent       bool
	lastArmor            float64
	lastToughness        float64
	lastKnockbackRes     float64
	selfCtrl             Controllable
	speedSent            bool
	lastBaseSpeed        float64
	prevInputFlags       uint8
	menuSlotCount        int
	anvilName            string
	anvilNameSet         bool
	anvilNameUsed        bool
	lecternBook          item.Stack
	selectedTrade        int
	merchantOffers       []entity.MerchantOffer
	selectedStonecutter  int
	selectedLoom         int
	dragMode             int8
	dragSlots            []int16
	creativeMem          [46]creativeSlotEntry
	hiddenHud            map[hud.Element]bool
	hudUpdates           map[hud.Element]bool
	debugShapes          map[debug.Shape]struct{}
	inputLocks           map[input.Lock]bool
	passengers           map[int32][]int32
	pendingLinks         map[*world.EntityHandle][]pendingPassenger
	wardenSonicBoom      map[int32]bool
	dyingEntities        map[int32]int
	dyingCount           atomic.Int32
	animatingPistons     map[cube.Pos]*animatingPistonState
	animatingPistonHeads map[cube.Pos]cube.Pos
	itemFrames           map[cube.Pos]virtualItemFrame
	itemFrameByID        map[int32]cube.Pos
	itemFrameChunks      map[world.ChunkPos]map[cube.Pos]struct{}
	virtualFrameCount    atomic.Int32
}

func (s *Session) extras() *sessionExtras {
	s.extrasOnce.Do(func() {
		s.extrasState.lastHealth = 20
		s.extrasState.lastFood = 20
		s.extrasState.lastSaturation = 5
		s.extrasState.selectedLoom = -1
		s.extrasState.hiddenHud = make(map[hud.Element]bool)
		s.extrasState.hudUpdates = make(map[hud.Element]bool)
		s.extrasState.debugShapes = make(map[debug.Shape]struct{})
		s.extrasState.inputLocks = make(map[input.Lock]bool)
		s.extrasState.passengers = make(map[int32][]int32)
		s.extrasState.wardenSonicBoom = make(map[int32]bool)
		s.extrasState.dyingEntities = make(map[int32]int)
		s.extrasState.pendingLinks = make(map[*world.EntityHandle][]pendingPassenger)
		s.extrasState.animatingPistons = make(map[cube.Pos]*animatingPistonState)
		s.extrasState.animatingPistonHeads = make(map[cube.Pos]cube.Pos)
		s.extrasState.itemFrames = make(map[cube.Pos]virtualItemFrame)
		s.extrasState.itemFrameByID = make(map[int32]cube.Pos)
		s.extrasState.itemFrameChunks = make(map[world.ChunkPos]map[cube.Pos]struct{})
	})
	return &s.extrasState
}

// ViewInventories binds the player's inventories and returns callbacks to reflect updates to the Java client.
func (s *Session) ViewInventories(_ *world.Tx, c Controllable, inv menu.Inventories, heldSlot *uint32) client.InventoryViews {
	if o, ok := c.(interface{ SetAllowAnyOffHand(bool) }); ok {
		o.SetAllowAnyOffHand(true)
	}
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
			s.sendArmorAttributes(false)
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
			if m.Kind() == menu.Enchantment && slot == menu.UIEnchantingInput && !isEnchantableInput(after) {
				s.ViewEnchantmentOptions([3]menu.EnchantmentOption{})
			}
			s.sendCraftingPreviewForUISlot(m, slot)
			return
		}
	}
	if pSlot, ok := uiIndexToPlayerSlot(slot); ok {
		s.sendPlayerSlot(pSlot, after)
		s.sendCraftingPreviewForUISlot(nil, slot)
	}
}

func isEnchantableInput(st item.Stack) bool {
	if st.Empty() || st.Count() != 1 || len(st.Enchantments()) > 0 {
		return false
	}
	_, ok := st.Item().(item.Enchantable)
	return ok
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
		Item:        s.encodePlayerSlotStack(s.table(), s.extras(), slot, st),
	})
}

func (s *Session) encodePlayerSlotStack(data *javadata.Table, ex *sessionExtras, slot int16, st item.Stack) v777.ItemStack {
	if ex != nil && slot >= 0 && int(slot) < len(ex.creativeMem) {
		ex.mu.Lock()
		entry := ex.creativeMem[slot]
		if !st.Empty() && !entry.stack.Empty() && entry.stack.Comparable(st) && entry.stack.Durability() == st.Durability() {
			wire := entry.wire
			wire.Count = int32(st.Count())
			ex.mu.Unlock()
			return wire
		}
		if !entry.stack.Empty() {
			ex.creativeMem[slot] = creativeSlotEntry{}
		}
		ex.mu.Unlock()
	}
	return encodeItemStack(data, st)
}

const (
	maxCreativePatchBytes      = 16 << 10
	maxCreativePatchComponents = 32
	maxCreativeNestingDepth    = 4
	maxCreativeBundleItems     = 256
)

func mapCompForTable(data *javadata.Table) func(int32) int32 {
	if data == nil {
		return nil
	}
	latest := javadata.Latest()
	if data == latest {
		return nil
	}
	return func(id int32) int32 {
		name, ok := data.DataComponentTypeName(id)
		if !ok {
			return id
		}
		if canonicalID, ok := latest.DataComponentTypeID(name); ok {
			return canonicalID
		}
		return id
	}
}

func nestedCreativeWireItems(data *javadata.Table, c v777.DataComponent) ([]v777.ItemStack, bool) {
	if items, ok := c.Value.([]v777.ItemStack); ok {
		if len(items) > maxCreativeBundleItems {
			return nil, false
		}
		return items, true
	}
	if len(c.Raw) == 0 {
		return nil, false
	}
	r := java.NewReader(c.Raw)
	mapComp := mapCompForTable(data)
	items := java.ReadSlice(r, maxCreativeBundleItems, func(r *java.Reader) v777.ItemStack {
		return v777.DecodeItemStackTemplateWith(r, mapComp)
	})
	if r.Err() != nil || r.Len() != 0 {
		return nil, false
	}
	return items, true
}

func fireworkFlightDuration(raw []byte) (int32, bool) {
	if len(raw) == 0 {
		return 0, false
	}
	r := java.NewReader(raw)
	flight := r.VarInt()
	if r.Err() != nil {
		return 0, false
	}
	return flight, true
}

func isForbiddenCreativeWireItem(data *javadata.Table, wire v777.ItemStack) bool {
	return isForbiddenCreativeWireItemDepth(data, wire, 0)
}

func isForbiddenCreativeWireItemDepth(data *javadata.Table, wire v777.ItemStack, depth int) bool {
	if depth > maxCreativeNestingDepth {
		return true
	}
	if wire.Count <= 0 || wire.ItemID <= 0 {
		return false
	}
	if data == nil {
		data = javadata.Latest()
	}
	name, ok := data.ItemName(wire.ItemID)
	if !ok {
		return false
	}
	switch name {
	case "minecraft:spectral_arrow":
		return true
	case "minecraft:painting":
		for _, c := range wire.Patch.Added {
			if cn, ok := data.DataComponentTypeName(c.TypeID); ok && cn == "minecraft:painting/variant" {
				return true
			}
		}
	case "minecraft:firework_rocket":
		for _, c := range wire.Patch.Added {
			if cn, ok := data.DataComponentTypeName(c.TypeID); ok && cn == "minecraft:fireworks" {
				if flight, ok := fireworkFlightDuration(c.Raw); ok && (flight < 0 || flight > 1) {
					return true
				}
			}
		}
	}
	for _, c := range wire.Patch.Added {
		cn, ok := data.DataComponentTypeName(c.TypeID)
		if !ok {
			continue
		}
		if cn != "minecraft:bundle_contents" && cn != "minecraft:charged_projectiles" {
			continue
		}
		items, ok := nestedCreativeWireItems(data, c)
		if !ok {
			return true
		}
		for _, child := range items {
			if isForbiddenCreativeWireItemDepth(data, child, depth+1) {
				return true
			}
		}
	}
	return false
}

func sanitizeCreativeWirePatch(data *javadata.Table, patch v777.DataComponentPatch) v777.DataComponentPatch {
	return sanitizeCreativeWirePatchFor(nil, data, patch, 0)
}

func sanitizeCreativeWirePatchDepth(data *javadata.Table, patch v777.DataComponentPatch, depth int) v777.DataComponentPatch {
	return sanitizeCreativeWirePatchFor(nil, data, patch, depth)
}

func sanitizeCreativeWirePatchFor(wc *codec.Codec, data *javadata.Table, patch v777.DataComponentPatch, depth int) v777.DataComponentPatch {
	if depth > maxCreativeNestingDepth {
		return v777.DataComponentPatch{}
	}
	if data == nil {
		data = javadata.Latest()
	}
	var kept []v777.DataComponent
	totalBytes := 0
	for _, c := range patch.Added {
		if len(kept) >= maxCreativePatchComponents {
			break
		}
		compName, ok := data.DataComponentTypeName(c.TypeID)
		if !ok || compName == "minecraft:painting/variant" {
			continue
		}
		if compName == "minecraft:fireworks" {
			if flight, ok := fireworkFlightDuration(c.Raw); ok && (flight < 0 || flight > 1) {
				continue
			}
		}
		if compName == "minecraft:bundle_contents" || compName == "minecraft:charged_projectiles" {
			items, ok := nestedCreativeWireItems(data, c)
			if !ok {
				continue
			}
			sanitized := make([]v777.ItemStack, 0, len(items))
			for _, child := range items {
				if isForbiddenCreativeWireItemDepth(data, child, depth+1) {
					continue
				}
				child.Patch = sanitizeCreativeWirePatchFor(wc, data, child.Patch, depth+1)
				sanitized = append(sanitized, child)
			}
			kept = append(kept, v777.DataComponent{
				TypeID: c.TypeID,
				Value:  sanitized,
			})
			continue
		}
		size, err := wc.EncodedDataComponentSize(c)
		if err != nil || size > maxCreativePatchBytes-totalBytes {
			continue
		}
		totalBytes += size
		kept = append(kept, v777.DataComponent{
			TypeID: c.TypeID,
			Value:  c.Value,
			Raw:    slices.Clone(c.Raw),
		})
	}
	var removed []int32
	if len(patch.Removed) > 0 {
		n := min(len(patch.Removed), maxCreativePatchComponents)
		removed = slices.Clone(patch.Removed[:n])
	}
	return v777.DataComponentPatch{
		Added:   kept,
		Removed: removed,
	}
}

func (s *Session) rememberCreativeSlot(slot int16, wire v777.ItemStack, st item.Stack) {
	if slot < 0 || int(slot) >= 46 {
		return
	}
	ex := s.extras()
	ex.mu.Lock()
	if st.Empty() {
		ex.creativeMem[slot] = creativeSlotEntry{}
	} else {
		wire.Count = int32(st.Count())
		wire.Patch = sanitizeCreativeWirePatchFor(s.codec(), s.table(), wire.Patch, 0)
		ex.creativeMem[slot] = creativeSlotEntry{wire: wire, stack: st}
	}
	ex.mu.Unlock()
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
	m := s.menu.Load()
	if m == nil || s.extras().inInventoryTx.Load() {
		return
	}
	if m.Kind() == menu.BrewingStand {
		slot = serverToJavaBrewingSlot(slot)
	} else if isChestedMountMenu(m) {
		slot += 2
	}
	s.sendOpenMenuSlot(int16(slot), newItem)
	if m.Kind() == menu.Crafter && slot >= 0 && slot < 9 {
		_, _, preview, _ := matchCraftingGrid(m.Inventory(), 0, 9, s.blockRegistry())
		s.sendOpenMenuSlot(45, preview)
	}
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
// Calls made while draining client packets in a tick are coalesced to a single resend.
func (s *Session) ResyncInventory() {
	if s.inDrain.Load() {
		s.resyncDirty.Store(true)
		return
	}
	s.flushResyncInventory()
}

func (s *Session) flushResyncInventory() {
	data := s.table()
	ex := s.extras()
	items := make([]v777.ItemStack, 46)
	if s.ui != nil {
		res := slotItemOrEmpty(s.ui, menu.UIResult)
		if res.Empty() {
			_, _, res, _ = matchCraftingGrid(s.ui, menu.UICraftingSmall, 4, s.blockRegistry())
		}
		items[0] = encodeItemStack(data, res)
		for i := range 4 {
			items[1+i] = encodeItemStack(data, slotItemOrEmpty(s.ui, menu.UICraftingSmall+i))
		}
	}
	if s.armour != nil {
		if aInv := s.armour.Inventory(); aInv != nil {
			for i := range 4 {
				items[5+i] = s.encodePlayerSlotStack(data, ex, int16(5+i), slotItemOrEmpty(aInv, i))
			}
		}
	}
	if s.inv != nil {
		for i := range 27 {
			items[9+i] = s.encodePlayerSlotStack(data, ex, int16(9+i), slotItemOrEmpty(s.inv, 9+i))
		}
		for i := range 9 {
			items[36+i] = s.encodePlayerSlotStack(data, ex, int16(36+i), slotItemOrEmpty(s.inv, i))
		}
	}
	if s.offHand != nil {
		items[45] = s.encodePlayerSlotStack(data, ex, 45, slotItemOrEmpty(s.offHand, 0))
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
	s.sendArmorAttributes(false)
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
