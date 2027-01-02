package world

import (
	"fmt"
	"strings"

	"github.com/dm-vev/adamant/server/world/chunk"
)

func isLeafBlock(name string) bool {
	return strings.HasSuffix(name, "_leaves") || strings.HasSuffix(name, "_leaves_flowered") || name == "minecraft:azalea_leaves"
}

func isSnowyGroundBlock(name string) bool {
	return name == "minecraft:grass_block" || name == "minecraft:podzol" || name == "minecraft:mycelium"
}

func leafLitterSegments(c ruleCtx, value any) error {
	growth := intPropertyValue(value)
	if growth < 0 || growth > 3 {
		return fmt.Errorf("java state codec: native leaf litter growth %d exceeds Java segment count", growth)
	}
	c.out["segment_amount"] = growth + 1
	return nil
}

func caveVinesName(_ chunk.BlockRegistry, canonical string, props map[string]any, _ string) (string, error) {
	berries, _ := boolProperty(props["berries"])
	switch {
	case berries && canonical == "minecraft:cave_vines":
		return "minecraft:cave_vines_head_with_berries", nil
	case berries:
		return "minecraft:cave_vines_body_with_berries", nil
	}
	return "minecraft:cave_vines", nil
}

func nativePlantStemCanonicalType(name string, properties map[string]any) string {
	if intPropertyValue(properties["growth"]) == 7 {
		facing, ok := nativeFacing("facing_direction", properties["facing_direction"])
		if ok && facing != "up" && facing != "down" {
			return "minecraft:attached_" + strings.TrimPrefix(name, "minecraft:")
		}
	}
	return name
}

func stemFacing(c ruleCtx) error {
	if _, exists := c.out["facing_direction"]; !exists {
		facing, err := convertCanonicalFacing("facing_direction", "up", c.canonical)
		if err != nil {
			return err
		}
		c.out["facing_direction"] = facing
	}
	return nil
}

var redFlowerNativeTypes = map[string]string{
	"minecraft:poppy":              "poppy",
	"minecraft:blue_orchid":        "orchid",
	"minecraft:allium":             "allium",
	"minecraft:azure_bluet":        "houstonia",
	"minecraft:red_tulip":          "red_tulip",
	"minecraft:orange_tulip":       "orange_tulip",
	"minecraft:white_tulip":        "white_tulip",
	"minecraft:pink_tulip":         "pink_tulip",
	"minecraft:oxeye_daisy":        "oxeye",
	"minecraft:cornflower":         "cornflower",
	"minecraft:lily_of_the_valley": "lily_of_the_valley",
}

var nativeRedFlowerCanonicalTypes = map[string]string{
	"poppy": "minecraft:poppy", "orchid": "minecraft:blue_orchid", "allium": "minecraft:allium",
	"houstonia": "minecraft:azure_bluet", "red_tulip": "minecraft:red_tulip", "orange_tulip": "minecraft:orange_tulip",
	"white_tulip": "minecraft:white_tulip", "pink_tulip": "minecraft:pink_tulip", "oxeye": "minecraft:oxeye_daisy",
	"cornflower": "minecraft:cornflower", "lily_of_the_valley": "minecraft:lily_of_the_valley",
}

var doublePlantNativeTypes = map[string]string{
	"minecraft:sunflower": "sunflower", "minecraft:lilac": "syringa", "minecraft:rose_bush": "rose", "minecraft:peony": "paeonia",
	"minecraft:tall_grass": "grass", "minecraft:large_fern": "fern",
}

var nativeDoublePlantCanonicalTypes = map[string]string{
	"sunflower": "minecraft:sunflower", "syringa": "minecraft:lilac", "rose": "minecraft:rose_bush", "paeonia": "minecraft:peony",
	"grass": "minecraft:tall_grass", "fern": "minecraft:large_fern",
}

// species writes the species of a native block that stands for several Java
// blocks into the first of keys the native block has.
func species(types map[string]string, alias, family string, keys ...string) func(ruleCtx) error {
	return func(c ruleCtx) error {
		kind, ok := types[c.canonical]
		if !ok {
			return fmt.Errorf("java state codec: unsupported %s %s", alias, c.canonical)
		}
		key := firstNativeProperty(c.nativeProps, keys)
		if key == "" {
			return fmt.Errorf("java state codec: %s native palette has no species property", family)
		}
		c.out[key] = kind
		return nil
	}
}

func tallSeagrass(c ruleCtx) error {
	half, ok := stringProperty(c.canonicalProps["half"])
	if !ok || (half != "upper" && half != "lower") {
		return fmt.Errorf("java state codec: tall seagrass needs upper/lower half, got %v", c.canonicalProps["half"])
	}
	c.out["sea_grass_type"] = "double_bot"
	if half == "upper" {
		c.out["sea_grass_type"] = "double_top"
	}
	return nil
}

func isMushroomBlock(name string) bool {
	return name == "minecraft:brown_mushroom_block" || name == "minecraft:red_mushroom_block" || name == "minecraft:mushroom_stem"
}

