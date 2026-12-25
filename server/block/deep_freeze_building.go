package block

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

var (
	hashCalcitePillar         = NextHash()
	hashPolishedCalcite       = NextHash()
	hashPolishedCalciteBricks = NextHash()
	hashChiseledPackedIce     = NextHash()
	hashPackedIceBricks       = NextHash()
	hashSnowBricks            = NextHash()
	hashChiseledSoulshale     = NextHash()
)

// CalcitePillar is a decorative pillar variant of calcite oriented along an axis.
type CalcitePillar struct {
	solid
	bassDrum

	// Axis is the axis which the calcite pillar faces.
	Axis cube.Axis
}

// UseOnBlock places the calcite pillar aligned with the clicked face axis.
func (c CalcitePillar) UseOnBlock(pos cube.Pos, face cube.Face, _ mgl64.Vec3, tx *world.Tx, user item.User, ctx *item.UseContext) (used bool) {
	pos, face, used = firstReplaceable(tx, pos, face, c)
	if !used {
		return
	}
	c.Axis = face.Axis()
	place(tx, pos, c, user, ctx)
	return placed(ctx)
}

// BreakInfo ...
func (c CalcitePillar) BreakInfo() BreakInfo {
	return newBreakInfo(0.75, pickaxeHarvestable, pickaxeEffective, oneOf(CalcitePillar{}))
}

// EncodeItem ...
func (CalcitePillar) EncodeItem() (name string, meta int16) {
	return "minecraft:calcite_pillar", 0
}

// EncodeBlock ...
func (c CalcitePillar) EncodeBlock() (string, map[string]any) {
	return "minecraft:calcite_pillar", map[string]any{"pillar_axis": c.Axis.String()}
}

// Hash ...
func (c CalcitePillar) Hash() (uint64, uint64) {
	return hashCalcitePillar, uint64(c.Axis)
}

// PolishedCalcite is a polished decorative variant of calcite.
type PolishedCalcite struct {
	solid
	bassDrum
}

// BreakInfo ...
func (p PolishedCalcite) BreakInfo() BreakInfo {
	return newBreakInfo(0.75, pickaxeHarvestable, pickaxeEffective, oneOf(p))
}

// EncodeItem ...
func (PolishedCalcite) EncodeItem() (name string, meta int16) {
	return "minecraft:polished_calcite", 0
}

// EncodeBlock ...
func (PolishedCalcite) EncodeBlock() (string, map[string]any) {
	return "minecraft:polished_calcite", nil
}

// Hash ...
func (PolishedCalcite) Hash() (uint64, uint64) {
	return hashPolishedCalcite, 0
}

// PolishedCalciteBricks is a brick decorative variant of polished calcite.
type PolishedCalciteBricks struct {
	solid
	bassDrum
}

// BreakInfo ...
func (p PolishedCalciteBricks) BreakInfo() BreakInfo {
	return newBreakInfo(0.75, pickaxeHarvestable, pickaxeEffective, oneOf(p))
}

// EncodeItem ...
func (PolishedCalciteBricks) EncodeItem() (name string, meta int16) {
	return "minecraft:polished_calcite_bricks", 0
}

// EncodeBlock ...
func (PolishedCalciteBricks) EncodeBlock() (string, map[string]any) {
	return "minecraft:polished_calcite_bricks", nil
}

// Hash ...
func (PolishedCalciteBricks) Hash() (uint64, uint64) {
	return hashPolishedCalciteBricks, 0
}

// ChiseledPackedIce is a chiseled decorative variant of packed ice.
type ChiseledPackedIce struct {
	solid
}

// Instrument ...
func (ChiseledPackedIce) Instrument() sound.Instrument { return sound.Chimes() }

// Friction ...
func (ChiseledPackedIce) Friction() float64 { return 0.98 }

// BreakInfo ...
func (c ChiseledPackedIce) BreakInfo() BreakInfo {
	return newBreakInfo(0.5, alwaysHarvestable, pickaxeEffective, silkTouchOnlyDrop(c))
}

// EncodeItem ...
func (ChiseledPackedIce) EncodeItem() (name string, meta int16) {
	return "minecraft:chiseled_packed_ice", 0
}

// EncodeBlock ...
func (ChiseledPackedIce) EncodeBlock() (string, map[string]any) {
	return "minecraft:chiseled_packed_ice", nil
}

// Hash ...
func (ChiseledPackedIce) Hash() (uint64, uint64) {
	return hashChiseledPackedIce, 0
}

// PackedIceBricks is a brick decorative variant of packed ice.
type PackedIceBricks struct {
	solid
}

// Instrument ...
func (PackedIceBricks) Instrument() sound.Instrument { return sound.Chimes() }

// Friction ...
func (PackedIceBricks) Friction() float64 { return 0.98 }

// BreakInfo ...
func (p PackedIceBricks) BreakInfo() BreakInfo {
	return newBreakInfo(0.5, alwaysHarvestable, pickaxeEffective, silkTouchOnlyDrop(p))
}

// EncodeItem ...
func (PackedIceBricks) EncodeItem() (name string, meta int16) {
	return "minecraft:packed_ice_bricks", 0
}

// EncodeBlock ...
func (PackedIceBricks) EncodeBlock() (string, map[string]any) {
	return "minecraft:packed_ice_bricks", nil
}

// Hash ...
func (PackedIceBricks) Hash() (uint64, uint64) {
	return hashPackedIceBricks, 0
}

// SnowBricks is a decorative brick block crafted from snow.
type SnowBricks struct {
	solid
}

// BreakInfo ...
func (s SnowBricks) BreakInfo() BreakInfo {
	return newBreakInfo(0.4, alwaysHarvestable, shovelEffective, oneOf(s))
}

// EncodeItem ...
func (SnowBricks) EncodeItem() (name string, meta int16) {
	return "minecraft:snow_bricks", 0
}

// EncodeBlock ...
func (SnowBricks) EncodeBlock() (string, map[string]any) {
	return "minecraft:snow_bricks", nil
}

// Hash ...
func (SnowBricks) Hash() (uint64, uint64) {
	return hashSnowBricks, 0
}

// ChiseledSoulshale is a chiseled decorative variant of soulshale.
type ChiseledSoulshale struct {
	solid
	bassDrum
}

// BreakInfo ...
func (c ChiseledSoulshale) BreakInfo() BreakInfo {
	return newBreakInfo(1.5, pickaxeHarvestable, pickaxeEffective, oneOf(c)).withBlastResistance(6)
}

// EncodeItem ...
func (ChiseledSoulshale) EncodeItem() (name string, meta int16) {
	return "minecraft:chiseled_soulshale", 0
}

// EncodeBlock ...
func (ChiseledSoulshale) EncodeBlock() (string, map[string]any) {
	return "minecraft:chiseled_soulshale", nil
}

// Hash ...
func (ChiseledSoulshale) Hash() (uint64, uint64) {
	return hashChiseledSoulshale, 0
}

func init() {
	for _, axis := range cube.Axes() {
		world.RegisterBlock(CalcitePillar{Axis: axis})
	}
	world.RegisterItem(CalcitePillar{})
	singles := []world.Block{
		PolishedCalcite{},
		PolishedCalciteBricks{},
		ChiseledPackedIce{},
		PackedIceBricks{},
		SnowBricks{},
		ChiseledSoulshale{},
	}
	for _, b := range singles {
		world.RegisterBlock(b)
		world.RegisterItem(b.(world.Item))
	}
}
