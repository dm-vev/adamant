package player

import (
	"sync/atomic"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// UsingOffHand reports whether the player is currently using the item in their off-hand.
func (p *Player) UsingOffHand() bool {
	return p.usingItem && p.usingOffHand
}

// UseOffHandItem uses the item currently held in the player's off-hand in the air.
func (p *Player) UseOffHandItem() {
	if p.Dead() || !p.GameMode().AllowsInteraction() {
		return
	}
	mainHand, left := p.HeldItems()
	if left.Empty() || p.HasCooldown(left.Item()) {
		return
	}
	if p.usingItem {
		if p.usingOffHand && p.usingStack.Equal(left) {
			return
		}
		// Never interrupt an active main-hand item use with a trailing off-hand packet.
		if !p.usingOffHand {
			return
		}
		p.cancelItemUse()
	}
	it := left.Item()
	if cd, ok := it.(item.Cooldown); ok {
		if _, consumable := it.(item.Consumable); !consumable {
			p.SetCooldown(it, cd.Cooldown())
		}
	}
	if _, ok := it.(item.Releasable); ok {
		if p.canReleaseStack(left) {
			p.startOffHandItemUse(left)
			return
		}
	}
	switch usable := it.(type) {
	case item.Chargeable:
		p.useOffHandChargeable(left, usable)
	case item.KineticWeapon:
		p.startOffHandItemUse(left)
	case item.Usable:
		p.useOffHandUsable(mainHand, left, usable)
	case item.Consumable:
		if p.canConsume(usable) {
			p.startOffHandItemUse(left)
		}
	}
}

func (p *Player) startOffHandItemUse(stack item.Stack) {
	p.useBegin(stack, atomic.LoadUint32(p.heldSlot))
	p.usingOffHand = true
	p.emitGameEvent(world.GameEventItemInteractStart, p.Position(), nil)
	p.updateState()
}

func (p *Player) useOffHandChargeable(left item.Stack, usable item.Chargeable) {
	useCtx := p.useContext()
	releaser := p.releaser(true)
	if usable.ReleaseCharge(releaser, p.tx, useCtx) {
		p.handleUseContextForHand(useCtx, true)
		p.updateState()
		return
	}
	if usable.CanCharge(releaser, p.tx, useCtx) {
		p.startOffHandItemUse(left)
	}
	p.handleUseContextForHand(useCtx, true)
}

func (p *Player) useOffHandUsable(mainHand, left item.Stack, usable item.Usable) {
	it := left.Item()
	if _, cooldown := it.(item.Cooldown); !cooldown && p.refuseFastUse(it) {
		p.resyncInventory()
		return
	}
	useCtx := p.useContext()
	if !usable.Use(p.tx, p, useCtx) {
		if consumable, ok := it.(item.Consumable); ok && p.canConsume(consumable) {
			p.startOffHandItemUse(left)
		}
		return
	}
	p.SetHeldItems(mainHand, p.subtractItem(p.damageItem(left, useCtx.Damage), useCtx.CountSub))
	p.addNewItem(useCtx)
}

// UseOffHandItemOnBlock uses the item held in the player's off-hand on a block
// (placing torches/blocks or activating off-hand UsableOnBlock items like buckets,
// flint & steel, hoes, or bone meal).
func (p *Player) UseOffHandItemOnBlock(pos cube.Pos, face cube.Face, clickPos mgl64.Vec3) {
	if p.Dead() || !p.GameMode().AllowsInteraction() || p.usingItem {
		return
	}
	if !p.canReachBlock(pos) || p.refuseUseOnBlock(pos, face, clickPos) {
		p.resendNearbyBlocks(pos, face)
		return
	}
	if _, ok := p.tx.Block(pos).(block.Air); ok {
		p.resendNearbyBlocks(pos, face)
		return
	}
	mainHand, left := p.HeldItems()
	if left.Empty() {
		return
	}
	b := p.tx.Block(pos)
	if p.refuseLockedBlockUse(b, left) {
		p.resendNearbyBlocks(pos, face)
		return
	}
	switch ib := left.Item().(type) {
	case item.UsableOnBlock:
		useCtx := p.useContext()
		if !ib.UseOnBlock(pos, face, clickPos, p.tx, p, useCtx) {
			return
		}
		if _, ok := left.Item().(item.BoneMeal); ok {
			p.emitGameEvent(world.GameEventItemInteractFinish, p.Position(), nil)
		}
		if useCtx.Damage != 0 || useCtx.CountSub != 0 {
			p.SetHeldItems(mainHand, p.subtractItem(p.damageItem(left, useCtx.Damage), useCtx.CountSub))
		}
		p.addNewItem(useCtx)
	case world.Block:
		p.placeOffHandBlock(pos, face, b, mainHand, left, ib)
	}
}

func (p *Player) placeOffHandBlock(pos cube.Pos, face cube.Face, b world.Block, mainHand, left item.Stack, ib world.Block) {
	replacedPos := pos
	if replaceable, ok := b.(block.Replaceable); !ok || !replaceable.ReplaceableBy(ib) {
		replacedPos = pos.Side(face)
	}
	if replaceable, ok := p.tx.Block(replacedPos).(block.Replaceable); !ok || !replaceable.ReplaceableBy(ib) || replacedPos.OutOfBounds(p.tx.Range()) {
		return
	}
	if p.refusePlaceRate(replacedPos) {
		p.resendNearbyBlocks(replacedPos, cube.Faces()...)
		return
	}
	if !p.placeBlock(replacedPos, ib, false) {
		return
	}
	p.emitGameEvent(world.GameEventBlockPlace, replacedPos.Vec3Centre(), p.tx.Block(replacedPos))
	if p.GameMode().CreativeInventory() {
		return
	}
	p.SetHeldItems(mainHand, p.subtractItem(left, 1))
}

// UseOffHandItemOnEntity uses the item held in the player's off-hand on e.
func (p *Player) UseOffHandItemOnEntity(e world.Entity) bool {
	ac, end := p.beginAction()
	defer end()
	if !p.canReachEntity(ac, e, nil) || p.roleRefusesEntity(e) {
		return false
	}
	mainHand, left := p.HeldItems()
	if left.Empty() || p.refuseLockedEntityUse(e, mainHand, left) {
		return false
	}
	useCtx := p.useContext()
	if usable, ok := left.Item().(item.UsableOnEntity); ok {
		if usable.UseOnEntity(e, p.tx, p, useCtx) {
			if useCtx.ReplaceHeldItem && !useCtx.NewItem.Empty() && left.Count() == 1 {
				p.SetHeldItems(mainHand, useCtx.NewItem)
				p.emitGameEvent(world.GameEventEntityInteract, e.Position(), nil)
				return true
			}
			p.SetHeldItems(mainHand, p.subtractItem(p.damageItem(left, useCtx.Damage), useCtx.CountSub))
			p.addNewItem(useCtx)
			p.emitGameEvent(world.GameEventEntityInteract, e.Position(), nil)
			return true
		}
	}
	if acceptor, ok := e.(entity.ItemAcceptor); ok && acceptor.AcceptItem(p, p.tx, useCtx) {
		p.emitGameEvent(world.GameEventEntityInteract, e.Position(), nil)
		p.SetHeldItems(mainHand, p.subtractItem(p.damageItem(left, useCtx.Damage), useCtx.CountSub))
		p.addNewItem(useCtx)
		return true
	}
	return false
}

func (p *Player) canReleaseStack(stack item.Stack) bool {
	releasable, ok := stack.Item().(item.Releasable)
	if !ok {
		return false
	}
	if p.GameMode().CreativeInventory() {
		return true
	}
	_, left := p.HeldItems()
	for _, req := range releasable.Requirements() {
		reqName, _ := req.Item().EncodeItem()
		if !left.Empty() {
			leftName, _ := left.Item().EncodeItem()
			if leftName == reqName {
				continue
			}
		}
		_, found := p.Inventory().FirstFunc(func(st item.Stack) bool {
			name, _ := st.Item().EncodeItem()
			return name == reqName
		})
		if !found {
			return false
		}
	}
	return true
}

func (p *Player) handleUseContextForHand(ctx *item.UseContext, offHand bool) {
	if ctx.Damage != 0 || ctx.CountSub != 0 {
		mainHand, left := p.HeldItems()
		if offHand {
			p.SetHeldItems(mainHand, p.subtractItem(p.damageItem(left, ctx.Damage), ctx.CountSub))
		} else {
			p.SetHeldItems(p.subtractItem(p.damageItem(mainHand, ctx.Damage), ctx.CountSub), left)
		}
	}
	p.addNewItem(ctx)
	for _, it := range ctx.ConsumedItems {
		_, off := p.HeldItems()
		if off.Comparable(it) {
			if err := p.offHand.RemoveItem(it); err == nil {
				continue
			}
			it = it.Grow(-off.Count())
		}
		_ = p.Inventory().RemoveItem(it)
	}
}
