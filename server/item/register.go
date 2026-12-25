package item

import (
	"github.com/dm-vev/adamant/server/item/potion"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
)

// noinspection SpellCheckingInspection
func init() {
	registerItemsAmethystShardToGoldenHorseArmour()
	registerItemsGoldenAppleToWrittenBook()
	registerItemVariants()
}

// registerItemsAmethystShardToGoldenHorseArmour registers the items from amethyst shards to golden horse armour, with bundles, harnesses, cushions and buckets of mobs.
func registerItemsAmethystShardToGoldenHorseArmour() {
	world.RegisterItem(AmethystShard{})
	world.RegisterItem(Apple{})
	world.RegisterItem(Bundle{})
	for _, colour := range Colours() {
		world.RegisterItem(Bundle{Colour: colour, Dyed: true})
		world.RegisterItem(Harness{Colour: colour})
		world.RegisterItem(Cushion{Colour: colour})
	}
	world.RegisterItem(ArmadilloScute{})
	world.RegisterItem(WolfArmor{})
	world.RegisterItem(ArmourStand{})
	world.RegisterItem(Painting{})
	world.RegisterItem(Arrow{})
	world.RegisterItem(BakedPotato{})
	world.RegisterItem(Beef{Cooked: true})
	world.RegisterItem(Beef{})
	world.RegisterItem(BeetrootSoup{})
	world.RegisterItem(Beetroot{})
	world.RegisterItem(BlazePowder{})
	world.RegisterItem(BlazeRod{})
	world.RegisterItem(BreezeRod{})
	world.RegisterItem(BoneMeal{})
	world.RegisterItem(Bone{})
	world.RegisterItem(BookAndQuill{})
	world.RegisterItem(Book{})
	world.RegisterItem(BottleOfEnchanting{})
	world.RegisterItem(Bowl{})
	world.RegisterItem(Bow{})
	world.RegisterItem(Bread{})
	world.RegisterItem(Brick{})
	world.RegisterItem(Bucket{})
	for _, entity := range []string{"minecraft:axolotl", "minecraft:sulfur_cube", "minecraft:tadpole"} {
		world.RegisterItem(MobBucket{Entity: entity})
	}
	for _, entity := range []string{"minecraft:cod", "minecraft:pufferfish", "minecraft:salmon", "minecraft:tropical_fish"} {
		world.RegisterItem(FishBucket{MobBucket: MobBucket{Entity: entity}})
	}
	world.RegisterItem(CarrotOnAStick{})
	world.RegisterItem(Charcoal{})
	world.RegisterItem(Chicken{Cooked: true})
	world.RegisterItem(Chicken{})
	world.RegisterItem(ClayBall{})
	world.RegisterItem(Brush{})
	world.RegisterItem(Clock{})
	world.RegisterItem(Coal{})
	world.RegisterItem(Cod{Cooked: true})
	world.RegisterItem(Cod{})
	world.RegisterItem(Compass{})
	world.RegisterItem(Compass{TrackingHandle: 1})
	world.RegisterItem(ChorusFruit{})
	world.RegisterItem(Cookie{})
	world.RegisterItem(CopperIngot{})
	world.RegisterItem(CopperHorseArmour{})
	world.RegisterItem(CopperNugget{})
	world.RegisterItem(Crossbow{})
	world.RegisterItem(Diamond{})
	world.RegisterItem(DiamondHorseArmour{})
	world.RegisterItem(NetheriteHorseArmour{})
	world.RegisterItem(DiscFragment{})
	world.RegisterItem(DragonBreath{})
	world.RegisterItem(EndCrystal{})
	world.RegisterItem(DriedKelp{})
	world.RegisterItem(EchoShard{})
	world.RegisterItem(Egg{})
	world.RegisterItem(Egg{Variant: EggBlue})
	world.RegisterItem(Egg{Variant: EggBrown})
	world.RegisterItem(Elytra{})
	world.RegisterItem(EmptyMap{})
	world.RegisterItem(EmptyMap{Locator: true})
	world.RegisterItem(Emerald{})
	world.RegisterItem(EnchantedApple{})
	world.RegisterItem(EnchantedBook{})
	world.RegisterItem(EnderEye{})
	world.RegisterItem(EnderPearl{})
	world.RegisterItem(Feather{})
	world.RegisterItem(FermentedSpiderEye{})
	world.RegisterItem(FireCharge{})
	world.RegisterItem(Firework{})
	world.RegisterItem(FlintAndSteel{})
	world.RegisterItem(Flint{})
	world.RegisterItem(GhastTear{})
	world.RegisterItem(GlassBottle{})
	world.RegisterItem(GlisteringMelonSlice{})
	world.RegisterItem(GlowstoneDust{})
	world.RegisterItem(GlowBerries{})
	world.RegisterItem(GoldIngot{})
	world.RegisterItem(GoldNugget{})
	world.RegisterItem(GoldenHorseArmour{})
}

