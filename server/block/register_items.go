package block

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

// registerItemsAirToCalcite registers the items of blocks from air to calcite.
func registerItemsAirToCalcite() {
	world.RegisterItem(Air{})
	world.RegisterItem(StrawBed{})
	world.RegisterItem(Amethyst{})
	world.RegisterItem(AncientDebris{})
	world.RegisterItem(Andesite{Polished: true})
	world.RegisterItem(Andesite{})
	world.RegisterItem(Azalea{})
	world.RegisterItem(Bamboo{})
	world.RegisterItem(BambooBlock{})
	world.RegisterItem(BambooBlock{Stripped: true})
	world.RegisterItem(BambooMosaic{})
	for _, b := range allTreeSaplings() {
		s := b.(TreeSapling)
		if s.Stage == 0 && s.Age == 0 && !s.Hanging {
			world.RegisterItem(s)
		}
	}
	world.RegisterItem(Barrel{})
	world.RegisterItem(Barrier{})
	world.RegisterItem(Allow{})
	world.RegisterItem(BorderBlock{})
	world.RegisterItem(Basalt{Polished: true})
	world.RegisterItem(Basalt{})
	world.RegisterItem(Beacon{})
	world.RegisterItem(Bedrock{})
	world.RegisterItem(BeetrootSeeds{})
	world.RegisterItem(BlastFurnace{})
	world.RegisterItem(BlueIce{})
	world.RegisterItem(Ice{})
	world.RegisterItem(Bone{})
	world.RegisterItem(Bookshelf{})
	world.RegisterItem(Bell{})
	world.RegisterItem(Beehive{})
	world.RegisterItem(BeeNest{})
	world.RegisterItem(BrewingStand{})
	world.RegisterItem(Bricks{})
	world.RegisterItem(BrownMushroom{})
	world.RegisterItem(Bush{})
	world.RegisterItem(BuddingAmethyst{})
	for stage := range 4 {
		world.RegisterItem(AmethystCluster{Stage: stage, Facing: cube.FaceUp})
	}
	world.RegisterItem(PointedDripstone{})
	world.RegisterItem(SulfurSpike{})
	world.RegisterItem(BigDripleaf{Head: true})
	world.RegisterItem(SmallDripleaf{})
	world.RegisterItem(TorchflowerCrop{})
	world.RegisterItem(PitcherCrop{})
	world.RegisterItem(PitcherPlant{})
	world.RegisterItem(Scaffolding{})
	world.RegisterItem(SnifferEgg{})
	world.RegisterItem(FrogSpawn{})
	world.RegisterItem(ShelfMushroom{})
	world.RegisterItem(NewPotentSulfur())
	world.RegisterItem(RedShrub{})
	world.RegisterItem(Cactus{})
	world.RegisterItem(CactusFlower{})
	world.RegisterItem(Cake{})
	world.RegisterItem(Calcite{})
}

