package session

import (
	"bytes"
	"time"

	mc "github.com/dm-vev/adamant/net/bedrock/proto/v2259"
	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/world"
)

// ViewFurnaceUpdate updates a furnace for the associated session based on previous times.
// Fuel values are UI-scaled and use the per-item cook requirement as the duration baseline.
func (s *Session) ViewFurnaceUpdate(prevCookTime, cookTime, prevRemainingFuelTime, remainingFuelTime, prevMaxFuelTime, maxFuelTime time.Duration) {
	if prevCookTime != cookTime {
		s.writePacket(&mc.ContainerSetDataPacket{
			WindowID: byte(s.openedWindowID.Load()),
			Key:      mc.ContainerDataFurnaceTickCount,
			Value:    int32(cookTime.Milliseconds() / 50),
		})
	}

	if prevRemainingFuelTime != remainingFuelTime {
		s.writePacket(&mc.ContainerSetDataPacket{
			WindowID: byte(s.openedWindowID.Load()),
			Key:      mc.ContainerDataFurnaceLitTime,
			Value:    int32(remainingFuelTime.Milliseconds() / 50),
		})
	}

	if prevMaxFuelTime != maxFuelTime {
		s.writePacket(&mc.ContainerSetDataPacket{
			WindowID: byte(s.openedWindowID.Load()),
			Key:      mc.ContainerDataFurnaceLitDuration,
			Value:    int32(maxFuelTime.Milliseconds() / 50),
		})
	}
}

// ViewBrewingUpdate updates a brewing stand for the associated session based on previous times.
func (s *Session) ViewBrewingUpdate(prevBrewTime, brewTime time.Duration, prevFuelAmount, fuelAmount, prevFuelTotal, fuelTotal int32) {
	if prevBrewTime != brewTime {
		s.writePacket(&mc.ContainerSetDataPacket{
			WindowID: byte(s.openedWindowID.Load()),
			Key:      mc.ContainerDataBrewingStandBrewTime,
			Value:    int32(brewTime.Milliseconds() / 50),
		})
	}

	if prevFuelAmount != fuelAmount {
		s.writePacket(&mc.ContainerSetDataPacket{
			WindowID: byte(s.openedWindowID.Load()),
			Key:      mc.ContainerDataBrewingStandFuelAmount,
			Value:    fuelAmount,
		})
	}

	if prevFuelTotal != fuelTotal {
		s.writePacket(&mc.ContainerSetDataPacket{
			WindowID: byte(s.openedWindowID.Load()),
			Key:      mc.ContainerDataBrewingStandFuelTotal,
			Value:    fuelTotal,
		})
	}
}

// OpenMenu shows the client m, the menu its player opened in tx, in a new
// window: ContainerOpen, or UpdateEquip for the inventory of a mount, then
// the items of the menu, if it holds any of its own, and the slot states of
// a crafter. A lectern opens a window the session keeps no state for, as
// the client sends no close for it.
func (s *Session) OpenMenu(m *menu.Menu, tx *world.Tx) {
	if s.closeWindow(false) {
		// The player closes its menu before it opens another. A client
		// told to open a window while it shows one would show both.
		s.logWindow("menu closed by the server", "why", "another menu opens")
	}
	// A menu replaces the screen of the inventory, which the client then
	// does not close by its own window.
	s.resetInventory("a menu opens")
	var mountEntity world.Entity
	if m.Kind() == menu.Entity && m.ContainerKind() == entity.ContainerMount {
		var ok bool
		mountEntity, ok = m.Entity().Entity(tx)
		if !ok {
			return
		}
	}
	nextID := s.nextWindowID()
	if m.Kind() != menu.Lectern {
		s.menu.Store(m)
		s.windows.menuAt = s.windows.stamp()
	}
	containerType := windowType(m, tx)
	s.openedContainerID.Store(uint32(containerType))

	pos := m.Pos()
	switch m.Kind() {
	case menu.Entity:
		if m.ContainerKind() == entity.ContainerMount {
			// BDS opens the inventory of a mount with UpdateEquip, which names the
			// slots of its screen, and no ContainerOpen.
			s.writePacket(&mc.UpdateEquipPacket{
				WindowID:                nextID,
				WindowType:              containerType,
				EntityUniqueID:          s.handleUniqueID(m.Entity()),
				SerialisedInventoryData: mountEquipDataOf(mountEntity),
			})
		} else {
			s.writePacket(&mc.ContainerOpenPacket{
				WindowID:                nextID,
				ContainerType:           containerType,
				ContainerPosition:       mc.BlockPos{int32(pos[0]), int32(pos[1]), int32(pos[2])},
				ContainerEntityUniqueID: s.handleUniqueID(m.Entity()),
			})
		}
		s.sendInv(m.Inventory(), uint32(nextID))
	case menu.Merchant:
		s.writePacket(&mc.ContainerOpenPacket{
			WindowID:                nextID,
			ContainerType:           containerType,
			ContainerPosition:       mc.BlockPos{int32(pos[0]), int32(pos[1]), int32(pos[2])},
			ContainerEntityUniqueID: s.handleUniqueID(m.Entity()),
		})
	case menu.Virtual:
		s.openVirtualMenu(m, nextID, containerType)
	default:
		s.writePacket(&mc.ContainerOpenPacket{
			WindowID:                nextID,
			ContainerType:           containerType,
			ContainerPosition:       mc.BlockPos{int32(pos[0]), int32(pos[1]), int32(pos[2])},
			ContainerEntityUniqueID: -1,
		})
		if blockContainer(m.Kind()) || m.Kind() == menu.EnderChest {
			s.sendInv(m.Inventory(), uint32(nextID))
		}
		if crafter, ok := tx.Block(pos).(block.Crafter); ok && m.Kind() == menu.Crafter {
			for slot := range 9 {
				s.ViewCrafterSlotState(slot, crafter.DisabledSlots&(1<<slot) != 0)
			}
			s.ViewCrafterTriggered(crafter.Triggered)
		}
	}
}

