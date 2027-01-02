package world

import (
	"strings"

	"github.com/dm-vev/adamant/server/world/chunk"
)

// nativeBlockNameOf names the native block of a Java state.
func nativeBlockNameOf(registry chunk.BlockRegistry, canonicalName string, canonicalProps map[string]any) (string, error) {
	// Available aliases also disambiguate identifiers shared by both palettes:
	// native stone_stairs are Java cobblestone_stairs, not Java stone_stairs.
	name := canonicalName
	if alias := canonicalToNativeBlockNames[canonicalName]; alias != "" && hasNativeBlock(registry, alias) {
		name = alias
	}
	for i := range blockRules {
		r := &blockRules[i]
		if r.name != nil && r.canonical(canonicalName) {
			var err error
			if name, err = r.name(registry, canonicalName, canonicalProps, name); err != nil {
				return "", err
			}
		}
	}
	return name, nil
}

// canonicalBlockOfNative names the Java block type of a native state.
func canonicalBlockOfNative(name string, properties map[string]any) string {
	for i := range blockRules {
		r := &blockRules[i]
		if r.typ != nil && r.native(name) {
			if canonicalName := r.typ(name, properties); canonicalName != "" {
				return canonicalName
			}
		}
	}
	return canonicalBaseNameOfNative(name)
}

// canonicalBaseNameOfNative names the Java block of a native block by its name
// alone.
func canonicalBaseNameOfNative(name string) string {
	if canonicalName := nativeToCanonicalBlockNames[name]; canonicalName != "" {
		return canonicalName
	}
	if wood, ok := strings.CutSuffix(name, "_standing_sign"); ok {
		if wood == "minecraft:darkoak" {
			wood = "minecraft:dark_oak"
		}
		return wood + "_sign"
	}
	if base, ok := strings.CutSuffix(name, "double_cut_copper_slab"); ok {
		return base + "cut_copper_slab"
	}
	if base, ok := strings.CutSuffix(name, "_double_slab"); ok {
		if canonicalName := nativeToCanonicalBlockNames[base+"_slab"]; canonicalName != "" {
			return canonicalName
		}
		return base + "_slab"
	}
	if strings.HasPrefix(name, "minecraft:light_block_") {
		return "minecraft:light"
	}
	return name
}

