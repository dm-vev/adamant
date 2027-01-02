package block

import (
	"math/rand/v2"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
)

// speleothemRandomTick ports SpeleothemBlock.randomTick: the top block of a
// stalactite occasionally grows the column or a stalagmite below it.
func speleothemRandomTick(s speleothem, pos cube.Pos, tx *world.Tx, r *rand.Rand) {
	if r.Float32() < 0.011377778 && speleothemStalactiteStart(s, pos, tx) {
		speleothemGrowIfPossible(s, pos, tx, r)
	}
}

// speleothemGrowIfPossible ports growStalactiteOrStalagmiteIfPossible.
func speleothemGrowIfPossible(s speleothem, pos cube.Pos, tx *world.Tx, r *rand.Rand) {
	if !s.grows(tx, pos) {
		return
	}
	tip, ok := speleothemFindTip(s, pos, tx, s.maxGrowthLength(), false)
	if !ok {
		return
	}
	tipBlock := tx.Block(tip)
	if !speleothemFreeHanging(tipBlock, tx, tip) || !speleothemTipCanGrow(s, tipBlock, tx, tip) {
		return
	}
	if r.IntN(2) == 0 {
		speleothemGrow(s, tx, tip, true)
		return
	}
	speleothemGrowStalagmiteBelow(s, tx, tip)
}

// speleothemStalactiteStart ports isStalactiteStartPos: the top block of a
// stalactite.
func speleothemStalactiteStart(s speleothem, pos cube.Pos, tx *world.Tx) bool {
	hanging, _ := s.speleothemState()
	return hanging && !s.sameSpeleothem(tx.Block(pos.Side(cube.FaceUp)))
}

// speleothemFreeHanging ports isFreeHangingStalactite: a dry, unmerged
// stalactite tip.
func speleothemFreeHanging(b world.Block, tx *world.Tx, pos cube.Pos) bool {
	s, ok := b.(speleothem)
	if !ok {
		return false
	}
	if hanging, thickness := s.speleothemState(); !hanging || thickness != SpeleothemTip {
		return false
	}
	_, waterlogged := tx.Liquid(pos)
	return !waterlogged
}

// speleothemFindTip ports findTip: the tip of the column pos belongs to,
// searching fewer than maxLength blocks.
func speleothemFindTip(s speleothem, pos cube.Pos, tx *world.Tx, maxLength int, includeMerged bool) (cube.Pos, bool) {
	if speleothemTip(s, includeMerged) {
		return pos, true
	}
	hanging, _ := s.speleothemState()
	inColumn := func(_ cube.Pos, b world.Block) bool {
		return s.sameSpeleothem(b) && speleothemWithDirection(b, hanging)
	}
	return speleothemFindVertical(tx, pos, tipFace(hanging), maxLength, inColumn, func(p cube.Pos, b world.Block) bool {
		return speleothemTip(b, includeMerged) && inColumn(p, b)
	})
}

// speleothemFindVertical ports findBlockVertical: the first block within
// maxSteps-1 blocks toward face matching target, following blocks matching
// path.
func speleothemFindVertical(tx *world.Tx, pos cube.Pos, face cube.Face, maxSteps int, path func(cube.Pos, world.Block) bool, target func(cube.Pos, world.Block) bool) (cube.Pos, bool) {
	for i := 1; i < maxSteps; i++ {
		pos = pos.Side(face)
		if pos.OutOfBounds(tx.Range()) {
			return cube.Pos{}, false
		}
		b := tx.Block(pos)
		if target(pos, b) {
			return pos, true
		}
		if !path(pos, b) {
			return cube.Pos{}, false
		}
	}
	return cube.Pos{}, false
}

