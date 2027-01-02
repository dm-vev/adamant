package block

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// FireflyBush is a decorative plant.
type FireflyBush struct {
	transparent
	empty
}

// NeighbourUpdateTick ...
func (b FireflyBush) NeighbourUpdateTick(pos, _ cube.Pos, tx *world.Tx) {
	if !onVegetationSoil(tx, pos) {
		breakBlock(b, pos, tx)
	}
}

// UseOnBlock ...
func (b FireflyBush) UseOnBlock(pos cube.Pos, face cube.Face, _ mgl64.Vec3, tx *world.Tx, user item.User, ctx *item.UseContext) bool {
	pos, _, used := firstReplaceable(tx, pos, face, b)
	if !used || !onVegetationSoil(tx, pos) {
		return false
	}
	place(tx, pos, b, user, ctx)
	return placed(ctx)
}

// BoneMeal spreads the bush to a free neighbour.
func (b FireflyBush) BoneMeal(pos cube.Pos, tx *world.Tx) item.BoneMealResult {
	return spreadToNeighbour(tx, pos, b)
}

// HasLiquidDrops ...
func (FireflyBush) HasLiquidDrops() bool {
	return true
}

// FlammabilityInfo ...
func (FireflyBush) FlammabilityInfo() FlammabilityInfo {
	return newFlammabilityInfo(60, 100, false)
}

// BreakInfo ...
func (b FireflyBush) BreakInfo() BreakInfo {
	return newBreakInfo(0, alwaysHarvestable, nothingEffective, oneOf(b))
}

// EncodeItem ...
func (FireflyBush) EncodeItem() (name string, meta int16) {
	return "minecraft:firefly_bush", 0
}

// EncodeBlock ...
func (FireflyBush) EncodeBlock() (string, map[string]any) {
	return "minecraft:firefly_bush", nil
}

// Bush is a decorative plant.
type Bush struct {
	transparent
	replaceable
	empty
}

// NeighbourUpdateTick ...
func (b Bush) NeighbourUpdateTick(pos, _ cube.Pos, tx *world.Tx) {
	if !onVegetationSoil(tx, pos) {
		breakBlock(b, pos, tx)
	}
}

// UseOnBlock ...
func (b Bush) UseOnBlock(pos cube.Pos, face cube.Face, _ mgl64.Vec3, tx *world.Tx, user item.User, ctx *item.UseContext) bool {
	pos, _, used := firstReplaceable(tx, pos, face, b)
	if !used || !onVegetationSoil(tx, pos) {
		return false
	}
	place(tx, pos, b, user, ctx)
	return placed(ctx)
}

// BoneMeal spreads the bush to a free neighbour.
func (b Bush) BoneMeal(pos cube.Pos, tx *world.Tx) item.BoneMealResult {
	return spreadToNeighbour(tx, pos, b)
}

// HasLiquidDrops ...
func (Bush) HasLiquidDrops() bool {
	return true
}

// FlammabilityInfo ...
func (Bush) FlammabilityInfo() FlammabilityInfo {
	return newFlammabilityInfo(60, 100, false)
}

// BreakInfo ...
func (b Bush) BreakInfo() BreakInfo {
	return newBreakInfo(0, alwaysHarvestable, nothingEffective, oneOf(b))
}

// EncodeItem ...
func (Bush) EncodeItem() (name string, meta int16) {
	return "minecraft:bush", 0
}

// EncodeBlock ...
func (Bush) EncodeBlock() (string, map[string]any) {
	return "minecraft:bush", nil
}

// CactusFlower is a decorative flower that can be placed on cactus or solid ground.
type CactusFlower struct {
	transparent
	empty
}

// UseOnBlock ...
func (c CactusFlower) UseOnBlock(pos cube.Pos, face cube.Face, _ mgl64.Vec3, tx *world.Tx, user item.User, ctx *item.UseContext) bool {
	pos, _, used := firstReplaceable(tx, pos, face, c)
	if !used || !c.canSurvive(pos, tx) {
		return false
	}
	place(tx, pos, c, user, ctx)
	return placed(ctx)
}

// NeighbourUpdateTick ...
func (c CactusFlower) NeighbourUpdateTick(pos, _ cube.Pos, tx *world.Tx) {
	if !c.canSurvive(pos, tx) {
		breakBlock(c, pos, tx)
	}
}

func (CactusFlower) canSurvive(pos cube.Pos, tx *world.Tx) bool {
	downPos := pos.Side(cube.FaceDown)
	down := tx.Block(downPos)
	switch down.(type) {
	case Cactus, Farmland:
		return true
	default:
		return down.Model().FaceSolid(downPos, cube.FaceUp, tx)
	}
}

