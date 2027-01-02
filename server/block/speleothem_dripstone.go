package block

import (
	"math/rand/v2"
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/particle"
	"github.com/go-gl/mathgl/mgl64"
)

// PointedDripstone is a stalactite or stalagmite segment of dripstone. It
// grows under dripstone blocks with water above, drips fluids into cauldrons,
// falls when unsupported and impales entities landing on its upward tip.
type PointedDripstone struct {
	transparent
	sourceWaterDisplacer

	// Hanging is set for stalactites, whose tip points down.
	Hanging bool
	// Thickness is the segment of the column.
	Thickness SpeleothemThickness
}

func (d PointedDripstone) speleothemState() (bool, SpeleothemThickness) {
	return d.Hanging, d.Thickness
}
func (d PointedDripstone) withSpeleothemState(h bool, t SpeleothemThickness) speleothem {
	d.Hanging, d.Thickness = h, t
	return d
}
func (PointedDripstone) sameSpeleothem(b world.Block) bool { _, ok := b.(PointedDripstone); return ok }
func (PointedDripstone) maxGrowthLength() int              { return 7 }
func (PointedDripstone) blocksStalagmiteScan(tx *world.Tx, pos cube.Pos, b world.Block) bool {
	return !dripThrough(tx, pos, b)
}

// grows ports PointedDripstoneBlock.canGrow: a dripstone block above with a
// water source above that.
func (PointedDripstone) grows(tx *world.Tx, pos cube.Pos) bool {
	if _, ok := tx.Block(pos.Side(cube.FaceUp)).(Dripstone); !ok {
		return false
	}
	water, ok := tx.Liquid(pos.Add(cube.Pos{0, 2, 0}))
	return ok && water.LiquidType() == "water" && water.LiquidDepth() == 8 && !water.LiquidFalling()
}

// Model ...
func (d PointedDripstone) Model() world.BlockModel { return speleothemModel{d.Hanging, d.Thickness} }

// SideClosed lets water flow around the thin column.
func (PointedDripstone) SideClosed(cube.Pos, cube.Pos, *world.Tx) bool { return false }

// BreakInfo ...
func (d PointedDripstone) BreakInfo() BreakInfo {
	return newBreakInfo(1.5, alwaysHarvestable, pickaxeEffective, oneOf(PointedDripstone{})).withBlastResistance(3)
}

// UseOnBlock ...
func (d PointedDripstone) UseOnBlock(pos cube.Pos, face cube.Face, _ mgl64.Vec3, tx *world.Tx, user item.User, ctx *item.UseContext) bool {
	return placeSpeleothem(d, pos, face, tx, user, ctx)
}

// NeighbourUpdateTick ...
func (d PointedDripstone) NeighbourUpdateTick(pos, changed cube.Pos, tx *world.Tx) {
	speleothemNeighbourUpdate(d, pos, changed, tx)
}

// ScheduledTick ...
func (d PointedDripstone) ScheduledTick(pos cube.Pos, tx *world.Tx, _ *rand.Rand) {
	speleothemScheduledTick(d, pos, tx)
}

// RandomTick ports PointedDripstoneBlock.randomTick: fluid above the
// stalactite drips into a cauldron below or dries mud into clay, then the
// column may grow.
func (d PointedDripstone) RandomTick(pos cube.Pos, tx *world.Tx, r *rand.Rand) {
	dripstoneTransferFluid(d, pos, tx, r.Float32())
	speleothemRandomTick(d, pos, tx, r)
}

// ProjectileHit ...
func (d PointedDripstone) ProjectileHit(pos cube.Pos, tx *world.Tx, projectile world.Entity, _ cube.Face) {
	speleothemProjectileHit(d, pos, tx, projectile)
}

// SurvivesFall reports whether a falling segment can be placed where it
// lands, which needs the same support as placing it.
func (d PointedDripstone) SurvivesFall(pos cube.Pos, tx *world.Tx) bool {
	return speleothemPlacementValid(d, tx, pos, d.Hanging)
}

// BrokenAfterFall plays the shattering of a falling segment.
func (PointedDripstone) BrokenAfterFall(tx *world.Tx, pos cube.Pos) {
	tx.AddParticle(pos.Vec3Centre(), particle.PointedDripstoneLand{})
}

// EntityLand ports PointedDripstoneBlock.fallOn: landing on a stalagmite tip
// counts 2.5 extra blocks and doubles the fall damage.
func (d PointedDripstone) EntityLand(_ cube.Pos, _ *world.Tx, e world.Entity, distance *float64) {
	if d.Hanging || d.Thickness != SpeleothemTip {
		return
	}
	if f, ok := e.(fallDamageTaker); ok {
		f.CauseFallDamage(*distance+2.5, 2, StalagmiteDamageSource{})
	}
	*distance = 0
}

// fallDamageTaker is an entity taking fall damage. A nil source is plain
// fall damage.
type fallDamageTaker interface {
	CauseFallDamage(distance, multiplier float64, src world.DamageSource)
}

