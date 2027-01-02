package session

import (
	"slices"
	"time"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	javatext "github.com/dm-vev/adamant/protocol/java/text"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/text"
	"github.com/dm-vev/adamant/server/world"
)

// OpenMenu displays m to the Java client and sends its initial container contents and properties.
func (s *Session) OpenMenu(m *menu.Menu, tx *world.Tx) {
	if m == nil {
		return
	}
	s.CloseMenu(nil, false)

	menuTypeName, slotCount, title := resolveJavaMenuSpec(m, tx)
	data := s.table()
	menuTypeID, _, _, ok := data.ResolveMenuType(menuTypeName)
	if !ok {
		menuTypeID, _, _, _ = data.ResolveMenuType("minecraft:generic_9x3")
	}

	s.menuMu.Lock()
	cid := s.menuContainerID%100 + 1
	s.menuContainerID = cid
	s.menuTypeID = menuTypeID
	s.menuMu.Unlock()

	ex := s.extras()
	var lecternBook item.Stack
	if m.Kind() == menu.Lectern && tx != nil {
		if l, ok := tx.Block(m.Pos()).(block.Lectern); ok {
			lecternBook = l.Book
		}
	}
	ex.mu.Lock()
	ex.menuSlotCount = slotCount
	ex.lecternBook = lecternBook
	ex.mu.Unlock()

	s.menu.Store(m)
	if m.Kind() == menu.Entity && m.ContainerKind() == entity.ContainerMount {
		entID := s.allocateEntityID(m.Entity())
		if entID == 0 {
			s.menu.Store(nil)
			s.menuMu.Lock()
			s.menuTypeID = 0
			s.menuMu.Unlock()
			ex.mu.Lock()
			ex.menuSlotCount = 0
			ex.mu.Unlock()
			return
		}
		cols := int32(0)
		if isChestedMountMenu(m) {
			cols = int32(m.Inventory().Size() / 3)
		}
		s.writePacket(&v777.PlayS2CMountScreenOpenPacket{
			ContainerID:      cid,
			InventoryColumns: cols,
			EntityID:         entID,
		})
	} else {
		s.writePacket(&v777.PlayS2COpenScreenPacket{
			ContainerID: cid,
			MenuTypeID:  menuTypeID,
			Title:       javatext.NBT(text.ParseLegacy(title)),
		})
	}

	s.sendMenuContent(m)
	s.sendInitialMenuProperties(m, tx, cid)
}

func (s *Session) sendInitialMenuProperties(m *menu.Menu, tx *world.Tx, cid int32) {
	switch m.Kind() {
	case menu.Beacon:
		if tx != nil {
			if b, ok := tx.Block(m.Pos()).(block.Beacon); ok {
				s.writePacket(&v777.PlayS2CContainerSetDataPacket{ContainerID: cid, IDField: 0, Value: int16(b.Level())})
				s.writePacket(&v777.PlayS2CContainerSetDataPacket{ContainerID: cid, IDField: 1, Value: beaconEffectWireID(s.table(), b.Primary)})
				s.writePacket(&v777.PlayS2CContainerSetDataPacket{ContainerID: cid, IDField: 2, Value: beaconEffectWireID(s.table(), b.Secondary)})
			}
		}
	case menu.Lectern:
		if tx != nil {
			if l, ok := tx.Block(m.Pos()).(block.Lectern); ok {
				s.writePacket(&v777.PlayS2CContainerSetDataPacket{ContainerID: cid, IDField: 0, Value: int16(l.Page)})
			}
		}
	case menu.BrewingStand:
		if tx != nil {
			if b, ok := tx.Block(m.Pos()).(block.BrewingStand); ok {
				brew := b.Duration()
				fuel, _ := b.Fuel()
				s.writePacket(&v777.PlayS2CContainerSetDataPacket{ContainerID: cid, IDField: 0, Value: int16(brew.Milliseconds() / 50)})
				s.writePacket(&v777.PlayS2CContainerSetDataPacket{ContainerID: cid, IDField: 1, Value: int16(fuel)})
			}
		}
	case menu.Crafter:
		if tx != nil {
			if crafter, ok := tx.Block(m.Pos()).(block.Crafter); ok {
				for slot := range 9 {
					s.ViewCrafterSlotState(slot, crafter.DisabledSlots&(1<<slot) != 0)
				}
				s.ViewCrafterTriggered(crafter.Triggered)
			}
		}
	case menu.Furnace, menu.BlastFurnace, menu.Smoker:
		total := int16(200)
		if m.Kind() != menu.Furnace {
			total = 100
		}
		var litTicks, litMaxTicks, cookTicks int16
		if tx != nil {
			if sm, ok := tx.Block(m.Pos()).(interface {
				Durations() (remaining, max, cook time.Duration)
			}); ok {
				rem, maxDur, cook := sm.Durations()
				remT := rem.Milliseconds() / 50
				maxT := maxDur.Milliseconds() / 50
				if remT > 0 && maxT > 0 {
					scaled := (remT*int64(total) + maxT - 1) / maxT
					litTicks = int16(max(0, min(scaled, int64(total))))
					litMaxTicks = total
				}
				cookTicks = int16(max(0, min(cook.Milliseconds()/50, int64(total))))
			}
		}
		s.writePacket(&v777.PlayS2CContainerSetDataPacket{ContainerID: cid, IDField: 0, Value: litTicks})
		s.writePacket(&v777.PlayS2CContainerSetDataPacket{ContainerID: cid, IDField: 1, Value: litMaxTicks})
		s.writePacket(&v777.PlayS2CContainerSetDataPacket{ContainerID: cid, IDField: 2, Value: cookTicks})
		s.writePacket(&v777.PlayS2CContainerSetDataPacket{ContainerID: cid, IDField: 3, Value: total})
	}
}

