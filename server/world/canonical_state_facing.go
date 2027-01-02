package world

import (
	"fmt"
	"strings"

	"github.com/dm-vev/adamant/server/world/chunk"
)

func convertCanonicalFacing(target string, value any, stateName string) (any, error) {
	facing, ok := stringProperty(value)
	if !ok {
		return nil, fmt.Errorf("java state codec: invalid facing %v on %s", value, stateName)
	}
	if target == "torch_facing_direction" {
		switch facing {
		case "up":
			return "top", nil
		case "north":
			return "south", nil
		case "south":
			return "north", nil
		case "east":
			return "west", nil
		case "west":
			return "east", nil
		default:
			return nil, fmt.Errorf("java state codec: invalid torch facing %q on %s", facing, stateName)
		}
	}
	if target == "minecraft:block_face" || target == "minecraft:cardinal_direction" ||
		target == "minecraft:facing_direction" && !isHorizontalOnly(stateName) {
		return value, nil
	}
	if target == "facing_direction" || target == "minecraft:facing_direction" {
		if isPistonFamily(stateName) {
			facing = pistonNativeHorizontal(facing)
		}
		switch facing {
		case "down":
			return int32(0), nil
		case "up":
			return int32(1), nil
		case "north":
			return int32(2), nil
		case "south":
			return int32(3), nil
		case "west":
			return int32(4), nil
		case "east":
			return int32(5), nil
		}
	}
	if target == "direction" {
		switch facing {
		case "south":
			return int32(0), nil
		case "west":
			return int32(1), nil
		case "north":
			return int32(2), nil
		case "east":
			return int32(3), nil
		}
	}
	if target == "weirdo_direction" {
		switch facing {
		case "east":
			return int32(0), nil
		case "west":
			return int32(1), nil
		case "south":
			return int32(2), nil
		case "north":
			return int32(3), nil
		}
	}
	return nil, fmt.Errorf("java state codec: facing %q cannot map to native property %q on %s", facing, target, stateName)
}

func nativeFacing(key string, value any) (string, bool) {
	if text, ok := stringProperty(value); ok {
		return text, true
	}
	n, ok := intProperty(value)
	if !ok {
		return "", false
	}
	if key == "minecraft:cardinal_direction" {
		return "", false
	}
	if key == "facing_direction" || key == "minecraft:facing_direction" {
		directions := [...]string{"down", "up", "north", "south", "west", "east"}
		if n >= 0 && n < len(directions) {
			return directions[n], true
		}
	}
	return "", false
}

// isPistonFamily reports whether a Java block is a piston or its head, whose
// Bedrock facing_direction numbers the horizontal directions the other way
// round: on BDS, facing_direction 4 pushes east and 5 west.
func isPistonFamily(stateName string) bool {
	return stateName == "minecraft:piston" || stateName == "minecraft:sticky_piston" || stateName == "minecraft:piston_head"
}

// pistonNativeHorizontal swaps a horizontal facing between Java's direction
// and the one Bedrock's piston facing_direction number names.
func pistonNativeHorizontal(facing string) string {
	switch facing {
	case "north":
		return "south"
	case "south":
		return "north"
	case "east":
		return "west"
	case "west":
		return "east"
	}
	return facing
}

// horizontalFacing maps a horizontal Java facing to a native direction.
var horizontalFacing = toEnum(horizontalFacings, "invalid horizontal facing {v}", "unsupported horizontal facing {q}")

func facingTo(c ruleCtx, value any) (string, any, error) {
	mapped, err := convertCanonicalFacing(c.target, value, c.canonical)
	return "", mapped, err
}

// facingBack reads a native facing, then lets write place it.
func facingBack(write func(c ruleCtx, facing string)) func(ruleCtx, any) error {
	return func(c ruleCtx, value any) error {
		facing, ok := nativeFacing(c.target, value)
		if !ok {
			return fmt.Errorf("java state codec: cannot reverse native facing %s=%v on %s", c.target, value, c.native)
		}
		if write != nil {
			write(c, facing)
		}
		return nil
	}
}

