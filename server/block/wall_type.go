package block

import "github.com/dm-vev/adamant/server/world"

// WallBlocks returns a list of all possible blocks for a wall.
func WallBlocks() []world.Block {
	return []world.Block{
		Andesite{},
		Blackstone{Type: PolishedBlackstone()},
		Blackstone{},
		Bricks{},
		Calcite{},
		Cinnabar{},
		CinnabarBricks{},
		Cobblestone{Mossy: true},
		Cobblestone{},
		DeepslateBricks{},
		DeepslateTiles{},
		Deepslate{Type: CobbledDeepslate()},
		Deepslate{Type: PolishedDeepslate()},
		Diorite{},
		EndBricks{},
		Granite{},
		MudBricks{},
		NetherBricks{Type: RedNetherBricks()},
		NetherBricks{},
		PackedIceBricks{},
		PolishedBlackstoneBrick{},
		PolishedCalcite{},
		PolishedCalciteBricks{},
		PolishedCinnabar{},
		PolishedSulfur{},
		PolishedTuff{},
		Prismarine{},
		ResinBricks{},
		Sandstone{Red: true},
		Sandstone{},
		SnowBricks{},
		StoneBricks{Type: MossyStoneBricks()},
		StoneBricks{},
		Sulfur{},
		SulfurBricks{},
		Tuff{},
		TuffBricks{},
	}
}
