package player

import (
	"fmt"
	"sync/atomic"
	"time"

	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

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
	hotbarSize                   int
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
	_, ok := pd.armour.Helmet().Item().(item.TurtleShell)
	pd.hasTurtleHelmet.Store(ok)
}

func (pd *playerData) initInventoryTracking() {
	// Inventory sizes are fixed. A custom inventory may have fewer than
	// nine slots, so validate the initial selection as well as later changes.
	pd.hotbarSize = min(9, pd.inv.Size())
	if int(atomic.LoadUint32(pd.heldSlot)) >= pd.hotbarSize {
		atomic.StoreUint32(pd.heldSlot, 0)
	}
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

func (p *Player) heldItem(offHand bool) item.Stack {
	if offHand {
		s, _ := p.offHand.Item(0)
		return s
	}
	s, _ := p.inv.Item(int(atomic.LoadUint32(p.heldSlot)))
	return s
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
	if to >= p.hotbarSize {
		return fmt.Errorf("held slot %d is outside the inventory", to)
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

// resyncInventory corrects a client-side release prediction that did not consume an item.
func (p *Player) resyncInventory() {
	p.client().ResyncInventory()
}

// Collect makes the player collect the item stack passed, adding it to the inventory. The amount of items that could
// be added is returned.
func (p *Player) Collect(s item.Stack) (int, bool) {
	if p.Dead() || !p.GameMode().AllowsInteraction() || s.Empty() {
		return 0, false
	}
	if !p.dispatchItemPickupEvent(&s) || s.Empty() {
		return 0, false
	}
	var added int
	if offHand := p.heldItem(true); !offHand.Empty() && offHand.Comparable(s) {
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
	if s.Empty() || !p.dispatchDropEvent(s) {
		return 0
	}
	opts := world.EntitySpawnOpts{Position: p.Position().Add(mgl64.Vec3{0, 1.4}), Velocity: p.Rotation().Vec3().Mul(0.4)}
	p.tx.AddEntity(entity.NewItemPickupDelay(opts, s, time.Second*2))
	// Item entities clamp their stack to one maximum stack.
	return min(s.Count(), s.MaxCount())
}

// DropItemAt spawns an item stack at an explicit position and velocity without treating it as a player drop.
func (p *Player) DropItemAt(pos mgl64.Vec3, stack item.Stack, velocity mgl64.Vec3) {
	if stack.Empty() {
		return
	}
	p.tx.AddEntity(entity.NewItem(world.EntitySpawnOpts{Position: pos, Velocity: velocity}, stack))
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
