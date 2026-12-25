# Item audit against Java 26.3

Every Java 26.3 item is checked against Adamant by hand: its components (dumped from the mapped Java runtime by the local item audit) and, for items with a class of their own, the Java class's behaviour. Combat stays as Bedrock has it and is not compared. Block items take their behaviour from their blocks, which are a separate audit.

Java has 1,658 items: 1,038 plain `BlockItem`s, 257 plain `Item`s whose behaviour lies in their components, and the item classes below.

## Components

Compared for all items: `max_stack_size`, `max_damage`, `enchantable`, `compostable`, `use_cooldown`, `damage_resistant`, `consumable` and its `onConsumeEffects`, `cooking_fuel` and the cooking recipes.

| Finding | Fixed |
|---|---|
| Cakes stacked to 64 and name tags to 1 | Cakes stack to 1, name tags to 64 |
| Bow 385, crossbow 464, elytra 433, fishing rod and flint and steel 65, turtle shell 276 durability | Java's 384, 465, 432, 64, 64 and 275 |
| Netherite ingots, scrap and blocks and ancient debris burned as items | Fire-resistant, as their `damage_resistant` for `is_fire` |
| 41 composting chances wrong or missing (saplings, sugar cane, vines, mushroom blocks, moss, glow lichen, cake and others could not be composted; chorus plants and grass blocks could) | Generated from the `compostable` components; an empty composter always takes a layer, as `ContextIntProviders.compostable` |
| Golden apples stacked absorption up to 16 | Absorption is raised to `max(current, 4 × level)` whenever the effect is added, as `AbsorptionMobEffect.onEffectStarted` |
| Enchanted golden apples gave 30 s of Regeneration II, pufferfish Nausea II | 20 s of Regeneration II, Nausea I |
| Chorus fruit teleported to block centres within ±8 by its own rules | `TeleportRandomlyConsumeEffect`: 16 attempts at a random point within 8 blocks, clamped to the logical height (128 in the Nether), dropping onto `entities_can_teleport_to` blocks clear of collisions and liquid, dismounting first |
| Suspicious sand and gravel and command blocks were no registered items; Java `light`, `spawner` and `dirt_path` did not resolve | Registered; resolved to `light_block_15`, `mob_spawner` and `grass_path` |
| Cooking recipes and fuels | See [Furnaces and cooking recipes](verification.md#furnaces-and-cooking-recipes) |

Items Java has and Bedrock does not: `debug_stick`, `furnace_minecart`, `test_block`, `test_instance_block`.

## Engine fixes found on the way

- A pitch of exactly 90° (looking straight down) wrapped to −90°, so view vectors pointed straight up; only pitches out of range now wrap.
- `Tx.DestroyBlock` ports `Level.destroyBlock` and `Tx.PlaceFire` ports `BaseFireBlock.canBePlacedAt` for items, which cannot reach the block package.
- A usable item whose use does nothing, such as a milk bucket, is consumed instead of doing nothing.

## Item classes

| Class | Items | Status |
|---|---:|---|
| ArmorStandItem | 1 | Ported `useOn`: no placement on the bottom face, the stand stands on the floor of the placed block (it floated half a block up), the box must be clear of blocks and entities, yaw rounds to 45° facing the player (it was negated), and the stack's custom name is applied as `createDefaultStackConfig` |
| ArrowItem, TippedArrowItem, SpectralArrowItem | 3 | combat: skipped |
| BannerItem | 16 | block placement: covered by the block audit |
| BoatItem | 22 | Ported `use`: the boat goes where the player's view first meets a block outline or liquid surface (it went to a block centre beside the clicked face), faces as the player does (the yaw was negated), is refused when the player is inside an entity or the boat would collide, and also places from a click into the air, as onto water. Custom names apply |
| BoneMealItem | 1 | Ported `useOn` and `growWaterPlant`: on a sturdy face beside water, seagrass, and in warm oceans corals, grow around. The blocks follow `BonemealableBlock`: weeping, twisting and cave vines, kelp (it stopped at age 25 and grew from the clicked block), pale hanging moss and moss carpet (whose placement now computes its sides and topper as `MossyCarpetBlock`), mangrove leaves, netherrack, rooted dirt, seagrass and dry grass took no bone meal; flowers and sugar cane, which are no bonemealables in Java, did |
| BottleItem | 1 | Ported `use`: past dragon's breath, the bottle fills from the water source the player's view meets (`Fluid.SOURCE_ONLY`), also from a click into the air or through water onto the floor, with the bottle fill sound and a `fluid_pickup` game event; flowing water no longer fills it. Dispensers fill from a water source in front |
| BowItem, CrossbowItem, TridentItem, MaceItem, ShieldItem | 5 | combat: skipped |
| BrushItem | 1 | Matches: 200-tick use, a stroke every 10 ticks from the fifth, durability only on completed brushing |
| BucketItem, SolidBucketItem, MobBucketItem | 11 | Ported `use` and `emptyContents`: the view ray picks the target (sources only for an empty bucket, none for a filled one), water goes into a block that takes it or beside the block looked at, never into a replaced plant, which now breaks with its drops; sneaking places beside; water evaporates in the Nether; `fluid_place`/`fluid_pickup` game events. Mob buckets empty their water (they never did: the water lookup failed) and spawn the mob standing on the placed block's floor with the stack's name, playing only their own sound; fish buckets can no longer be eaten. Dispensers empty and fill as `DispensibleContainerItem` |
| BundleItem | 17 | Ported `BundleContents` weights: shulker boxes no longer fit (`canFitInsideContainerItems`), a hive with bees fills the bundle; using a bundle throws out the whole selected stack (`removeOne`), not one item. The Bedrock bundle screen stays client-driven |
| CompassItem | 1 | Matches through Bedrock's position tracking: lodestones link compasses, a missing lodestone reports its target as not found |
| CushionItem | 16 | Ported `useOn` and `Cushion.canBePlacedAt`/`wouldSurviveAt`: an anchor within 1/64 below, covered only when every block in the box suffocates (any overlap refused before), not buried; cauldrons, hoppers and composters are clicked on their collision shape; the cushion faces the nearest cardinal direction and takes the stack's name |
| DiscFragmentItem | 1 | Tooltip only |
| DoubleHighBlockItem | 29 | block placement: covered by the block audit |
| DyeItem | 16 | Ported `interactLivingEntity` and `tryApplyToSign`: sheep take a dye only alive, unsheared and of another colour, with the dye sound and an update to viewers; signs and hanging signs only when not waxed and the facing side has text, with the dye sound and a `block_change` game event |
| EggItem, SnowballItem | 4 | Ported `spawnProjectileFromRotation` for every thrown item (also ender pearls, bottles o' enchanting and splash and lingering potions): 0.1 below the eyes, Java's uncertainty spread and the thrower's movement; bottles o' enchanting fly at 0.7 (0.6) and potions use Java's −20° pitch offset instead of an approximation. Snowballs deal 3 to blazes. Eggs hatch as `ThrownEgg` |
| EmptyMapItem, MapItem | 18 | Matches: a map centred on the player at scale 0 with the cartography sound; maps keep Java's colours and native persistence |
| EndCrystalItem | 1 | Ported `useOn`: the crystal stands on the floor of the block above (it floated half a block up), with an `entity_place` game event; obsidian or bedrock, an air block above and no entity in the two blocks |
| EnderEyeItem | 1 | Matches: frames take eyes and complete portals, eyes fly to the nearest `eye_of_ender_located` structure within 100 chunks from mid-height; now with a `projectile_shoot` game event. Bedrock has no launch sound and plays the throw |
| EnderpearlItem | 1 | Ported `ThrownEnderpearl.onHit`: the owner arrives where the pearl was when its tick began, not at the hit point inside the block, only when alive and not asleep; only player owners take the 5 fall damage and may leave an endermite, 5% of the time where monsters spawn outside Peaceful, at their own position |
| ExperienceBottleItem | 1 | Experience is `3 + nextInt(5) + nextInt(5)`, not uniform over 3–11 |
| FireChargeItem | 1 | Ported with flint and steel: lights what it lights, otherwise places fire beside the clicked face only where `BaseFireBlock.canBePlacedAt` allows (a sturdy floor, a neighbour that burns or a Nether portal frame; it placed fire in any air), soul fire on soul sand and soil, with a `block_place` game event |
| FireworkRocketItem | 1 | Ported `useOn`/`use`: a gliding player clicking a block boosts instead of launching; the rocket starts 0.15 off the clicked face rising at 0.05 with Java's drift; its lifetime is `10 × (flight + 1) + nextInt(6) + nextInt(7)` ticks. Boosting stays client-driven, as Bedrock does it |
| FishingRodItem | 1 | Ported with `FishingHook`: the hook leaves 0.3 beside the eyes at Java's launch speed, flies until it hooks a mob or item or lands in water, then bobs on the surface; fish are lured for 100–600 ticks less 100 a Lure level (rain speeds, covered sky slows), approach for 20–80 and nibble for 20–40; open water is checked over Java's 5×5×4 layers; the hook goes when the owner stops holding a rod or is 32 blocks away. Retrieving pulls hooked entities, lands the catch towards the player with 1–6 experience at the player and wears the rod by 5, 3, 1 or 2; casting no longer costs durability. Catches never landed before: the loot context lacked the hook, so the open-water predicate failed |
| FlintAndSteelItem | 1 | As fire charges, and a use that does nothing costs no durability |
| FoodOnAStickItem | 2 | Matches: boosts the pig or strider ridden for 7 or 1 durability and leaves a fishing rod when broken |
| GameMasterBlockItem | 7 | Command, structure and jigsaw blocks are placed only by operators in creative mode, as `canUseGameMasterBlocks`; command blocks face the placer as BDS places them (they always faced down). Structure blocks keep BDS's Save default rather than Java's Load |
| GlowInkSacItem, InkSacItem | 2 | As dye: not on waxed signs or empty sides, with their sounds and a `block_change` game event |
| HangingEntityItem, ItemFrameItem | 3 | Paintings pick a fitting variant on a horizontal face, now with an `entity_place` game event. Item frames are Bedrock blocks, not entities |
| HangingSignItem | 13 | block placement: covered by the block audit |
| HoneycombItem | 1 | Waxes copper and signs with the wax-on event and a `block_change` game event |
| InstrumentItem | 1 | Goat horns play with their 7 s cooldown and now emit `instrument_play`, so sculk sensors and wardens hear them |
| KnowledgeBookItem | 1 | Unlocks its recipes through Bedrock's recipe unlocking |
| LeadItem | 1 | Ported `bindPlayerMobs`: gathers the mobs the player leads within a 32 block cube around the fence (±7 before), reuses the fence's knot instead of adding another, ties only mobs within the 12 block snap distance, with the knot sound and a `block_attach` game event |
| MinecartItem | 6 | Carts start 1/16 above the rail, half a block higher on slopes (they started half a block too high), with the stack's name and an `entity_place` game event |
| NameTagItem | 1 | Matches |
| PlaceOnWaterBlockItem | 2 | Ported: lily pads and frogspawn go above the water source the player looks at, also from a click into the air; they need a source below (flowing water counted), and lily pads also sit on ice and frosted ice |
| PlayerHeadItem | 1 | block placement: covered by the block audit |
| PotionItem, SplashPotionItem, LingeringPotionItem | 3 | done: water on convertible_to_mud makes mud; throws at -20 pitch, 0.5 power; splash scales by box distance and drops effects of 20 ticks or less; clouds (only of potions with effects) form at the hit entity's feet, wait 10 ticks, reach mobs whose box meets them, apply every 5 ticks with a 1 s reapplication delay, a quarter of lasting durations and half-strength instant effects; exploding creepers leave a cloud of their effects |
| ScaffoldingBlockItem | 1 | done: placement context ported with the block |
| ShearsItem | 1 | done: trims growing plant tips to max age first; wears on instant-break blocks except fire |
| SmithingTemplateItem | 19 | done: plain material; behaviour lives in the smithing recipes |
| SpawnEggItem | 88 | done: spawns in a clicked block without collision or beside the face, dropped by getYOffset; air use spawns in a liquid source; peaceful refuses notInPeaceful types; own-type clicks spawn offspring (breeding offspring, Age -24000 or IsBaby), zombie loot pickup and fox trust; dispensers spawn in front; the mob plays its ambient sound on spawn |
| SpyglassItem | 1 | Bedrock: the client zooms and plays the sounds |
| StandingAndWallBlockItem | 33 | block placement: covered by the block audit |
| WindChargeItem | 1 | combat projectile: behaviour only |
| WritableBookItem, WrittenBookItem | 2 | Bedrock: the client edits books; the server keeps the protocol's 50 pages of 256 bytes |

## Delta in Java 26.4 / 26.4.1 (The Deep Freeze)

Automated registry diff between `java_26.3_export.json` (`26.3`, protocol `777`, world version `5023`, data pack `121`, resource pack `97`, `35,723` block states) and `java_26.4.1_export.json` (`26.4.1`, protocol `779`, world version `5141`, data pack `129`, resource pack `104`, `37,840` block states). Compared with `java_26.4_export.json` (`26.4`, protocol `778`, world version `5136`), `26.4.1` differs only in `version`, `protocol_version`, `world_version`, and `synchronized_registries`. This section records the export delta only; per-class behaviour auditing for the new items has not yet been performed.

### Registry summary

| Registry | Source | 26.3 | 26.4.1 | Delta |
|---|---|---:|---:|---|
| `minecraft:item` | static | 1,658 | 1,686 | +28 / -0 |
| `minecraft:block` | static | 1,286 | 1,311 | +25 / -0 |
| `minecraft:entity_type` | static | 161 | 163 | +2 / -0 |
| `minecraft:worldgen/biome` | synchronized | 67 | 68 | +1 / -0 |
| `minecraft:dispense_behavior` | synchronized (new) | 0 | 27 | +27 / -0 |
| `minecraft:block_sound_set` | synchronized (new) | 0 | 138 | +138 / -0 |
| `minecraft:data_component_type` | static | 122 | 123 | +1 / -0 |
| `minecraft:mob_effect` | static | 40 | 41 | +1 / -0 |
| `minecraft:potion` | static | 46 | 48 | +2 / -0 |
| `minecraft:menu` | static | 25 | 26 | +1 / -0 |
| `minecraft:particle_type` | static | 128 | 128 | +1 / -1 |
| `minecraft:fluid` | static | 5 | 3 | +0 / -2 |
| `minecraft:sound_event` | static | 1,991 | 2,049 | +59 / -1 |
| `minecraft:command_argument_type` | static | 62 | 63 | +9 / -8 |
| `minecraft:block_transformer` | synchronized | 3 | 4 | +1 / -0 |
| `minecraft:jukebox_song` | synchronized | 22 | 23 | +1 / -0 |
| `minecraft:sulfur_cube_archetype` | synchronized | 12 | 13 | +1 / -0 |

Synchronized registries grew from `32` to `34` (`minecraft:block_sound_set` and `minecraft:dispense_behavior`), and tag registries grew from `15` to `16` (`minecraft:block_sound_set`). `entity_data_serializers` stayed at `44`.

### Items (+28)

`minecraft:brittle_ice`, `minecraft:calcite_pillar`, `minecraft:calcite_slab`, `minecraft:calcite_stairs`, `minecraft:calcite_wall`, `minecraft:chiseled_packed_ice`, `minecraft:chiseled_soulshale`, `minecraft:frostbite_spawn_egg`, `minecraft:ice_ball`, `minecraft:ice_crystal`, `minecraft:icicle`, `minecraft:music_disc_flurry`, `minecraft:packed_ice_brick_slab`, `minecraft:packed_ice_brick_stairs`, `minecraft:packed_ice_brick_wall`, `minecraft:packed_ice_bricks`, `minecraft:polished_calcite`, `minecraft:polished_calcite_brick_slab`, `minecraft:polished_calcite_brick_stairs`, `minecraft:polished_calcite_brick_wall`, `minecraft:polished_calcite_bricks`, `minecraft:polished_calcite_slab`, `minecraft:polished_calcite_stairs`, `minecraft:polished_calcite_wall`, `minecraft:snow_brick_slab`, `minecraft:snow_brick_stairs`, `minecraft:snow_brick_wall`, `minecraft:snow_bricks`.

### Blocks (+25)

All 28 added items except `minecraft:frostbite_spawn_egg`, `minecraft:ice_ball`, and `minecraft:music_disc_flurry`.

### Entities, biomes, components, effects, menus, fluids, particles, and misc

- **`minecraft:entity_type` (+2):** `minecraft:frostbite`, `minecraft:ice_ball`.
- **`minecraft:worldgen/biome` (+1):** `minecraft:ice_caves`.
- **`minecraft:data_component_type` (+1):** `minecraft:dispense_behavior`.
- **`minecraft:mob_effect` (+1):** `minecraft:freezing`.
- **`minecraft:potion` (+2):** `minecraft:freezing`, `minecraft:long_freezing`.
- **`minecraft:menu` (+1):** `minecraft:jukebox`.
- **`minecraft:particle_type` (+1 / -1):** added `minecraft:freezing`; removed `minecraft:item_snowball`.
- **`minecraft:fluid` (-2):** removed `minecraft:flowing_lava`, `minecraft:flowing_water`.
- **`minecraft:block_transformer` (+1):** `minecraft:honeycomb`.
- **`minecraft:jukebox_song` (+1):** `minecraft:flurry`.
- **`minecraft:sulfur_cube_archetype` (+1):** `minecraft:cold`.
- **`minecraft:command_argument_type` (+9 / -8):** added `minecraft:bool`, `minecraft:double`, `minecraft:float`, `minecraft:greedy_string`, `minecraft:integer`, `minecraft:long`, `minecraft:pattern`, `minecraft:quoted_string`, `minecraft:word`; removed `brigadier:bool`, `brigadier:double`, `brigadier:float`, `brigadier:integer`, `brigadier:long`, `brigadier:string`, `minecraft:resource_key`, `minecraft:resource_or_tag_key`.

### New synchronized registries

- **`minecraft:dispense_behavior` (27 entries):** `minecraft:armor_stand`, `minecraft:boat`, `minecraft:bone_meal`, `minecraft:brush`, `minecraft:carved_pumpkin`, `minecraft:chest`, `minecraft:default`, `minecraft:default_projectile`, `minecraft:dropper`, `minecraft:empty_bucket`, `minecraft:equipment`, `minecraft:filled_bucket`, `minecraft:fire_charge`, `minecraft:firework_rocket`, `minecraft:flint_and_steel`, `minecraft:glass_bottle`, `minecraft:glowstone`, `minecraft:honeycomb`, `minecraft:minecart`, `minecraft:potion`, `minecraft:shears`, `minecraft:shulker_box`, `minecraft:spawn_egg`, `minecraft:thrown_potion`, `minecraft:tnt`, `minecraft:wind_charge`, `minecraft:wither_skeleton_skull`.
- **`minecraft:block_sound_set` (138 entries):** `minecraft:amethyst_block`, `minecraft:amethyst_cluster`, `minecraft:ancient_debris`, `minecraft:anvil`, `minecraft:azalea`, `minecraft:azalea_leaves`, `minecraft:bamboo`, `minecraft:bamboo_sapling`, `minecraft:bamboo_wood`, `minecraft:bamboo_wood_hanging_sign`, `minecraft:basalt`, `minecraft:big_dripleaf`, `minecraft:blue_ice`, `minecraft:bone_block`, `minecraft:brittle_ice`, `minecraft:cactus_flower`, `minecraft:calcite`, `minecraft:candle`, `minecraft:cave_vines`, `minecraft:chain`, `minecraft:cherry_leaves`, `minecraft:cherry_sapling`, `minecraft:cherry_wood`, `minecraft:cherry_wood_hanging_sign`, `minecraft:chiseled_bookshelf`, `minecraft:chiseled_soulshale`, `minecraft:cinnabar`, `minecraft:cobweb`, `minecraft:copper`, `minecraft:copper_bulb`, `minecraft:copper_golem_statue`, `minecraft:copper_grate`, `minecraft:coral_block`, `minecraft:creaking_heart`, `minecraft:crop`, `minecraft:decorated_pot`, `minecraft:decorated_pot_cracked`, `minecraft:deepslate`, `minecraft:deepslate_bricks`, `minecraft:deepslate_tiles`, `minecraft:dried_ghast`, `minecraft:dripstone_block`, `minecraft:fire`, `minecraft:flowering_azalea`, `minecraft:froglight`, `minecraft:frogspawn`, `minecraft:frosted_ice`, `minecraft:fungus`, `minecraft:gilded_blackstone`, `minecraft:glass`, `minecraft:glow_lichen`, `minecraft:grass`, `minecraft:gravel`, `minecraft:hanging_roots`, `minecraft:hanging_sign`, `minecraft:hard_crop`, `minecraft:heavy_core`, `minecraft:honey_block`, `minecraft:ice`, `minecraft:ice_crystal`, `minecraft:icicle`, `minecraft:iron`, `minecraft:ladder`, `minecraft:lantern`, `minecraft:large_amethyst_bud`, `minecraft:leaf_litter`, `minecraft:lily_pad`, `minecraft:lodestone`, `minecraft:mangrove_roots`, `minecraft:medium_amethyst_bud`, `minecraft:metal`, `minecraft:moss`, `minecraft:moss_carpet`, `minecraft:mud`, `minecraft:mud_bricks`, `minecraft:muddy_mangrove_roots`, `minecraft:nether_bricks`, `minecraft:nether_gold_ore`, `minecraft:nether_ore`, `minecraft:nether_sprouts`, `minecraft:nether_wart`, `minecraft:nether_wood`, `minecraft:nether_wood_hanging_sign`, `minecraft:netherite_block`, `minecraft:netherrack`, `minecraft:nylium`, `minecraft:packed_ice`, `minecraft:packed_mud`, `minecraft:pink_petals`, `minecraft:pointed_dripstone`, `minecraft:polished_deepslate`, `minecraft:polished_tuff`, `minecraft:poplar_leaves`, `minecraft:potent_sulfur`, `minecraft:powder_snow`, `minecraft:red_shrub`, `minecraft:resin`, `minecraft:resin_bricks`, `minecraft:rooted_dirt`, `minecraft:roots`, `minecraft:sand`, `minecraft:scaffolding`, `minecraft:sculk`, `minecraft:sculk_catalyst`, `minecraft:sculk_sensor`, `minecraft:sculk_shrieker`, `minecraft:sculk_vein`, `minecraft:shelf`, `minecraft:shelf_mushroom`, `minecraft:shroomlight`, `minecraft:slime_block`, `minecraft:small_amethyst_bud`, `minecraft:small_dripleaf`, `minecraft:snow`, `minecraft:soul_sand`, `minecraft:soul_soil`, `minecraft:spawner`, `minecraft:sponge`, `minecraft:spore_blossom`, `minecraft:stem`, `minecraft:stone`, `minecraft:straw_bed`, `minecraft:sulfur`, `minecraft:sulfur_spike`, `minecraft:suspicious_gravel`, `minecraft:suspicious_sand`, `minecraft:sweet_berry_bush`, `minecraft:trial_spawner`, `minecraft:tuff`, `minecraft:tuff_bricks`, `minecraft:vault`, `minecraft:vine`, `minecraft:wart_block`, `minecraft:weeping_vines`, `minecraft:wet_grass`, `minecraft:wet_sponge`, `minecraft:wood`, `minecraft:wool`.

### Sound events (+59 / -1)

- **Removed (1):** `minecraft:intentionally_empty`.
- **Added (59):**
  - Blocks (44): `block.{blue_ice,brittle_ice,chiseled_soulshale,frosted_ice,ice,ice_crystal,icicle,packed_ice}.{break,fall,hit,place,step}`, plus `block.brittle_ice.crack`, `block.ice.ambient`, `block.ice_crystal.ambient`, and `block.icicle.land`.
  - Entities (13): `entity.chicken_picky.step`, `entity.drowned.converted_to_zombie`, `entity.frostbite.{ambient,converted_to_zombie,death,hurt,step,throw}`, `entity.ice_ball.{break,throw}`, `entity.parrot.imitate.frostbite`, `entity.zombie.converted_to_frostbite`, `entity.zombie_nautilus.riding`.
  - Events and music (2): `event.mob_effect.freezing`, `music_disc.flurry`.
