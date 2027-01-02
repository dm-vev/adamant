package block

import (
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

// SpeleothemThickness is the segment of a pointed dripstone or sulfur spike
// column.
type SpeleothemThickness uint8

const (
	// SpeleothemTip is the pointed end of a column.
	SpeleothemTip SpeleothemThickness = iota
	// SpeleothemTipMerge is a tip touching the opposing tip of another column.
	SpeleothemTipMerge
	// SpeleothemFrustum is the segment behind a tip.
	SpeleothemFrustum
	// SpeleothemMiddle is a segment between the frustum and the base.
	SpeleothemMiddle
	// SpeleothemBase is the thick segment at the root of a column.
	SpeleothemBase
)

// Uint8 returns the thickness as a uint8.
func (t SpeleothemThickness) Uint8() uint8 { return uint8(t) }

// String returns the Bedrock dripstone_thickness value.
func (t SpeleothemThickness) String() string {
	switch t {
	case SpeleothemTipMerge:
		return "merge"
	case SpeleothemFrustum:
		return "frustum"
	case SpeleothemMiddle:
		return "middle"
	case SpeleothemBase:
		return "base"
	default:
		return "tip"
	}
}

// speleothem is a block of Java's SpeleothemBlock family: a column of
// segments pointing up (stalagmite) or down (stalactite).
type speleothem interface {
	world.Block
	// speleothemState returns whether the tip points down and the thickness.
	speleothemState() (hanging bool, thickness SpeleothemThickness)
	// withSpeleothemState returns the same kind of block in another state.
	withSpeleothemState(hanging bool, thickness SpeleothemThickness) speleothem
	// sameSpeleothem reports whether b is the same kind of speleothem.
	sameSpeleothem(b world.Block) bool
	// grows reports whether a stalactite starting at pos grows.
	grows(tx *world.Tx, pos cube.Pos) bool
	// maxGrowthLength is the longest stalactite that keeps growing.
	maxGrowthLength() int
	// blocksStalagmiteScan reports whether b stops the search for the floor a
	// stalagmite grows on.
	blocksStalagmiteScan(tx *world.Tx, pos cube.Pos, b world.Block) bool
}

// speleothemWithDirection ports isSpeleothemWithDirection over the
// #speleothems tag.
func speleothemWithDirection(b world.Block, hanging bool) bool {
	s, ok := b.(speleothem)
	if !ok {
		return false
	}
	h, _ := s.speleothemState()
	return h == hanging
}

// speleothemTip reports whether b is a tip, optionally counting merged tips.
func speleothemTip(b world.Block, includeMerged bool) bool {
	s, ok := b.(speleothem)
	if !ok {
		return false
	}
	_, t := s.speleothemState()
	return t == SpeleothemTip || includeMerged && t == SpeleothemTipMerge
}

// tipFace returns the face a speleothem points toward.
func tipFace(hanging bool) cube.Face {
	if hanging {
		return cube.FaceDown
	}
	return cube.FaceUp
}

// speleothemPlacementValid ports isValidSpeleothemPlacement: the block behind
// the tip needs a sturdy face, or must be the same kind pointing the same way.
func speleothemPlacementValid(s speleothem, tx *world.Tx, pos cube.Pos, hanging bool) bool {
	behind := pos.Side(tipFace(hanging).Opposite())
	b := tx.Block(behind)
	return b.Model().FaceSolid(behind, tipFace(hanging), tx) || speleothemWithDirection(b, hanging) && s.sameSpeleothem(b)
}

// speleothemThickness ports calculateSpeleothemThickness.
func speleothemThickness(s speleothem, tx *world.Tx, pos cube.Pos, hanging, mergeOpposingTips bool) SpeleothemThickness {
	inFront := tx.Block(pos.Side(tipFace(hanging)))
	if speleothemWithDirection(inFront, !hanging) && s.sameSpeleothem(inFront) {
		if _, t := inFront.(speleothem).speleothemState(); !mergeOpposingTips && t != SpeleothemTipMerge {
			return SpeleothemTip
		}
		return SpeleothemTipMerge
	}
	if !speleothemWithDirection(inFront, hanging) || !s.sameSpeleothem(inFront) {
		return SpeleothemTip
	}
	if _, t := inFront.(speleothem).speleothemState(); t == SpeleothemTip || t == SpeleothemTipMerge {
		return SpeleothemFrustum
	}
	behind := tx.Block(pos.Side(tipFace(hanging).Opposite()))
	if !speleothemWithDirection(behind, hanging) || !s.sameSpeleothem(behind) {
		return SpeleothemBase
	}
	return SpeleothemMiddle
}

// placeSpeleothem ports getStateForPlacement: the tip points away from the
// vertical direction the user looks in where it is supported, otherwise the
// other way. Sneaking places a tip without merging it into an opposing one.
func placeSpeleothem(s speleothem, pos cube.Pos, face cube.Face, tx *world.Tx, user item.User, ctx *item.UseContext) bool {
	pos, _, used := firstReplaceable(tx, pos, face, s)
	if !used {
		return false
	}
	hanging := user.Rotation().Pitch() < 0
	if !speleothemPlacementValid(s, tx, pos, hanging) {
		if hanging = !hanging; !speleothemPlacementValid(s, tx, pos, hanging) {
			return false
		}
	}
	merge := true
	if sn, ok := user.(interface{ Sneaking() bool }); ok && sn.Sneaking() {
		merge = false
	}
	place(tx, pos, s.withSpeleothemState(hanging, speleothemThickness(s, tx, pos, hanging, merge)), user, ctx)
	return placed(ctx)
}

// speleothemNeighbourUpdate ports updateShape for vertical neighbours: an
// unsupported column schedules its fall or break, otherwise its thickness
// follows the neighbours.
func speleothemNeighbourUpdate(s speleothem, pos, changed cube.Pos, tx *world.Tx) {
	if changed.X() != pos.X() || changed.Z() != pos.Z() {
		return
	}
	hanging, thickness := s.speleothemState()
	if hanging && tx.HasScheduledBlockUpdate(pos, s) {
		return
	}
	if changed == pos.Side(tipFace(hanging).Opposite()) && !speleothemPlacementValid(s, tx, pos, hanging) {
		delay := time.Second / 20
		if hanging {
			delay *= 2
		}
		tx.ScheduleBlockUpdate(pos, s, delay)
		return
	}
	if next := speleothemThickness(s, tx, pos, hanging, thickness == SpeleothemTipMerge); next != thickness {
		tx.SetBlock(pos, s.withSpeleothemState(hanging, next), nil)
	}
}

// speleothemScheduledTick ports SpeleothemBlock.tick: an unsupported
// stalagmite breaks, and a stalactite falls with every segment below it. The
// falling tip hurts entities it lands on by the column length, at least six,
// per block fallen, up to 40.
func speleothemScheduledTick(s speleothem, pos cube.Pos, tx *world.Tx) {
	if hanging, _ := s.speleothemState(); !hanging {
		if !speleothemPlacementValid(s, tx, pos, false) {
			breakBlock(s, pos, tx)
		}
		return
	}
	if speleothemPlacementValid(s, tx, pos, true) {
		return
	}
	create := tx.World().EntityRegistry().Config().FallingBlock
	if create == nil {
		return
	}
	for fall := pos; !fall.OutOfBounds(tx.Range()); fall = fall.Side(cube.FaceDown) {
		b := tx.Block(fall)
		if !speleothemWithDirection(b, true) || !s.sameSpeleothem(b) {
			return
		}
		tx.SetBlock(fall, nil, nil)
		e := tx.AddEntity(create(world.EntitySpawnOpts{Position: fall.Vec3Middle()}, b))
		if speleothemTip(b, true) {
			if h, ok := e.(interface {
				HurtEntities(perBlock, maxDamage float64)
			}); ok {
				h.HurtEntities(float64(max(1+pos.Y()-fall.Y(), 6)), 40)
			}
			return
		}
	}
}

// speleothemModel is the column shape of a speleothem segment.
type speleothemModel struct {
	hanging   bool
	thickness SpeleothemThickness
}

// BBox ...
func (m speleothemModel) BBox(cube.Pos, world.BlockSource) []cube.BBox {
	column := func(width, minY, maxY float64) []cube.BBox {
		half := width / 32
		return []cube.BBox{cube.Box(0.5-half, minY/16, 0.5-half, 0.5+half, maxY/16, 0.5+half)}
	}
	switch m.thickness {
	case SpeleothemTipMerge:
		return column(6, 0, 16)
	case SpeleothemTip:
		if m.hanging {
			return column(6, 5, 16)
		}
		return column(6, 0, 11)
	case SpeleothemFrustum:
		return column(8, 0, 16)
	case SpeleothemMiddle:
		return column(10, 0, 16)
	default:
		return column(12, 0, 16)
	}
}

// FaceSolid ...
func (speleothemModel) FaceSolid(cube.Pos, cube.Face, world.BlockSource) bool { return false }

// speleothemProjectileHit ports onProjectileHit: a trident faster than 0.6
// blocks per tick shatters the segment.
func speleothemProjectileHit(s speleothem, pos cube.Pos, tx *world.Tx, projectile world.Entity) {
	if projectile.H().Type().EncodeEntity() != "minecraft:thrown_trident" || !projectileMayInteract(tx, projectile) || !projectileMayBreak(tx, projectile) {
		return
	}
	if v, ok := projectile.(velocityEntity); ok && v.Velocity().Len() > 0.6 {
		breakBlock(s, pos, tx)
	}
}

// allSpeleothems returns every pointed dripstone and sulfur spike state.
func allSpeleothems() (b []world.Block) {
	for _, hanging := range []bool{false, true} {
		for t := SpeleothemTip; t <= SpeleothemBase; t++ {
			b = append(b, PointedDripstone{Hanging: hanging, Thickness: t}, SulfurSpike{Hanging: hanging, Thickness: t})
		}
	}
	return
}