// EncodeItem ...
func (PointedDripstone) EncodeItem() (name string, meta int16) {
	return "minecraft:pointed_dripstone", 0
}

// EncodeBlock ...
func (d PointedDripstone) EncodeBlock() (string, map[string]any) {
	return "minecraft:pointed_dripstone", map[string]any{"hanging": d.Hanging, "dripstone_thickness": d.Thickness.String()}
}

// StalagmiteDamageSource is the damage of landing on a stalagmite tip. It is
// fall damage: armour does not reduce it but Feather Falling does.
type StalagmiteDamageSource struct{}

func (StalagmiteDamageSource) ReducedByArmour() bool     { return false }
func (StalagmiteDamageSource) ReducedByResistance() bool { return true }
func (StalagmiteDamageSource) Fire() bool                { return false }
func (StalagmiteDamageSource) IgnoreTotem() bool         { return false }
func (StalagmiteDamageSource) AffectedByEnchantment(e item.EnchantmentType) bool {
	return e == enchantment.FeatherFalling
}

// dripstoneTransferFluid ports PointedDripstoneBlock.maybeTransferFluid: with
// a chance of 0.176 for water and 0.059 for lava, fluid above a stalactite
// drips: mud above dries into clay, or a cauldron below the tip is scheduled
// to receive the drop.
func dripstoneTransferFluid(d PointedDripstone, pos cube.Pos, tx *world.Tx, chance float32) {
	if chance > 0.17578125 || !speleothemStalactiteStart(d, pos, tx) {
		return
	}
	source, fluid, ok := dripstoneFluidAbove(d, pos, tx)
	if !ok {
		return
	}
	switch fluid {
	case "water":
		if chance >= 0.17578125 {
			return
		}
	case "lava":
		if chance >= 0.05859375 {
			return
		}
	default:
		return
	}
	tip, ok := speleothemFindTip(d, pos, tx, 11, false)
	if !ok || !speleothemFreeHanging(tx.Block(tip), tx, tip) {
		return
	}
	if mud, ok := tx.Block(source).(Mud); ok && fluid == "water" {
		tx.SetBlock(source, Clay{}, nil)
		pushEntitiesUp(tx, source, mud)
		tx.EmitGameEvent(world.GameEventBlockChange, source.Vec3Centre(), world.GameEventContext{AffectedState: Clay{}})
		tx.AddParticle(tip.Vec3Centre(), particle.DripstoneDrip{})
		return
	}
	cauldronPos, ok := speleothemFindVertical(tx, tip, cube.FaceDown, 11, func(p cube.Pos, b world.Block) bool {
		return dripThrough(tx, p, b)
	}, func(_ cube.Pos, b world.Block) bool {
		c, ok := b.(Cauldron)
		return ok && c.receivesDrip(fluid)
	})
	if !ok {
		return
	}
	tx.AddParticle(tip.Vec3Centre(), particle.DripstoneDrip{})
	tx.ScheduleBlockUpdate(cauldronPos, tx.Block(cauldronPos), time.Duration(50+tip.Y()-cauldronPos.Y())*time.Second/20)
}

// dripstoneFluidAbove ports getFluidAboveStalactite: the position above the
// block a stalactite hangs from and the fluid there, counting mud as water
// where water does not evaporate.
func dripstoneFluidAbove(s speleothem, pos cube.Pos, tx *world.Tx) (cube.Pos, string, bool) {
	if hanging, _ := s.speleothemState(); !hanging {
		return cube.Pos{}, "", false
	}
	root, ok := speleothemFindVertical(tx, pos, cube.FaceUp, 11, func(_ cube.Pos, b world.Block) bool {
		return s.sameSpeleothem(b) && speleothemWithDirection(b, true)
	}, func(_ cube.Pos, b world.Block) bool {
		return !s.sameSpeleothem(b)
	})
	if !ok {
		return cube.Pos{}, "", false
	}
	above := root.Side(cube.FaceUp)
	if _, mud := tx.Block(above).(Mud); mud && !tx.World().Dimension().WaterEvaporates() {
		return above, "water", true
	}
	if liquid, ok := tx.Liquid(above); ok {
		return above, liquid.LiquidType(), true
	}
	return above, "", true
}

// dripstoneFluidAboveCauldron ports findStalactiteTipAboveCauldron and
// getCauldronFillFluidType: the water or lava a stalactite above the
// cauldron drips.
func dripstoneFluidAboveCauldron(tx *world.Tx, cauldron cube.Pos) (string, bool) {
	tip, ok := speleothemFindVertical(tx, cauldron, cube.FaceUp, 11, func(p cube.Pos, b world.Block) bool {
		return dripThrough(tx, p, b)
	}, func(p cube.Pos, b world.Block) bool {
		d, ok := b.(PointedDripstone)
		return ok && speleothemFreeHanging(d, tx, p)
	})
	if !ok {
		return "", false
	}
	_, fluid, ok := dripstoneFluidAbove(tx.Block(tip).(speleothem), tip, tx)
	return fluid, ok && (fluid == "water" || fluid == "lava")
}
