package block

import (
	"math/rand/v2"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/particle"
	"github.com/go-gl/mathgl/mgl64"
)

var hashIcicle = NextHash()

// Icicle is a hanging or standing pointed ice formation introduced in the Deep
// Freeze update (Bedrock 1.26.70 / Java 26.4). It mirrors pointed dripstone
// column mechanics, melts under bright light, falls when unsupported, and
// impales entities landing on an upward tip.
type Icicle struct {
	transparent
	sourceWaterDisplacer

	// Hanging is true for downward-pointing ceiling icicles and false for
	// upward-pointing floor icicles.
	Hanging bool
	// Thickness is the segment of the icicle column.
	Thickness SpeleothemThickness
	// Attached corresponds to Bedrock's attached_bit property, set when the
	// segment is directly supported by a solid block face.
	Attached bool
}

func (i Icicle) speleothemState() (bool, SpeleothemThickness) {
	return i.Hanging, i.Thickness
}

func (i Icicle) withSpeleothemState(h bool, t SpeleothemThickness) speleothem {
	i.Hanging, i.Thickness = h, t
	return i
}

func (Icicle) sameSpeleothem(b world.Block) bool { _, ok := b.(Icicle); return ok }
func (Icicle) maxGrowthLength() int              { return 7 }
func (Icicle) blocksStalagmiteScan(tx *world.Tx, pos cube.Pos, b world.Block) bool {
	return !dripThrough(tx, pos, b)
}

// grows reports whether an icicle stalactite can grow beneath an ice block
// with a water source above it.
func (Icicle) grows(tx *world.Tx, pos cube.Pos) bool {
	switch tx.Block(pos.Side(cube.FaceUp)).(type) {
	case Ice, PackedIce, BlueIce:
	default:
		return false
	}
	water, ok := tx.Liquid(pos.Add(cube.Pos{0, 2, 0}))
	return ok && water.LiquidType() == "water" && water.LiquidDepth() == 8 && !water.LiquidFalling()
}

// icicleAttached reports whether the block behind the icicle tip presents a solid face.
func icicleAttached(pos cube.Pos, tx *world.Tx, hanging bool) bool {
	support := pos.Side(tipFace(hanging).Opposite())
	return tx.Block(support).Model().FaceSolid(support, tipFace(hanging), tx)
}

// Model ...
func (i Icicle) Model() world.BlockModel { return speleothemModel{i.Hanging, i.Thickness} }

// SideClosed lets water flow around the thin icicle column.
func (Icicle) SideClosed(cube.Pos, cube.Pos, *world.Tx) bool { return false }

// BreakInfo returns mining info matching ice: icicles only drop with Silk Touch.
func (Icicle) BreakInfo() BreakInfo {
	return newBreakInfo(0.5, alwaysHarvestable, pickaxeEffective, silkTouchOnlyDrop(Icicle{})).withBlastResistance(0.5)
}

// UseOnBlock places the icicle column segment and sets attached_bit based on its support.
func (i Icicle) UseOnBlock(pos cube.Pos, face cube.Face, _ mgl64.Vec3, tx *world.Tx, user item.User, ctx *item.UseContext) bool {
	placedPos, _, used := firstReplaceable(tx, pos, face, i)
	if !used || !placeSpeleothem(i, pos, face, tx, user, ctx) {
		return false
	}
	if cur, ok := tx.Block(placedPos).(Icicle); ok {
		cur.Attached = icicleAttached(placedPos, tx, cur.Hanging)
		tx.SetBlock(placedPos, cur, &world.SetOpts{DisableBlockUpdates: true})
	}
	return true
}

// NeighbourUpdateTick updates thickness, support checks, and attached_bit.
func (i Icicle) NeighbourUpdateTick(pos, changed cube.Pos, tx *world.Tx) {
	speleothemNeighbourUpdate(i, pos, changed, tx)
	if cur, ok := tx.Block(pos).(Icicle); ok {
		if attached := icicleAttached(pos, tx, cur.Hanging); attached != cur.Attached {
			cur.Attached = attached
			tx.SetBlock(pos, cur, &world.SetOpts{DisableBlockUpdates: true})
		}
	}
}

