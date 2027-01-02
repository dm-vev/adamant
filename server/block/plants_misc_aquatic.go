package block

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// SeaGrassType is the type of sea grass.
type SeaGrassType struct {
	seaGrass
}

// SeaGrassDefault returns the default sea grass type.
func SeaGrassDefault() SeaGrassType {
	return SeaGrassType{0}
}

// SeaGrassDoubleBottom returns the bottom part of double sea grass.
func SeaGrassDoubleBottom() SeaGrassType {
	return SeaGrassType{1}
}

// SeaGrassDoubleTop returns the top part of double sea grass.
func SeaGrassDoubleTop() SeaGrassType {
	return SeaGrassType{2}
}

type seaGrass uint8

// Uint8 returns the sea grass type as a uint8.
func (s seaGrass) Uint8() uint8 {
	return uint8(s)
}

// String returns the sea grass type as a string.
func (s seaGrass) String() string {
	switch s {
	case 0:
		return "default"
	case 1:
		return "double_bot"
	case 2:
		return "double_top"
	}
	panic("unknown sea grass type")
}

// SeaGrass is a plant that grows underwater.
type SeaGrass struct {
	empty
	transparent
	sourceWaterDisplacer

	Type SeaGrassType
}

// SideClosed never closes a side. Together with sourceWaterDisplacer it makes
// the seagrass a block that holds water, as SeagrassBlock.canPlaceLiquid is
// false: no liquid flows into the cell of a seagrass and removes it.
func (SeaGrass) SideClosed(cube.Pos, cube.Pos, *world.Tx) bool {
	return false
}

// ReplaceableBy reports whether b may replace seagrass. Liquids are handled by
// sourceWaterDisplacer so flowing water and lava do not displace the plant.
func (SeaGrass) ReplaceableBy(b world.Block) bool {
	_, liquid := b.(world.Liquid)
	return !liquid
}

// NeighbourUpdateTick ...
func (s SeaGrass) NeighbourUpdateTick(pos, _ cube.Pos, tx *world.Tx) {
	if !s.canSurvive(pos, tx) {
		breakBlock(s, pos, tx)
	}
}

func (s SeaGrass) canSurvive(pos cube.Pos, tx *world.Tx) bool {
	liquid, _ := tx.Liquid(pos)
	if !isSourceWater(liquid) {
		return false
	}
	below := pos.Side(cube.FaceDown)
	if s.Type == SeaGrassDoubleTop() {
		return tx.Block(below) == (SeaGrass{Type: SeaGrassDoubleBottom()})
	}
	if s.Type == SeaGrassDoubleBottom() && tx.Block(pos.Side(cube.FaceUp)) != (SeaGrass{Type: SeaGrassDoubleTop()}) {
		return false
	}
	return tx.Block(below).Model().FaceSolid(below, cube.FaceUp, tx)
}

// UseOnBlock ...
func (s SeaGrass) UseOnBlock(pos cube.Pos, face cube.Face, _ mgl64.Vec3, tx *world.Tx, user item.User, ctx *item.UseContext) bool {
	if s.Type != SeaGrassDefault() {
		return false
	}
	pos, _, used := firstReplaceable(tx, pos, face, s)
	if !used || !s.canSurvive(pos, tx) {
		return false
	}

	place(tx, pos, s, user, ctx)
	return placed(ctx)
}

// BreakInfo ...
func (s SeaGrass) BreakInfo() BreakInfo {
	return newBreakInfo(0, alwaysHarvestable, nothingEffective, s.drops)
}

// drops ports the loot tables of seagrass and tall seagrass, whose
// tool/can_shear condition leaves a plant that breaks by hand, by a neighbour
// update or by an explosion without a drop. Shears take one seagrass from a
// seagrass and two from either half of a tall seagrass.
func (s SeaGrass) drops(t item.Tool, _ []item.Enchantment) []item.Stack {
	if t.ToolType() != item.TypeShears {
		return nil
	}
	count := 1
	if s.Type != SeaGrassDefault() {
		count = 2
	}
	return []item.Stack{item.NewStack(SeaGrass{Type: SeaGrassDefault()}, count)}
}

// EncodeItem ...
func (SeaGrass) EncodeItem() (name string, meta int16) {
	return "minecraft:seagrass", 0
}

// EncodeBlock ...
func (s SeaGrass) EncodeBlock() (name string, properties map[string]any) {
	return "minecraft:seagrass", map[string]any{"sea_grass_type": s.Type.String()}
}

// allSeaGrass returns all sea grass states.
func allSeaGrass() (b []world.Block) {
	for _, t := range []SeaGrassType{SeaGrassDefault(), SeaGrassDoubleBottom(), SeaGrassDoubleTop()} {
		b = append(b, SeaGrass{Type: t})
	}
	return
}

// UnderwaterTorch is a torch that can be placed underwater.
type UnderwaterTorch struct {
	transparent
	empty

	// Facing is the direction from the torch to the block.
	Facing cube.Face
}

// BreakInfo ...
func (t UnderwaterTorch) BreakInfo() BreakInfo {
	return newBreakInfo(0, alwaysHarvestable, nothingEffective, oneOf(UnderwaterTorch{}))
}

// LightEmissionLevel ...
func (UnderwaterTorch) LightEmissionLevel() uint8 {
	return 14
}

// UseOnBlock ...
func (t UnderwaterTorch) UseOnBlock(pos cube.Pos, face cube.Face, _ mgl64.Vec3, tx *world.Tx, user item.User, ctx *item.UseContext) bool {
	pos, face, used := firstReplaceable(tx, pos, face, t)
	if !used {
		return false
	}
	if face == cube.FaceDown {
		return false
	}
	liquid, ok := tx.Liquid(pos)
	if !ok {
		return false
	}
	if _, ok := liquid.(Water); !ok {
		return false
	}
	if !tx.Block(pos.Side(face.Opposite())).Model().FaceSolid(pos.Side(face.Opposite()), face, tx) {
		return false
	}
	t.Facing = face.Opposite()

	place(tx, pos, t, user, ctx)
	return placed(ctx)
}

// NeighbourUpdateTick ...
func (t UnderwaterTorch) NeighbourUpdateTick(pos, _ cube.Pos, tx *world.Tx) {
	if !tx.Block(pos.Side(t.Facing)).Model().FaceSolid(pos.Side(t.Facing), t.Facing.Opposite(), tx) {
		breakBlock(t, pos, tx)
		return
	}
	liquid, ok := tx.Liquid(pos)
	if !ok {
		breakBlock(t, pos, tx)
		return
	}
	if _, ok := liquid.(Water); !ok {
		breakBlock(t, pos, tx)
	}
}

// HasLiquidDrops ...
func (UnderwaterTorch) HasLiquidDrops() bool {
	return true
}

// EncodeItem ...
func (UnderwaterTorch) EncodeItem() (name string, meta int16) {
	return "minecraft:underwater_torch", 0
}

// EncodeBlock ...
func (t UnderwaterTorch) EncodeBlock() (name string, properties map[string]any) {
	var face string
	if t.Facing == cube.FaceDown {
		face = "top"
	} else if t.Facing == unknownFace {
		face = "unknown"
	} else {
		face = t.Facing.String()
	}
	return "minecraft:underwater_torch", map[string]any{"torch_facing_direction": face}
}

// allUnderwaterTorches returns all underwater torch states.
func allUnderwaterTorches() (b []world.Block) {
	for _, face := range cube.Faces() {
		if face == cube.FaceUp {
			face = unknownFace
		}
		b = append(b, UnderwaterTorch{Facing: face})
	}
	return
}
