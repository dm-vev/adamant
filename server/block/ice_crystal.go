package block

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

var hashIceCrystal = NextHash()

// IceCrystal is a decorative glowing ice crystal block introduced in the Deep
// Freeze update (Bedrock 1.26.70 / Java 26.4). It emits light level 4 and
// attaches to any sturdy block face.
type IceCrystal struct {
	transparent
	sourceWaterDisplacer

	// Facing is the direction the crystal points, away from its supporting face.
	Facing cube.Face
}

// LightEmissionLevel returns 4.
func (IceCrystal) LightEmissionLevel() uint8 {
	return 4
}

// Model returns the collision box oriented along the crystal's facing.
func (c IceCrystal) Model() world.BlockModel { return iceCrystalModel{c} }

// SideClosed lets water flow around the crystal.
func (IceCrystal) SideClosed(cube.Pos, cube.Pos, *world.Tx) bool { return false }

// BreakInfo returns mining info matching ice: ice crystals only drop with Silk Touch.
func (IceCrystal) BreakInfo() BreakInfo {
	return newBreakInfo(0.5, alwaysHarvestable, pickaxeEffective, silkTouchOnlyDrop(IceCrystal{Facing: cube.FaceUp})).withBlastResistance(0.5)
}

// UseOnBlock places the ice crystal pointing away from the clicked face when supported.
func (c IceCrystal) UseOnBlock(pos cube.Pos, face cube.Face, _ mgl64.Vec3, tx *world.Tx, user item.User, ctx *item.UseContext) bool {
	pos, face, used := firstReplaceable(tx, pos, face, c)
	if !used {
		return false
	}
	c.Facing = face
	if !c.supported(pos, tx) {
		return false
	}
	place(tx, pos, c, user, ctx)
	return placed(ctx)
}

// NeighbourUpdateTick breaks the crystal when its supporting face is no longer sturdy.
func (c IceCrystal) NeighbourUpdateTick(pos, _ cube.Pos, tx *world.Tx) {
	if !c.supported(pos, tx) {
		breakBlock(c, pos, tx)
	}
}

// supported reports whether the block behind the crystal presents a solid face.
func (c IceCrystal) supported(pos cube.Pos, tx *world.Tx) bool {
	support := pos.Side(c.Facing.Opposite())
	return tx.Block(support).Model().FaceSolid(support, c.Facing, tx)
}

// EncodeItem ...
func (IceCrystal) EncodeItem() (name string, meta int16) {
	return "minecraft:ice_crystal", 0
}

// EncodeBlock ...
func (c IceCrystal) EncodeBlock() (string, map[string]any) {
	return "minecraft:ice_crystal", map[string]any{"minecraft:block_face": c.Facing.String()}
}

// Hash ...
func (c IceCrystal) Hash() (uint64, uint64) {
	return hashIceCrystal, uint64(c.Facing)
}

// allIceCrystals returns all 6 Bedrock ice crystal states.
func allIceCrystals() (blocks []world.Block) {
	for _, face := range cube.Faces() {
		blocks = append(blocks, IceCrystal{Facing: face})
	}
	return
}

// iceCrystalModel is the collision shape of an ice crystal, matching a cluster
// of width 10 and height 7 pixels extending from its supporting face.
type iceCrystalModel struct{ c IceCrystal }

func (m iceCrystalModel) BBox(cube.Pos, world.BlockSource) []cube.BBox {
	const half, height = 10.0 / 32, 7.0 / 16
	box := cube.Box(0.5-half, 0, 0.5-half, 0.5+half, height, 0.5+half)
	switch m.c.Facing {
	case cube.FaceDown:
		box = cube.Box(0.5-half, 1-height, 0.5-half, 0.5+half, 1, 0.5+half)
	case cube.FaceNorth:
		box = cube.Box(0.5-half, 0.5-half, 1-height, 0.5+half, 0.5+half, 1)
	case cube.FaceSouth:
		box = cube.Box(0.5-half, 0.5-half, 0, 0.5+half, 0.5+half, height)
	case cube.FaceWest:
		box = cube.Box(1-height, 0.5-half, 0.5-half, 1, 0.5+half, 0.5+half)
	case cube.FaceEast:
		box = cube.Box(0, 0.5-half, 0.5-half, height, 0.5+half, 0.5+half)
	}
	return []cube.BBox{box}
}

func (iceCrystalModel) FaceSolid(cube.Pos, cube.Face, world.BlockSource) bool { return false }

var _ world.NeighbourUpdateTicker = IceCrystal{}

// init registers all 6 ice crystal states and its block item.
func init() {
	registerAll(allIceCrystals())
	world.RegisterItem(IceCrystal{})
}