func beaconEffectWireID(data *javadata.Table, eff effect.LastingType) int16 {
	if eff == nil {
		return 0
	}
	if data == nil {
		data = javadata.Latest()
	}
	name, ok := effect.Name(eff)
	if !ok {
		return 0
	}
	if id, _, _, ok := data.ResolveMobEffect("minecraft:" + name); ok {
		return int16(id + 1)
	}
	return 0
}

// CloseMenu closes the open menu window on the client unless clientRequested is true.
func (s *Session) CloseMenu(_ *menu.Menu, clientRequested bool) {
	prev := s.menu.Swap(nil)
	if prev == nil {
		return
	}
	s.menuMu.Lock()
	cid := s.menuContainerID
	s.menuTypeID = 0
	s.menuMu.Unlock()

	ex := s.extras()
	ex.mu.Lock()
	ex.menuSlotCount = 0
	ex.dragSlots = nil
	ex.anvilName = ""
	ex.anvilNameSet = false
	ex.anvilNameUsed = false
	ex.lecternBook = item.Stack{}
	ex.merchantOffers = nil
	ex.selectedTrade = 0
	ex.merchantOffers = nil
	ex.selectedStonecutter = 0
	ex.selectedLoom = -1
	ex.mu.Unlock()

	if c := s.controlled(); c != nil {
		c.MoveItemsToInventory()
	}
	if !clientRequested && cid > 0 {
		s.writePacket(&v777.PlayS2CContainerClosePacket{ContainerID: cid})
	}
}

func (s *Session) sendMenuContent(m *menu.Menu) {
	s.menuMu.Lock()
	cid := s.menuContainerID
	s.menuMu.Unlock()
	if cid <= 0 || m == nil {
		return
	}
	data := s.table()
	if m.Kind() == menu.Lectern {
		ex := s.extras()
		ex.mu.Lock()
		book := ex.lecternBook
		ex.mu.Unlock()
		items := []v777.ItemStack{encodeItemStack(data, book)}
		s.writePacket(&v777.PlayS2CContainerSetContentPacket{
			ContainerID: cid,
			StateID:     s.menuStateID.Add(1),
			Items:       items,
			CarriedItem: encodeItemStack(data, s.currentCursor()),
		})
		return
	}
	n := menuSlotCountOf(m)
	total := n + 36
	if m.Kind() == menu.Crafter {
		total = n + 36 + 1
	}
	items := make([]v777.ItemStack, total)
	for slot := range n {
		if sl, ok := s.openMenuSlotToGameSlot(m, slot); ok {
			st := slotItemOrEmpty(sl.Inv, sl.Index)
			if st.Empty() && sl.Inv == s.ui && sl.Index == menu.UIResult {
				if prev, ok := s.previewMenuResult(m); ok {
					st = prev
				}
			}
			items[slot] = encodeItemStack(data, st)
		}
	}
	if m.Kind() == menu.Crafter && total == 46 {
		_, _, preview, _ := matchCraftingGrid(m.Inventory(), 0, 9, s.blockRegistry())
		items[45] = encodeItemStack(data, preview)
	}
	if s.inv != nil {
		ex := s.extras()
		for i := range 27 {
			items[n+i] = s.encodePlayerSlotStack(data, ex, int16(9+i), slotItemOrEmpty(s.inv, 9+i))
		}
		for i := range 9 {
			items[n+27+i] = s.encodePlayerSlotStack(data, ex, int16(36+i), slotItemOrEmpty(s.inv, i))
		}
	}
	s.writePacket(&v777.PlayS2CContainerSetContentPacket{
		ContainerID: cid,
		StateID:     s.menuStateID.Add(1),
		Items:       items,
		CarriedItem: encodeItemStack(data, s.currentCursor()),
	})
}