func (s *Session) openVirtualMenu(m *menu.Menu, windowID, containerType byte) {
	positions := m.VirtualPositions()
	if len(positions) == 0 {
		positions = []cube.Pos{m.Pos()}
	}
	w := s.tables()
	hashes := w.hashes()
	var fakeBlock world.Block = block.Chest{Facing: cube.South}
	actorID := "Chest"
	if m.VirtualKind() == menu.VirtualHopper {
		fakeBlock = block.Hopper{}
		actorID = "Hopper"
	}
	rid := hashes.blockID(w.br, fakeBlock)
	for _, p := range positions {
		s.writePacket(&mc.UpdateBlockPacket{
			Position:          blockPos(p),
			NewBlockRuntimeID: rid,
			Flags:             mc.BlockUpdateNetwork,
			Layer:             0,
		})
	}
	p0 := positions[0]
	nbt0 := map[string]any{
		"id": actorID,
		"x":  int32(p0[0]),
		"y":  int32(p0[1]),
		"z":  int32(p0[2]),
	}
	if m.Title() != "" {
		nbt0["CustomName"] = m.Title()
	}
	if m.VirtualKind() == menu.VirtualDoubleChest && len(positions) > 1 {
		p1 := positions[1]
		nbt0["pairx"] = int32(p1[0])
		nbt0["pairz"] = int32(p1[2])
		nbt0["pairlead"] = byte(1)
		s.writePacket(&mc.BlockActorDataPacket{Position: blockPos(p0), NBTData: nbt0})
		nbt1 := map[string]any{
			"id":       actorID,
			"x":        int32(p1[0]),
			"y":        int32(p1[1]),
			"z":        int32(p1[2]),
			"pairx":    int32(p0[0]),
			"pairz":    int32(p0[2]),
			"pairlead": byte(0),
		}
		s.writePacket(&mc.BlockActorDataPacket{Position: blockPos(p1), NBTData: nbt1})
	} else {
		s.writePacket(&mc.BlockActorDataPacket{Position: blockPos(p0), NBTData: nbt0})
	}
	s.writePacket(&mc.ContainerOpenPacket{
		WindowID:                windowID,
		ContainerType:           containerType,
		ContainerPosition:       blockPos(p0),
		ContainerEntityUniqueID: -1,
	})
	s.sendInv(m.Inventory(), uint32(windowID))
}

// blockContainer reports whether menus of the kind passed are open for a
// block.Container.
func blockContainer(k menu.Kind) bool {
	switch k {
	case menu.Generic, menu.Furnace, menu.BlastFurnace, menu.Smoker, menu.BrewingStand, menu.Hopper, menu.Crafter:
		return true
	}
	return false
}

// window returns the inventory of the menu the player has open as requests
// name it: that of a block container, of an entity or the ender chest of
// the player, and noWindow while no menu, or one with no items of its own,
// is open.
func (s *Session) window() *inventory.Inventory {
	if m := s.menu.Load(); m != nil && (blockContainer(m.Kind()) || m.Kind() == menu.EnderChest || m.Kind() == menu.Entity || m.Kind() == menu.Virtual) {
		return m.Inventory()
	}
	return s.noWindow
}

