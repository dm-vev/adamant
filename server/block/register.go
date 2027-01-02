package block

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
)

//go:generate go run register_generate.go

// Register blocks before items. Keep both init functions in this file to
// preserve their order relative to the other package initialisers.
func init() {
	registerBlockHooks()
	registerBlocksAirToInfestedCobblestone()
	registerBlocksSnowLayersToPolishedTuff()
	registerBlocksSuspiciousToWeb()
	registerOres()
	registerStatesAnvilsToLooms()
	registerStatesMelonStemsToChiseledBookshelves()
	registerCopperAndTrialStates()
	registerRedstoneStates()
}

func init() {
	registerItemsAirToCalcite()
	registerItemsCarrotToShulkerBoxes()
	registerItemsFarmlandToObsidian()
	registerItemsPaleMossToSulfur()
	registerItemsTargetToFern()
	registerRedstoneAndBucketItems()
	registerVariantItems()
	registerItemsColouredTorchesToDeepslate()
	registerIronAndCopperItems()
}

// registerBlockHooks registers the functions the world calls to place fire and destroy blocks.
func registerBlockHooks() {
	world.RegisterFirePlacer(placeItemFire)
	world.RegisterBlockDestroyer(func(tx *world.Tx, pos cube.Pos, drops bool) {
		if b := tx.Block(pos); drops {
			breakBlock(b, pos, tx)
		} else {
			breakBlockNoDrops(b, pos, tx)
		}
	})
}

func registerAll(blocks []world.Block) {
	for _, b := range blocks {
		world.RegisterBlock(b)
	}
}