// registerItemsCarrotToShulkerBoxes registers the items of blocks from carrots to shulker boxes.
func registerItemsCarrotToShulkerBoxes() {
	world.RegisterItem(Carrot{})
	world.RegisterItem(Cinnabar{})
	world.RegisterItem(Cinnabar{Chiseled: true})
	world.RegisterItem(CinnabarBricks{})
	world.RegisterItem(PolishedCinnabar{})
	world.RegisterItem(IronChain{})
	world.RegisterItem(Chest{})
	world.RegisterItem(TrappedChest{})
	world.RegisterItem(ChorusFlower{})
	world.RegisterItem(ChorusPlant{})
	world.RegisterItem(ChiseledQuartz{})
	world.RegisterItem(NewChiseledBookshelf())
	world.RegisterItem(Crafter{Facing: cube.FaceDown, Top: cube.FaceEast})
	world.RegisterItem(Clay{})
	world.RegisterItem(ClientRequestPlaceholderBlock{})
	world.RegisterItem(Coal{})
	world.RegisterItem(CopperTorch{})
	world.RegisterItem(Cobblestone{Mossy: true})
	world.RegisterItem(Cobblestone{})
	world.RegisterItem(CocoaBean{})
	world.RegisterItem(Composter{})
	world.RegisterItem(CraftingTable{})
	world.RegisterItem(CartographyTable{})
	world.RegisterItem(Camera{})
	world.RegisterItem(ChemicalHeat{})
	world.RegisterItem(DeadBush{})
	world.RegisterItem(Deny{})
	world.RegisterItem(DeprecatedAnvil{})
	world.RegisterItem(DeprecatedPurpurBlock1{})
	world.RegisterItem(DeprecatedPurpurBlock2{})
	world.RegisterItem(DeepslateBricks{Cracked: true})
	world.RegisterItem(DeepslateBricks{})
	world.RegisterItem(DeepslateTiles{Cracked: true})
	world.RegisterItem(DeepslateTiles{})
	world.RegisterItem(Diamond{})
	world.RegisterItem(Diorite{Polished: true})
	world.RegisterItem(Diorite{})
	world.RegisterItem(DirtWithRoots{})
	world.RegisterItem(DirtPath{})
	world.RegisterItem(Dirt{Coarse: true})
	world.RegisterItem(Dirt{})
	world.RegisterItem(Dispenser{})
	world.RegisterItem(Dropper{})
	world.RegisterItem(SweetBerries{})
	world.RegisterItem(CreakingHeart{Axis: cube.Y})
	for _, waxed := range []bool{false, true} {
		for _, oxidation := range OxidationTypes() {
			world.RegisterItem(CopperBulb{Oxidation: oxidation, Waxed: waxed})
		}
	}
	world.RegisterItem(DragonEgg{})
	world.RegisterItem(DriedKelp{})
	world.RegisterItem(DriedGhast{})
	world.RegisterItem(Dripstone{})
	world.RegisterItem(Emerald{})
	world.RegisterItem(EnchantingTable{})
	world.RegisterItem(Eyeblossom{Open: false})
	world.RegisterItem(Eyeblossom{Open: true})
	world.RegisterItem(EndBricks{})
	world.RegisterItem(EndPortalFrame{})
	world.RegisterItem(EndRod{})
	world.RegisterItem(EndStone{})
	world.RegisterItem(MobSpawner{})
	world.RegisterItem(Vault{})
	world.RegisterItem(TrialSpawner{})
	world.RegisterItem(EnderChest{})
	for _, t := range ShulkerBoxTypes() {
		world.RegisterItem(ShulkerBox{Type: t})
	}
}

// registerItemsFarmlandToObsidian registers the items of blocks from farmland to obsidian.
func registerItemsFarmlandToObsidian() {
	world.RegisterItem(Farmland{})
	world.RegisterItem(FletchingTable{})
	world.RegisterItem(FloweringAzalea{})
	world.RegisterItem(Furnace{})
	world.RegisterItem(FireflyBush{})
	world.RegisterItem(GlassPane{})
	world.RegisterItem(Glass{})
	world.RegisterItem(Glowstone{})
	world.RegisterItem(GlowingObsidian{})
	world.RegisterItem(Gold{})
	world.RegisterItem(GoldenDandelion{})
	world.RegisterItem(Granite{Polished: true})
	world.RegisterItem(Granite{})
	world.RegisterItem(Grass{})
	world.RegisterItem(Gravel{})
	world.RegisterItem(HangingRoots{})
	world.RegisterItem(Mycelium{})
	world.RegisterItem(Grindstone{})
	world.RegisterItem(HayBale{})
	world.RegisterItem(HardenedGlass{})
	world.RegisterItem(HardenedGlassPane{})
	world.RegisterItem(Honeycomb{})
	world.RegisterItem(HoneyBlock{})
	world.RegisterItem(Hopper{})
	world.RegisterItem(Conduit{})
	world.RegisterItem(InfoUpdate{})
	world.RegisterItem(InfoUpdate2{})
	world.RegisterItem(InfestedStone{})
	world.RegisterItem(InfestedCobblestone{})
	for _, t := range StoneBricksTypes() {
		world.RegisterItem(InfestedStoneBricks{Type: t})
	}
	world.RegisterItem(InfestedDeepslate{})
	world.RegisterItem(InvisibleBedrock{})
	world.RegisterItem(IronBars{})
	world.RegisterItem(Iron{})
	world.RegisterItem(ItemFrame{Glowing: true})
	world.RegisterItem(ItemFrame{})
	world.RegisterItem(Jukebox{})
	world.RegisterItem(Kelp{})
	world.RegisterItem(LeafLitter{})
	world.RegisterItem(Ladder{})
	world.RegisterItem(Lapis{})
	world.RegisterItem(Lectern{})
	world.RegisterItem(Lever{})
	world.RegisterItem(TripwireHook{})
	world.RegisterItem(LilyPad{})
	world.RegisterItem(Lodestone{})
	world.RegisterItem(Magma{})
	world.RegisterItem(LegacyStonecutter{})
	world.RegisterItem(LitPumpkin{})
	world.RegisterItem(Loom{})
	world.RegisterItem(MelonSeeds{})
	world.RegisterItem(Melon{})
	world.RegisterItem(MangroveRoots{})
	world.RegisterItem(MossCarpet{})
	world.RegisterItem(MossBlock{})
	world.RegisterItem(MudBricks{})
	world.RegisterItem(MuddyMangroveRoots{})
	world.RegisterItem(Mud{})
	world.RegisterItem(NetherBrickFence{})
	world.RegisterItem(NetherGoldOre{})
	world.RegisterItem(NetherQuartzOre{})
	world.RegisterItem(NetherSprouts{})
	world.RegisterItem(CrimsonRoots{})
	world.RegisterItem(Fungus{})
	world.RegisterItem(WarpedRoots{})
	world.RegisterItem(Fungus{Warped: true})
	world.RegisterItem(NetherReactor{})
	world.RegisterItem(NetherWartBlock{Warped: true})
	world.RegisterItem(NetherWartBlock{})
	world.RegisterItem(NetherWart{})
	world.RegisterItem(Netherite{})
	world.RegisterItem(Netherrack{})
	world.RegisterItem(Nylium{Warped: false})
	world.RegisterItem(Nylium{Warped: true})
	world.RegisterItem(Note{Pitch: 24})
	world.RegisterItem(Obsidian{Crying: true})
	world.RegisterItem(Obsidian{})
}

