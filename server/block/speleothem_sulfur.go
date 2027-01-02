package block

import (
	"math/rand/v2"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/particle"
	"github.com/go-gl/mathgl/mgl64"
)

// SulfurSpike is a stalactite or stalagmite segment of sulfur. It grows under
// sulfur blocks up to two blocks long and falls when unsupported.
type SulfurSpike struct {
	transparent
	sourceWaterDisplacer

	// Hanging is set for stalactites, whose tip points down.
	Hanging bool
	// Thickness is the segment of the column.
	Thickness SpeleothemThickness
}

func (s SulfurSpike) speleothemState() (bool, SpeleothemThickness) { return s.Hanging, s.Thickness }
func (s SulfurSpike) withSpeleothemState(h bool, t SpeleothemThickness) speleothem {
	s.Hanging, s.Thickness = h, t
	return s
}
func (SulfurSpike) sameSpeleothem(b world.Block) bool                          { _, ok := b.(SulfurSpike); return ok }
func (SulfurSpike) maxGrowthLength() int                                       { return 2 }
func (SulfurSpike) blocksStalagmiteScan(*world.Tx, cube.Pos, world.Block) bool { return false }
func (SulfurSpike) grows(tx *world.Tx, pos cube.Pos) bool {
	_, ok := tx.Block(pos.Side(cube.FaceUp)).(Sulfur)
	return ok
}

// Model ...
func (s SulfurSpike) Model() world.BlockModel { return speleothemModel{s.Hanging, s.Thickness} }

// SideClosed lets water flow around the thin column.
func (SulfurSpike) SideClosed(cube.Pos, cube.Pos, *world.Tx) bool { return false }

// BreakInfo ...
func (s SulfurSpike) BreakInfo() BreakInfo {
	return newBreakInfo(1.5, alwaysHarvestable, pickaxeEffective, oneOf(SulfurSpike{})).withBlastResistance(3)
}

// UseOnBlock ...
func (s SulfurSpike) UseOnBlock(pos cube.Pos, face cube.Face, _ mgl64.Vec3, tx *world.Tx, user item.User, ctx *item.UseContext) bool {
	return placeSpeleothem(s, pos, face, tx, user, ctx)
}

// NeighbourUpdateTick ...
func (s SulfurSpike) NeighbourUpdateTick(pos, changed cube.Pos, tx *world.Tx) {
	speleothemNeighbourUpdate(s, pos, changed, tx)
}

// ScheduledTick ...
func (s SulfurSpike) ScheduledTick(pos cube.Pos, tx *world.Tx, _ *rand.Rand) {
	speleothemScheduledTick(s, pos, tx)
}

// RandomTick ...
func (s SulfurSpike) RandomTick(pos cube.Pos, tx *world.Tx, r *rand.Rand) {
	speleothemRandomTick(s, pos, tx, r)
}

// ProjectileHit ...
func (s SulfurSpike) ProjectileHit(pos cube.Pos, tx *world.Tx, projectile world.Entity, _ cube.Face) {
	speleothemProjectileHit(s, pos, tx, projectile)
}

// SurvivesFall reports whether a falling segment can be placed where it
// lands, which needs the same support as placing it.
func (s SulfurSpike) SurvivesFall(pos cube.Pos, tx *world.Tx) bool {
	return speleothemPlacementValid(s, tx, pos, s.Hanging)
}

// BrokenAfterFall plays the shattering of a falling segment.
func (s SulfurSpike) BrokenAfterFall(tx *world.Tx, pos cube.Pos) {
	tx.AddParticle(pos.Vec3Centre(), particle.BlockBreak{Block: s})
}

// EncodeItem ...
func (SulfurSpike) EncodeItem() (name string, meta int16) {
	return "minecraft:sulfur_spike", 0
}

// EncodeBlock ...
func (s SulfurSpike) EncodeBlock() (string, map[string]any) {
	return "minecraft:sulfur_spike", map[string]any{"hanging": s.Hanging, "dripstone_thickness": s.Thickness.String()}
}
