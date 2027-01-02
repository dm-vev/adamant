package player

import (
	"fmt"
	"sync/atomic"
	"time"

	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/event"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

// UseItem uses the item currently held in the player's main hand in the air. Generally, nothing happens,
// unless the held item implements the item.Usable interface, in which case it will be activated.
// This generally happens for items such as throwable items like snowballs.
func (p *Player) UseItem() {
	if p.Dead() || !p.GameMode().AllowsInteraction() {
		return
	}
	i := p.heldItem(false)
	it := i.Item()
	allowed := !p.HasCooldown(it)
	if allowed {
		var observed bool
		allowed, observed = p.dispatchItemUseEvent(i)
		if observed {
			// The handler or a listener may have switched slots, replaced the
			// stack or started a cooldown, even if it cancelled the event.
			i = p.heldItem(false)
			it = i.Item()
			allowed = allowed && !p.Dead() && p.GameMode().AllowsInteraction() && !p.HasCooldown(it)
		}
	}
	if p.usingItem {
		active := i
		if p.usingOffHand {
			active = p.heldItem(true)
		}
		if p.itemUseMatches(active) {
			// Repeated packets leave completion to Tick.
			return
		}
		p.cancelItemUse()
	}
	if !allowed || p.recentlyCompletedItemUse(i) {
		return
	}

	if cd, ok := it.(item.Cooldown); ok {
		if _, consumable := it.(item.Consumable); !consumable {
			p.SetCooldown(it, cd.Cooldown())
		}
	}

	mainHandActed := false
	if _, ok := it.(item.Releasable); ok {
		if p.canReleaseStack(i) {
			p.startItemUse(i)
			mainHandActed = true
		}
	}
	switch usable := it.(type) {
	case item.Chargeable:
		if p.useChargeable(i, usable) {
			mainHandActed = true
		}
	case item.KineticWeapon:
		p.useKineticWeapon(i, it)
		mainHandActed = true
	case item.Usable:
		if p.useUsable(i, p.heldItem(true), usable) {
			mainHandActed = true
		}
	case item.Consumable:
		if p.canConsume(usable) {
			p.startItemUse(i)
			mainHandActed = true
		}
	}
	if !p.usingItem && !mainHandActed {
		left := p.heldItem(true)
		if shield, ok := left.Item().(item.Shield); ok && !p.HasCooldown(shield) {
			p.startOffHandItemUse(left)
		}
	}
}

// useChargeable uses a chargeable item i in the air, such as a crossbow: it releases the charge it holds, or
// starts to charge.
func (p *Player) useChargeable(i item.Stack, usable item.Chargeable) bool {
	useCtx := p.useContext()
	if usable.ReleaseCharge(p, p.tx, useCtx) {
		p.handleUseContext(useCtx)
		p.updateState()
		return true
	}
	acted := false
	if usable.CanCharge(p, p.tx, useCtx) {
		p.startItemUse(i)
		acted = true
	}
	p.handleUseContext(useCtx)
	return acted
}

// useKineticWeapon starts the use of a kinetic weapon i, a spear, which plays the sound of its use.
func (p *Player) useKineticWeapon(i item.Stack, it world.Item) {
	p.startItemUse(i)
	if spear, ok := it.(item.Spear); ok {
		name := "item.spear.use"
		if spear.Tier == item.ToolTierWood {
			name = "item.spear_wood.use"
		}
		p.PlaySound(sound.Custom{Name: name, Volume: 1, Pitch: 1})
	}
}

// useUsable uses a usable item i in the air, such as a snowball. left is the item in the off hand. An item that
// does nothing may still be consumed, as a milk bucket is.
func (p *Player) useUsable(i, left item.Stack, usable item.Usable) bool {
	it := i.Item()
	if _, cooldown := it.(item.Cooldown); !cooldown && p.refuseFastUse(it) {
		p.resyncInventory()
		return true
	}
	useCtx := p.useContext()
	if !usable.Use(p.tx, p, useCtx) {
		// Armour swaps the held stack and returns false to suppress the arm
		// swing. The same input must not also raise an off-hand shield.
		if useCtx.HeldItemSet || !i.Equal(p.heldItem(false)) {
			return true
		}
		// An item used in no other way may still be consumed, as a milk
		// bucket that is not pouring anything.
		if consumable, ok := it.(item.Consumable); ok && p.canConsume(consumable) {
			p.startItemUse(i)
			return true
		}
		return false
	}
	if _, ok := it.(item.FishingRod); ok {
		event := world.GameEventItemInteractFinish
		if p.IsFishing() {
			event = world.GameEventItemInteractStart
		}
		p.emitGameEvent(event, p.Position(), nil)
	}
	// We only swing the player's arm if the item held actually does something. If it doesn't, there is no
	// reason to swing the arm.
	p.SwingArm()
	if !useCtx.HeldItemSet {
		p.SetHeldItems(p.subtractItem(p.damageItem(i, useCtx.Damage), useCtx.CountSub), left)
	}
	p.addNewItem(useCtx)
	return true
}

// ReleaseItem stops using the active hand. A releasable item acts on the
// time it was held, provided it is still in that hand after the handler.
func (p *Player) ReleaseItem() {
	if !p.usingItem {
		p.resyncInventory()
		return
	}
	offHand, slot := p.usingOffHand, p.usingSlot
	stack := p.heldItem(offHand)
	if !p.itemUseMatches(stack) || p.Dead() || !p.GameMode().AllowsInteraction() {
		p.cancelItemUse()
		p.resyncInventory()
		return
	}
	dur := p.useDuration()
	_, kinetic := stack.Item().(item.KineticWeapon)
	if !kinetic {
		p.cancelItemUse()
		if !p.canReleaseStack(stack) {
			p.resyncInventory()
			return
		}
	}
	if !p.hasNopHandler() {
		started := p.usingSince
		ctx := NewEventContext(p.tx, p)
		p.Handler().HandleItemRelease(ctx, stack, dur)
		// A handler that started another use owns that new action.
		if started != p.usingSince {
			return
		}
		if ctx.Cancelled() || (kinetic && !p.usingItem) || slot != atomic.LoadUint32(p.heldSlot) ||
			!stack.Equal(p.heldItem(offHand)) || p.Dead() || !p.GameMode().AllowsInteraction() {
			if kinetic {
				p.cancelItemUse()
			}
			p.resyncInventory()
			return
		}
	}
	if kinetic {
		p.completeItemUse()
		return
	}
	useCtx := p.useContext()
	stack.Item().(item.Releasable).Release(p.releaser(offHand), p.tx, useCtx, dur)
	p.handleUseContextForHand(useCtx, offHand)
	if len(useCtx.ConsumedItems) == 0 {
		// Revert the item the client predicted the release would consume.
		p.resyncInventory()
	}
}

// offHandItems presents the active stack first to items such as crossbows
// without swapping the player's inventory during a callback.
type offHandItems struct{ p *Player }

func (r offHandItems) HeldItems() (item.Stack, item.Stack) {
	main, off := r.p.HeldItems()
	return off, main
}

func (r offHandItems) SetHeldItems(active, other item.Stack) {
	r.p.SetHeldItems(other, active)
}

func (p *Player) releaser(offHand bool) item.Releaser {
	if !offHand {
		return p
	}
	// Promote the player's other actions one level below the hand accessors.
	type actions struct{ *Player }
	return struct {
		actions
		offHandItems
	}{actions{p}, offHandItems{p}}
}

func (p *Player) startItemUse(stack item.Stack) {
	p.useBegin(stack, atomic.LoadUint32(p.heldSlot))
	p.usingOffHand = false
	p.emitGameEvent(world.GameEventItemInteractStart, p.Position(), nil)
	p.updateState()
}

func (p *Player) cancelItemUse() {
	if !p.usingItem {
		return
	}
	p.useFinish()
	p.emitGameEvent(world.GameEventItemInteractFinish, p.Position(), nil)
	p.updateState()
}

func (p *Player) completeItemUse() {
	offHand := p.usingOffHand
	p.useFinish()
	p.emitGameEvent(world.GameEventItemInteractFinish, p.Position(), nil)
	// Only main-hand use packets consult the duplicate completion guard.
	if !offHand {
		p.useMarkCompleted(p.heldItem(false), atomic.LoadUint32(p.heldSlot))
	}
	p.updateState()
}

func (p *Player) itemUseMatches(stack item.Stack) bool {
	return !stack.Empty() && p.useMatches(atomic.LoadUint32(p.heldSlot), stack)
}

func (p *Player) recentlyCompletedItemUse(stack item.Stack) bool {
	return p.useRecentlyCompleted(atomic.LoadUint32(p.heldSlot), stack)
}

func (p *Player) canConsume(consumable item.Consumable) bool {
	if c, ok := consumable.(interface{ CanConsume() bool }); ok && !c.CanConsume() {
		return false
	}
	return consumable.AlwaysConsumable() || !p.GameMode().AllowsTakingDamage() || p.Food() < 20
}

func (p *Player) tryConsumeItem(consumable item.Consumable, stack item.Stack) {
	if !p.canConsume(consumable) {
		p.cancelItemUse()
		return
	}
	if p.useDuration() < consumable.ConsumeDuration() {
		return
	}
	offHand, started := p.usingOffHand, p.usingSince
	allowed := p.dispatchItemConsumeEvent(stack)
	if !p.usingItem || p.usingSince != started {
		return
	}
	if !p.itemUseMatches(p.heldItem(offHand)) || p.Dead() || !p.GameMode().AllowsInteraction() {
		p.cancelItemUse()
		return
	}
	if !allowed {
		p.completeItemUse()
		return
	}
	useCtx := p.useContext()
	useCtx.CountSub, useCtx.NewItem = 1, consumable.Consume(p.tx, p)
	p.handleUseContext(useCtx)
	if cd, ok := stack.Item().(item.Cooldown); ok {
		// The use_cooldown of a consumable starts once it is consumed.
		p.SetCooldown(stack.Item(), cd.Cooldown())
	}
	gameEvent := world.GameEventEat
	switch consumed := stack.Item().(type) {
	case item.Potion:
		gameEvent = world.GameEventDrink
	case item.HoneyBottle, item.OminousBottle:
		gameEvent = world.GameEventDrink
	case item.Bucket:
		if consumed.Content.String() == "milk" {
			gameEvent = world.GameEventDrink
		}
	}
	p.emitGameEvent(gameEvent, p.Position(), nil)
	p.tx.PlaySound(p.Position().Add(mgl64.Vec3{0, 1.5}), sound.Burp{})
	p.completeItemUse()
}

func (p *Player) tryChargeItem(chargeable item.Chargeable) {
	useCtx, dur := p.useContext(), p.useDuration()
	started := p.usingSince
	releaser := p.releaser(p.usingOffHand)
	chargeable.ContinueCharge(releaser, p.tx, useCtx, dur)
	if !p.usingItem || p.usingSince != started {
		return
	}
	completed := chargeable.Charge(releaser, p.tx, useCtx, dur)
	if !p.usingItem || p.usingSince != started {
		return
	}
	p.handleUseContext(useCtx)
	if !completed {
		return
	}
	p.client().SendChargeItemComplete()
	p.completeItemUse()
}

// handleUseContext handles the item.UseContext after the item has been used.
func (p *Player) handleUseContext(ctx *item.UseContext) {
	p.handleUseContextForHand(ctx, p.usingOffHand)
}

// useDuration returns how long the player has been using the active item.
func (p *Player) useDuration() time.Duration {
	return p.useElapsed()
}

// UsingItem checks if the Player is currently using an item. True is returned if the Player is currently eating an
// item or using it over a longer duration such as when using a bow.
func (p *Player) UsingItem() bool {
	return p.usingItem
}

func callInventorySlotHandler(ctx *inventory.Context, slot int, it item.Stack, f func(ctx *inventory.Context, slot int, it item.Stack)) error {
	if ctx.Cancelled() {
		return fmt.Errorf("action was cancelled")
	}
	f(ctx, slot, it)
	if ctx.Cancelled() {
		return fmt.Errorf("action was cancelled")
	}
	return nil
}

// useContext returns an item.UseContext initialised for a Player.
func (p *Player) useContext() *item.UseContext {
	return &item.UseContext{
		SwapHeldWithArmour: func(i int) {
			src, dst, srcInv, dstInv := int(atomic.LoadUint32(p.heldSlot)), i, p.inv, p.armour.Inventory()
			srcIt, _ := srcInv.Item(src)
			dstIt, _ := dstInv.Item(dst)
			if srcIt.LockMode() == item.LockInSlot || dstIt.LockMode() == item.LockInSlot {
				return
			}
			if !p.GameMode().CreativeInventory() {
				if _, bound := dstIt.Enchantment(enchantment.CurseOfBinding); bound {
					return
				}
			}

			ctx := event.C(inventory.Holder(p))
			_ = callInventorySlotHandler(ctx, src, srcIt, srcInv.Handler().HandleTake)
			_ = callInventorySlotHandler(ctx, src, dstIt, srcInv.Handler().HandlePlace)
			_ = callInventorySlotHandler(ctx, dst, dstIt, dstInv.Handler().HandleTake)
			if err := callInventorySlotHandler(ctx, dst, srcIt, dstInv.Handler().HandlePlace); err == nil {
				_ = srcInv.SetItem(src, dstIt)
				_ = dstInv.SetItem(dst, srcIt)
				p.tx.PlaySound(entity.EyePosition(p), sound.EquipItem{Item: srcIt.Item()})
			}
		},
		FirstFunc: func(comparable func(item.Stack) bool) (item.Stack, bool) {
			_, left := p.HeldItems()
			if !left.Empty() && comparable(left) {
				return left, true
			}
			inv := p.Inventory()
			s, ok := inv.FirstFunc(comparable)
			if !ok {
				return item.Stack{}, false
			}
			it, _ := inv.Item(s)
			return it, ok
		},
	}
}