// ViewFurnaceUpdate pushes burn and cook progress ticks via ContainerSetData.
func (s *Session) ViewFurnaceUpdate(prevCook, cook, prevFuel, fuel, prevMaxFuel, maxFuel time.Duration) {
	m := s.menu.Load()
	if m == nil || (m.Kind() != menu.Furnace && m.Kind() != menu.BlastFurnace && m.Kind() != menu.Smoker) {
		return
	}
	s.menuMu.Lock()
	cid := s.menuContainerID
	s.menuMu.Unlock()
	if cid <= 0 {
		return
	}
	if prevFuel != fuel {
		s.writePacket(&v777.PlayS2CContainerSetDataPacket{ContainerID: cid, IDField: 0, Value: int16(fuel.Milliseconds() / 50)})
	}
	if prevMaxFuel != maxFuel {
		s.writePacket(&v777.PlayS2CContainerSetDataPacket{ContainerID: cid, IDField: 1, Value: int16(maxFuel.Milliseconds() / 50)})
	}
	if prevCook != cook {
		s.writePacket(&v777.PlayS2CContainerSetDataPacket{ContainerID: cid, IDField: 2, Value: int16(cook.Milliseconds() / 50)})
	}
}

// ViewBrewingUpdate pushes brew timer and fuel level via ContainerSetData.
func (s *Session) ViewBrewingUpdate(prevBrew, brew time.Duration, prevFuel, fuel, _, _ int32) {
	m := s.menu.Load()
	if m == nil || m.Kind() != menu.BrewingStand {
		return
	}
	s.menuMu.Lock()
	cid := s.menuContainerID
	s.menuMu.Unlock()
	if cid <= 0 {
		return
	}
	if prevBrew != brew {
		s.writePacket(&v777.PlayS2CContainerSetDataPacket{ContainerID: cid, IDField: 0, Value: int16(brew.Milliseconds() / 50)})
	}
	if prevFuel != fuel {
		s.writePacket(&v777.PlayS2CContainerSetDataPacket{ContainerID: cid, IDField: 1, Value: int16(fuel)})
	}
}

// ViewEnchantmentOptions sends costs, seed, and enchantment clues to an open enchanting menu.
func (s *Session) ViewEnchantmentOptions(options [3]menu.EnchantmentOption) {
	m := s.menu.Load()
	if m == nil || m.Kind() != menu.Enchantment {
		return
	}
	s.menuMu.Lock()
	cid := s.menuContainerID
	s.menuMu.Unlock()
	if cid <= 0 {
		return
	}
	var seed int16
	if c := s.controlled(); c != nil {
		if owner, ok := c.(interface{ EnchantmentSeed() int64 }); ok {
			seed = int16(owner.EnchantmentSeed())
		}
	}
	data := s.table()
	s.writePacket(&v777.PlayS2CContainerSetDataPacket{ContainerID: cid, IDField: 3, Value: seed})
	for i, opt := range options {
		s.writePacket(&v777.PlayS2CContainerSetDataPacket{ContainerID: cid, IDField: int16(i), Value: int16(opt.Cost)})
		enchID, enchLvl := int16(-1), int16(-1)
		if len(opt.Enchantments) > 0 {
			if id, ok := data.EnchantmentID(item.CanonicalEnchantmentID(opt.Enchantments[0].Type())); ok {
				enchID = int16(id)
				enchLvl = int16(opt.Enchantments[0].Level())
			}
		}
		s.writePacket(&v777.PlayS2CContainerSetDataPacket{ContainerID: cid, IDField: int16(4 + i), Value: enchID})
		s.writePacket(&v777.PlayS2CContainerSetDataPacket{ContainerID: cid, IDField: int16(7 + i), Value: enchLvl})
	}
}