func mushroomBits(c ruleCtx, _ any) (string, any, error) {
	if c.alreadyPacked() {
		return "", consumed, nil
	}
	variant, err := mushroomVariant(c.canonical, c.canonicalProps)
	return "", int32(variant), err
}

func mushroomFacesBack(c ruleCtx, value any) error {
	variant := intPropertyValue(value)
	if variant < 0 || variant > 15 {
		return c.fail("invalid native mushroom variant {v}", value)
	}
	setMushroomFaces(c.out, int(variant))
	return nil
}

// mushroomVariant returns the Bedrock huge_mushroom_bits of the Java faces of
// a huge mushroom block. The variants are an enumeration, not a bitmask: 1-9
// put the cap texture on the top and on at most one north/south and one
// west/east side, 10 is a stem with pored ends and 14 and 15 cover all six
// faces with cap or stem. Faces no variant shows keep their Java state through
// the retained state ID. A face missing from properties has its default, the
// outside texture.
func mushroomVariant(name string, properties map[string]any) (int, error) {
	var faces [6]bool
	for i, key := range mushroomFaceNames {
		faces[i] = true
		if value, exists := properties[key]; exists {
			outside, ok := boolProperty(value)
			if !ok {
				return 0, fmt.Errorf("java state codec: invalid mushroom side %s=%v", key, value)
			}
			faces[i] = outside
		}
	}
	up, down, north, east, south, west := faces[0], faces[1], faces[2], faces[3], faces[4], faces[5]
	switch {
	case !up && !down && !north && !east && !south && !west:
		return 0, nil
	case name == "minecraft:mushroom_stem" && up && down && north && east && south && west:
		return 15, nil
	case name == "minecraft:mushroom_stem":
		return 10, nil
	case up && down && north && east && south && west:
		return 14, nil
	}
	row, column := 1, 1
	if north && !south {
		row = 0
	} else if south && !north {
		row = 2
	}
	if west && !east {
		column = 0
	} else if east && !west {
		column = 2
	}
	return 1 + row*3 + column, nil
}

// mushroomFaceNames are the Java faces of a huge mushroom block.
var mushroomFaceNames = [...]string{"up", "down", "north", "east", "south", "west"}

// setMushroomFaces writes the Java faces Bedrock huge_mushroom_bits
// variant shows with the outside texture. Unused variants show pores only.
func setMushroomFaces(faces map[string]any, variant int) {
	for _, key := range mushroomFaceNames {
		faces[key] = false
	}
	switch {
	case variant >= 1 && variant <= 9:
		row, column := (variant-1)/3, (variant-1)%3
		faces["up"] = true
		faces["north"], faces["south"] = row == 0, row == 2
		faces["west"], faces["east"] = column == 0, column == 2
	case variant == 10:
		faces["north"], faces["east"], faces["south"], faces["west"] = true, true, true, true
	case variant == 14 || variant == 15:
		for _, key := range mushroomFaceNames {
			faces[key] = true
		}
	}
}

func vineBits(c ruleCtx, _ any) (string, any, error) {
	if c.alreadyPacked() {
		return "", consumed, nil
	}
	bits, err := vineDirectionBits(c.canonicalProps)
	return "", int32(bits), err
}

func vineBitsBack(c ruleCtx, value any) error {
	variant := intPropertyValue(value)
	if variant < 0 || variant > 15 {
		return c.fail("invalid native vine direction bits {v}", value)
	}
	for bit, side := range [...]string{"south", "west", "north", "east"} {
		c.out[side] = variant&(1<<bit) != 0
	}
	c.out["up"] = false
	return nil
}

func vineDirectionBits(properties map[string]any) (int, error) {
	bits := 0
	for bit, key := range [...]string{"south", "west", "north", "east"} {
		value, exists := properties[key]
		if !exists {
			continue
		}
		attached, ok := boolProperty(value)
		if !ok {
			return 0, fmt.Errorf("java state codec: invalid vine attachment %s=%v", key, value)
		}
		if attached {
			bits |= 1 << bit
		}
	}
	return bits, nil
}

func turtleEggs(c ruleCtx, value any) (string, any, error) {
	n, ok := intProperty(value)
	if !ok {
		return "", nil, c.fail("invalid {block} property {prop}={v}", value)
	}
	if n < 1 || n > 4 {
		return "", nil, fmt.Errorf("java state codec: unsupported turtle egg count %d", n)
	}
	return "", turtleEggCounts[n-1].native, nil
}

func eggHatch(c ruleCtx, value any) (string, any, error) {
	n, ok := intProperty(value)
	if !ok {
		return "", nil, c.fail("invalid {block} property {prop}={v}", value)
	}
	if n < 0 || n > 2 {
		return "", nil, fmt.Errorf("java state codec: unsupported %s hatch %d", c.canonical, n)
	}
	return "", eggHatches[n].native, nil
}