var canonicalToNativeBlockNames = map[string]string{
	"minecraft:grass_block":                  "minecraft:grass",
	"minecraft:dead_bush":                    "minecraft:deadbush",
	"minecraft:cobweb":                       "minecraft:web",
	"minecraft:lily_pad":                     "minecraft:waterlily",
	"minecraft:snow":                         "minecraft:snow_layer",
	"minecraft:moving_piston":                "minecraft:moving_block",
	"minecraft:cave_air":                     "minecraft:air",
	"minecraft:void_air":                     "minecraft:air",
	"minecraft:magma_block":                  "minecraft:magma",
	"minecraft:spawner":                      "minecraft:mob_spawner",
	"minecraft:end_stone_bricks":             "minecraft:end_bricks",
	"minecraft:piston_head":                  "minecraft:piston_arm_collision",
	"minecraft:tripwire":                     "minecraft:trip_wire",
	"minecraft:powered_rail":                 "minecraft:golden_rail",
	"minecraft:large_fern":                   "minecraft:double_plant",
	"minecraft:tall_grass":                   "minecraft:double_plant",
	"minecraft:lilac":                        "minecraft:double_plant",
	"minecraft:peony":                        "minecraft:double_plant",
	"minecraft:rose_bush":                    "minecraft:double_plant",
	"minecraft:sunflower":                    "minecraft:double_plant",
	"minecraft:torchflower":                  "minecraft:torchflower",
	"minecraft:melon":                        "minecraft:melon_block",
	"minecraft:dandelion":                    "minecraft:yellow_flower",
	"minecraft:poppy":                        "minecraft:red_flower",
	"minecraft:blue_orchid":                  "minecraft:red_flower",
	"minecraft:allium":                       "minecraft:red_flower",
	"minecraft:azure_bluet":                  "minecraft:red_flower",
	"minecraft:red_tulip":                    "minecraft:red_flower",
	"minecraft:orange_tulip":                 "minecraft:red_flower",
	"minecraft:white_tulip":                  "minecraft:red_flower",
	"minecraft:pink_tulip":                   "minecraft:red_flower",
	"minecraft:oxeye_daisy":                  "minecraft:red_flower",
	"minecraft:cornflower":                   "minecraft:red_flower",
	"minecraft:lily_of_the_valley":           "minecraft:red_flower",
	"minecraft:sugar_cane":                   "minecraft:reeds",
	"minecraft:jack_o_lantern":               "minecraft:lit_pumpkin",
	"minecraft:note_block":                   "minecraft:noteblock",
	"minecraft:wall_torch":                   "minecraft:torch",
	"minecraft:soul_wall_torch":              "minecraft:soul_torch",
	"minecraft:redstone_wall_torch":          "minecraft:redstone_torch",
	"minecraft:copper_wall_torch":            "minecraft:copper_torch",
	"minecraft:dirt_path":                    "minecraft:grass_path",
	"minecraft:terracotta":                   "minecraft:hardened_clay",
	"minecraft:snow_block":                   "minecraft:snow",
	"minecraft:attached_melon_stem":          "minecraft:melon_stem",
	"minecraft:attached_pumpkin_stem":        "minecraft:pumpkin_stem",
	"minecraft:bricks":                       "minecraft:brick_block",
	"minecraft:cobblestone_stairs":           "minecraft:stone_stairs",
	"minecraft:light_gray_glazed_terracotta": "minecraft:silver_glazed_terracotta",
	"minecraft:stone_stairs":                 "minecraft:normal_stone_stairs",
	"minecraft:end_stone_brick_stairs":       "minecraft:end_brick_stairs",
	"minecraft:prismarine_brick_stairs":      "minecraft:prismarine_bricks_stairs",
	"minecraft:nether_bricks":                "minecraft:nether_brick",
	"minecraft:red_nether_bricks":            "minecraft:red_nether_brick",
	"minecraft:nether_portal":                "minecraft:portal",
	"minecraft:frogspawn":                    "minecraft:frog_spawn",
	"minecraft:slime_block":                  "minecraft:slime",
	"minecraft:oak_button":                   "minecraft:wooden_button",
	"minecraft:oak_door":                     "minecraft:wooden_door",
	"minecraft:oak_fence_gate":               "minecraft:fence_gate",
	"minecraft:oak_pressure_plate":           "minecraft:wooden_pressure_plate",
	"minecraft:oak_trapdoor":                 "minecraft:trapdoor",
	"minecraft:stonecutter":                  "minecraft:stonecutter_block",
	"minecraft:nether_quartz_ore":            "minecraft:quartz_ore",
	"minecraft:flowering_azalea_leaves":      "minecraft:azalea_leaves_flowered",
	"minecraft:beetroots":                    "minecraft:beetroot",
	"minecraft:skeleton_wall_skull":          "minecraft:skeleton_skull",
	"minecraft:wither_skeleton_wall_skull":   "minecraft:wither_skeleton_skull",
	"minecraft:zombie_wall_head":             "minecraft:zombie_head",
	"minecraft:player_wall_head":             "minecraft:player_head",
	"minecraft:creeper_wall_head":            "minecraft:creeper_head",
	"minecraft:dragon_wall_head":             "minecraft:dragon_head",
	"minecraft:piglin_wall_head":             "minecraft:piglin_head",
	"minecraft:stone_slab":                   "minecraft:normal_stone_slab",
	"minecraft:twisting_vines_plant":         "minecraft:twisting_vines",
	"minecraft:weeping_vines_plant":          "minecraft:weeping_vines",
	"minecraft:waxed_copper_block":           "minecraft:waxed_copper",
	"minecraft:rooted_dirt":                  "minecraft:dirt_with_roots",
	"minecraft:big_dripleaf_stem":            "minecraft:big_dripleaf",
}

