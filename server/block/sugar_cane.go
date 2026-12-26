package block

import (
	"math/rand/v2"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// SugarCane is a plant block that generates naturally near water.
type SugarCane struct {
	empty
	transparent

	// Age is the growth state of sugar cane. Values range from 0 to 15.
	Age int
}

// UseOnBlock ensures the placement of the block is OK.
func (c SugarCane) UseOnBlock(pos cube.Pos, face cube.Face, _ mgl64.Vec3, tx *world.Tx, user item.User, ctx *item.UseContext) (used bool) {
	pos, _, used = firstReplaceable(tx, pos, face, c)
	if !used {
		return false
	}
	if !c.canGrowHere(pos, tx, true) {
		return false
	}

	c.Age = 0
	place(tx, pos, c, user, ctx)
	return placed(ctx)
}

// NeighbourUpdateTick ...
func (c SugarCane) NeighbourUpdateTick(pos, _ cube.Pos, tx *world.Tx) {
	if !c.canGrowHere(pos, tx, true) {
		breakBlock(c, pos, tx)
	}
}

// RandomTick ...
func (c SugarCane) RandomTick(pos cube.Pos, tx *world.Tx, _ *rand.Rand) {
	if !c.canGrowHere(pos, tx, true) {
		breakBlock(c, pos, tx)
		return
	}
	if c.Age < 15 {
		c.Age++
	} else if c.Age == 15 {
		c.Age = 0
		up := pos.Side(cube.FaceUp)
		if !up.OutOfBounds(tx.Range()) {
			if _, ok := tx.Block(up).(Air); ok {
				height := 1
				for {
					if _, ok := tx.Block(pos.Sub(cube.Pos{0, height})).(SugarCane); !ok {
						break
					}
					height++
				}
				if height < 3 && c.canGrowHere(up, tx, true) {
					tx.SetBlock(up, SugarCane{}, nil)
				}
			}
		}
	}
	tx.SetBlock(pos, c, nil)
}

// canGrowHere implements logic to check if sugar cane can live/grow here.
func (c SugarCane) canGrowHere(pos cube.Pos, tx *world.Tx, recursive bool) bool {
	if _, ok := tx.Block(pos.Side(cube.FaceDown)).(SugarCane); ok && recursive {
		return c.canGrowHere(pos.Side(cube.FaceDown), tx, recursive)
	}

	if supportsVegetation(c, tx.Block(pos.Sub(cube.Pos{0, 1}))) {
		for _, face := range cube.HorizontalFaces() {
			if liquid, ok := tx.Liquid(pos.Side(face).Side(cube.FaceDown)); ok {
				if _, ok := liquid.(Water); ok {
					return true
				}
			}
		}
	}
	return false
}

// HasLiquidDrops ...
func (c SugarCane) HasLiquidDrops() bool {
	return true
}

// BreakInfo ...
func (c SugarCane) BreakInfo() BreakInfo {
	return newBreakInfo(0, alwaysHarvestable, nothingEffective, oneOf(SugarCane{}))
}

// EncodeItem ...
func (c SugarCane) EncodeItem() (name string, meta int16) {
	return "minecraft:sugar_cane", 0
}

// EncodeBlock ...
func (c SugarCane) EncodeBlock() (name string, properties map[string]any) {
	return "minecraft:reeds", map[string]any{"age": int32(c.Age)}
}

// allSugarCane returns all possible states of a sugar cane block.
func allSugarCane() (b []world.Block) {
	for i := 0; i < 16; i++ {
		b = append(b, SugarCane{Age: i})
	}
	return
}