// registerItemsPaleMossToSulfur registers the items of blocks from pale hanging moss to polished sulfur.
func registerItemsPaleMossToSulfur() {
	world.RegisterItem(PaleHangingMoss{})
	world.RegisterItem(PaleMossBlock{})
	world.RegisterItem(PaleMossCarpet{})
	world.RegisterItem(PackedIce{})
	world.RegisterItem(PackedMud{})
	world.RegisterItem(PinkPetals{})
	world.RegisterItem(Podzol{})
	world.RegisterItem(PolishedBlackstoneBrick{Cracked: true})
	world.RegisterItem(PolishedBlackstoneBrick{})
	world.RegisterItem(Potato{})
	world.RegisterItem(Reserved6{})
	world.RegisterItem(ResinClump{})
	world.RegisterItem(PumpkinSeeds{})
	world.RegisterItem(Pumpkin{Carved: true})
	world.RegisterItem(Pumpkin{})
	world.RegisterItem(PurpurPillar{})
	world.RegisterItem(Purpur{})
	world.RegisterItem(QuartzBricks{})
	world.RegisterItem(QuartzPillar{})
	world.RegisterItem(Quartz{Smooth: true})
	world.RegisterItem(Quartz{})
	world.RegisterItem(RawCopper{})
	world.RegisterItem(RawGold{})
	world.RegisterItem(RawIron{})
	world.RegisterItem(SuspiciousSand{})
	world.RegisterItem(SuspiciousGravel{})
	for mode := CommandBlockImpulse; mode <= CommandBlockChain; mode++ {
		world.RegisterItem(CommandBlock{Mode: mode})
	}
	world.RegisterItem(ReinforcedDeepslate{})
	world.RegisterItem(RedMushroom{})
	world.RegisterItem(ResinBricks{Chiseled: true})
	world.RegisterItem(ResinBricks{})
	world.RegisterItem(Resin{})
	world.RegisterItem(RespawnAnchor{})
	world.RegisterItem(Sand{Red: true})
	world.RegisterItem(Sand{})
	world.RegisterItem(SeaGrass{Type: SeaGrassDefault()})
	world.RegisterItem(SeaLantern{})
	world.RegisterItem(SeaPickle{})
	world.RegisterItem(Sculk{})
	world.RegisterItem(SculkVein{})
	world.RegisterItem(SculkCatalyst{})
	world.RegisterItem(GlowLichen{})
	world.RegisterItem(SculkSensor{})
	world.RegisterItem(CalibratedSculkSensor{})
	world.RegisterItem(SculkShrieker{})
	for _, m := range ShelfMaterials() {
		world.RegisterItem(Shelf{Material: m})
	}
	world.RegisterItem(Shroomlight{})
	world.RegisterItem(Slime{})
	world.RegisterItem(SmithingTable{})
	world.RegisterItem(Smoker{})
	world.RegisterItem(SmoothBasalt{})
	world.RegisterItem(Snow{})
	world.RegisterItem(SnowLayer{Layers: 1})
	world.RegisterItem(SoulSand{})
	world.RegisterItem(SoulSoil{})
	world.RegisterItem(Sponge{Wet: true})
	world.RegisterItem(Sponge{})
	world.RegisterItem(SporeBlossom{})
	world.RegisterItem(Stonecutter{})
	world.RegisterItem(Stone{Smooth: true})
	world.RegisterItem(Stone{})
	world.RegisterItem(SugarCane{})
	world.RegisterItem(Sulfur{})
	world.RegisterItem(Sulfur{Chiseled: true})
	world.RegisterItem(SulfurBricks{})
	world.RegisterItem(PolishedSulfur{})
}