// registerItemsGoldenAppleToWrittenBook registers the items from golden apples to written books, with boats, nautilus armour and tools.
func registerItemsGoldenAppleToWrittenBook() {
	world.RegisterItem(GoldenApple{})
	world.RegisterItem(GoldenCarrot{})
	world.RegisterItem(Gunpowder{})
	world.RegisterItem(HoneyBottle{})
	world.RegisterItem(FishingRod{})
	world.RegisterItem(HeartOfTheSea{})
	world.RegisterItem(HeavyCore{})
	world.RegisterItem(KnowledgeBook{})
	world.RegisterItem(FilledMap{})
	world.RegisterItem(NameTag{})
	world.RegisterItem(Honeycomb{})
	world.RegisterItem(InkSac{Glowing: true})
	world.RegisterItem(InkSac{})
	world.RegisterItem(IronIngot{})
	world.RegisterItem(IronNugget{})
	world.RegisterItem(IronHorseArmour{})
	world.RegisterItem(LapisLazuli{})
	world.RegisterItem(Leather{})
	world.RegisterItem(Lead{})
	world.RegisterItem(LeatherHorseArmour{})
	world.RegisterItem(MagmaCream{})
	world.RegisterItem(Mace{})
	world.RegisterItem(Minecart{})
	world.RegisterItem(MinecartChest{})
	world.RegisterItem(MinecartHopper{})
	world.RegisterItem(MinecartTNT{})
	world.RegisterItem(MinecartCommandBlock{})
	for _, variant := range BoatVariants() {
		world.RegisterItem(Boat{Variant: variant})
		world.RegisterItem(ChestBoat{Variant: variant})
	}
	world.RegisterItem(MelonSlice{})
	world.RegisterItem(MushroomStew{})
	world.RegisterItem(Mutton{Cooked: true})
	world.RegisterItem(Mutton{})
	world.RegisterItem(NautilusShell{})
	for material := NautilusArmorCopper; material <= NautilusArmorNetherite; material++ {
		world.RegisterItem(NautilusArmor{Material: material})
	}
	world.RegisterItem(NetherBrick{})
	world.RegisterItem(NetherQuartz{})
	world.RegisterItem(NetherStar{})
	world.RegisterItem(NetheriteIngot{})
	world.RegisterItem(NetheriteScrap{})
	world.RegisterItem(OminousBottle{})
	world.RegisterItem(TrialKey{})
	world.RegisterItem(OminousTrialKey{})
	world.RegisterItem(Paper{})
	world.RegisterItem(PhantomMembrane{})
	world.RegisterItem(PoisonousPotato{})
	world.RegisterItem(PoppedChorusFruit{})
	world.RegisterItem(Porkchop{Cooked: true})
	world.RegisterItem(Porkchop{})
	world.RegisterItem(PrismarineCrystals{})
	world.RegisterItem(PrismarineShard{})
	world.RegisterItem(Pufferfish{})
	world.RegisterItem(PumpkinPie{})
	world.RegisterItem(Saddle{})
	world.RegisterItem(RabbitFoot{})
	world.RegisterItem(RabbitHide{})
	world.RegisterItem(RabbitStew{})
	world.RegisterItem(Rabbit{Cooked: true})
	world.RegisterItem(Rabbit{})
	world.RegisterItem(RawCopper{})
	world.RegisterItem(RawGold{})
	world.RegisterItem(RawIron{})
	world.RegisterItem(RecoveryCompass{})
	world.RegisterItem(ResinBrick{})
	world.RegisterItem(RottenFlesh{})
	world.RegisterItem(Salmon{Cooked: true})
	world.RegisterItem(Salmon{})
	world.RegisterItem(Scute{})
	world.RegisterItem(Shears{})
	world.RegisterItem(Shield{})
	world.RegisterItem(ShulkerShell{})
	world.RegisterItem(Slimeball{})
	world.RegisterItem(String{})
	world.RegisterItem(Snowball{})
	world.RegisterItem(IceBall{})
	world.RegisterItem(WindCharge{})
	world.RegisterItem(SpiderEye{})
	world.RegisterItem(Spyglass{})
	world.RegisterItem(Stick{})
	world.RegisterItem(Sugar{})
	world.RegisterItem(Totem{})
	world.RegisterItem(TropicalFish{})
	world.RegisterItem(TurtleShell{})
	world.RegisterItem(Trident{})
	for _, t := range ToolTiers() {
		world.RegisterItem(Spear{Tier: t})
	}
	world.RegisterItem(WarpedFungusOnAStick{})
	world.RegisterItem(Wheat{})
	world.RegisterItem(WrittenBook{})
}