// HasLiquidDrops ...
func (CactusFlower) HasLiquidDrops() bool {
	return true
}

// BreakInfo ...
func (c CactusFlower) BreakInfo() BreakInfo {
	return newBreakInfo(0, alwaysHarvestable, nothingEffective, oneOf(c))
}

// EncodeItem ...
func (CactusFlower) EncodeItem() (name string, meta int16) {
	return "minecraft:cactus_flower", 0
}

// EncodeBlock ...
func (CactusFlower) EncodeBlock() (string, map[string]any) {
	return "minecraft:cactus_flower", nil
}

// ShortDryGrass is a dry grass variant.
type ShortDryGrass struct {
	replaceable
	transparent
	empty
}

// FlammabilityInfo ...
func (ShortDryGrass) FlammabilityInfo() FlammabilityInfo {
	return newFlammabilityInfo(60, 100, false)
}

// BreakInfo ...
func (g ShortDryGrass) BreakInfo() BreakInfo {
	return newBreakInfo(0, alwaysHarvestable, nothingEffective, func(t item.Tool, enchantments []item.Enchantment) []item.Stack {
		if t.ToolType() == item.TypeShears || hasSilkTouch(enchantments) {
			return []item.Stack{item.NewStack(g, 1)}
		}
		return nil
	})
}

// NeighbourUpdateTick ...
func (g ShortDryGrass) NeighbourUpdateTick(pos, _ cube.Pos, tx *world.Tx) {
	if !supportsVegetation(g, tx.Block(pos.Side(cube.FaceDown))) {
		breakBlock(g, pos, tx)
	}
}

// HasLiquidDrops ...
func (ShortDryGrass) HasLiquidDrops() bool {
	return true
}

// UseOnBlock ...
func (g ShortDryGrass) UseOnBlock(pos cube.Pos, face cube.Face, _ mgl64.Vec3, tx *world.Tx, user item.User, ctx *item.UseContext) bool {
	pos, _, used := firstReplaceable(tx, pos, face, g)
	if !used || !supportsVegetation(g, tx.Block(pos.Side(cube.FaceDown))) {
		return false
	}
	place(tx, pos, g, user, ctx)
	return placed(ctx)
}

// EncodeItem ...
func (ShortDryGrass) EncodeItem() (name string, meta int16) {
	return "minecraft:short_dry_grass", 0
}

// EncodeBlock ...
func (ShortDryGrass) EncodeBlock() (string, map[string]any) {
	return "minecraft:short_dry_grass", nil
}

// TallDryGrass is a tall dry grass variant.
type TallDryGrass struct {
	replaceable
	transparent
	empty
}

// FlammabilityInfo ...
func (TallDryGrass) FlammabilityInfo() FlammabilityInfo {
	return newFlammabilityInfo(60, 100, false)
}

// BreakInfo ...
func (g TallDryGrass) BreakInfo() BreakInfo {
	return newBreakInfo(0, alwaysHarvestable, nothingEffective, func(t item.Tool, enchantments []item.Enchantment) []item.Stack {
		if t.ToolType() == item.TypeShears || hasSilkTouch(enchantments) {
			return []item.Stack{item.NewStack(g, 1)}
		}
		return nil
	})
}

// NeighbourUpdateTick ...
func (g TallDryGrass) NeighbourUpdateTick(pos, _ cube.Pos, tx *world.Tx) {
	if !supportsVegetation(g, tx.Block(pos.Side(cube.FaceDown))) {
		breakBlock(g, pos, tx)
	}
}

// HasLiquidDrops ...
func (TallDryGrass) HasLiquidDrops() bool {
	return true
}

// UseOnBlock ...
func (g TallDryGrass) UseOnBlock(pos cube.Pos, face cube.Face, _ mgl64.Vec3, tx *world.Tx, user item.User, ctx *item.UseContext) bool {
	pos, _, used := firstReplaceable(tx, pos, face, g)
	if !used || !supportsVegetation(g, tx.Block(pos.Side(cube.FaceDown))) {
		return false
	}
	place(tx, pos, g, user, ctx)
	return placed(ctx)
}

// EncodeItem ...
func (TallDryGrass) EncodeItem() (name string, meta int16) {
	return "minecraft:tall_dry_grass", 0
}

// EncodeBlock ...
func (TallDryGrass) EncodeBlock() (string, map[string]any) {
	return "minecraft:tall_dry_grass", nil
}
