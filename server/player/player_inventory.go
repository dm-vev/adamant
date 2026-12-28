package player

import (
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

// cooldownState is the cooldowns of the items of the player.
type cooldownState struct {
	cooldowns map[string]time.Time
	// cooldownsMu guards the cooldowns map, which is accessed from gameplay and
	// network goroutines.
	cooldownsMu  sync.Mutex
	hasCooldowns atomic.Bool
}

// cooldownActive reports if the item of the name passed has a cooldown that
// has not run out at the time passed. A cooldown that has is deleted.
func (s *cooldownState) cooldownActive(name string, now time.Time) bool {
	if !s.hasCooldowns.Load() {
		return false
	}
	s.cooldownsMu.Lock()
	defer s.cooldownsMu.Unlock()

	otherTime, ok := s.cooldowns[name]
	if !ok {
		return false
	}
	if now.After(otherTime) {
		delete(s.cooldowns, name)
		s.hasCooldowns.Store(len(s.cooldowns) > 0)
		return false
	}
	return true
}

// cooldownSet starts a cooldown of the duration passed for the item of the
// name passed.
func (s *cooldownState) cooldownSet(name string, cooldown time.Duration) {
	s.cooldownsMu.Lock()
	s.cooldowns[name] = time.Now().Add(cooldown)
	s.hasCooldowns.Store(true)
	s.cooldownsMu.Unlock()
}

// cooldownExpire deletes the cooldowns that have run out at the time passed.
func (s *cooldownState) cooldownExpire(now time.Time) {
	if !s.hasCooldowns.Load() {
		return
	}
	s.cooldownsMu.Lock()
	defer s.cooldownsMu.Unlock()
	for it, ti := range s.cooldowns {
		if now.After(ti) {
			delete(s.cooldowns, it)
		}
	}
	s.hasCooldowns.Store(len(s.cooldowns) > 0)
}

// inventoryState is the inventories of the player and the menu it has open.
type inventoryState struct {
	// menu is the menu the player has open, nil if none. It is atomic as
	// the slot functions of the inventories, which may run off the
	// transaction, read it.
	menu atomic.Pointer[menu.Menu]
	// menuTx is set while a batch of BeginMenu runs.
	menuTx atomic.Bool
	// menuIgnoredAt is when a request to open a menu open already was last
	// logged, and menuIgnoredCount how many were left out since.
	menuIgnoredAt    time.Time
	menuIgnoredCount int
	// menuWorld is the world the menu of the player was opened in.
	menuWorld                    *world.World
	inv, offHand, enderChest, ui *inventory.Inventory
	armour                       *inventory.Armour
	heldSlot                     *uint32
	menuDone                     func()
	// carriedMaps tracks how many slots across inv, offHand and armour hold a
	// FilledMap, avoiding a 41-slot scan every tick when none are carried.
	carriedMaps atomic.Int32
	// hasTurtleHelmet tracks whether the helmet slot currently holds a TurtleShell.
	hasTurtleHelmet atomic.Bool
	// invVersion increments on every mutation to inv so tickAttackStrength can
	// skip inventory locks and EncodeItem when the main hand is unchanged.
	invVersion atomic.Uint64
	// allowAnyOffHand lifts Bedrock's restricted off-hand item filter for
	// Java Edition sessions.
	allowAnyOffHand atomic.Bool
}

// SetAllowAnyOffHand controls whether the player's off-hand slot accepts any
// item instead of only Bedrock Edition's restricted off-hand item set.
func (p *Player) SetAllowAnyOffHand(allow bool) {
	p.allowAnyOffHand.Store(allow)
}

func isFilledMapStack(s item.Stack) bool {
	if s.Empty() {
		return false
	}
	_, ok := s.Item().(item.FilledMap)
	return ok
}

func (pd *playerData) trackMapSlot(before, after item.Stack) {
	wasMap, isMap := isFilledMapStack(before), isFilledMapStack(after)
	if wasMap == isMap {
		return
	}
	if isMap {
		pd.carriedMaps.Add(1)
	} else {
		pd.carriedMaps.Add(-1)
	}
}

func (pd *playerData) refreshTurtleHelmet() {
	helmet := pd.armour.Helmet()
	if helmet.Empty() {
		pd.hasTurtleHelmet.Store(false)
		return
	}
	_, ok := helmet.Item().(item.TurtleShell)
	pd.hasTurtleHelmet.Store(ok)
}

func (pd *playerData) initInventoryTracking() {
	var maps int32
	for _, inv := range [...]*inventory.Inventory{pd.inv, pd.offHand, pd.armour.Inventory()} {
		for slot := range inv.Size() {
			if s, err := inv.Item(slot); err == nil && isFilledMapStack(s) {
				maps++
			}
		}
	}
	pd.carriedMaps.Store(maps)
	pd.refreshTurtleHelmet()
	pd.invVersion.Add(1)
}

// MoveItemsToInventory moves items kept in 'temporary' slots, such as the
// crafting grid of slots in an enchantment table, to the player's inventory.
// If no space is left for these items, the leftover items are dropped.
func (p *Player) MoveItemsToInventory() {
	for slot := range p.ui.Size() {
		i, err := p.ui.Item(slot)
		if err != nil || i.Empty() {
			continue
		}
		if n, addErr := p.inv.AddItem(i); addErr != nil {
			// We couldn't add the item to the main inventory (probably because
			// it was full), so we drop the leftover instead. If the drop is
			// cancelled, keep whatever remains in the UI slot rather than losing it.
			leftover := i.Grow(-n)
			dropped := p.Drop(leftover)
			if remaining := leftover.Grow(-dropped); !remaining.Empty() {
				_ = p.ui.SetItem(slot, remaining)
				continue
			}
		}
		_ = p.ui.SetItem(slot, item.Stack{})
	}
}

// Inventory returns the inventory of the player. This inventory holds the items stored in the normal part of
// the inventory and the hotbar. It also includes the item in the main hand as returned by Player.HeldItems().
func (p *Player) Inventory() *inventory.Inventory {
	return p.inv
}

// Armour returns the armour inventory of the player. This inventory yields 4 slots, for the helmet,
// chestplate, leggings and boots respectively.
func (p *Player) Armour() *inventory.Armour {
	return p.armour
}

// HeldItems returns the items currently held in the hands of the player. The first item stack returned is the
// one held in the main hand, the second is held in the off-hand.
// If no item was held in a hand, the stack returned has a count of 0. Stack.Empty() may be used to check if
// the hand held anything.
func (p *Player) HeldItems() (mainHand, offHand item.Stack) {
	offHand, _ = p.offHand.Item(0)
	heldSlot := int(atomic.LoadUint32(p.heldSlot))
	mainHand, _ = p.inv.Item(heldSlot)
	return mainHand, offHand
}

// SetHeldItems sets items to the main hand and the off-hand of the player. The Stacks passed may be empty
// (Stack.Empty()) to clear the held item.
func (p *Player) SetHeldItems(mainHand, offHand item.Stack) {
	heldSlot := int(atomic.LoadUint32(p.heldSlot))
	_ = p.inv.SetItem(heldSlot, mainHand)
	_ = p.offHand.SetItem(0, offHand)
}

// SetHeldSlot updates the held slot of the player to the slot provided. The
// slot must be between 0 and 8.
func (p *Player) SetHeldSlot(to int) error {
	// The slot that the player might have selected must be within the hotbar:
	// The held item cannot be in a different place in the inventory.
	if to < 0 || to > 8 {
		return fmt.Errorf("held slot exceeds hotbar range 0-8: slot is %v", to)
	}
	from := int(atomic.LoadUint32(p.heldSlot))
	if from == to {
		// Old slot was the same as new slot, so don't do anything.
		return nil
	}

	if !p.dispatchHeldSlotChangeEvent(from, to) {
		// The slot change was cancelled, resend held slot.
		p.client().SendHeldSlot(from, p, true)
		return nil
	}
	atomic.StoreUint32(p.heldSlot, uint32(to))
	p.cancelItemUse()
	p.itemUseRecentlyCompleted = false

	p.broadcastHeldItems()
	p.client().SendHeldSlot(to, p, false)
	return nil
}

// EnderChestInventory returns the player's ender chest inventory. Its accessed by the player when opening
// ender chests anywhere.
func (p *Player) EnderChestInventory() *inventory.Inventory {
	return p.enderChest
}

// HasCooldown returns true if the item passed has an active cooldown, meaning it currently cannot be used again. If the
// world.Item passed is nil, HasCooldown always returns false.
func (p *Player) HasCooldown(item world.Item) bool {
	if item == nil {
		return false
	}
	name, _ := item.EncodeItem()
	return p.cooldownActive(name, time.Now())
}

// SetCooldown sets a cooldown for an item. If the world.Item passed is nil, nothing happens.
func (p *Player) SetCooldown(item world.Item, cooldown time.Duration) {
	if item == nil {
		return
	}
	name, _ := item.EncodeItem()
	p.cooldownSet(name, cooldown)
	p.client().ViewItemCooldown(item, cooldown)
}

// resyncInventory corrects a client-side release prediction that did not consume an item.
func (p *Player) resyncInventory() {
	p.client().ResyncInventory()
}

// Collect makes the player collect the item stack passed, adding it to the inventory. The amount of items that could
// be added is returned.
func (p *Player) Collect(s item.Stack) (int, bool) {
	if p.Dead() || !p.GameMode().AllowsInteraction() {
		return 0, false
	}
	if !p.dispatchItemPickupEvent(&s) {
		return 0, false
	}
	var added int
	if _, offHand := p.HeldItems(); !offHand.Empty() && offHand.Comparable(s) {
		added, _ = p.offHand.AddItem(s)
	}
	if s.Count() != added {
		n, _ := p.Inventory().AddItem(s.Grow(-added))
		added += n
	}
	return added, true
}

// Drop makes the player drop the item.Stack passed as an entity.Item, so that it may be picked up from the
// ground.
// The dropped item entity has a pickup delay of 2 seconds.
// The number of items that was dropped in the end is returned. It is generally the count of the stack passed
// or 0 if dropping the item.Stack was cancelled.
func (p *Player) Drop(s item.Stack) int {
	if !p.dispatchDropEvent(s) {
		return 0
	}
	opts := world.EntitySpawnOpts{Position: p.Position().Add(mgl64.Vec3{0, 1.4}), Velocity: p.Rotation().Vec3().Mul(0.4)}
	p.tx.AddEntity(entity.NewItemPickupDelay(opts, s, time.Second*2))
	return s.Count()
}

// DropItemAt spawns an item stack at an explicit position and velocity without treating it as a player drop.
func (p *Player) DropItemAt(pos mgl64.Vec3, stack item.Stack, velocity mgl64.Vec3) {
	p.tx.AddEntity(entity.NewItem(world.EntitySpawnOpts{Position: pos, Velocity: velocity}, stack))
}

// OpenBlockContainer opens the menu of the block at the position passed: its
// container, such as that of a chest, or its screen, such as that of a
// crafting table, which the client of the player is shown. A menu the player
// had open closes first, unless it is open for that position already.
// OpenBlockContainer does nothing if the player has no client.
func (p *Player) OpenBlockContainer(pos cube.Pos, tx *world.Tx) {
	switch tx.Block(pos).(type) {
	case block.Chest, block.TrappedChest, block.CopperChest, block.EnderChest, block.Barrel, block.ShulkerBox:
		// The blocks of these containers anger the piglins that see a
		// player open them, as PiglinAi.angerNearbyPiglins.
		entity.AngerNearbyPiglins(tx, p, true)
	}
	if !p.hasClient() {
		return
	}
	if m := p.Menu(); m != nil && m.Pos() == pos && p.menuWorld == tx.World() {
		p.logMenuIgnored("block", pos)
		return
	}
	p.closeMenu(tx, false)
	m := menu.OpenBlock(tx, pos, p.c, p.enderChest)
	if m.Kind() != menu.Lectern {
		// The client sends no close for a lectern: the player keeps no
		// menu open for it.
		p.menu.Store(m)
		p.menuWorld = tx.World()
	}
	p.c.OpenMenu(m, tx)
}

// OpenEntityContainer opens inv, the inventory of the entity e, such as a
// chest minecart, as a container of the kind passed. A menu the player had
// open closes first, unless it is open for e already. It does nothing if
// the player has no client.
func (p *Player) OpenEntityContainer(e world.Entity, inv *inventory.Inventory, kind entity.ContainerKind, tx *world.Tx) {
	if _, mount := e.(*entity.Mount); !mount {
		// ContainerEntity.interactWithContainerVehicle angers piglins.
		entity.AngerNearbyPiglins(tx, p, true)
	}
	if !p.hasClient() {
		return
	}
	if m := p.Menu(); m != nil && m.Entity() == e.H() && p.menuWorld == tx.World() {
		p.logMenuIgnored("entity", e.Position())
		return
	}
	p.closeMenu(tx, false)
	m := menu.OpenEntity(e, inv, kind, p.c)
	p.menu.Store(m)
	p.menuWorld = tx.World()
	p.c.OpenMenu(m, tx)
}

// OpenVirtualContainer opens inv as a virtual container GUI (chest, double
// chest, or hopper) with a custom title for this player without modifying any
// blocks in the world. Real blocks at the temporary virtual positions are
// restored to the client when the menu closes.
func (p *Player) OpenVirtualContainer(inv *inventory.Inventory, kind menu.VirtualKind, title string, onClose func(tx *world.Tx), tx *world.Tx) {
	if !p.hasClient() || inv == nil || tx == nil || tx.Closed() {
		return
	}
	p.closeMenu(tx, false)
	positions := virtualMenuPositions(p.Position(), tx.Range(), kind)
	m := menu.OpenVirtual(positions, inv, kind, title, p.c, onClose)
	p.menu.Store(m)
	p.menuWorld = tx.World()
	p.c.OpenMenu(m, tx)
}

func virtualMenuPositions(playerPos mgl64.Vec3, r cube.Range, kind menu.VirtualKind) []cube.Pos {
	base := cube.PosFromVec3(playerPos)
	y := base[1] + 3
	if y > r.Max() {
		y = base[1] - 3
	}
	if y < r.Min() {
		y = r.Min()
	}
	if y > r.Max() {
		y = r.Max()
	}
	p0 := cube.Pos{base[0], y, base[2]}
	if kind == menu.VirtualDoubleChest {
		return []cube.Pos{p0, p0.Add(cube.Pos{1, 0, 0})}
	}
	return []cube.Pos{p0}
}

// OpenMerchant opens the trades of merchant, the entity e, and shows the
// client of the player its offers. A menu the player had open closes first,
// unless it is open for e already. It does nothing if the player has no
// client, if the offers cannot be had, or if the merchant does not agree to
// trade.
func (p *Player) OpenMerchant(e world.Entity, merchant entity.Merchant, tx *world.Tx) {
	if !p.hasClient() {
		return
	}
	if m := p.Menu(); m != nil && m.Entity() == e.H() && p.menuWorld == tx.World() {
		p.logMenuIgnored("merchant", e.Position())
		return
	}
	offers, err := merchant.MerchantOffersFor(p)
	if err != nil {
		p.log.Error("failed to load merchant offers", "err", err)
		p.Message("Merchant offers are temporarily unavailable.")
		return
	}
	if len(offers) == 0 {
		return
	}
	p.closeMenu(tx, false)
	m, ok := menu.OpenMerchant(e, merchant, p.H())
	if !ok {
		return
	}
	p.menu.Store(m)
	p.menuWorld = tx.World()
	p.c.OpenMenu(m, tx)
	p.c.ViewTrades(m, merchant, offers)
}

// Menu returns the menu the player has open, nil if none. It may be called
// from any goroutine.
func (p *Player) Menu() *menu.Menu {
	return p.menu.Load()
}

// A Player is the owner of the batches of its menus.
var _ menu.Owner = (*Player)(nil)

// BeginMenu starts a batch of operations on the inventories of the player and
// its open menu, whose slots n names as the caller's protocol does. The
// batch runs within the transaction of the player and ends with its Commit
// or Rollback.
func (p *Player) BeginMenu(n menu.Namer) *menu.Tx {
	p.menuTx.Store(true)
	if p.menuDone == nil {
		d := p.playerData
		p.menuDone = func() { d.menuTx.Store(false) }
	}
	return menu.Begin(menu.Opts{
		Tx:     p.tx,
		Owner:  p,
		Inv:    menu.Inventories{Main: p.inv, OffHand: p.offHand, EnderChest: p.enderChest, UI: p.ui, Armour: p.armour},
		Menu:   p.Menu(),
		Viewer: p.client(),
		Name:   n,
		Log:    p.log,
		Done:   p.menuDone,
		Refuse: p.menuRefusal(),
	})
}

// CloseMenu closes the menu the player has open, if any: as its client
// closed it, or, when clientRequested is false, as the server closes it,
// which the client is shown.
func (p *Player) CloseMenu(clientRequested bool) {
	p.closeMenu(p.tx, clientRequested)
}

// CloseMenuInTx closes the menu the player has open using tx, if any.
func (p *Player) CloseMenuInTx(tx *world.Tx, clientRequested bool) {
	p.closeMenu(tx, clientRequested)
}

// closeMenu closes the menu the player has open in tx, if any: the client
// is shown the close first, and the menu then releases what it held, such
// as the viewer of a chest or the trade of a villager.
func (p *Player) closeMenu(tx *world.Tx, clientRequested bool) {
	menuWorld := p.menuWorld
	p.menuWorld = nil
	m := p.menu.Swap(nil)
	if m == nil {
		return
	}
	p.client().CloseMenu(m, clientRequested)
	if tx == nil || tx.Closed() || (menuWorld != nil && tx.World() != menuWorld) {
		return
	}
	if m.Kind() == menu.Virtual {
		for _, pos := range m.VirtualPositions() {
			b, loaded := tx.BlockLoaded(pos)
			if !loaded {
				continue
			}
			p.client().ViewBlockUpdate(pos, b, 0)
			if liq, ok := tx.Liquid(pos); ok {
				p.client().ViewBlockUpdate(pos, liq, 1)
			}
		}
	}
	m.Close(tx, p.H())
}

// expireCooldowns removes the cooldowns of items that have run out.
func (p *Player) expireCooldowns() {
	if !p.hasCooldowns.Load() {
		return
	}
	p.cooldownExpire(time.Now())
}

// damageItem damages the item stack passed with the damage passed and returns the new stack. If the item
// broke, a breaking sound is played.
// If the player is not survival, the original stack is returned.
func (p *Player) damageItem(s item.Stack, d int) item.Stack {
	if p.GameMode().CreativeInventory() || d == 0 || s.MaxDurability() == -1 {
		return s
	}
	ctx := NewEventContext(p.tx, p)
	if p.Handler().HandleItemDamage(ctx, s, &d); ctx.Cancelled() || d <= 0 {
		return s
	}
	if e, ok := s.Enchantment(enchantment.Unbreaking); ok {
		d = enchantment.Unbreaking.Reduce(s.Item(), e.Level(), d)
	}
	if s = s.Damage(d); s.Empty() {
		p.tx.PlaySound(p.Position(), sound.ItemBreak{})
	}
	return s
}

// subtractItem subtracts d from the count of the item stack passed and returns it, if the player is in
// survival or adventure mode.
func (p *Player) subtractItem(s item.Stack, d int) item.Stack {
	if !p.GameMode().CreativeInventory() && d != 0 {
		return s.Grow(-d)
	}
	return s
}

// addNewItem adds the new item of the context passed to the inventory.
func (p *Player) addNewItem(ctx *item.UseContext) {
	if (ctx.NewItemSurvivalOnly && p.GameMode().CreativeInventory()) || ctx.NewItem.Empty() {
		return
	}
	held, left := p.HeldItems()
	if held.Empty() {
		p.SetHeldItems(ctx.NewItem, left)
		return
	}
	n, err := p.Inventory().AddItem(ctx.NewItem)
	if err != nil {
		// Not all items could be added to the inventory, so drop the rest.
		p.Drop(ctx.NewItem.Grow(-n))
	}
	if p.Dead() {
		p.dropItems()
	}
}

// broadcastItems broadcasts the items held to viewers.
func (p *Player) broadcastItems(int, item.Stack, item.Stack) {
	world.BroadcastEntityItems(p.tx, p)
}

// broadcastArmour broadcasts the armour equipped to viewers.
func (p *Player) broadcastArmour(_ int, before, after item.Stack) {
	if before.Comparable(after) && before.Empty() == after.Empty() {
		// Only send armour if the type of the armour changed.
		return
	}
	if p.tx != nil && p.GameMode() != world.GameModeSpectator {
		event := world.GameEventEquip
		if after.Empty() {
			event = world.GameEventUnequip
		}
		p.emitGameEvent(event, p.Position(), nil)
	}
	world.BroadcastEntityArmour(p.tx, p)
}
