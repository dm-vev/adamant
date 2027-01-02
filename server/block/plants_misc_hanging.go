package block

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// HangingRoots are decorative roots hanging from blocks.
type HangingRoots struct {
	transparent
	replaceable
	empty
}

// NeighbourUpdateTick ...
func (h HangingRoots) NeighbourUpdateTick(pos, _ cube.Pos, tx *world.Tx) {
	if !tx.Block(pos.Side(cube.FaceUp)).Model().FaceSolid(pos.Side(cube.FaceUp), cube.FaceDown, tx) {
		breakBlock(h, pos, tx)
	}
}

// UseOnBlock ...
func (h HangingRoots) UseOnBlock(pos cube.Pos, face cube.Face, _ mgl64.Vec3, tx *world.Tx, user item.User, ctx *item.UseContext) bool {
	pos, _, used := firstReplaceable(tx, pos, face, h)
	if !used {
		return false
	}
	if !tx.Block(pos.Side(cube.FaceUp)).Model().FaceSolid(pos.Side(cube.FaceUp), cube.FaceDown, tx) {
		return false
	}
	place(tx, pos, h, user, ctx)
	return placed(ctx)
}

// HasLiquidDrops ...
func (HangingRoots) HasLiquidDrops() bool {
	return true
}

// FlammabilityInfo ...
func (HangingRoots) FlammabilityInfo() FlammabilityInfo {
	return newFlammabilityInfo(30, 60, true)
}

// BreakInfo ...
func (h HangingRoots) BreakInfo() BreakInfo {
	return newBreakInfo(0, alwaysHarvestable, nothingEffective, oneOf(h))
}

// EncodeItem ...
func (HangingRoots) EncodeItem() (name string, meta int16) {
	return "minecraft:hanging_roots", 0
}

// EncodeBlock ...
func (HangingRoots) EncodeBlock() (string, map[string]any) {
	return "minecraft:hanging_roots", nil
}

// PaleHangingMoss is a decorative hanging moss.
type PaleHangingMoss struct {
	transparent
	empty

	Tip bool
}

// NeighbourUpdateTick ...
func (p PaleHangingMoss) NeighbourUpdateTick(pos, _ cube.Pos, tx *world.Tx) {
	above := tx.Block(pos.Side(cube.FaceUp))
	if _, ok := above.(PaleHangingMoss); !ok && !above.Model().FaceSolid(pos.Side(cube.FaceUp), cube.FaceDown, tx) {
		breakBlock(p, pos, tx)
		return
	}
	p = p.updateTip(tx, pos)
	tx.SetBlock(pos, p, nil)
}

// UseOnBlock ...
func (p PaleHangingMoss) UseOnBlock(pos cube.Pos, face cube.Face, _ mgl64.Vec3, tx *world.Tx, user item.User, ctx *item.UseContext) bool {
	// Extending a strand must leave its existing segments intact, even
	// when the item's Tip differs from the segment that was clicked.
	canPlace := func(at cube.Pos) bool {
		_, moss := tx.Block(at).(PaleHangingMoss)
		return !moss && replaceableWith(tx, at, p)
	}
	if !canPlace(pos) {
		pos = pos.Side(face)
		if !canPlace(pos) {
			return false
		}
	}
	above := tx.Block(pos.Side(cube.FaceUp))
	if _, ok := above.(PaleHangingMoss); !ok && !above.Model().FaceSolid(pos.Side(cube.FaceUp), cube.FaceDown, tx) {
		return false
	}
	p = p.updateTip(tx, pos)
	place(tx, pos, p, user, ctx)
	return placed(ctx)
}

func (p PaleHangingMoss) updateTip(tx *world.Tx, pos cube.Pos) PaleHangingMoss {
	if _, ok := tx.Block(pos.Side(cube.FaceDown)).(PaleHangingMoss); ok {
		p.Tip = false
	} else {
		p.Tip = true
	}
	return p
}

// HasLiquidDrops ...
func (PaleHangingMoss) HasLiquidDrops() bool {
	return true
}

// BreakInfo ...
func (p PaleHangingMoss) BreakInfo() BreakInfo {
	return newBreakInfo(0, alwaysHarvestable, nothingEffective, oneOf(PaleHangingMoss{}))
}

// FlammabilityInfo ...
func (PaleHangingMoss) FlammabilityInfo() FlammabilityInfo {
	return newFlammabilityInfo(30, 60, true)
}

// EncodeItem ...
func (PaleHangingMoss) EncodeItem() (name string, meta int16) {
	return "minecraft:pale_hanging_moss", 0
}

// EncodeBlock ...
func (p PaleHangingMoss) EncodeBlock() (string, map[string]any) {
	return "minecraft:pale_hanging_moss", map[string]any{"tip": boolByte(p.Tip)}
}

// allPaleHangingMoss returns all pale hanging moss states.
func allPaleHangingMoss() (b []world.Block) {
	b = append(b, PaleHangingMoss{Tip: false})
	b = append(b, PaleHangingMoss{Tip: true})
	return
}