// registerItemsTargetToFern registers the items of blocks from targets to ferns.
func registerItemsTargetToFern() {
	world.RegisterItem(Target{})
	world.RegisterItem(TNT{})
	world.RegisterItem(TallDryGrass{})
	world.RegisterItem(Terracotta{})
	world.RegisterItem(TintedGlass{})
	world.RegisterItem(Torchflower{})
	world.RegisterItem(UnderwaterTNT{})
	world.RegisterItem(Tuff{})
	world.RegisterItem(Tuff{Chiseled: true})
	world.RegisterItem(TuffBricks{})
	world.RegisterItem(TuffBricks{Chiseled: true})
	world.RegisterItem(PolishedTuff{})
	world.RegisterItem(StructureVoid{})
	world.RegisterItem(StructureBlock{})
	world.RegisterItem(Jigsaw{})
	world.RegisterItem(UnknownBlock{})
	world.RegisterItem(UnderwaterTorch{})
	world.RegisterItem(WeepingVines{})
	world.RegisterItem(Vines{})
	world.RegisterItem(TwistingVines{})
	world.RegisterItem(Web{})
	world.RegisterItem(WheatSeeds{})
	world.RegisterItem(Wildflowers{})
	world.RegisterItem(DecoratedPot{})
	world.RegisterItem(ShortGrass{})
	world.RegisterItem(ShortDryGrass{})
	world.RegisterItem(Fern{})
}

// registerRedstoneAndBucketItems registers the items of redstone components, rails, pistons, buckets and cauldrons.
func registerRedstoneAndBucketItems() {
	world.RegisterItem(RedstoneWire{})
	world.RegisterItem(RedstoneTorch{})
	world.RegisterItem(RedstoneRepeater{})
	world.RegisterItem(RedstoneComparator{})
	world.RegisterItem(RedstoneLamp{})
	world.RegisterItem(RedstoneBlock{})
	world.RegisterItem(Observer{})
	world.RegisterItem(DaylightDetector{})
	for _, t := range PressurePlateTypes() {
		world.RegisterItem(PressurePlate{Type: t})
	}
	for _, t := range ButtonTypes() {
		world.RegisterItem(Button{Type: t})
	}
	world.RegisterItem(Rail{})
	world.RegisterItem(PoweredRail{})
	world.RegisterItem(DetectorRail{})
	world.RegisterItem(ActivatorRail{})
	world.RegisterItem(Piston{Sticky: false})
	world.RegisterItem(Piston{Sticky: true})
	world.RegisterItem(item.Bucket{Content: item.LiquidBucketContent(Lava{})})
	world.RegisterItem(item.Bucket{Content: item.LiquidBucketContent(Water{})})
	world.RegisterItem(item.Bucket{Content: item.MilkBucketContent()})
	world.RegisterItem(item.Bucket{Content: item.SolidBucketContent(PowderSnow{})})
	world.RegisterItem(Cauldron{})
}