// ScheduledTick breaks unsupported standing icicles and drops unsupported hanging ones.
func (i Icicle) ScheduledTick(pos cube.Pos, tx *world.Tx, _ *rand.Rand) {
	speleothemScheduledTick(i, pos, tx)
}

// RandomTick melts icicles exposed to block light above 10, otherwise runs column growth.
func (i Icicle) RandomTick(pos cube.Pos, tx *world.Tx, r *rand.Rand) {
	if tx.BlockLight(pos) > 10 {
		i.melt(pos, tx)
		return
	}
	speleothemRandomTick(i, pos, tx, r)
}

// melt turns the icicle into still water over a solid or liquid block, or removes it otherwise.
func (Icicle) melt(pos cube.Pos, tx *world.Tx) {
	if tx.World().Dimension().WaterEvaporates() {
		tx.SetBlock(pos, nil, nil)
		return
	}
	below := pos.Side(cube.FaceDown)
	_, liquid := tx.Liquid(below)
	if liquid || len(tx.Block(below).Model().BBox(below, tx)) > 0 {
		tx.SetBlock(pos, Water{Depth: 8, Still: true}, nil)
		return
	}
	tx.SetBlock(pos, nil, nil)
}

// ProjectileHit shatters icicles struck by fast tridents, matching pointed dripstone.
func (i Icicle) ProjectileHit(pos cube.Pos, tx *world.Tx, projectile world.Entity, _ cube.Face) {
	speleothemProjectileHit(i, pos, tx, projectile)
}

// SurvivesFall reports whether a falling icicle segment can land at pos.
func (i Icicle) SurvivesFall(pos cube.Pos, tx *world.Tx) bool {
	return speleothemPlacementValid(i, tx, pos, i.Hanging)
}

// BrokenAfterFall plays the shattering particle when a falling icicle breaks.
func (i Icicle) BrokenAfterFall(tx *world.Tx, pos cube.Pos) {
	tx.AddParticle(pos.Vec3Centre(), particle.BlockBreak{Block: i})
}

// EntityLand impales entities landing on an upward icicle tip, matching pointed dripstone.
func (i Icicle) EntityLand(_ cube.Pos, _ *world.Tx, e world.Entity, distance *float64) {
	if i.Hanging || i.Thickness != SpeleothemTip {
		return
	}
	if f, ok := e.(fallDamageTaker); ok {
		f.CauseFallDamage(*distance+2.5, 2, StalagmiteDamageSource{})
	}
	*distance = 0
}

// EncodeItem ...
func (Icicle) EncodeItem() (name string, meta int16) {
	return "minecraft:icicle", 0
}

// EncodeBlock ...
func (i Icicle) EncodeBlock() (string, map[string]any) {
	return "minecraft:icicle", map[string]any{
		"attached_bit":        i.Attached,
		"dripstone_thickness": i.Thickness.String(),
		"hanging":             i.Hanging,
	}
}

// Hash ...
func (i Icicle) Hash() (uint64, uint64) {
	h := uint64(i.Thickness.Uint8())
	if i.Hanging {
		h |= 1 << 3
	}
	if i.Attached {
		h |= 1 << 4
	}
	return hashIcicle, h
}

// allIcicles returns all 20 Bedrock icicle block states.
func allIcicles() (blocks []world.Block) {
	for _, attached := range []bool{false, true} {
		for _, hanging := range []bool{false, true} {
			for t := SpeleothemTip; t <= SpeleothemBase; t++ {
				blocks = append(blocks, Icicle{Hanging: hanging, Thickness: t, Attached: attached})
			}
		}
	}
	return
}

var (
	_ world.RandomTicker          = Icicle{}
	_ world.ScheduledTicker       = Icicle{}
	_ world.NeighbourUpdateTicker = Icicle{}
	_ EntityLander                = Icicle{}
)

// init registers all 20 icicle states and its block item.
func init() {
	registerAll(allIcicles())
	world.RegisterItem(Icicle{})
}
