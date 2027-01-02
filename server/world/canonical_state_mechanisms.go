package world

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/dm-vev/adamant/server/world/chunk"
)

func isRail(name string) bool {
	return strings.HasSuffix(name, "_rail") || name == "minecraft:rail"
}

func isRedstoneWire(name string) bool { return name == "minecraft:redstone_wire" }

func isShelf(name string) bool { return strings.HasSuffix(name, "_shelf") }

func isCampfire(name string) bool {
	return name == "minecraft:campfire" || name == "minecraft:soul_campfire"
}

func isFire(name string) bool { return name == "minecraft:fire" || name == "minecraft:soul_fire" }

func isChest(name string) bool { return strings.HasSuffix(name, "_chest") || name == "minecraft:chest" }

func isRedstoneLitBlock(name string) bool {
	switch name {
	case "minecraft:redstone_torch", "minecraft:redstone_wall_torch", "minecraft:redstone_lamp", "minecraft:redstone_ore", "minecraft:deepslate_redstone_ore":
		return true
	}
	return false
}

func isButton(name string) bool {
	return strings.HasSuffix(name, "_button") || name == "minecraft:button"
}

func isLever(name string) bool { return name == "minecraft:lever" }

func isTrapdoor(name string) bool { return strings.HasSuffix(name, "_trapdoor") }

func isBell(name string) bool { return name == "minecraft:bell" }

func isGrindstone(name string) bool { return name == "minecraft:grindstone" }

func poweredSignal(c ruleCtx, value any) (string, any, error) {
	b, ok := boolProperty(value)
	if !ok {
		return "", nil, c.fail("invalid powered property {v}", value)
	}
	if b {
		return "", int32(15), nil
	}
	return "", int32(0), nil
}

func poweredName(_ chunk.BlockRegistry, canonical string, props map[string]any, _ string) (string, error) {
	prefix := "unpowered_"
	if powered, _ := boolProperty(props["powered"]); powered {
		prefix = "powered_"
	}
	return "minecraft:" + prefix + strings.TrimPrefix(canonical, "minecraft:"), nil
}

func redstoneTorchName(_ chunk.BlockRegistry, _ string, props map[string]any, name string) (string, error) {
	if lit, present := boolProperty(props["lit"]); present && !lit {
		return "minecraft:unlit_redstone_torch", nil
	}
	if name != "minecraft:unlit_redstone_torch" {
		return "minecraft:redstone_torch", nil
	}
	return name, nil
}

func pistonHeadName(_ chunk.BlockRegistry, _ string, props map[string]any, name string) (string, error) {
	headType, ok := stringProperty(props["type"])
	if !ok || (headType != "normal" && headType != "sticky") {
		return "", fmt.Errorf("java state codec: invalid piston head type %v", props["type"])
	}
	if headType == "sticky" {
		return "minecraft:sticky_piston_arm_collision", nil
	}
	return name, nil
}

func repeaterDelayBack(c ruleCtx, value any) error {
	delay := intPropertyValue(value)
	if delay < 0 || delay > 3 {
		return c.fail("invalid native repeater delay {v}", value)
	}
	c.out["delay"] = delay + 1
	return nil
}

func buttonFacing(properties map[string]any) (int32, error) {
	face, ok := stringProperty(properties["face"])
	if !ok {
		return 0, fmt.Errorf("java state codec: button has no face property")
	}
	switch face {
	case "floor":
		return 1, nil
	case "ceiling":
		return 0, nil
	case "wall":
		facing, ok := stringProperty(properties["facing"])
		if !ok {
			return 0, fmt.Errorf("java state codec: wall button has no facing property")
		}
		switch facing {
		case "north":
			return 2, nil
		case "south":
			return 3, nil
		case "west":
			return 4, nil
		case "east":
			return 5, nil
		}
	}
	return 0, fmt.Errorf("java state codec: unsupported button face/facing %v/%v", face, properties["facing"])
}

func buttonFacingRule(c ruleCtx, _ any) (string, any, error) {
	direction, err := buttonFacing(c.canonicalProps)
	return "", direction, err
}

func buttonFaceBack(c ruleCtx) error {
	switch c.out["facing"] {
	case "up":
		c.out["face"], c.out["facing"] = "floor", "north"
	case "down":
		c.out["face"], c.out["facing"] = "ceiling", "north"
	case "north", "south", "east", "west":
		c.out["face"] = "wall"
	}
	return nil
}