// registerVariantItems registers the items of blocks by their variants: light, coral, sandstone, stone bricks, anvils, colours, woods, leaves, ores, fire and elements.
func registerVariantItems() {
	for _, b := range allLight() {
		world.RegisterItem(b.(world.Item))
	}
	for _, c := range allCoral() {
		world.RegisterItem(c.(world.Item))
	}
	for _, c := range allCoralBlocks() {
		world.RegisterItem(c.(world.Item))
	}
	for _, t := range SandstoneTypes() {
		world.RegisterItem(Sandstone{Type: t, Red: true})
		world.RegisterItem(Sandstone{Type: t})
	}
	for _, s := range allStoneBricks() {
		world.RegisterItem(s.(world.Item))
	}
	for _, t := range AnvilTypes() {
		world.RegisterItem(Anvil{Type: t})
	}
	for _, c := range item.Colours() {
		world.RegisterItem(Bed{Colour: c})
		world.RegisterItem(Banner{Colour: c})
		world.RegisterItem(Carpet{Colour: c})
		world.RegisterItem(ConcretePowder{Colour: c})
		world.RegisterItem(Concrete{Colour: c})
		world.RegisterItem(GlazedTerracotta{Colour: c})
		world.RegisterItem(StainedGlassPane{Colour: c})
		world.RegisterItem(StainedGlass{Colour: c})
		world.RegisterItem(StainedTerracotta{Colour: c})
		world.RegisterItem(Wool{Colour: c})
	}
	for _, w := range WoodTypes() {
		if w != BambooWood() {
			world.RegisterItem(Log{Wood: w, Stripped: true})
			world.RegisterItem(Log{Wood: w})
			world.RegisterItem(Wood{Wood: w, Stripped: true})
			world.RegisterItem(Wood{Wood: w})
		}
		world.RegisterItem(HangingSign{Wood: w})
		world.RegisterItem(Planks{Wood: w})
		world.RegisterItem(Sign{Wood: w})
		world.RegisterItem(WoodDoor{Wood: w})
		world.RegisterItem(WoodFenceGate{Wood: w})
		world.RegisterItem(WoodFence{Wood: w})
		world.RegisterItem(WoodTrapdoor{Wood: w})
	}
	for _, t := range LeavesTypes() {
		world.RegisterItem(Leaves{Type: t, Persistent: true})
	}
	for _, ore := range OreTypes() {
		world.RegisterItem(CoalOre{Type: ore})
		world.RegisterItem(CopperOre{Type: ore})
		world.RegisterItem(DiamondOre{Type: ore})
		world.RegisterItem(EmeraldOre{Type: ore})
		world.RegisterItem(GoldOre{Type: ore})
		world.RegisterItem(IronOre{Type: ore})
		world.RegisterItem(LapisOre{Type: ore})
		world.RegisterItem(RedstoneOre{Type: ore})
	}
	for _, f := range FireTypes() {
		world.RegisterItem(Lantern{Type: f})
		world.RegisterItem(Torch{Type: f})
		world.RegisterItem(Campfire{Type: f})
	}
	for _, e := range allElements() {
		world.RegisterItem(e.(world.Item))
	}
}