// ViewTrades sends villager/merchant offers for the currently open merchant screen.
func (s *Session) ViewTrades(_ *menu.Menu, merchant entity.Merchant, offers []entity.MerchantOffer) {
	ex := s.extras()
	ex.mu.Lock()
	ex.merchantOffers = slices.Clone(offers)
	ex.mu.Unlock()

	s.menuMu.Lock()
	cid := s.menuContainerID
	s.menuMu.Unlock()
	if cid <= 0 {
		return
	}
	data := s.table()
	wireOffers := make([]v777.MerchantOffer, 0, len(offers))
	for _, o := range offers {
		costA := encodeItemStack(data, o.Input)
		var costB java.Optional[v777.ItemCost]
		if !o.SecondaryInput.Empty() {
			stB := encodeItemStack(data, o.SecondaryInput)
			costB = java.Some(v777.ItemCost{
				ItemID:     stB.ItemID,
				Count:      stB.Count,
				Components: stB.Patch.Added,
			})
		}
		wireOffers = append(wireOffers, v777.MerchantOffer{
			CostA:            v777.ItemCost{ItemID: costA.ItemID, Count: costA.Count, Components: costA.Patch.Added},
			Result:           encodeItemStack(data, o.Output),
			CostB:            costB,
			OutOfStock:       o.MaxUses > 0 && o.Uses >= o.MaxUses,
			Uses:             int32(o.Uses),
			MaxUses:          int32(o.MaxUses),
			XP:               int32(o.XP),
			SpecialPriceDiff: int32(o.SpecialPrice),
			PriceMultiplier:  o.PriceMultiplier,
			Demand:           int32(o.Demand),
		})
	}
	level := int32(1)
	villagerXP := int32(0)
	showProgress, canRestock := true, true
	if merchant != nil {
		if merchant.MerchantLevel() > 0 {
			level = int32(merchant.MerchantLevel())
		}
		if xp, ok := merchant.(interface{ MerchantXP() int }); ok {
			villagerXP = int32(xp.MerchantXP())
		}
		if sp, ok := merchant.(interface{ ShowTradeProgress() bool }); ok && !sp.ShowTradeProgress() {
			showProgress, canRestock = false, false
		}
	}
	ex = s.extras()
	ex.mu.Lock()
	ex.merchantOffers = slices.Clone(offers)
	ex.mu.Unlock()
	s.writePacket(&v777.PlayS2CMerchantOffersPacket{
		ContainerID:   cid,
		Offers:        wireOffers,
		VillagerLevel: level,
		VillagerXP:    villagerXP,
		ShowProgress:  showProgress,
		CanRestock:    canRestock,
	})
}

// ViewCrafterSlotState updates the enabled/disabled property for one crafter slot (0..8).
func (s *Session) ViewCrafterSlotState(slot int, disabled bool) {
	m := s.menu.Load()
	if m == nil || m.Kind() != menu.Crafter || slot < 0 || slot >= 9 {
		return
	}
	s.menuMu.Lock()
	cid := s.menuContainerID
	s.menuMu.Unlock()
	if cid <= 0 {
		return
	}
	val := int16(0)
	if disabled {
		val = 1
	}
	s.writePacket(&v777.PlayS2CContainerSetDataPacket{ContainerID: cid, IDField: int16(slot), Value: val})
}

// ViewCrafterTriggered updates property 9 on an open crafter screen.
func (s *Session) ViewCrafterTriggered(triggered bool) {
	m := s.menu.Load()
	if m == nil || m.Kind() != menu.Crafter {
		return
	}
	s.menuMu.Lock()
	cid := s.menuContainerID
	s.menuMu.Unlock()
	if cid <= 0 {
		return
	}
	val := int16(0)
	if triggered {
		val = 1
	}
	s.writePacket(&v777.PlayS2CContainerSetDataPacket{ContainerID: cid, IDField: 9, Value: val})
}

// OpenSign opens the sign text editor for the sign at pos.
func (s *Session) OpenSign(pos cube.Pos, frontSide bool) {
	s.writePacket(&v777.PlayS2COpenSignEditorPacket{
		Pos:         java.Position{X: int32(pos[0]), Y: int32(pos[1]), Z: int32(pos[2])},
		IsFrontText: frontSide,
	})
}