func leverDirection(properties map[string]any) (string, error) {
	face, faceOK := stringProperty(properties["face"])
	facing, facingOK := stringProperty(properties["facing"])
	if !faceOK || !facingOK {
		return "", fmt.Errorf("java state codec: lever needs face and facing properties")
	}
	switch face {
	case "wall":
		if facing == "north" || facing == "south" || facing == "east" || facing == "west" {
			return facing, nil
		}
	case "floor", "ceiling":
		if facing == "north" || facing == "south" {
			if face == "floor" {
				return "up_north_south", nil
			}
			return "down_north_south", nil
		}
		if facing == "east" || facing == "west" {
			if face == "floor" {
				return "up_east_west", nil
			}
			return "down_east_west", nil
		}
	}
	return "", fmt.Errorf("java state codec: unsupported lever face/facing %q/%q", face, facing)
}

func nativeLeverDirection(value any) (face, facing string, ok bool) {
	text, ok := stringProperty(value)
	if !ok {
		return "", "", false
	}
	switch text {
	case "down_east_west":
		return "ceiling", "east", true
	case "down_north_south":
		return "ceiling", "north", true
	case "up_east_west":
		return "floor", "east", true
	case "up_north_south":
		return "floor", "north", true
	case "north", "south", "east", "west":
		return "wall", text, true
	}
	return "", "", false
}

func leverDirectionRule(c ruleCtx, _ any) (string, any, error) {
	direction, err := leverDirection(c.canonicalProps)
	return "", direction, err
}

func leverDirectionBack(c ruleCtx, value any) error {
	face, facing, ok := nativeLeverDirection(value)
	if !ok {
		return c.fail("unsupported native lever direction {v}", value)
	}
	c.out["face"], c.out["facing"] = face, facing
	return nil
}

func copperGolemPose(c ruleCtx, value any) (string, any, error) {
	switch value {
	case "standing", "sitting", "running", "star":
		return "", consumed, nil
	}
	return "", nil, c.fail("invalid copper golem pose {v}", value)
}

// Each occupied slot is one bit of the native books_stored property.
var bookshelfSlotKeys = [...]string{
	"slot_0_occupied", "slot_1_occupied", "slot_2_occupied",
	"slot_3_occupied", "slot_4_occupied", "slot_5_occupied",
}

func bookshelfSlots(c ruleCtx, _ any) (string, any, error) {
	index, ok := occupiedSlotIndex(c.prop)
	if !ok || index >= len(bookshelfSlotKeys) {
		return "", nil, fmt.Errorf("java state codec: invalid chiseled bookshelf slot property %q", c.prop)
	}
	if c.alreadyPacked() {
		return "", consumed, nil
	}
	mask, err := occupiedSlotMask(c.canonicalProps)
	return "", int32(mask), err
}

func bookshelfSlotsBack(c ruleCtx, value any) error {
	mask, ok := intProperty(value)
	if !ok || mask < 0 || mask > 63 {
		return c.fail("invalid native bookshelf mask {v}", value)
	}
	for slot, key := range bookshelfSlotKeys {
		c.out[key] = mask&(1<<slot) != 0
	}
	return nil
}

func occupiedSlotIndex(key string) (int, bool) {
	if !strings.HasPrefix(key, "slot_") || !strings.HasSuffix(key, "_occupied") {
		return 0, false
	}
	index, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(key, "slot_"), "_occupied"))
	return index, err == nil
}

func occupiedSlotMask(properties map[string]any) (int, error) {
	mask := 0
	for index, key := range bookshelfSlotKeys {
		value, exists := properties[key]
		if !exists {
			continue
		}
		occupied, ok := boolProperty(value)
		if !ok {
			return 0, fmt.Errorf("java state codec: invalid bookshelf slot %d occupancy %v", index, value)
		}
		if occupied {
			mask |= 1 << index
		}
	}
	return mask, nil
}

// brewingStandSlots are the native bottle slots, by Java index.
var brewingStandSlots = [...]string{"brewing_stand_slot_a_bit", "brewing_stand_slot_b_bit", "brewing_stand_slot_c_bit"}

func brewingStandSlot(c ruleCtx, value any) (string, any, error) {
	index, err := strconv.Atoi(strings.TrimPrefix(c.prop, "has_bottle_"))
	if err != nil || index < 0 || index > 2 {
		return "", nil, fmt.Errorf("java state codec: invalid brewing stand slot property %q", c.prop)
	}
	key := brewingStandSlots[index]
	return key, valueForSchema(value, c.nativeProps[key]), nil
}

func brewingStandSlotBack(c ruleCtx, value any) error {
	keys := [...]string{"has_bottle_0", "has_bottle_1", "has_bottle_2"}
	c.out[keys[slices.Index(brewingStandSlots[:], c.target)]] = nativeBoolValue(value)
	return nil
}
