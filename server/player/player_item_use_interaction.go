package player

import (
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"math"
)

// UseItemOnBlock uses the item held in the main hand of the player on a block at the position passed. The
// player is assumed to have clicked the face passed with the relative click position clickPos.
// If the item could not be used successfully, for example when the position is out of range, the method
// returns immediately.
// UseItemOnBlock does nothing if the block at the cube.Pos passed is of the type block.Air.
func (p *Player) UseItemOnBlock(pos cube.Pos, face cube.Face, clickPos mgl64.Vec3) {
	if face < 0 || face > cube.FaceEast || !finiteVec3(clickPos) ||
		math.Abs(clickPos[0]) > 16 || math.Abs(clickPos[1]) > 16 || math.Abs(clickPos[2]) > 16 {
		return
	}
	if !p.canReachBlock(pos) || p.refuseUseOnBlock(pos, face, clickPos) {
		p.resendNearbyBlocks(pos, face)
		return
	}
	for axis := range 3 {
		clickPos[axis] = max(-1, min(2, clickPos[axis]))
	}
	b, loaded := p.tx.BlockLoaded(pos)
	if !loaded {
		return
	}
	if _, ok := b.(block.Air); ok {
		// The client used its item on a block that does not exist server-side. Stop trying
		// to use the item immediately.
		p.resendNearbyBlocks(pos, face)
		return
	}
	if !p.dispatchItemUseOnBlockEvent(pos, face, clickPos) {
		p.resendNearbyBlocks(pos, face)
		return
	}
	i, left := p.HeldItems()
	b, loaded = p.tx.BlockLoaded(pos)
	if !loaded {
		return
	}
	if p.refuseLockedBlockUse(b, i) {
		p.resendNearbyBlocks(pos, face)
		return
	}
	if p.activateBlock(pos, face, clickPos, b, i, left) || i.Empty() {
		return
	}
	switch ib := i.Item().(type) {
	case item.UsableOnBlock:
		p.useOnBlock(pos, face, clickPos, i, left, ib)
	case world.Block:
		p.placeHeldBlock(pos, face, b, i, left, ib)
	}
}

// activateBlock activates the block b at pos that the player clicked with the item i of its main hand, as
// Block.useItemOn does, and returns true if it was activated. left is the item of the off hand. A sneaking
// player holding an item does not activate the block, unless it depends on the hit.
func (p *Player) activateBlock(pos cube.Pos, face cube.Face, clickPos mgl64.Vec3, b world.Block, i, left item.Stack) bool {
	// Hit-dependent blocks are given the exact packet click position before ordinary
	// activation or item use, so they can choose a precise slot.
	hitAct, hitDependent := b.(block.HitActivatable)
	if !hitDependent && p.Sneaking() && !i.Empty() {
		return false
	}
	useCtx := p.useContext()
	activated := false
	p.tx.WithBlockInteraction(func() {
		if hitDependent {
			activated = hitAct.ActivateAt(pos, face, clickPos, p.tx, p, useCtx)
		} else if act, ok := b.(block.Activatable); ok {
			activated = act.Activate(pos, face, p.tx, p, useCtx)
		}
	})
	if activated {
		p.SwingArm()
		if useCtx.HeldItemSet {
			return true
		}
		if useCtx.ReplaceHeldItem && !useCtx.NewItem.Empty() {
			p.SetHeldItems(useCtx.NewItem, left)
			return true
		}
		p.SetHeldItems(p.subtractItem(p.damageItem(i, useCtx.Damage), useCtx.CountSub), left)
		p.addNewItem(useCtx)
		return true
	}
	if bell, ok := b.(block.Bell); ok {
		p.client().ViewBlockAction(pos, block.BellUseRejectedAction{Bell: bell})
	}
	return false
}

// useOnBlock uses an item i that does something when used on a block, such as a hoe, on the block at pos.
func (p *Player) useOnBlock(pos cube.Pos, face cube.Face, clickPos mgl64.Vec3, i, left item.Stack, ib item.UsableOnBlock) {
	useCtx := p.useContext()
	if !ib.UseOnBlock(pos, face, clickPos, p.tx, p, useCtx) {
		return
	}
	if _, ok := i.Item().(item.BoneMeal); ok {
		p.emitGameEvent(world.GameEventItemInteractFinish, p.Position(), nil)
	}
	p.SwingArm()
	if useCtx.Damage != 0 || useCtx.CountSub != 0 {
		p.SetHeldItems(p.subtractItem(p.damageItem(i, useCtx.Damage), useCtx.CountSub), left)
	}
	p.addNewItem(useCtx)
}

