package world

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/dm-vev/adamant/server/world/chunk"
)

// blockRule is one row of blockRules.
type blockRule struct {
	// canonical selects the row forward, native in reverse.
	canonical, native stateSel
	// name picks the native block of a Java state, given the name so far.
	name func(registry chunk.BlockRegistry, canonical string, props map[string]any, name string) (string, error)
	// typ picks the Java block of a native state; "" leaves it to the rows
	// after and to the name maps.
	typ func(name string, props map[string]any) string
	// check rejects native states with no Java form before their properties
	// are mapped.
	check func(name string, props map[string]any) error
	// props maps all properties of the native state in place of the rows.
	props func(name string, props map[string]any) (map[string]any, error)
	// fix adjusts the Java properties of the native state after the rows.
	fix func(name string, props map[string]any, out map[string]any) error
}

// blockRules names native blocks for Java states and Java blocks for native
// states. Forward, the name of each row that selects the Java block applies
// in order, after the alias of canonicalToNativeBlockNames. In reverse, the first
// row whose typ names a Java block wins, and nativeToCanonicalBlockNames and the
// native suffixes name the rest.
var blockRules = []blockRule{
	{canonical: blocks("cave_vines", "cave_vines_plant"), name: caveVinesName,
		native: blocksWithPrefix("cave_vines"), typ: func(name string, _ map[string]any) string {
			if strings.HasSuffix(name, "body_with_berries") {
				return "minecraft:cave_vines_plant"
			}
			return "minecraft:cave_vines"
		}},
	{canonical: blocks("water_cauldron", "lava_cauldron", "powder_snow_cauldron"), name: renamed("minecraft:cauldron"),
		native: blocks("cauldron"), typ: cauldronType, check: func(_ string, props map[string]any) error {
			switch liquid := nativePropertyText(props, "cauldron_liquid"); liquid {
			case "water", "powder_snow", "lava", "empty", "":
				return nil
			default:
				return fmt.Errorf("java state codec: unsupported native cauldron liquid %q", liquid)
			}
		}},
	{canonical: blocks("daylight_detector"), name: ifTrue("inverted", "minecraft:daylight_detector_inverted")},
	{canonical: blocksWithPrefix("potted_"), name: unlessNative("minecraft:flower_pot")},
	{canonical: blocksWithSuffix("_wall_hanging_sign"), name: func(_ chunk.BlockRegistry, canonical string, _ map[string]any, _ string) (string, error) {
		return strings.TrimSuffix(canonical, "_wall_hanging_sign") + "_hanging_sign", nil
	}, native: blocksWithSuffix("_hanging_sign"), typ: func(name string, props map[string]any) string {
		if !nativeBoolValue(props["hanging"]) {
			return strings.TrimSuffix(name, "_hanging_sign") + "_wall_hanging_sign"
		}
		return ""
	}, props: canonicalHangingSignProperties},
	{canonical: blocks("oak_sign"), name: unlessNative("")},
	{canonical: blocksWithSuffix("_sign").and(not(blocks("oak_sign").or(blocksWithSuffix("_wall_sign", "_hanging_sign")))), name: woodSignName},
	{canonical: blocksWithSuffix("_wall_sign"), name: unlessNative("minecraft:wall_sign")},
	{canonical: blocks("repeater", "comparator"), name: poweredName,
		native: blocksWithPrefix("powered_").or(blocksWithPrefix("unpowered_")), fix: func(name string, _, out map[string]any) error {
			out["powered"] = strings.HasPrefix(name, "minecraft:powered_")
			return nil
		}},
	// Bedrock tells lit furnaces, lamps, ores and torches by their name.
	{canonical: blocks("furnace", "smoker", "blast_furnace", "redstone_lamp", "redstone_ore", "deepslate_redstone_ore"), name: ifTrue("lit", ""),
		native: blocks("furnace", "smoker", "blast_furnace", "redstone_lamp", "redstone_ore", "deepslate_redstone_ore",
			"lit_furnace", "lit_smoker", "lit_blast_furnace", "lit_redstone_lamp", "lit_redstone_ore", "lit_deepslate_redstone_ore"),
		fix: func(name string, _, out map[string]any) error {
			out["lit"] = strings.HasPrefix(name, "minecraft:lit_")
			return nil
		}},
	{canonical: blocks("redstone_torch", "redstone_wall_torch"), name: redstoneTorchName,
		native: blocks("redstone_torch", "lit_redstone_torch", "unlit_redstone_torch"), fix: func(name string, _, out map[string]any) error {
			out["lit"] = name != "minecraft:unlit_redstone_torch"
			return nil
		}},
	{canonical: blocks("big_dripleaf_stem"), name: unlessNative("minecraft:big_dripleaf"),
		native: blocks("big_dripleaf"), typ: func(_ string, props map[string]any) string {
			if head, _ := boolProperty(props["big_dripleaf_head"]); head {
				return "minecraft:big_dripleaf"
			}
			return "minecraft:big_dripleaf_stem"
		}, fix: func(_ string, _, out map[string]any) error {
			delete(out, "big_dripleaf_head")
			return nil
		}},
	{canonical: blocks("small_dripleaf"), name: unlessNative("minecraft:small_dripleaf_block")},
	{canonical: blocks("light"), name: lightName,
		native: blocksWithPrefix("light_block_"), typ: func(string, map[string]any) string { return "minecraft:light" },
		fix: func(name string, _, out map[string]any) error {
			level, err := strconv.Atoi(strings.TrimPrefix(name, "minecraft:light_block_"))
			if err != nil || level < 0 || level > 15 {
				return fmt.Errorf("java state codec: invalid native light block name %q", name)
			}
			out["level"] = int32(level)
			return nil
		}},
	{canonical: blocks("double_plant"), name: func(_ chunk.BlockRegistry, canonical string, _ map[string]any, _ string) (string, error) {
		return "", fmt.Errorf("java state codec: unsupported synthetic Java block name %q", canonical)
	}, native: blocks("double_plant"), typ: func(_ string, props map[string]any) string {
		return nativeDoublePlantCanonicalTypes[nativePropertyText(props, "double_plant_type", "tall_grass_type", "type")]
	}, fix: func(_ string, props, out map[string]any) error {
		typ := nativePropertyText(props, "double_plant_type", "tall_grass_type", "type")
		if _, found := nativeDoublePlantCanonicalTypes[typ]; !found {
			return fmt.Errorf("java state codec: unsupported native double plant type %q", typ)
		}
		out["half"] = "lower"
		if upper, _ := boolProperty(props["upper_block_bit"]); upper {
			out["half"] = "upper"
		}
		return nil
	}},
	{canonical: blocksWithSuffix("_slab"), name: doubleSlabName,
		native: blocksWhere(isNativeDoubleSlab), fix: func(_ string, _, out map[string]any) error {
			out["type"] = "double"
			delete(out, "half")
			return nil
		}},
	{canonical: blocks("tall_seagrass"), name: unlessNative("minecraft:seagrass"),
		native: blocks("seagrass"), typ: func(_ string, props map[string]any) string {
			switch nativePropertyText(props, "sea_grass_type") {
			case "double_top", "double_bot":
				return "minecraft:tall_seagrass"
			}
			return ""
		}, fix: func(_ string, props, out map[string]any) error {
			switch nativePropertyText(props, "sea_grass_type") {
			case "double_top":
				out["half"] = "upper"
			case "double_bot":
				out["half"] = "lower"
			}
			delete(out, "sea_grass_type")
			return nil
		}},
	{canonical: blocks("kelp_plant"), name: unlessNative("minecraft:kelp")},
	{canonical: blocks("piston_head"), name: pistonHeadName},
	{native: blocks("red_flower"), typ: func(_ string, props map[string]any) string {
		return nativeRedFlowerCanonicalTypes[nativePropertyText(props, "red_flower_type", "flower_type", "type")]
	}, fix: func(_ string, props, _ map[string]any) error {
		flowerType := nativePropertyText(props, "red_flower_type", "flower_type", "type")
		if _, found := nativeRedFlowerCanonicalTypes[flowerType]; !found {
			return fmt.Errorf("java state codec: unsupported native red flower type %q", flowerType)
		}
		return nil
	}},
	// A native skull on a wall is a Java wall skull or head; Java has no
	// ceiling skull.
	{native: blocksWhere(isSkull), typ: func(name string, props map[string]any) string {
		if facing := intPropertyValue(props["facing_direction"]); facing >= 2 && facing <= 5 {
			if base, ok := strings.CutSuffix(name, "_skull"); ok {
				return base + "_wall_skull"
			}
			if base, ok := strings.CutSuffix(name, "_head"); ok {
				return base + "_wall_head"
			}
		}
		return name
	}, check: func(_ string, props map[string]any) error {
		if intPropertyValue(props["facing_direction"]) == 0 {
			return fmt.Errorf("java state codec: native ceiling skull has no Java block-state representation")
		}
		return nil
	}},
	{native: blocks("torch", "soul_torch", "copper_torch", "redstone_torch", "unlit_redstone_torch", "lit_redstone_torch"),
		typ: wallTorchType, check: func(_ string, props map[string]any) error {
			switch facing := nativePropertyText(props, "torch_facing_direction"); facing {
			case "north", "south", "east", "west", "top":
				return nil
			case "unknown":
				return fmt.Errorf("java state codec: native torch orientation %q has no Java block-state representation", "unknown")
			default:
				return fmt.Errorf("java state codec: invalid native torch orientation %q", facing)
			}
		}},
}

