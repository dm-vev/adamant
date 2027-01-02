package world

import (
	"github.com/dm-vev/adamant/server/internal/gamedata"
)

func isFreeFluid(name string) bool {
	return name == "minecraft:water" || name == "minecraft:flowing_water" || name == "minecraft:lava" || name == "minecraft:flowing_lava"
}

func needsWaterLayer(name string, props map[string]any) bool {
	if waterlogged, ok := boolProperty(props["waterlogged"]); ok && waterlogged {
		return true
	}
	return isIntrinsicWaterBlock(name)
}

func hasWaterloggedProperty(name string) bool {
	return gamedata.BlockHasProperty(name, "waterlogged")
}

func isIntrinsicWaterBlock(name string) bool {
	switch name {
	case "minecraft:kelp", "minecraft:kelp_plant", "minecraft:seagrass", "minecraft:tall_seagrass", "minecraft:bubble_column":
		return true
	}
	return false
}

func waterlogged(c ruleCtx, value any) (string, any, error) {
	waterlogged, ok := boolProperty(value)
	if !ok {
		return "", nil, c.fail("non-boolean waterlogged property on {block}", value)
	}
	if waterlogged && !hasWaterloggedProperty(c.canonical) {
		return "", nil, c.fail("{block} has no Java waterlogged state", value)
	}
	return "", consumed, nil
}

func cauldronType(_ string, props map[string]any) string {
	if intPropertyValue(props["fill_level"]) <= 0 {
		return ""
	}
	switch nativePropertyText(props, "cauldron_liquid") {
	case "water":
		return "minecraft:water_cauldron"
	case "powder_snow":
		return "minecraft:powder_snow_cauldron"
	case "lava":
		return "minecraft:lava_cauldron"
	}
	return ""
}

func cauldronLevel(c ruleCtx, value any) (string, any, error) {
	level, ok := intProperty(value)
	if !ok || level < 1 || level > 3 {
		return "", nil, c.fail("invalid cauldron level {v}", value)
	}
	return "", int32(level*2 - 1), nil
}

func cauldronLiquid(c ruleCtx) error {
	switch c.canonical {
	case "minecraft:water_cauldron":
		c.out["cauldron_liquid"] = "water"
	case "minecraft:powder_snow_cauldron":
		c.out["cauldron_liquid"] = "powder_snow"
	case "minecraft:lava_cauldron":
		c.out["cauldron_liquid"] = "lava"
		c.out["fill_level"] = int32(5)
	}
	return nil
}