// placeHeldBlock places the block ib, which is the item i, against the block b at pos, in the replaceable
// block there or the one at its face.
func (p *Player) placeHeldBlock(pos cube.Pos, face cube.Face, b world.Block, i, left item.Stack, ib world.Block) {
	replacedPos := pos
	if replaceable, ok := b.(block.Replaceable); !ok || !replaceable.ReplaceableBy(ib) {
		// The block clicked was either not replaceable, or not replaceable using the block passed.
		replacedPos = pos.Side(face)
	}
	targetBlock, loaded := p.tx.BlockLoaded(replacedPos)
	if !loaded {
		return
	}
	if replaceable, ok := targetBlock.(block.Replaceable); !ok || !replaceable.ReplaceableBy(ib) || replacedPos.OutOfBounds(p.tx.Range()) {
		return
	}
	if p.refusePlaceRate(replacedPos) {
		p.resendNearbyBlocks(replacedPos, cube.Faces()...)
		return
	}
	if !p.placeBlock(replacedPos, ib, false) {
		return
	}
	if placedBlock, ok := p.tx.BlockLoaded(replacedPos); ok {
		p.emitGameEvent(world.GameEventBlockPlace, replacedPos.Vec3Centre(), placedBlock)
	}
	if p.GameMode().CreativeInventory() {
		return
	}
	p.SetHeldItems(p.subtractItem(i, 1), left)
}

// UseItemOnEntity uses the item held in the main hand of the player on the entity passed, provided it is
// within range of the player.
// If the item held in the main hand of the player does nothing when used on an entity, nothing will happen.
func (p *Player) UseItemOnEntity(e world.Entity) bool {
	ac, end := p.beginAction()
	defer end()
	if !p.canReachEntity(ac, e, nil) || p.roleRefusesEntity(e) {
		return false
	}
	if !p.dispatchItemUseOnEntityEvent(e) {
		return false
	}
	i, left := p.HeldItems()
	if p.refuseLockedEntityUse(e, i, left) {
		return false
	}
	useCtx := p.useContext()

	if usable, ok := i.Item().(item.UsableOnEntity); ok {
		if usable.UseOnEntity(e, p.tx, p, useCtx) {
			if useCtx.ReplaceHeldItem && !useCtx.NewItem.Empty() && i.Count() == 1 {
				p.SetHeldItems(useCtx.NewItem, left)
				p.emitGameEvent(world.GameEventEntityInteract, e.Position(), nil)
				return true
			}
			p.SetHeldItems(p.subtractItem(p.damageItem(i, useCtx.Damage), useCtx.CountSub), left)
			p.addNewItem(useCtx)
			p.emitGameEvent(world.GameEventEntityInteract, e.Position(), nil)
			return true
		}
	}

	used := false
	if acceptor, ok := e.(entity.ItemAcceptor); ok {
		if acceptor.AcceptItem(p, p.tx, useCtx) {
			used = true
		}
	}
	if !used {
		if interactable, ok := e.(entity.Interactable); ok {
			if interactable.Interact(p.tx, p, useCtx) {
				used = true
			}
		}
	}
	if !used {
		return true
	}
	p.emitGameEvent(world.GameEventEntityInteract, e.Position(), nil)
	p.SwingArm()
	newMain, newOff := p.subtractItem(p.damageItem(i, useCtx.Damage), useCtx.CountSub), left
	if i.Empty() && !left.Empty() && useCtx.CountSub > 0 && e.H().Type().EncodeEntity() == "minecraft:allay" {
		newMain, newOff = i, p.subtractItem(left, useCtx.CountSub)
	}
	p.SetHeldItems(newMain, newOff)
	p.addNewItem(useCtx)
	return true
}

func (p *Player) refuseLockedBlockUse(b world.Block, held item.Stack) bool {
	if shelf, ok := b.(block.Shelf); ok && shelf.Powered {
		for slot := range 9 {
			if st, err := p.inv.Item(slot); err == nil && st.Locked() {
				return true
			}
		}
	}
	if !held.Locked() {
		return false
	}
	switch b.(type) {
	case block.Shelf, block.ItemFrame, block.DecoratedPot, block.Jukebox, block.Lectern, block.ChiseledBookshelf:
		return true
	}
	return false
}

func (p *Player) refuseLockedEntityUse(e world.Entity, main, off item.Stack) bool {
	switch e.H().Type().EncodeEntity() {
	case "minecraft:allay":
		return main.Locked() || (main.Empty() && off.Locked())
	case "minecraft:piglin":
		return main.Locked()
	}
	if _, isMount := e.(*entity.Mount); isMount && main.Locked() {
		return true
	}
	return false
}