func isStandingSign(name string) bool { return strings.HasSuffix(name, "_standing_sign") }

func isSign(name string) bool { return strings.Contains(name, "sign") }

func isBanner(name string) bool { return strings.Contains(name, "banner") }

func isSkull(name string) bool {
	switch name {
	case "minecraft:skeleton_skull", "minecraft:skeleton_wall_skull",
		"minecraft:wither_skeleton_skull", "minecraft:wither_skeleton_wall_skull",
		"minecraft:zombie_head", "minecraft:zombie_wall_head",
		"minecraft:player_head", "minecraft:player_wall_head",
		"minecraft:creeper_head", "minecraft:creeper_wall_head",
		"minecraft:dragon_head", "minecraft:dragon_wall_head",
		"minecraft:piglin_head", "minecraft:piglin_wall_head":
		return true
	}
	return false
}

func isHorizontalOnly(name string) bool {
	return isRail(name) || strings.HasSuffix(name, "_stairs") || isWall(name) || isStandingSign(name) ||
		name == "minecraft:attached_melon_stem" || name == "minecraft:attached_pumpkin_stem"
}

func isTorchLike(name string) bool {
	return strings.Contains(name, "torch") || name == "minecraft:redstone_torch" || name == "minecraft:soul_torch"
}

func jigsawOrientationParts(orientation string) (front string, rotation int32, ok bool) {
	switch orientation {
	case "north_up":
		return "north", 0, true
	case "south_up":
		return "south", 0, true
	case "west_up":
		return "west", 0, true
	case "east_up":
		return "east", 0, true
	case "up_north":
		return "up", 0, true
	case "up_east":
		return "up", 1, true
	case "up_south":
		return "up", 2, true
	case "up_west":
		return "up", 3, true
	case "down_north":
		return "down", 0, true
	case "down_west":
		return "down", 1, true
	case "down_south":
		return "down", 2, true
	case "down_east":
		return "down", 3, true
	default:
		return "", 0, false
	}
}

func nativeJigsawOrientation(properties map[string]any) (string, error) {
	front, ok := nativeFacing("facing_direction", properties["facing_direction"])
	if !ok {
		return "", fmt.Errorf("java state codec: unsupported native jigsaw facing_direction %v", properties["facing_direction"])
	}
	rotation, ok := intProperty(properties["rotation"])
	if !ok || rotation < 0 || rotation > 3 {
		return "", fmt.Errorf("java state codec: invalid native jigsaw rotation %v", properties["rotation"])
	}
	if front != "up" && front != "down" {
		if rotation != 0 {
			return "", fmt.Errorf("java state codec: native jigsaw orientation front=%s rotation=%d has no Java FrontAndTop state", front, rotation)
		}
		return front + "_up", nil
	}
	if front == "up" {
		top := [...]string{"north", "east", "south", "west"}[rotation]
		return "up_" + top, nil
	}
	top := [...]string{"north", "west", "south", "east"}[rotation]
	return "down_" + top, nil
}

func jigsawOrientation(c ruleCtx, value any) (string, any, error) {
	orientation, ok := stringProperty(value)
	if !ok {
		return "", nil, c.fail("invalid jigsaw orientation {v}", value)
	}
	front, rotation, ok := jigsawOrientationParts(orientation)
	if !ok {
		return "", nil, fmt.Errorf("java state codec: unsupported jigsaw orientation %q", orientation)
	}
	if schema, ok := c.nativeProps["orientation"]; ok {
		return "orientation", valueForSchema(value, schema), nil
	}
	if _, ok := c.nativeProps["facing_direction"]; !ok {
		return "", nil, fmt.Errorf("java state codec: native jigsaw has no facing_direction property")
	}
	if _, ok := c.nativeProps["rotation"]; !ok {
		return "", nil, fmt.Errorf("java state codec: native jigsaw has no rotation property")
	}
	mapped, err := convertCanonicalFacing("facing_direction", front, c.canonical)
	if err != nil {
		return "", nil, err
	}
	c.out["rotation"] = valueForSchema(rotation, c.nativeProps["rotation"])
	return "facing_direction", mapped, nil
}