// windowType returns the type of the window that m opens in, as BDS
// 1.26.52.3 opens it.
func windowType(m *menu.Menu, tx *world.Tx) byte {
	switch m.Kind() {
	case menu.Generic:
		switch tx.Block(m.Pos()).(type) {
		case block.Dispenser:
			// BDS 1.26.52.3 opens a dispenser as type 6 and a dropper as 7
			// (testdata/bedrock_1_26_52_menu_requests.json).
			return mc.ContainerTypeDispenser
		case block.Dropper:
			return mc.ContainerTypeDropper
		}
	case menu.Furnace:
		return mc.ContainerTypeFurnace
	case menu.BrewingStand:
		return mc.ContainerTypeBrewingStand
	case menu.BlastFurnace:
		return mc.ContainerTypeBlastFurnace
	case menu.Smoker:
		return mc.ContainerTypeSmoker
	case menu.Hopper:
		return mc.ContainerTypeHopper
	case menu.Crafter:
		return mc.ContainerTypeCrafter
	case menu.Crafting:
		return mc.ContainerTypeWorkbench
	case menu.Enchantment:
		return mc.ContainerTypeEnchantment
	case menu.Anvil:
		return mc.ContainerTypeAnvil
	case menu.Beacon:
		return mc.ContainerTypeBeacon
	case menu.Lectern:
		return mc.ContainerTypeLectern
	case menu.Loom:
		return mc.ContainerTypeLoom
	case menu.Grindstone:
		return mc.ContainerTypeGrindstone
	case menu.Cartography:
		return mc.ContainerTypeCartography
	case menu.Stonecutter:
		return mc.ContainerTypeStonecutter
	case menu.Smithing:
		return mc.ContainerTypeSmithingTable
	case menu.Entity:
		t, _ := entityContainerType(m.ContainerKind())
		return t
	case menu.Merchant:
		return mc.ContainerTypeTrade
	case menu.Virtual:
		if m.VirtualKind() == menu.VirtualHopper {
			return mc.ContainerTypeHopper
		}
		return mc.ContainerTypeContainer
	}
	// A chest, a barrel, an ender chest and any other block.
	return mc.ContainerTypeContainer
}

// CloseMenu closes the window of the menu m: the client closed it itself if
// clientRequested, otherwise it is sent a close.
func (s *Session) CloseMenu(_ *menu.Menu, clientRequested bool) {
	s.closeWindow(clientRequested)
}

// entityContainerType returns the container type that the inventory of an
// entity of the kind passed opens with, as BDS 1.26.52.3 opens it: a mount
// with UpdateEquip of window type 12 (Horse), for every mount, chested or
// not; a chest boat and a chest minecart as a plain container (0); a hopper
// minecart as a hopper (8). The actor data of these entities names other
// types, which they give themselves.
func entityContainerType(kind entity.ContainerKind) (byte, bool) {
	switch kind {
	case entity.ContainerMount:
		return mc.ContainerTypeHorse, true
	case entity.ContainerChestBoat, entity.ContainerMinecartChest:
		return mc.ContainerTypeContainer, true
	case entity.ContainerMinecartHopper:
		return mc.ContainerTypeHopper, true
	}
	return 0, false
}

// ViewTrades shows the client the offers of merchant, the merchant of the
// menu m, in the window of m.
func (s *Session) ViewTrades(m *menu.Menu, merchant entity.Merchant, offers []entity.MerchantOffer) {
	serializedOffers, err := serializeMerchantOffers(offers)
	if err != nil {
		if s.conf.Log != nil {
			s.conf.Log.Error("failed to serialize merchant offers", "err", err)
		}
		return
	}
	s.sendMerchantOffers(m.Entity(), merchant, s.ent, offers, serializedOffers)
}

func (s *Session) sendMerchantOffers(e *world.EntityHandle, merchant entity.Merchant, user *world.EntityHandle, offers []entity.MerchantOffer, serializedOffers []byte) {
	level := merchant.MerchantLevel() - 1
	if level < 0 {
		level = 0
	}
	s.writePacket(&mc.UpdateTradePacket{
		WindowID:          byte(s.openedWindowID.Load()),
		WindowType:        15,
		Size:              int32(len(offers)),
		TradeTier:         int32(level),
		VillagerUniqueID:  s.handleUniqueID(e),
		EntityUniqueID:    s.handleUniqueID(user),
		DisplayName:       merchant.MerchantName(),
		NewTradeUI:        true,
		DemandBasedPrices: true,
		SerialisedOffers:  serializedOffers,
	})
}

// merchantRecipe is an offer of the trade screen. A struct, as the encoder
// writes the keys of a map in random order. BuyA, BuyB and Sell are item
// NBT, maps of item.WriteNBT, whose keys the encoder still writes in random
// order.
type merchantRecipe struct {
	NetID            int32          `nbt:"netId"`
	BuyA             map[string]any `nbt:"buyA"`
	BuyB             map[string]any `nbt:"buyB"`
	BuyCountA        int32          `nbt:"buyCountA"`
	BuyCountB        int32          `nbt:"buyCountB"`
	Sell             map[string]any `nbt:"sell"`
	Uses             int32          `nbt:"uses"`
	MaxUses          int32          `nbt:"maxUses"`
	RewardExp        byte           `nbt:"rewardExp"`
	Tier             int32          `nbt:"tier"`
	TraderExp        int32          `nbt:"traderExp"`
	PriceMultiplierA float32        `nbt:"priceMultiplierA"`
	PriceMultiplierB float32        `nbt:"priceMultiplierB"`
	Demand           int32          `nbt:"demand"`
}