// registerItemVariants registers the items of each variant: spawn eggs, armour, smithing templates, banner patterns, dyes, goat horns, potions, tools, music discs, stews and pottery sherds.
func registerItemVariants() {
	for _, entity := range spawnEggEntities {
		world.RegisterItem(SpawnEgg{Entity: entity})
	}
	for _, t := range ArmourTiers() {
		world.RegisterItem(Helmet{Tier: t})
		world.RegisterItem(Chestplate{Tier: t})
		world.RegisterItem(Leggings{Tier: t})
		world.RegisterItem(Boots{Tier: t})
	}
	for _, t := range SmithingTemplates() {
		world.RegisterItem(SmithingTemplate{Template: t})
	}
	for _, pattern := range BannerPatterns() {
		world.RegisterItem(BannerPattern{Type: pattern})
	}
	for _, c := range Colours() {
		world.RegisterItem(Dye{Colour: c})
		world.RegisterItem(FireworkStar{FireworkExplosion: FireworkExplosion{Colour: c}})
	}
	for _, horn := range sound.GoatHorns() {
		world.RegisterItem(GoatHorn{Type: horn})
	}
	for i, p := range potion.All() {
		if i > 4 {
			world.RegisterItem(Arrow{Tip: p})
		}
		world.RegisterItem(LingeringPotion{Type: p})
		world.RegisterItem(SplashPotion{Type: p})
		world.RegisterItem(Potion{Type: p})
	}
	for _, t := range ToolTiers() {
		world.RegisterItem(Pickaxe{Tier: t})
		world.RegisterItem(Axe{Tier: t})
		world.RegisterItem(Shovel{Tier: t})
		world.RegisterItem(Sword{Tier: t})
		world.RegisterItem(Hoe{Tier: t})
	}
	for _, disc := range sound.MusicDiscs() {
		world.RegisterItem(MusicDisc{DiscType: disc})
	}
	for _, stew := range StewTypes() {
		world.RegisterItem(SuspiciousStew{Type: stew})
	}
	for _, sherd := range SherdTypes() {
		world.RegisterItem(PotterySherd{Type: sherd})
	}
}