// registerItemsColouredTorchesToDeepslate registers the items of coloured torches, coral fans, mushroom blocks and the blocks of colours, candles, flowers, prismarine, nether bricks, froglights, skulls, slabs, walls, stairs, blackstone and deepslate.
func registerItemsColouredTorchesToDeepslate() {
	world.RegisterItem(ColoredTorch{Colour: BlueTorch()})
	world.RegisterItem(ColoredTorch{Colour: GreenTorch()})
	world.RegisterItem(ColoredTorch{Colour: PurpleTorch()})
	world.RegisterItem(ColoredTorch{Colour: RedTorch()})
	world.RegisterItem(CoralFan{Type: TubeCoral(), Axis: cube.Z})
	world.RegisterItem(CoralFan{Type: BrainCoral(), Axis: cube.Z})
	world.RegisterItem(CoralFan{Type: BubbleCoral(), Axis: cube.Z})
	world.RegisterItem(CoralFan{Type: FireCoral(), Axis: cube.Z})
	world.RegisterItem(CoralFan{Type: HornCoral(), Axis: cube.Z})
	world.RegisterItem(CoralFan{Type: TubeCoral(), Dead: true, Axis: cube.Z})
	world.RegisterItem(CoralFan{Type: BrainCoral(), Dead: true, Axis: cube.Z})
	world.RegisterItem(CoralFan{Type: BubbleCoral(), Dead: true, Axis: cube.Z})
	world.RegisterItem(CoralFan{Type: FireCoral(), Dead: true, Axis: cube.Z})
	world.RegisterItem(CoralFan{Type: HornCoral(), Dead: true, Axis: cube.Z})
	world.RegisterItem(HugeMushroomBlock{Kind: BrownMushroomBlock()})
	world.RegisterItem(HugeMushroomBlock{Kind: RedMushroomBlock()})
	world.RegisterItem(HugeMushroomBlock{Kind: MushroomStemBlock()})
	for _, c := range item.Colours() {
		world.RegisterItem(HardenedStainedGlass{Colour: c})
		world.RegisterItem(HardenedStainedGlassPane{Colour: c})
	}
	for _, variant := range candleVariants() {
		world.RegisterItem(Candle{Colour: variant.Colour, Coloured: variant.Coloured})
	}
	for _, f := range FlowerTypes() {
		world.RegisterItem(Flower{Type: f})
	}
	for _, f := range DoubleFlowerTypes() {
		world.RegisterItem(DoubleFlower{Type: f})
	}
	for _, g := range DoubleTallGrassTypes() {
		world.RegisterItem(DoubleTallGrass{Type: g})
	}
	for _, p := range PrismarineTypes() {
		world.RegisterItem(Prismarine{Type: p})
	}
	for _, t := range NetherBricksTypes() {
		world.RegisterItem(NetherBricks{Type: t})
	}
	for _, t := range FroglightTypes() {
		world.RegisterItem(Froglight{Type: t})
	}
	for _, s := range SkullTypes() {
		world.RegisterItem(Skull{Type: s})
	}
	for _, t := range SlabBlocks() {
		world.RegisterItem(Slab{Block: t})
	}
	for _, t := range WallBlocks() {
		world.RegisterItem(Wall{Block: t})
	}
	for _, s := range StairsBlocks() {
		world.RegisterItem(Stairs{Block: s})
	}
	for _, t := range BlackstoneTypes() {
		world.RegisterItem(Blackstone{Type: t})
	}
	for _, t := range DeepslateTypes() {
		world.RegisterItem(Deepslate{Type: t})
	}
}

// registerIronAndCopperItems registers the items of iron doors and trapdoors, flower pots and copper blocks.
func registerIronAndCopperItems() {
	world.RegisterItem(IronDoor{})
	world.RegisterItem(IronTrapdoor{})
	world.RegisterItem(FlowerPot{})
	for _, o := range OxidationTypes() {
		world.RegisterItem(LightningRod{Facing: cube.FaceUp, Oxidation: o})
		world.RegisterItem(LightningRod{Facing: cube.FaceUp, Oxidation: o, Waxed: true})
		world.RegisterItem(CopperBars{Oxidation: o})
		world.RegisterItem(CopperBars{Oxidation: o, Waxed: true})
		world.RegisterItem(CopperChain{Oxidation: o})
		world.RegisterItem(CopperChain{Oxidation: o, Waxed: true})
		world.RegisterItem(CopperDoor{Oxidation: o})
		world.RegisterItem(CopperDoor{Oxidation: o, Waxed: true})
		world.RegisterItem(CopperGolemStatue{Oxidation: o})
		world.RegisterItem(CopperGolemStatue{Oxidation: o, Waxed: true})
		world.RegisterItem(CopperGrate{Oxidation: o})
		world.RegisterItem(CopperGrate{Oxidation: o, Waxed: true})
		world.RegisterItem(CopperLantern{Oxidation: o})
		world.RegisterItem(CopperLantern{Oxidation: o, Waxed: true})
		world.RegisterItem(CopperTrapdoor{Oxidation: o})
		world.RegisterItem(CopperTrapdoor{Oxidation: o, Waxed: true})

		for _, c := range CopperTypes() {
			world.RegisterItem(Copper{Type: c, Oxidation: o})
			world.RegisterItem(Copper{Type: c, Oxidation: o, Waxed: true})
		}
	}
	for _, item := range allCopperChestItems() {
		world.RegisterItem(item)
	}
}