var nativeToCanonicalBlockNames = map[string]string{
	"minecraft:flowing_water":                "minecraft:water",
	"minecraft:flowing_lava":                 "minecraft:lava",
	"minecraft:melon_block":                  "minecraft:melon",
	"minecraft:magma":                        "minecraft:magma_block",
	"minecraft:mob_spawner":                  "minecraft:spawner",
	"minecraft:end_bricks":                   "minecraft:end_stone_bricks",
	"minecraft:grass":                        "minecraft:grass_block",
	"minecraft:sticky_piston_arm_collision":  "minecraft:piston_head",
	"minecraft:deadbush":                     "minecraft:dead_bush",
	"minecraft:web":                          "minecraft:cobweb",
	"minecraft:waterlily":                    "minecraft:lily_pad",
	"minecraft:snow_layer":                   "minecraft:snow",
	"minecraft:moving_block":                 "minecraft:moving_piston",
	"minecraft:piston_arm_collision":         "minecraft:piston_head",
	"minecraft:trip_wire":                    "minecraft:tripwire",
	"minecraft:yellow_flower":                "minecraft:dandelion",
	"minecraft:small_dripleaf_block":         "minecraft:small_dripleaf",
	"minecraft:reeds":                        "minecraft:sugar_cane",
	"minecraft:lit_pumpkin":                  "minecraft:jack_o_lantern",
	"minecraft:noteblock":                    "minecraft:note_block",
	"minecraft:cave_vines_body_with_berries": "minecraft:cave_vines_plant",
	"minecraft:cave_vines_head_with_berries": "minecraft:cave_vines",
	"minecraft:grass_path":                   "minecraft:dirt_path",
	"minecraft:daylight_detector_inverted":   "minecraft:daylight_detector",
	"minecraft:hardened_clay":                "minecraft:terracotta",
	"minecraft:snow":                         "minecraft:snow_block",
	"minecraft:brick_block":                  "minecraft:bricks",
	"minecraft:stone_stairs":                 "minecraft:cobblestone_stairs",
	"minecraft:silver_glazed_terracotta":     "minecraft:light_gray_glazed_terracotta",
	"minecraft:normal_stone_stairs":          "minecraft:stone_stairs",
	"minecraft:end_brick_stairs":             "minecraft:end_stone_brick_stairs",
	"minecraft:prismarine_bricks_stairs":     "minecraft:prismarine_brick_stairs",
	"minecraft:nether_brick":                 "minecraft:nether_bricks",
	"minecraft:red_nether_brick":             "minecraft:red_nether_bricks",
	"minecraft:portal":                       "minecraft:nether_portal",
	"minecraft:frog_spawn":                   "minecraft:frogspawn",
	"minecraft:slime":                        "minecraft:slime_block",
	"minecraft:wooden_button":                "minecraft:oak_button",
	"minecraft:wooden_door":                  "minecraft:oak_door",
	"minecraft:fence_gate":                   "minecraft:oak_fence_gate",
	"minecraft:wooden_pressure_plate":        "minecraft:oak_pressure_plate",
	"minecraft:trapdoor":                     "minecraft:oak_trapdoor",
	"minecraft:stonecutter_block":            "minecraft:stonecutter",
	"minecraft:quartz_ore":                   "minecraft:nether_quartz_ore",
	"minecraft:azalea_leaves_flowered":       "minecraft:flowering_azalea_leaves",
	"minecraft:beetroot":                     "minecraft:beetroots",
	"minecraft:normal_stone_slab":            "minecraft:stone_slab",
	"minecraft:twisting_vines":               "minecraft:twisting_vines_plant",
	"minecraft:weeping_vines":                "minecraft:weeping_vines_plant",
	"minecraft:waxed_copper":                 "minecraft:waxed_copper_block",
	"minecraft:dirt_with_roots":              "minecraft:rooted_dirt",
	"minecraft:standing_sign":                "minecraft:oak_sign",
	"minecraft:wall_sign":                    "minecraft:oak_wall_sign",
	"minecraft:golden_rail":                  "minecraft:powered_rail",
	"minecraft:powered_repeater":             "minecraft:repeater",
	"minecraft:unpowered_repeater":           "minecraft:repeater",
	"minecraft:powered_comparator":           "minecraft:comparator",
	"minecraft:unpowered_comparator":         "minecraft:comparator",
	"minecraft:lit_redstone_torch":           "minecraft:redstone_torch",
	"minecraft:unlit_redstone_torch":         "minecraft:redstone_torch",
	"minecraft:lit_redstone_lamp":            "minecraft:redstone_lamp",
	"minecraft:lit_redstone_ore":             "minecraft:redstone_ore",
	"minecraft:lit_deepslate_redstone_ore":   "minecraft:deepslate_redstone_ore",
	"minecraft:lit_furnace":                  "minecraft:furnace",
	"minecraft:lit_smoker":                   "minecraft:smoker",
	"minecraft:lit_blast_furnace":            "minecraft:blast_furnace",
}
