package player

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/block/cube/trace"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

// StartBrushUse starts continuous brushing when the player holds a brush in their active hand.
func (p *Player) StartBrushUse() bool {
	if p.Dead() || !p.GameMode().AllowsInteraction() {
		return false
	}
	mainHand, offHand := p.HeldItems()
	if _, ok := mainHand.Item().(item.Brush); ok {
		if p.usingItem && !p.usingOffHand && p.itemUseMatches(mainHand) {
			return true
		}
		p.startItemUse(mainHand)
		return true
	}
	if _, ok := offHand.Item().(item.Brush); ok {
		if p.usingItem && p.usingOffHand && p.usingStack.Equal(offHand) {
			return true
		}
		p.startOffHandItemUse(offHand)
		return true
	}
	return false
}

// BrushTarget returns the block position and face currently targeted by the player's gaze within block reach.
func (p *Player) BrushTarget(tx *world.Tx) (cube.Pos, cube.Face, bool) {
	if tx == nil {
		return cube.Pos{}, 0, false
	}
	reach := 4.5
	if p.GameMode().CreativeInventory() {
		reach = 5.0
	}
	start := entity.EyePosition(p)
	end := start.Add(p.Rotation().Vec3().Mul(reach))
	hit, ok := trace.Perform(start, end, tx, cube.BBox{}, noTraceEntities, trace.CollisionShape)
	if !ok {
		return cube.Pos{}, 0, false
	}
	res, ok := hit.(trace.BlockResult)
	if !ok {
		return cube.Pos{}, 0, false
	}
	return res.BlockPosition(), res.Face(), true
}

// DamageItem applies d durability damage to s, respecting creative mode, Unbreaking, and break sounds.
func (p *Player) DamageItem(s item.Stack, d int) item.Stack {
	return p.damageItem(s, d)
}