// merchantOffersPayload is the serialised offers of the trade screen.
type merchantOffersPayload struct {
	Recipes             []any `nbt:"Recipes"`
	TierExpRequirements []any `nbt:"TierExpRequirements"`
}

func serializeMerchantOffers(offers []entity.MerchantOffer) ([]byte, error) {
	recipes := make([]any, len(offers))
	for i, offer := range offers {
		rewardXP := byte(0)
		if offer.RewardXP {
			rewardXP = 1
		}
		// The client shows buyA as priced and names the offer by netId, the
		// recipe network ID its trade request carries.
		recipes[i] = merchantRecipe{
			NetID:            int32(i + 1),
			BuyA:             tradeItemNBT(offer.CostA()),
			BuyB:             tradeItemNBT(offer.SecondaryInput),
			BuyCountA:        int32(offer.Input.Count()),
			BuyCountB:        int32(offer.SecondaryInput.Count()),
			Sell:             tradeItemNBT(offer.Output),
			Uses:             int32(offer.Uses),
			MaxUses:          int32(offer.MaxUses),
			RewardExp:        rewardXP,
			Tier:             int32(offer.Tier),
			TraderExp:        int32(offer.XP),
			PriceMultiplierA: offer.PriceMultiplier,
			PriceMultiplierB: 0,
			Demand:           int32(offer.Demand),
		}
	}
	// The experience a villager needs for each level, as
	// VillagerData.NEXT_LEVEL_XP_THRESHOLDS.
	tiers := []any{
		map[string]any{"0": int32(0)}, map[string]any{"1": int32(10)}, map[string]any{"2": int32(70)},
		map[string]any{"3": int32(150)}, map[string]any{"4": int32(250)},
	}
	var buf bytes.Buffer
	if err := nbt.NewEncoderWithEncoding(&buf, nbt.NetworkLittleEndian).Encode(merchantOffersPayload{Recipes: recipes, TierExpRequirements: tiers}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ViewSlotChange ...
func (s *Session) ViewSlotChange(slot int, newItem item.Stack) {
	if s.menu.Load() == nil {
		return
	}
	if s.inTransaction.Load() {
		// Don't send slot changes to the player itself.
		return
	}
	s.writePacket(&mc.InventorySlotPacket{
		WindowID: s.openedWindowID.Load(),
		Slot:     uint32(slot),
		NewItem:  instanceFromItem(s.tables(), newItem),
	})
}

// ViewCrafterSlotState sends the disabled/enabled state for one native Crafter slot.
func (s *Session) ViewCrafterSlotState(slot int, disabled bool) {
	if s.menu.Load() == nil || s.openedContainerID.Load() != uint32(mc.ContainerTypeCrafter) {
		return
	}
	value := int32(0)
	if disabled {
		value = 1
	}
	s.writePacket(&mc.ContainerSetDataPacket{WindowID: byte(s.openedWindowID.Load()), Key: int32(slot), Value: value})
}

// ViewCrafterTriggered sends the native Crafter's redstone data property.
func (s *Session) ViewCrafterTriggered(triggered bool) {
	if s.menu.Load() == nil || s.openedContainerID.Load() != uint32(mc.ContainerTypeCrafter) {
		return
	}
	value := int32(0)
	if triggered {
		value = 1
	}
	s.writePacket(&mc.ContainerSetDataPacket{WindowID: byte(s.openedWindowID.Load()), Key: 9, Value: value})
}

// nextWindowID produces the next window ID for a new window. It is an int of 1-99.
func (s *Session) nextWindowID() byte {
	if s.openedWindowID.CompareAndSwap(99, 1) {
		return 1
	}
	return byte(s.openedWindowID.Add(1))
}

// closeWindow closes the container window currently opened. If no window is open, closeWindow will do
// nothing.
func (s *Session) closeWindow(clientRequested bool) bool {
	if s.menu.Swap(nil) == nil {
		return false
	}
	containerType := byte(s.openedContainerID.Load())
	windowID := byte(s.openedWindowID.Load())
	s.openedContainerID.Store(0)
	if !clientRequested {
		s.writePacket(&mc.ContainerClosePacket{
			WindowID:      windowID,
			ContainerType: containerType,
			ServerSide:    true,
		})
	}
	return true
}