// ViewItemCooldown displays a use cooldown for item on the hotbar.
func (s *Session) ViewItemCooldown(it world.Item, duration time.Duration) {
	if it == nil {
		return
	}
	ticks := int32(duration.Milliseconds() / 50)
	s.writePacket(&v777.PlayS2CCooldownPacket{
		CooldownGroup: javaItemName(it),
		Duration:      ticks,
	})
}

// ViewRecipesUnlocked records newly unlocked recipe IDs.
func (s *Session) ViewRecipesUnlocked([]string) {}

// ViewMapData sends map texture pixels and decorations to the Java client.
func (s *Session) ViewMapData(data world.MapData) error {
	mapID := int32(data.ID)
	if data.HasCanonicalID {
		mapID = data.CanonicalID
	}
	decos := make([]v777.MapDecoration, len(data.Decorations))
	for i, d := range data.Decorations {
		decos[i] = v777.MapDecoration{
			Type: int32(d.Type),
			X:    d.X,
			Y:    d.Z,
			Rot:  int8(d.Rotation),
			Name: javatextOptional(d.Label),
		}
	}
	var patch v777.MapPatch
	if p := data.PixelPatch; p != nil && p.Width > 0 && p.Height > 0 {
		patch = v777.MapPatch{
			Width:     uint8(p.Width),
			Height:    uint8(p.Height),
			StartX:    uint8(p.X),
			StartY:    uint8(p.Y),
			MapColors: slices.Clone(p.Colors),
		}
	} else if len(data.Colors) == 128*128 && (data.ColorsChanged || data.ForceFullTexture) {
		patch = v777.MapPatch{Width: 128, Height: 128, MapColors: slices.Clone(data.Colors)}
	}
	s.writePacket(&v777.PlayS2CMapItemDataPacket{
		MapID:       mapID,
		Scale:       int8(data.Scale),
		Locked:      data.Locked,
		Decorations: java.Some(decos),
		ColorPatch:  patch,
	})
	return nil
}

func resolveJavaMenuSpec(m *menu.Menu, tx *world.Tx) (typeName string, slots int, title string) {
	if m.Title() != "" {
		title = m.Title()
	}
	switch m.Kind() {
	case menu.Generic:
		if tx != nil {
			switch tx.Block(m.Pos()).(type) {
			case block.Dispenser:
				return "minecraft:generic_3x3", 9, orTitle(title, "Dispenser")
			case block.Dropper:
				return "minecraft:generic_3x3", 9, orTitle(title, "Dropper")
			case block.ShulkerBox:
				return "minecraft:shulker_box", 27, orTitle(title, "Shulker Box")
			case block.Barrel:
				return "minecraft:generic_9x3", 27, orTitle(title, "Barrel")
			}
		}
		sz := 27
		if m.Inventory() != nil {
			sz = m.Inventory().Size()
		}
		return genericMenuName(sz), sz, orTitle(title, "Chest")
	case menu.EnderChest:
		return "minecraft:generic_9x3", 27, orTitle(title, "Ender Chest")
	case menu.Virtual:
		switch m.VirtualKind() {
		case menu.VirtualDoubleChest:
			return "minecraft:generic_9x6", 54, orTitle(title, "Large Chest")
		case menu.VirtualHopper:
			return "minecraft:hopper", 5, orTitle(title, "Hopper")
		default:
			return "minecraft:generic_9x3", 27, orTitle(title, "Chest")
		}
	case menu.Entity:
		if m.ContainerKind() == entity.ContainerMinecartHopper {
			return "minecraft:hopper", 5, orTitle(title, "Minecart with Hopper")
		}
		if isChestedMountMenu(m) {
			return "minecraft:generic_9x3", 2 + m.Inventory().Size(), orTitle(title, "Chest")
		}
		sz := 27
		if m.Inventory() != nil {
			sz = m.Inventory().Size()
		}
		return genericMenuName(sz), sz, orTitle(title, "Chest")
	case menu.Furnace:
		return "minecraft:furnace", 3, orTitle(title, "Furnace")
	case menu.BlastFurnace:
		return "minecraft:blast_furnace", 3, orTitle(title, "Blast Furnace")
	case menu.Smoker:
		return "minecraft:smoker", 3, orTitle(title, "Smoker")
	case menu.BrewingStand:
		return "minecraft:brewing_stand", 5, orTitle(title, "Brewing Stand")
	case menu.Hopper:
		return "minecraft:hopper", 5, orTitle(title, "Hopper")
	case menu.Crafter:
		return "minecraft:crafter_3x3", 9, orTitle(title, "Crafter")
	case menu.Crafting:
		return "minecraft:crafting", 10, orTitle(title, "Crafting")
	case menu.Enchantment:
		return "minecraft:enchantment", 2, orTitle(title, "Enchant")
	case menu.Anvil:
		return "minecraft:anvil", 3, orTitle(title, "Repair & Name")
	case menu.Beacon:
		return "minecraft:beacon", 1, orTitle(title, "Beacon")
	case menu.Loom:
		return "minecraft:loom", 4, orTitle(title, "Loom")
	case menu.Grindstone:
		return "minecraft:grindstone", 3, orTitle(title, "Repair & Disenchant")
	case menu.Cartography:
		return "minecraft:cartography_table", 3, orTitle(title, "Cartography Table")
	case menu.Stonecutter:
		return "minecraft:stonecutter", 2, orTitle(title, "Stonecutter")
	case menu.Smithing:
		return "minecraft:smithing", 4, orTitle(title, "Upgrade Gear")
	case menu.Merchant:
		if title == "" && tx != nil {
			if _, merchant, err := m.Merchant(tx); err == nil {
				if mt, ok := merchant.(interface{ MerchantTitle() string }); ok && mt.MerchantTitle() != "" {
					title = mt.MerchantTitle()
				} else if merchant.MerchantName() == "entity.wandering_trader.name" {
					title = "Wandering Trader"
				}
			}
		}
		return "minecraft:merchant", 3, orTitle(title, "Villager")
	case menu.Lectern:
		return "minecraft:lectern", 1, orTitle(title, "Lectern")
	default:
		return "minecraft:generic_9x3", 27, orTitle(title, "Container")
	}
}

