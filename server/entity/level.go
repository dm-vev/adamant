package entity

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/world"
)

func mobGriefingDisabled(tx *world.Tx) bool {
	return !tx.World().GameRuleBool("mob_griefing")
}

// brightOutside ports Level.isBrightOutside: the sky darkening from the
// time of day, rain and thunder stays below 4.
func brightOutside(tx *world.Tx) bool {
	return tx.World().Dimension().TimeCycle() && !tx.IsDarkOutside()
}

// seaLevel ports Level.getSeaLevel: the sea level of the noise settings of
// the dimension.
func seaLevel(tx *world.Tx) int {
	switch tx.World().Dimension() {
	case world.Nether:
		return 32
	case world.End:
		return 0
	}
	return 63
}

// difficultyID is Difficulty.getId.
func difficultyID(d world.Difficulty) int {
	switch d {
	case world.DifficultyEasy:
		return 1
	case world.DifficultyNormal:
		return 2
	case world.DifficultyHard:
		return 3
	}
	return 0
}

// blockShape returns the source shape metadata of the block at pos.
func blockShape(tx *world.Tx, pos cube.Pos) (gamedata.GenerationShape, bool) {
	id, err := tx.BlockStateID(pos)
	if err != nil {
		return gamedata.GenerationShape{}, false
	}
	shape, err := gamedata.BlockGenerationShapeID(id)
	return shape, err == nil
}