func jigsawOrientationBack(c ruleCtx) error {
	orientation, err := nativeJigsawOrientation(c.nativeProps)
	if err != nil {
		return err
	}
	c.out["orientation"] = orientation
	return nil
}

func woodSignName(registry chunk.BlockRegistry, canonical string, props map[string]any, name string) (string, error) {
	if hasNativeBlock(registry, canonical) {
		return name, nil
	}
	wood := strings.TrimSuffix(canonical, "_sign")
	if wood == "minecraft:dark_oak" {
		wood = "minecraft:darkoak"
	}
	if props["rotation"] != nil {
		return wood + "_standing_sign", nil
	}
	return wood + "_wall_sign", nil
}

func hangingSign(c ruleCtx) error {
	wall := strings.HasSuffix(c.canonical, "_wall_hanging_sign")
	c.out["hanging"] = nativeBool(!wall, c.nativeProps["hanging"])
	if wall {
		c.out["attached_bit"] = nativeBool(false, c.nativeProps["attached_bit"])
		c.out["ground_sign_direction"] = int32(0)
		return nil
	}
	rotation, ok := intProperty(c.canonicalProps["rotation"])
	if !ok || rotation < 0 || rotation > 15 {
		return fmt.Errorf("java state codec: invalid hanging sign rotation %v", c.canonicalProps["rotation"])
	}
	attached, _ := boolProperty(c.canonicalProps["attached"])
	c.out["facing_direction"] = int32(0)
	c.out["ground_sign_direction"] = int32(rotation)
	if !attached && rotation%4 == 0 {
		c.out["facing_direction"] = [...]int32{3, 4, 2, 5}[rotation/4]
		c.out["ground_sign_direction"] = int32(0)
	}
	return nil
}

// canonicalHangingSignProperties ignores inactive native orientation fields. Wall
// signs use facing_direction; ceiling signs use either a cardinal facing or
// the sixteen-step ground rotation.
func canonicalHangingSignProperties(name string, properties map[string]any) (map[string]any, error) {
	if !nativeBoolValue(properties["hanging"]) {
		facing, ok := nativeFacing("facing_direction", properties["facing_direction"])
		if !ok || facing == "up" || facing == "down" {
			return nil, fmt.Errorf("java state codec: native wall hanging sign %s has non-horizontal facing %v", name, properties["facing_direction"])
		}
		return map[string]any{"facing": facing}, nil
	}
	attached := nativeBoolValue(properties["attached_bit"])
	rotation := intPropertyValue(properties["ground_sign_direction"])
	facing := intPropertyValue(properties["facing_direction"])
	if !attached && facing >= 2 && facing <= 5 {
		rotation = [...]int32{8, 0, 4, 12}[facing-2]
	}
	return map[string]any{"attached": attached, "rotation": rotation}, nil
}

func nativeTorchFacing(properties map[string]any) (string, error) {
	face, ok := stringProperty(properties["face"])
	if !ok {
		return "", fmt.Errorf("java state codec: torch face is not a string")
	}
	switch face {
	case "floor":
		return "top", nil
	case "ceiling":
		return "unknown", nil
	case "wall":
		facing, ok := stringProperty(properties["facing"])
		if ok && (facing == "north" || facing == "south" || facing == "east" || facing == "west") {
			return facing, nil
		}
		return "", fmt.Errorf("java state codec: wall torch has unsupported facing %v", properties["facing"])
	}
	return "", fmt.Errorf("java state codec: unsupported torch face %q", face)
}

func wallTorchType(name string, props map[string]any) string {
	switch nativePropertyText(props, "torch_facing_direction") {
	case "north", "south", "east", "west":
	default:
		return ""
	}
	switch {
	case strings.Contains(name, "redstone"):
		return "minecraft:redstone_wall_torch"
	case name == "minecraft:soul_torch":
		return "minecraft:soul_wall_torch"
	case name == "minecraft:copper_torch":
		return "minecraft:copper_wall_torch"
	}
	return "minecraft:wall_torch"
}
