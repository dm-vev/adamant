package block

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// LeafLitter is a decorative plant block.
type LeafLitter struct {
	empty
	transparent
	replaceable

	// AdditionalCount is the amount of additional litter.
	AdditionalCount int
	// Facing is the direction the litter is facing.
	Facing cube.Direction
}

// UseOnBlock ...
func (l LeafLitter) UseOnBlock(pos cube.Pos, face cube.Face, _ mgl64.Vec3, tx *world.Tx, user item.User, ctx *item.UseContext) bool {
	if existing, ok := tx.Block(pos).(LeafLitter); ok {
		if existing.AdditionalCount >= 7 || !tx.BlockFaceSturdy(pos.Side(cube.FaceDown), cube.FaceUp) {
			return false
		}
		existing.AdditionalCount++
		place(tx, pos, existing, user, ctx)
		return placed(ctx)
	}

	pos, _, used := firstReplaceable(tx, pos, face, l)
	if !used {
		return false
	}
	if !tx.BlockFaceSturdy(pos.Side(cube.FaceDown), cube.FaceUp) {
		return false
	}
	l.AdditionalCount = 0
	l.Facing = user.Rotation().Direction().Opposite()
	place(tx, pos, l, user, ctx)
	return placed(ctx)
}

// NeighbourUpdateTick ...
func (l LeafLitter) NeighbourUpdateTick(pos, _ cube.Pos, tx *world.Tx) {
	if !tx.BlockFaceSturdy(pos.Side(cube.FaceDown), cube.FaceUp) {
		breakBlock(l, pos, tx)
	}
}

// HasLiquidDrops ...
func (LeafLitter) HasLiquidDrops() bool {
	return true
}

// BreakInfo ...
func (l LeafLitter) BreakInfo() BreakInfo {
	return newBreakInfo(0, alwaysHarvestable, nothingEffective, simpleDrops(item.NewStack(LeafLitter{}, l.AdditionalCount+1)))
}

// FlammabilityInfo ...
func (LeafLitter) FlammabilityInfo() FlammabilityInfo {
	return newFlammabilityInfo(30, 100, true)
}

// EncodeItem ...
func (LeafLitter) EncodeItem() (name string, meta int16) {
	return "minecraft:leaf_litter", 0
}

// EncodeBlock ...
func (l LeafLitter) EncodeBlock() (string, map[string]any) {
	return "minecraft:leaf_litter", map[string]any{"growth": int32(l.AdditionalCount), "minecraft:cardinal_direction": l.Facing.String()}
}

// Wildflowers are a decorative plant block.
type Wildflowers struct {
	empty
	transparent

	// AdditionalCount is the amount of additional flowers.
	AdditionalCount int
	// Facing is the direction the flowers are facing.
	Facing cube.Direction
}

// UseOnBlock ...
func (w Wildflowers) UseOnBlock(pos cube.Pos, face cube.Face, _ mgl64.Vec3, tx *world.Tx, user item.User, ctx *item.UseContext) bool {
	if existing, ok := tx.Block(pos).(Wildflowers); ok {
		if existing.AdditionalCount >= 7 || !supportsVegetation(w, tx.Block(pos.Side(cube.FaceDown))) {
			return false
		}
		existing.AdditionalCount++
		place(tx, pos, existing, user, ctx)
		return placed(ctx)
	}

	pos, _, used := firstReplaceable(tx, pos, face, w)
	if !used {
		return false
	}
	if !supportsVegetation(w, tx.Block(pos.Side(cube.FaceDown))) {
		return false
	}
	w.AdditionalCount = 0
	w.Facing = user.Rotation().Direction().Opposite()
	place(tx, pos, w, user, ctx)
	return placed(ctx)
}

// NeighbourUpdateTick ...
func (w Wildflowers) NeighbourUpdateTick(pos, _ cube.Pos, tx *world.Tx) {
	if !supportsVegetation(w, tx.Block(pos.Side(cube.FaceDown))) {
		breakBlock(w, pos, tx)
	}
}

// HasLiquidDrops ...
func (Wildflowers) HasLiquidDrops() bool {
	return true
}

// BreakInfo ...
func (w Wildflowers) BreakInfo() BreakInfo {
	return newBreakInfo(0, alwaysHarvestable, nothingEffective, simpleDrops(item.NewStack(Wildflowers{}, w.AdditionalCount+1)))
}

// FlammabilityInfo ...
func (Wildflowers) FlammabilityInfo() FlammabilityInfo {
	return newFlammabilityInfo(30, 100, true)
}

// EncodeItem ...
func (Wildflowers) EncodeItem() (name string, meta int16) {
	return "minecraft:wildflowers", 0
}

// EncodeBlock ...
func (w Wildflowers) EncodeBlock() (string, map[string]any) {
	return "minecraft:wildflowers", map[string]any{"growth": int32(w.AdditionalCount), "minecraft:cardinal_direction": w.Facing.String()}
}

// allLeafLitter returns all leaf litter states.
func allLeafLitter() (b []world.Block) {
	for i := 0; i <= 7; i++ {
		for _, d := range cube.Directions() {
			b = append(b, LeafLitter{AdditionalCount: i, Facing: d})
		}
	}
	return
}

// allWildflowers returns all wildflower states.
func allWildflowers() (b []world.Block) {
	for i := 0; i <= 7; i++ {
		for _, d := range cube.Directions() {
			b = append(b, Wildflowers{AdditionalCount: i, Facing: d})
		}
	}
	return
}