func genericMenuName(sz int) string {
	switch {
	case sz <= 9:
		return "minecraft:generic_9x1"
	case sz <= 18:
		return "minecraft:generic_9x2"
	case sz <= 27:
		return "minecraft:generic_9x3"
	case sz <= 36:
		return "minecraft:generic_9x4"
	case sz <= 45:
		return "minecraft:generic_9x5"
	default:
		return "minecraft:generic_9x6"
	}
}

func orTitle(title, fallback string) string {
	if title != "" {
		return title
	}
	return fallback
}

func isChestedMountMenu(m *menu.Menu) bool {
	if m == nil || m.Kind() != menu.Entity || m.ContainerKind() != entity.ContainerMount || m.Inventory() == nil {
		return false
	}
	return m.Inventory().Size() != 2
}

func menuSlotCountOf(m *menu.Menu) int {
	switch m.Kind() {
	case menu.Generic, menu.EnderChest, menu.Virtual, menu.Entity:
		if isChestedMountMenu(m) {
			return 2 + m.Inventory().Size()
		}
		if m.Inventory() != nil {
			return m.Inventory().Size()
		}
		return 27
	case menu.Furnace, menu.BlastFurnace, menu.Smoker, menu.Anvil, menu.Grindstone, menu.Cartography, menu.Merchant:
		return 3
	case menu.BrewingStand, menu.Hopper:
		return 5
	case menu.Crafter:
		return 9
	case menu.Crafting:
		return 10
	case menu.Enchantment, menu.Stonecutter:
		return 2
	case menu.Loom, menu.Smithing:
		return 4
	case menu.Beacon, menu.Lectern:
		return 1
	}
	return 0
}