// speleothemTipCanGrow ports canTipGrow: the space ahead must be dry air or
// an opposing unmerged tip.
func speleothemTipCanGrow(s speleothem, tip world.Block, tx *world.Tx, pos cube.Pos) bool {
	hanging, _ := tip.(speleothem).speleothemState()
	ahead := pos.Side(tipFace(hanging))
	if ahead.OutOfBounds(tx.Range()) {
		return false
	}
	if _, wet := tx.Liquid(ahead); wet {
		return false
	}
	b := tx.Block(ahead)
	if _, air := b.(Air); air {
		return true
	}
	return speleothemUnmergedTip(s, b, !hanging)
}

// speleothemUnmergedTip ports isUnmergedTipWithDirection.
func speleothemUnmergedTip(s speleothem, b world.Block, hanging bool) bool {
	return speleothemTip(b, false) && speleothemWithDirection(b, hanging) && s.sameSpeleothem(b)
}

// speleothemGrow ports grow: the column extends from pos, merging with an
// opposing tip it meets.
func speleothemGrow(s speleothem, tx *world.Tx, from cube.Pos, downward bool) {
	target := from.Side(tipFace(downward))
	existing := tx.Block(target)
	if speleothemUnmergedTip(s, existing, !downward) {
		stalactite, stalagmite := from, target
		if !downward {
			stalactite, stalagmite = target, from
		}
		tx.SetBlock(stalactite, withSpeleothemAt(s, tx, stalactite, true, SpeleothemTipMerge), nil)
		tx.SetBlock(stalagmite, withSpeleothemAt(s, tx, stalagmite, false, SpeleothemTipMerge), nil)
		return
	}
	_, air := existing.(Air)
	_, water := existing.(Water)
	if air || water {
		tx.SetBlock(target, withSpeleothemAt(s, tx, target, downward, SpeleothemTip), nil)
	}
}

func withSpeleothemAt(s speleothem, tx *world.Tx, pos cube.Pos, hanging bool, thickness SpeleothemThickness) world.Block {
	if ic, ok := s.(Icicle); ok {
		ic.Hanging = hanging
		ic.Thickness = thickness
		ic.Attached = icicleAttached(pos, tx, hanging)
		return ic
	}
	return s.withSpeleothemState(hanging, thickness)
}

// speleothemGrowStalagmiteBelow ports growStalagmiteBelow: a stalagmite
// grows on the first floor within ten blocks below the tip.
func speleothemGrowStalagmiteBelow(s speleothem, tx *world.Tx, above cube.Pos) {
	pos := above
	for range 10 {
		pos = pos.Side(cube.FaceDown)
		if pos.OutOfBounds(tx.Range()) {
			return
		}
		if _, wet := tx.Liquid(pos); wet {
			return
		}
		b := tx.Block(pos)
		if speleothemUnmergedTip(s, b, false) && speleothemTipCanGrow(s, b, tx, pos) {
			speleothemGrow(s, tx, pos, false)
			return
		}
		if speleothemPlacementValid(s, tx, pos, false) && !waterAt(tx, pos.Side(cube.FaceDown)) {
			speleothemGrow(s, tx, pos.Side(cube.FaceDown), false)
			return
		}
		if s.blocksStalagmiteScan(tx, pos, b) {
			return
		}
	}
}

// waterAt reports whether pos holds water, as a block or waterlogged.
func waterAt(tx *world.Tx, pos cube.Pos) bool {
	l, ok := tx.Liquid(pos)
	return ok && l.LiquidType() == "water"
}

// dripThrough ports PointedDripstoneBlock.canDripThrough: drops pass air and
// dry blocks leaving a four pixel wide column free.
func dripThrough(tx *world.Tx, pos cube.Pos, b world.Block) bool {
	if _, air := b.(Air); air {
		return true
	}
	if _, wet := tx.Liquid(pos); wet {
		return false
	}
	column := cube.Box(6.0/16, 0, 6.0/16, 10.0/16, 1, 10.0/16)
	for _, box := range b.Model().BBox(pos, tx) {
		if box.IntersectsWith(column) {
			return false
		}
	}
	return true
}
