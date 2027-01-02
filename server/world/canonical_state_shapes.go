package world

import (
	"fmt"
	"strings"

	"github.com/dm-vev/adamant/server/world/chunk"
)

func slabType(c ruleCtx, value any) (string, any, error) {
	text, ok := stringProperty(value)
	if !ok {
		return "", nil, c.fail("invalid slab type {v}", value)
	}
	if text == "double" {
		return "", consumed, nil
	}
	return "", value, nil
}

func slabTypeBack(c ruleCtx, value any) error {
	if isNativeDoubleSlab(c.native) {
		c.out["type"] = "double"
	} else {
		c.out["type"] = value
	}
	return nil
}

func stairShape(c ruleCtx, value any) (string, any, error) {
	shape, ok := stringProperty(value)
	if !ok {
		return "", nil, c.fail("invalid stair shape {v}", value)
	}
	if shape == "straight" {
		return "", "none", nil
	}
	return "", value, nil
}

func stairShapeBack(c ruleCtx, value any) error {
	if text, ok := stringProperty(value); ok {
		if text == "none" {
			value = "straight"
		}
		c.out["shape"] = value
	}
	return nil
}

func isNativeDoubleSlab(name string) bool {
	return strings.HasSuffix(name, "_double_slab") || strings.HasSuffix(name, "double_cut_copper_slab")
}

func doubleSlabName(registry chunk.BlockRegistry, canonical string, props map[string]any, name string) (string, error) {
	if slabType, ok := stringProperty(props["type"]); !ok || slabType != "double" {
		return name, nil
	}
	if base, ok := strings.CutSuffix(name, "cut_copper_slab"); ok {
		name = base + "double_cut_copper_slab"
	} else {
		name = strings.TrimSuffix(name, "_slab") + "_double_slab"
	}
	if !hasNativeBlock(registry, name) {
		return "", fmt.Errorf("java state codec: no native double-slab block for %q", canonical)
	}
	return name, nil
}

func dripstoneDirection(c ruleCtx, value any) (string, any, error) {
	direction, ok := stringProperty(value)
	if !ok {
		return "", nil, c.fail("invalid dripstone vertical_direction {v}", value)
	}
	if direction != "up" && direction != "down" {
		return "", nil, fmt.Errorf("java state codec: unsupported dripstone vertical_direction %q", direction)
	}
	if schemaValue, ok := c.nativeProps["hanging"]; ok {
		return "hanging", nativeBool(direction == "down", schemaValue), nil
	}
	if schemaValue, ok := c.nativeProps["vertical_direction"]; ok {
		return "vertical_direction", valueForSchema(value, schemaValue), nil
	}
	return "", nil, c.fail("native {block} has neither hanging nor vertical_direction", value)
}

func dripstoneThickness(c ruleCtx, value any) (string, any, error) {
	thickness, ok := stringProperty(value)
	if !ok {
		return "", nil, c.fail("invalid dripstone thickness {v}", value)
	}
	if _, ok := c.nativeProps["dripstone_thickness"]; ok {
		if thickness == "tip_merge" {
			thickness = "merge"
		}
		return "dripstone_thickness", thickness, nil
	}
	if schemaValue, ok := c.nativeProps["thickness"]; ok {
		return "thickness", valueForSchema(value, schemaValue), nil
	}
	return "", nil, c.fail("native {block} has no dripstone thickness property", value)
}

func dripstoneThicknessBack(c ruleCtx, value any) error {
	thickness, ok := stringProperty(value)
	if !ok {
		return c.fail("invalid native dripstone thickness {v}", value)
	}
	if thickness == "merge" {
		thickness = "tip_merge"
	}
	c.out["thickness"] = thickness
	return nil
}

func isWall(name string) bool { return strings.HasSuffix(name, "_wall") }

func isConnectionBlock(name string) bool {
	return strings.HasSuffix(name, "_fence") || strings.HasSuffix(name, "_pane") || strings.HasSuffix(name, "_bars") ||
		name == "minecraft:iron_bars" || name == "minecraft:glass_pane" || name == "minecraft:tripwire"
}

func paleMossSide(c ruleCtx, value any) (string, any, error) {
	side, ok := stringProperty(value)
	if !ok || (side != "none" && side != "low" && side != "tall") {
		return "", nil, c.fail("invalid pale moss side {prop}={v}", value)
	}
	if side == "low" {
		side = "short"
	}
	return "", side, nil
}

func paleMossSideBack(c ruleCtx, value any) error {
	side, ok := stringProperty(value)
	if !ok {
		return fmt.Errorf("java state codec: invalid pale moss carpet side %s=%v", c.target, value)
	}
	if side == "short" {
		side = "low"
	}
	c.out[c.prop] = side
	return nil
}

func wallSide(_ ruleCtx, value any) (string, any, error) {
	if b, ok := boolProperty(value); ok {
		if b {
			return "", "short", nil
		}
		return "", "none", nil
	}
	text, ok := stringProperty(value)
	if !ok {
		return "", nil, fmt.Errorf("java state codec: invalid wall side %v", value)
	}
	switch text {
	case "none":
		return "", "none", nil
	case "low":
		return "", "short", nil
	case "tall":
		return "", "tall", nil
	default:
		return "", nil, fmt.Errorf("java state codec: unsupported wall side %q", text)
	}
}

func isMultiFaceBlock(name string) bool {
	return name == "minecraft:glow_lichen" || name == "minecraft:resin_clump" || name == "minecraft:sculk_vein"
}

func multiFaceBits(c ruleCtx, _ any) (string, any, error) {
	if c.alreadyPacked() {
		return "", consumed, nil
	}
	bits, err := canonicalMultiFaceBits(c.canonicalProps)
	return "", int32(bits), err
}

func multiFaceBitsBack(c ruleCtx, value any) error {
	bits, ok := intProperty(value)
	if !ok || bits < 0 || bits > 63 {
		return c.fail("invalid native multiface mask {v}", value)
	}
	for bit, side := range [...]string{"down", "up", "south", "west", "north", "east"} {
		c.out[side] = bits&(1<<bit) != 0
	}
	return nil
}

func canonicalMultiFaceBits(properties map[string]any) (int, error) {
	bits := 0
	for bit, side := range [...]string{"down", "up", "south", "west", "north", "east"} {
		value, exists := properties[side]
		if !exists {
			continue
		}
		attached, ok := boolProperty(value)
		if !ok {
			return 0, fmt.Errorf("java state codec: invalid multiface side %s=%v", side, value)
		}
		if attached {
			bits |= 1 << bit
		}
	}
	return bits, nil
}