func (s *Session) openMenuSlotToGameSlot(m *menu.Menu, slot int) (menu.Slot, bool) {
	if slot < 0 {
		return menu.Slot{}, false
	}
	if m.Kind() == menu.Lectern && slot >= 1 {
		return menu.Slot{}, false
	}
	n := menuSlotCountOf(m)
	if m.Kind() == menu.Crafter && slot >= n+36 {
		return menu.Slot{}, false
	}
	if slot >= n {
		invIdx := slot - n
		switch {
		case invIdx >= 0 && invIdx < 27:
			return menu.Slot{Inv: s.inv, Index: 9 + invIdx}, s.inv != nil
		case invIdx >= 27 && invIdx < 36:
			return menu.Slot{Inv: s.inv, Index: invIdx - 27}, s.inv != nil
		}
		return menu.Slot{}, false
	}
	if m.Inventory() != nil && isInventoryBackedMenu(m.Kind()) {
		if isChestedMountMenu(m) {
			if slot < 2 {
				return menu.Slot{}, false
			}
			idx := slot - 2
			return menu.Slot{Inv: m.Inventory(), Index: idx}, idx >= 0 && idx < m.Inventory().Size()
		}
		idx := slot
		if m.Kind() == menu.BrewingStand {
			idx = javaToServerBrewingSlot(slot)
		}
		return menu.Slot{Inv: m.Inventory(), Index: idx}, idx >= 0 && idx < m.Inventory().Size()
	}
	if s.ui == nil {
		return menu.Slot{}, false
	}
	if idx, ok := uiMenuSlotIndex(m.Kind(), slot); ok {
		return menu.Slot{Inv: s.ui, Index: idx}, true
	}
	return menu.Slot{}, false
}

func javaToServerBrewingSlot(slot int) int {
	switch slot {
	case 0, 1, 2:
		return slot + 1
	case 3:
		return 0
	default:
		return slot
	}
}

func serverToJavaBrewingSlot(slot int) int {
	switch slot {
	case 0:
		return 3
	case 1, 2, 3:
		return slot - 1
	default:
		return slot
	}
}

func isInventoryBackedMenu(k menu.Kind) bool {
	switch k {
	case menu.Generic, menu.EnderChest, menu.Furnace, menu.BlastFurnace, menu.Smoker,
		menu.BrewingStand, menu.Hopper, menu.Crafter, menu.Entity, menu.Virtual:
		return true
	}
	return false
}

var uiMenuMappings = map[menu.Kind][]int{
	menu.Crafting:    {menu.UIResult, menu.UICraftingLarge, menu.UICraftingLarge + 1, menu.UICraftingLarge + 2, menu.UICraftingLarge + 3, menu.UICraftingLarge + 4, menu.UICraftingLarge + 5, menu.UICraftingLarge + 6, menu.UICraftingLarge + 7, menu.UICraftingLarge + 8},
	menu.Enchantment: {menu.UIEnchantingInput, menu.UIEnchantingLapis},
	menu.Anvil:       {menu.UIAnvilInput, menu.UIAnvilMaterial, menu.UIResult},
	menu.Beacon:      {menu.UIBeaconPayment},
	menu.Loom:        {menu.UILoomBanner, menu.UILoomDye, menu.UILoomPattern, menu.UIResult},
	menu.Grindstone:  {menu.UIGrindstoneFirst, menu.UIGrindstoneSecond, menu.UIResult},
	menu.Cartography: {menu.UICartographyInput, menu.UICartographyAdditional, menu.UIResult},
	menu.Stonecutter: {menu.UIStonecutterInput, menu.UIResult},
	menu.Smithing:    {menu.UISmithingTemplate, menu.UISmithingInput, menu.UISmithingMaterial, menu.UIResult},
	menu.Merchant:    {menu.UITradeInputA, menu.UITradeInputB, menu.UIResult},
}

func uiMenuSlotIndex(kind menu.Kind, slot int) (int, bool) {
	slots, ok := uiMenuMappings[kind]
	if !ok || slot < 0 || slot >= len(slots) {
		return 0, false
	}
	return slots[slot], true
}

func (s *Session) mainIndexToOpenMenuSlot(m *menu.Menu, invIdx int) (int16, bool) {
	n := menuSlotCountOf(m)
	switch {
	case invIdx >= 9 && invIdx < 36:
		return int16(n + (invIdx - 9)), true
	case invIdx >= 0 && invIdx < 9:
		return int16(n + 27 + invIdx), true
	}
	return 0, false
}

func (s *Session) uiIndexToOpenMenuSlot(m *menu.Menu, uiIdx int) (int32, int16, bool) {
	s.menuMu.Lock()
	cid := s.menuContainerID
	s.menuMu.Unlock()
	if cid <= 0 {
		return 0, 0, false
	}
	slots, ok := uiMenuMappings[m.Kind()]
	if !ok {
		return 0, 0, false
	}
	for slot, mapped := range slots {
		if mapped == uiIdx {
			return cid, int16(slot), true
		}
	}
	return 0, 0, false
}