// renamed names the native block to.
func renamed(to string) func(chunk.BlockRegistry, string, map[string]any, string) (string, error) {
	return func(chunk.BlockRegistry, string, map[string]any, string) (string, error) { return to, nil }
}

// unlessNative names the native block to, if the Java name is no native
// block. An empty to is a sign: standing with a rotation, else on a wall.
func unlessNative(to string) func(chunk.BlockRegistry, string, map[string]any, string) (string, error) {
	return func(registry chunk.BlockRegistry, canonical string, props map[string]any, name string) (string, error) {
		switch {
		case hasNativeBlock(registry, canonical):
			return name, nil
		case to != "":
			return to, nil
		case props["rotation"] != nil:
			return "minecraft:standing_sign", nil
		}
		return "minecraft:wall_sign", nil
	}
}

// ifTrue names the native block to, or lit_ before the Java name with to
// empty, when the boolean property key is true.
func ifTrue(key, to string) func(chunk.BlockRegistry, string, map[string]any, string) (string, error) {
	return func(_ chunk.BlockRegistry, canonical string, props map[string]any, name string) (string, error) {
		if on, _ := boolProperty(props[key]); !on {
			return name, nil
		}
		if to == "" {
			return "minecraft:lit_" + strings.TrimPrefix(canonical, "minecraft:"), nil
		}
		return to, nil
	}
}

func lightName(registry chunk.BlockRegistry, canonical string, props map[string]any, name string) (string, error) {
	if hasNativeBlock(registry, canonical) {
		return name, nil
	}
	level, ok := intProperty(props["level"])
	if !ok {
		level = 0
	}
	if level < 0 || level > 15 {
		return "", fmt.Errorf("java state codec: invalid light level %d", level)
	}
	return "minecraft:light_block_" + strconv.Itoa(level), nil
}
