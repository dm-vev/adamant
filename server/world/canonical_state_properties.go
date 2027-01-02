package world

import (
	"fmt"
	"strings"
)

var facingPropertyCandidates = [...]string{"minecraft:cardinal_direction", "facing_direction", "direction", "weirdo_direction", "minecraft:facing_direction", "minecraft:block_face", "torch_facing_direction"}
var rotationPropertyCandidates = [...]string{"ground_sign_direction", "rotation"}
var poweredPropertyCandidates = [...]string{"powered_bit", "rail_data_bit", "output_lit_bit", "button_pressed_bit", "toggle_bit", "open_bit"}
var agePropertyCandidates = [...]string{"age", "growth", "age_bit", "kelp_age", "twisting_vines_age", "weeping_vines_age", "propagule_stage", "growing_plant_age"}
var levelPropertyCandidates = [...]string{"liquid_depth", "depth", "fill_level"}

// Families of Java blocks.
var (
	dripstones      = blocks("pointed_dripstone", "sulfur_spike", "icicle")
	sculkSensors    = blocks("sculk_sensor", "calibrated_sculk_sensor")
	candles         = blocks("candle").or(blocksWithSuffix("_candle"))
	facingKeys      = []string{"minecraft:cardinal_direction", "facing_direction", "minecraft:facing_direction"}
	horizontalSides = []string{"north", "south", "east", "west"}
)

// Enums shared by both directions.
var (
	wireSides         = stateEnum{{"none", "none"}, {"side", "side"}, {"up", "up"}}
	shelfSideChains   = stateEnum{{"unconnected", int32(0)}, {"right", int32(1)}, {"center", int32(2)}, {"left", int32(3)}}
	bambooLeaves      = stateEnum{{"none", "no_leaves"}, {"small", "small_leaves"}, {"large", "large_leaves"}}
	dripleafTilts     = stateEnum{{"partial", "partial_tilt"}, {"full", "full_tilt"}, {"none", "none"}, {"unstable", "unstable"}}
	grindstoneFaces   = stateEnum{{"floor", "standing"}, {"ceiling", "hanging"}, {"wall", "side"}, {"wall", "multiple"}}
	bellAttachments   = stateEnum{{"floor", "standing"}, {"ceiling", "hanging"}, {"single_wall", "side"}, {"double_wall", "multiple"}}
	doorFacings       = stateEnum{{"north", "east"}, {"south", "west"}, {"west", "north"}, {"east", "south"}}
	coralWallFacings  = stateEnum{{"west", int32(0)}, {"east", int32(1)}, {"north", int32(2)}, {"south", int32(3)}}
	sculkPhases       = stateEnum{{"inactive", int32(0)}, {"active", int32(1)}, {"cooldown", int32(2)}}
	trialSpawnerState = stateEnum{{"inactive", int32(0)}, {"waiting_for_players", int32(1)}, {"active", int32(2)},
		{"waiting_for_reward_ejection", int32(3)}, {"ejecting_reward", int32(4)}, {"cooldown", int32(5)}}
	turtleEggCounts = stateEnum{{int32(1), "one_egg"}, {int32(2), "two_egg"}, {int32(3), "three_egg"}, {int32(4), "four_egg"}}
	eggHatches      = stateEnum{{int32(0), "no_cracks"}, {int32(1), "cracked"}, {int32(2), "max_cracked"}}
	torchFacings    = stateEnum{{"south", "north"}, {"north", "south"}, {"west", "east"}, {"east", "west"}}
	// horizontalFacings are the native direction of most blocks,
	// trapdoorFacings that of trapdoors and stairFacings weirdo_direction.
	horizontalFacings = stateEnum{{"south", int32(0)}, {"west", int32(1)}, {"north", int32(2)}, {"east", int32(3)}}
	trapdoorFacings   = stateEnum{{"east", int32(0)}, {"west", int32(1)}, {"south", int32(2)}, {"north", int32(3)}}
	stairFacings      = trapdoorFacings
	railShapes        = stateEnum{{"north_south", int32(0)}, {"east_west", int32(1)}, {"ascending_east", int32(2)}, {"ascending_west", int32(3)},
		{"ascending_north", int32(4)}, {"ascending_south", int32(5)}, {"south_east", int32(6)}, {"south_west", int32(7)},
		{"north_west", int32(8)}, {"north_east", int32(9)}}
)

// propertyRules maps the Java properties to the native palette and back. The
// order of the rows that take the same Java property, or the same native
// property in reverse, is their precedence.
var propertyRules = []propertyRule{
	{canonical: blocks("nether_portal"), prop: "axis", native: "portal_axis", do: schemaValue,
		back: fromStrings(stateEnum{{"x", "x"}, {"z", "z"}}, "native portal axis {v} has no Java block-state representation", "native portal axis {v} has no Java block-state representation")},
	{canonical: blocks("sea_pickle"), prop: "pickles", native: "cluster_count", do: offset(-1, 1, 4, "invalid sea pickle count {v}"), back: plus(1)},
	// Jigsaw orientations are a front and a top; Bedrock keeps them as a
	// facing and a rotation.
	{canonical: blocks("jigsaw"), prop: "orientation", do: jigsawOrientation, backKeys: []string{"rotation"}, back: drop, restore: jigsawOrientationBack},
	{canonical: dripstones, prop: "vertical_direction", do: dripstoneDirection, backKeys: []string{"hanging"},
		back: flagTo("down", "up")},
	{canonical: dripstones, prop: "thickness", do: dripstoneThickness, backKeys: []string{"dripstone_thickness"}, back: dripstoneThicknessBack},
	{canonical: blocks("pink_petals", "wildflowers"), prop: "flower_amount", native: "growth", gate: gateAfter,
		do: offset(-1, 1, 4, "invalid flower amount {v} on {block}"), back: plus(1)},
	{canonical: blocks("farmland"), prop: "moisture", native: "moisturized_amount", gate: gateAfter,
		do: offset(0, 0, 7, "invalid farmland moisture {v}"), back: toInt},
	{canonical: blocks("leaf_litter"), prop: "segment_amount", native: "growth", do: offset(-1, 1, 4, "invalid leaf litter segment amount {v}"),
		back: leafLitterSegments},
	{canonical: blocksWhere(isSnowyGroundBlock), prop: "snowy", do: consume, restore: fixed(false)},
	// Bedrock tells an inverted daylight detector by its name.
	{canonical: blocks("daylight_detector"), prop: "inverted", do: consume, restore: func(c ruleCtx) error {
		c.out["inverted"] = c.native == "minecraft:daylight_detector_inverted"
		return nil
	}},
	{canonical: blocks("target"), prop: "power", do: consume, restore: fixed(int32(0))},
	// Bedrock tells a sticky piston head by its name.
	{canonical: blocks("piston_head"), prop: "type", do: checkOneOf("invalid piston head type {v}", "normal", "sticky"), restore: func(c ruleCtx) error {
		c.out["type"] = "normal"
		if c.native == "minecraft:sticky_piston_arm_collision" {
			c.out["type"] = "sticky"
		}
		return nil
	}},
	// The native moving-block palette has no properties. Java facing/type
	// remain in the retained canonical state, independently of its actor.
	{canonical: blocks("moving_piston"), prop: "facing", do: func(c ruleCtx, value any) (string, any, error) {
		_, err := convertCanonicalFacing("facing_direction", value, c.canonical)
		return "", consumed, err
	}},
	{canonical: blocks("moving_piston"), prop: "type", do: checkOneOf("invalid moving piston type {v}", "normal", "sticky")},
	// Repeater/skull activation is neighbor-derived in Java, while piston extension
	// is represented by a separate head block rather than a native base-state bit.
	{canonical: blocks("repeater"), prop: "locked", when: lacks("locked"), do: consume, restore: fixed(false)},
	{canonical: blocks("piston", "sticky_piston"), prop: "extended", when: lacks("extended_bit"), do: consume, restore: fixed(false)},
	{canonical: blocks("piston_head"), prop: "short", when: lacks("short"), do: consume, restore: fixed(false)},
	{canonical: blocksWhere(isSkull), prop: "powered", when: lacks("powered"), do: consume, restore: fixed(false)},
	// Native open_bit carries openness, not Java's independent power latch.
	{canonical: blocksWithSuffix("_door", "_trapdoor", "_fence_gate"), prop: "powered", do: checkBool("invalid powered property {v}")},
	// The six connections of a chorus plant are minecraft:connection_*,
	// bytes, since 1.26.60.
	{canonical: blocks("chorus_plant"), props: []string{"up", "down", "north", "south", "east", "west"}, nativePrefix: "minecraft:connection_", gate: gateBefore,
		do: boolTo(false, "invalid chorus connection {prop}={v}"), back: toBool},
	// NativeBlockForState carries pose in the block actor, not the palette.
	{canonical: blocksWithSuffix("copper_golem_statue"), prop: "copper_golem_pose", do: copperGolemPose},
	// The tree-growth latch is server-side; native propagule_stage carries age.
	{canonical: blocks("mangrove_propagule"), prop: "stage", do: checkInt(0, 1, "invalid propagule stage {v}")},
	{canonical: candles, prop: "candles", native: "candles", gate: gateAfter, do: offset(-1, 1, 4, "invalid candle count {v}"), back: plus(1)},
	// Power lives in the source actor sidecar, not the native palette.
	{canonical: sculkSensors, prop: "power", when: func(c ruleCtx) bool { return c.nativeProps["redstone_signal"] == nil },
		do: checkInt(0, 15, "invalid sculk sensor power {v}"), restore: fixed(int32(0))},
	{canonical: blocks("structure_block"), prop: "mode", native: "structure_block_type", gate: gateBefore, do: schemaValue,
		back: fromStrings(stateEnum{{"data", "data"}, {"save", "save"}, {"load", "load"}, {"corner", "corner"}},
			"invalid native structure block type {v}", "unsupported native structure block type {q}")},
	{canonical: blocks("hopper"), prop: "enabled", native: "toggle_bit", do: boolTo(true, "invalid hopper enabled property {v}"), back: notBool},
	{canonical: blocks("bell"), native: "toggle_bit", prop: "powered", back: toBool},
	// A huge mushroom's six faces are one native variant.
	{canonical: blocksWhere(isMushroomBlock), props: horizontalSides, native: "huge_mushroom_bits", do: mushroomBits, back: mushroomFacesBack},
	// The side keys already encoded the variant, which reads all six faces.
	{canonical: blocksWhere(isMushroomBlock), props: []string{"up", "down"}, do: consume},
	{canonical: blocks("chiseled_bookshelf"), prop: "slot_*", native: "books_stored", do: bookshelfSlots, back: bookshelfSlotsBack},
	// Bedrock's 0..3 shelf type represents Java's side-chain part, not inventory occupancy.
	{canonical: blocksWhere(isShelf), prop: "side_chain", native: "powered_shelf_type", gate: gateBefore,
		do:   toEnum(shelfSideChains, "invalid shelf side chain {v}", "unsupported shelf side chain {q}"),
		back: fromInts(shelfSideChains, "invalid native shelf type {v}")},
	{canonical: blocks("brewing_stand"), prop: "has_bottle_*", do: brewingStandSlot,
		backKeys: brewingStandSlots[:], back: brewingStandSlotBack},
	{canonical: blocks("comparator"), prop: "mode", native: "output_subtract_bit",
		do: flagOf("invalid comparator mode {v}", []string{"compare", "subtract"}, "subtract"), back: flagTo("subtract", "compare")},
	{canonical: blocks("repeater"), prop: "delay", native: "repeater_delay", do: offset(-1, 1, 4, "invalid repeater delay {v}"), back: repeaterDelayBack},
	// Bedrock tells cave vines with berries by their name.
	{canonical: blocksWithPrefix("cave_vines"), prop: "berries", do: consume, restore: func(c ruleCtx) error {
		c.out["berries"] = strings.HasSuffix(c.native, "with_berries")
		return nil
	}},
	{canonical: blocksWhere(isCampfire), prop: "lit", native: "extinguished", do: boolTo(true, "invalid campfire lit property {v}"), back: notBool},
	// Java derives this state from the hay block below; Bedrock recalculates it.
	{canonical: blocksWhere(isCampfire), prop: "signal_fire", do: consume, restore: fixed(false)},
	// The five sides fire burns on are minecraft:connection_*, bytes, since
	// 1.26.60. Soul fire has none.
	{canonical: blocks("fire"), props: []string{"north", "south", "east", "west", "up"}, nativePrefix: "minecraft:connection_", gate: gateBefore,
		do: boolTo(false, "invalid fire connection {prop}={v}"), back: toBool},
	{canonical: blocks("vine"), props: horizontalSides, native: "vine_direction_bits", do: vineBits, back: vineBitsBack},
	// Java's top attachment has no Bedrock vine_direction_bits equivalent.
	{canonical: blocks("vine"), prop: "up", do: consume},
	{canonical: blocksWhere(isFire), prop: "age", native: "age", gate: gateBefore, do: schemaValue},
	// Bedrock tells lit furnaces, lamps, ores and torches by their name.
	{canonical: blocksContaining("furnace").or(blocks("smoker")).or(isRedstoneLitBlock), prop: "lit", do: consume},
	// Pressure plates are powered by a signal above zero.
	{canonical: blocksWithSuffix("_pressure_plate"), native: "redstone_signal", prop: "powered", back: func(c ruleCtx, value any) error {
		c.out["powered"] = intPropertyValue(value) > 0
		return nil
	}},
	{prop: "power", native: "redstone_signal", when: func(c ruleCtx) bool { return c.nativeProps["redstone_signal"] != nil },
		do: offset(0, 0, 15, "invalid redstone power {v}"), back: toInt},
	{prop: "layers", native: "height", gate: gateBefore, do: offset(-1, 1, int(^uint(0)>>1), "invalid snow layer count {v}"), back: plus(1)},
	{canonical: blocks("repeater", "comparator"), prop: "powered", do: consume},
	{prop: "waterlogged", do: waterlogged},
	{canonical: blocksWhere(isMultiFaceBlock), props: []string{"down", "up", "north", "south", "west", "east"}, native: "multi_face_direction_bits",
		do: multiFaceBits, back: multiFaceBitsBack},
	// Java leaf distance is derived from nearby logs. The Bedrock palette stores only
	// persistent_bit/update_bit; recomputing distance requires the neighborhood, so it
	// is intentionally reconstructed as the conservative distance 7.
	{canonical: blocksWhere(isLeafBlock), prop: "distance", do: consume, restore: unlessSet(int32(7))},
	// A double slab is a block of its own in Bedrock.
	{canonical: blocksWithSuffix("_slab"), prop: "type", native: "minecraft:vertical_half", gate: gateAfter, do: slabType, back: slabTypeBack},
	{canonical: blocks("bamboo"), prop: "leaves", native: "bamboo_leaf_size", gate: gateBefore,
		do:   toEnum(bambooLeaves, "invalid bamboo leaves {v}", "unsupported bamboo leaves {q}"),
		back: fromStrings(bambooLeaves, "invalid native bamboo leaf size {v}", "unsupported bamboo leaf size {q}")},
	{canonical: blocks("bamboo"), prop: "age", do: consume},
	{canonical: blocks("tall_seagrass"), onNative: blocks("seagrass"), prop: "half", do: consume},
	{canonical: blocksWhere(isRail), prop: "shape", native: "rail_direction",
		do: toEnum(railShapes, "invalid rail shape {v}", "unsupported rail shape {q}"), back: fromInts(railShapes, "")},
	{canonical: blocksWithSuffix("_stairs"), prop: "shape", native: "minecraft:corner", gate: gateBefore, do: stairShape, back: stairShapeBack},
	{canonical: blocksWhere(isGrindstone), prop: "face", native: "attachment", gate: gateBefore,
		do:   toEnum(grindstoneFaces, "invalid grindstone face {v}", "unsupported grindstone face {q}"),
		back: fromStrings(grindstoneFaces, "unsupported native grindstone attachment {v}", "unsupported native grindstone attachment {v}")},
	{canonical: blocks("bee_nest", "beehive"), prop: "facing", native: "direction", gate: gateBefore, do: horizontalFacing,
		back: fromInts(horizontalFacings, "unsupported native bee direction {v}")},
	{canonical: blocksWhere(isBell), prop: "attachment", native: "attachment", gate: gateBefore,
		do:   toEnum(bellAttachments, "invalid bell attachment {v}", "unsupported bell attachment {q}"),
		back: fromStrings(bellAttachments, "unsupported native bell attachment {v}", "unsupported native bell attachment {v}")},
	{canonical: blocksWhere(isButton), props: []string{"face", "facing"}, native: "facing_direction", gate: gateBefore, do: buttonFacingRule,
		restore: buttonFaceBack},
	{canonical: blocksWhere(isLever), props: []string{"face", "facing"}, native: "lever_direction", gate: gateBefore, do: leverDirectionRule,
		back: leverDirectionBack},
	{canonical: blocks("big_dripleaf_stem"), native: "big_dripleaf_tilt", back: drop},
	{canonical: blocks("big_dripleaf"), prop: "tilt", native: "big_dripleaf_tilt", gate: gateBefore,
		do:   toEnum(dripleafTilts, "invalid big dripleaf tilt {v}", "unsupported big dripleaf tilt {q}"),
		back: fromStrings(dripleafTilts, "invalid native big dripleaf tilt {v}", "unsupported native big dripleaf tilt {q}")},
	{canonical: blocksWhere(isTrapdoor), prop: "facing", native: "direction", gate: gateBefore,
		do: toEnum(trapdoorFacings, "invalid trapdoor facing {v}", "unsupported trapdoor facing {q}"), back: fromInts(trapdoorFacings, "")},
	{onNative: blocksWhere(isSign).or(isRail), native: "direction", back: drop},
	{canonical: blocksWhere(isBell).or(isGrindstone), prop: "facing", native: "direction", gate: gateBefore, do: horizontalFacing},
	{native: "direction", prop: "facing", back: fromInts(horizontalFacings, "")},
	// Unattached stems point up; the attached ones are their own Java blocks.
	{canonical: blocks("melon_stem", "pumpkin_stem"), native: "facing_direction", set: stemFacing, backKeys: facingKeys, back: drop},
	{canonical: blocks("jigsaw"), backKeys: facingKeys, back: facingBack(nil)},
	// Bedrock's piston facing_direction numbers the horizontal directions the
	// other way round.
	{canonical: blocksWhere(isPistonFamily), backKeys: facingKeys, back: facingBack(func(c ruleCtx, facing string) {
		c.out["facing"] = pistonNativeHorizontal(facing)
	})},
	{canonical: blocksWhere(isSkull), prop: "facing", native: "facing_direction", gate: gateBefore, do: facingTo, backKeys: facingKeys,
		back: facingBack(func(c ruleCtx, facing string) {
			if facing == "up" {
				c.out["rotation"] = int32(0)
			} else {
				c.out["facing"] = facing
			}
		})},
	{canonical: blocksWithSuffix("_door"), prop: "facing", native: "minecraft:cardinal_direction", gate: gateBefore,
		do: toEnum(doorFacings, "invalid door facing {v}", "unsupported door facing {q}"), backKeys: facingKeys,
		back: facingBack(func(c ruleCtx, facing string) {
			for _, pair := range doorFacings {
				if pair.native == facing {
					facing = pair.canonical.(string)
					break
				}
			}
			c.out["facing"] = facing
		})},
	{canonical: blocksWithSuffix("_coral_wall_fan"), prop: "facing", native: "coral_direction", gate: gateBefore,
		do:   toEnum(coralWallFacings, "invalid coral wall fan facing {v}", "unsupported coral wall fan facing {q}"),
		back: fromInts(coralWallFacings, "unsupported coral wall fan direction {v}")},
	{prop: "facing", natives: facingPropertyCandidates[:], do: facingTo},
	{backKeys: facingKeys, back: facingBack(func(c ruleCtx, facing string) { c.out["facing"] = facing })},
	{native: "weirdo_direction", prop: "facing", back: fromInts(stairFacings, "")},
	{native: "minecraft:block_face", prop: "facing", back: toSame},
	{prop: "rotation", natives: rotationPropertyCandidates[:], do: schemaValue},
	{onNative: blocksWhere(isStandingSign).or(isBanner).or(isSkull), native: "ground_sign_direction", prop: "rotation", back: toInt},
	{native: "ground_sign_direction", back: drop},
	// Bedrock's skull palette has only six facing states; the Java 16-step
	// floor rotation is retained by its block-entity payload, not block state.
	{canonical: blocksWhere(isSkull), prop: "rotation", native: "facing_direction", gate: gateBefore, do: func(ruleCtx, any) (string, any, error) {
		return "", int32(1), nil
	}},
	{canonical: blocks("pale_moss_carpet"), prop: "bottom", native: "upper_block_bit", gate: gateBefore,
		do: boolTo(true, "invalid pale moss bottom property {v}"), back: notBool},
	{prop: "half", native: "minecraft:vertical_half", gate: gateBefore, do: schemaValue, back: toSame},
	{prop: "half", native: "upside_down_bit", gate: gateBefore,
		do: flagOf("invalid half {v} on {block}", []string{"top", "bottom"}, "top"), back: flagToIf("top", "bottom")},
	{prop: "half", native: "upper_block_bit", gate: gateBefore,
		do: flagOf("invalid half {v} on {block}", []string{"upper", "lower", "top", "bottom"}, "upper", "top"), back: flagToIf("upper", "lower")},
	{canonical: blocks("bed", "straw_bed"), prop: "part", native: "head_piece_bit", gate: gateBefore,
		do: flagOf("invalid bed part {v}", []string{"head", "foot"}, "head"), back: flagTo("head", "foot")},
	{prop: "in_wall", native: "in_wall_bit", gate: gateBefore, do: schemaValue, back: toBool},
	// Bedrock stores note-block sound, pitch and power in its block actor, not palette state.
	{canonical: blocks("note_block"), props: []string{"instrument", "note", "powered"}, do: consume},
	// Record presence is represented by the jukebox block actor.
	{canonical: blocks("jukebox"), prop: "has_record", do: consume},
	// Book contents and presence are represented by the lectern block actor.
	{canonical: blocks("lectern"), prop: "has_book", do: consume},
	// Pot sherds and cracking are carried by the decorated-pot block actor.
	{canonical: blocks("decorated_pot"), prop: "cracked", do: consume},
	{prop: "hinge", native: "door_hinge_bit", gate: gateBefore,
		do: flagOf("invalid door hinge {v}", []string{"left", "right"}, "right"), back: flagToIf("right", "left")},
	{canonical: blocksWhere(isLeafBlock), prop: "persistent", native: "persistent_bit", gate: gateBefore,
		do: boolTo(false, "invalid persistent leaf property {v}"), back: toBoolIf, restore: unlessSet(false)},
	{canonical: blocksWhere(isWall), props: horizontalSides, nativePrefix: "wall_connection_type_", gate: gateBefore, do: wallSide,
		back: func(c ruleCtx, value any) error {
			if text, ok := stringProperty(value); ok {
				if text == "short" {
					value = "low"
				}
				c.out[c.prop] = value
			}
			return nil
		}},
	{nativePrefix: "wall_connection_type_", back: func(c ruleCtx, value any) error {
		if text, ok := stringProperty(value); ok {
			c.out[c.prop] = text != "none"
		}
		return nil
	}},
	{canonical: blocks("pale_moss_carpet"), props: horizontalSides, nativePrefix: "pale_moss_carpet_side_", gate: gateBefore,
		do: paleMossSide, back: paleMossSideBack},
	// How wire connects to each side is redstone_<side> since 1.26.60, of
	// Java's values.
	{canonical: blocksWhere(isRedstoneWire), props: horizontalSides, nativePrefix: "redstone_", gate: gateBefore,
		do:   toEnum(wireSides, "invalid redstone wire side {prop}={v}", "unsupported redstone wire side {prop}={q}"),
		back: fromStrings(wireSides, "invalid native redstone wire side {key}={v}", "unsupported native redstone wire side {key}={q}")},
	{canonical: blocksWhere(isConnectionBlock), props: horizontalSides, nativePrefix: "minecraft:connection_", gate: gateBefore,
		do: boolTo(false, "invalid connection {prop}={v}"), back: toBool},
	{canonical: blocksWhere(isWall), prop: "up", native: "wall_post_bit", gate: gateBefore, do: boolTo(false, "invalid wall post property {v}")},
	{native: "wall_post_bit", prop: "up", back: toBool},
	{canonical: blocksWhere(isLever), native: "open_bit", prop: "powered", back: toBool},
	{prop: "powered", natives: poweredPropertyCandidates[:], do: boolTo(false, "invalid powered property {v}")},
	{backKeys: []string{"button_pressed_bit", "powered_bit", "output_lit_bit"}, prop: "powered", back: toBool},
	{native: "rail_data_bit", prop: "powered", back: toBoolIf},
	{prop: "powered", native: "redstone_signal", gate: gateBefore, do: poweredSignal},
	{canonical: sculkSensors, prop: "sculk_sensor_phase", native: "sculk_sensor_phase", gate: gateBefore,
		do:   toEnum(sculkPhases, "invalid sculk sensor phase {v}", "unsupported sculk sensor phase {q}"),
		back: fromInts(sculkPhases, "unsupported native sculk sensor phase {v}")},
	{canonical: blocks("sculk_shrieker"), prop: "shrieking", native: "active", gate: gateBefore, do: boolTo(false, "invalid shrieking property {v}"), back: toBool},
	{canonical: blocks("turtle_egg"), prop: "eggs", native: "turtle_egg_count", do: turtleEggs,
		back: fromStrings(turtleEggCounts, "invalid native turtle egg count {v}", "unsupported native turtle egg count {q}")},
	{canonical: blocks("turtle_egg", "sniffer_egg"), prop: "hatch", native: "cracked_state", do: eggHatch,
		back: fromStrings(eggHatches, "invalid native turtle egg crack state {v}", "unsupported native turtle egg crack state {q}")},
	{canonical: blocks("scaffolding"), prop: "distance", native: "stability", gate: gateBefore, do: schemaValue, back: toInt},
	{canonical: blocks("scaffolding"), prop: "bottom", when: lacks("bottom"), do: consume, restore: fixed(false)},
	// Bedrock distinguishes native fan orientation; Java coral fans do not.
	{canonical: blocksWithSuffix("_coral_fan"), prop: "coral_fan_direction", native: "coral_fan_direction", do: consume, back: drop},
	{canonical: blocks("dried_ghast"), prop: "hydration", native: "rehydration_level", gate: gateBefore, do: schemaValue, back: toInt},
	// Bedrock stores this Java enum as an integer palette property.
	{canonical: blocks("trial_spawner"), prop: "trial_spawner_state", native: "trial_spawner_state",
		do:   toEnum(trialSpawnerState, "invalid trial spawner state {v}", "unsupported trial spawner state {q}"),
		back: fromInts(trialSpawnerState, "unsupported native trial spawner state {v}")},
	// Attached stems are their own Java blocks, fully grown.
	{canonical: blocks("attached_melon_stem", "attached_pumpkin_stem"), native: "growth", set: func(c ruleCtx) error {
		c.out["growth"] = valueForSchema(int32(7), c.nativeProps["growth"])
		return nil
	}, back: drop},
	{native: "growth", prop: "age", back: toInt},
	{prop: "age", natives: agePropertyCandidates[:], do: schemaValue},
	{backKeys: []string{"twisting_vines_age", "weeping_vines_age", "propagule_stage"}, prop: "age", back: toInt},
	// The age of cave vines with berries is their name.
	{onNative: blocksWithPrefix("cave_vines"), native: "growing_plant_age", set: func(c ruleCtx) error {
		if _, exists := c.out["growing_plant_age"]; !exists {
			c.out["growing_plant_age"] = int32(0)
		}
		return nil
	}, back: func(c ruleCtx, value any) error {
		if c.native != "minecraft:cave_vines_body_with_berries" {
			c.out["age"] = intPropertyValue(value)
		}
		return nil
	}},
	{native: "growing_plant_age", back: func(c ruleCtx, _ any) error {
		return fmt.Errorf("java state codec: unsupported native growing_plant_age on %s", c.native)
	}},
	{canonical: blocks("bamboo"), prop: "stage", native: "age_bit", gate: gateBefore,
		do: flagOfInt("invalid bamboo stage {v}"), back: boolIntIf},
	{canonical: blocksContaining("sapling"), native: "age_bit", prop: "stage", back: boolIntIf},
	{prop: "stage", native: "age_bit", gate: gateBefore, do: flagOfInt("invalid plant stage {v}")},
	{native: "age_bit", prop: "age", back: boolIntIf},
	{canonical: blocks("light"), prop: "level", do: consume},
	{canonical: blocks("water_cauldron", "powder_snow_cauldron"), prop: "level", native: "fill_level", do: cauldronLevel, back: func(c ruleCtx, value any) error {
		c.out["level"] = intPropertyValue(value)/2 + intPropertyValue(value)%2
		return nil
	}},
	{native: "fill_level", back: drop},
	{canonical: blocks("composter"), prop: "level", native: "composter_fill_level", gate: gateBefore, do: schemaValue, back: toInt},
	{prop: "level", natives: levelPropertyCandidates[:], do: schemaValue},
	{canonical: blocks("water", "lava"), prop: "level", native: "liquid_depth", set: func(c ruleCtx) error {
		if level, ok := intProperty(c.canonicalProps["level"]); ok {
			c.out["liquid_depth"] = int32(level)
		}
		return nil
	}, back: toInt},
	// Chest left/right/single is neighbor-derived; Bedrock infers the pair from adjacent chests.
	{canonical: blocksWhere(isChest), prop: "type", do: func(_ ruleCtx, value any) (string, any, error) {
		if _, ok := stringProperty(value); ok {
			return "", consumed, nil
		}
		return "", passed, nil
	}},
	// Pane/fence/cable connections are Java neighbor-derived and represented by their four side properties.
	{canonical: blocksWhere(isConnectionBlock), prop: "shape", do: consume},
	{canonical: blocksWhere(isTorchLike), prop: "face", native: "torch_facing_direction", gate: gateBefore, do: func(c ruleCtx, _ any) (string, any, error) {
		text, err := nativeTorchFacing(c.canonicalProps)
		return "", text, err
	}, back: func(c ruleCtx, value any) error {
		text, ok := stringProperty(value)
		if !ok || text == "top" {
			return nil
		}
		for _, pair := range torchFacings {
			if pair.native == text {
				c.out["facing"] = pair.canonical
				return nil
			}
		}
		return fmt.Errorf("java state codec: unsupported native torch facing %q", text)
	}},
	// Fixed native properties.
	{canonical: blocks("torch", "soul_torch", "redstone_torch", "copper_torch"), native: "torch_facing_direction", set: setNative("top")},
	{canonical: blocksWithSuffix("_hanging_sign"), set: hangingSign},
	// Bedrock sea-pickle state is not the Java waterlogged property; liquid uses the secondary layer.
	{canonical: blocks("sea_pickle"), native: "dead_bit", set: func(c ruleCtx) error {
		waterlogged, _ := boolProperty(c.canonicalProps["waterlogged"])
		c.out["dead_bit"] = nativeBool(!waterlogged, c.nativeProps["dead_bit"])
		return nil
	}, back: drop},
	{native: "dead_bit", back: func(c ruleCtx, _ any) error {
		return fmt.Errorf("java state codec: unsupported dead_bit on %s", c.native)
	}},
	// The native liquid variant selects the Java cauldron block name.
	{canonical: blocks("cauldron", "water_cauldron", "powder_snow_cauldron", "lava_cauldron"), onNative: blocks("cauldron"),
		native: "cauldron_liquid", set: cauldronLiquid, back: drop},
	{canonical: blocks("comparator"), native: "output_lit_bit", set: func(c ruleCtx) error {
		if _, exists := c.nativeProps["output_lit_bit"]; exists {
			powered, ok := boolProperty(c.canonicalProps["powered"])
			if !ok {
				return fmt.Errorf("java state codec: comparator has invalid powered property %v", c.canonicalProps["powered"])
			}
			c.out["output_lit_bit"] = nativeBool(powered, c.nativeProps["output_lit_bit"])
		}
		return nil
	}},
	{canonical: blocksWithSuffix("_slab"), set: func(c ruleCtx) error {
		if slabType, ok := stringProperty(c.canonicalProps["type"]); ok && slabType == "double" {
			// A double slab is represented by its distinct native block name.
			delete(c.out, "type")
		}
		return nil
	}},
	// Native head/stem variants are converted to Java block names after property decoding.
	{onNative: blocks("big_dripleaf"), native: "big_dripleaf_head", set: func(c ruleCtx) error {
		if head, ok := c.nativeProps["big_dripleaf_head"]; ok {
			c.out["big_dripleaf_head"] = nativeBool(c.canonical == "minecraft:big_dripleaf", head)
		}
		return nil
	}, back: drop},
	// Old-style Bedrock flower aliases encode species in this palette property.
	{onNative: blocks("red_flower"), set: species(redFlowerNativeTypes, "flower alias", "red flower", "red_flower_type", "flower_type", "type")},
	{onNative: blocks("double_plant"), set: species(doublePlantNativeTypes, "double-plant alias", "double plant", "double_plant_type", "tall_grass_type", "type")},
	{backKeys: []string{"red_flower_type", "flower_type", "double_plant_type", "tall_grass_type"}, back: drop},
	// Converted to Java seagrass/tall_seagrass by the block-family adapter.
	{canonical: blocks("tall_seagrass"), onNative: blocks("seagrass"), native: "sea_grass_type", set: tallSeagrass},
	{native: "sea_grass_type", back: drop},
	{canonical: blocks("kelp_plant"), onNative: blocks("kelp"), native: "kelp_age", set: setNative(int32(0))},
	{native: "kelp_age", prop: "age", back: toInt},
	// Java names for native properties.
	{prop: "open", native: "open_bit", gate: gateBefore, do: schemaValue, back: toBool},
	{prop: "extended", native: "extended_bit", gate: gateBefore, do: schemaValue, back: toBool},
	{prop: "triggered", native: "triggered_bit", gate: gateBefore, do: schemaValue, back: toBool},
	{prop: "locked", native: "open_bit", gate: gateBefore, do: schemaValue},
	{prop: "bites", native: "bite_counter", gate: gateBefore, do: schemaValue, back: toInt},
	{prop: "berries", native: "berry", gate: gateBefore, do: schemaValue, back: toBool},
	{prop: "attached", native: "attached_bit", gate: gateBefore, do: schemaValue, back: toBool},
	{prop: "mode", native: "output_subtract_bit", gate: gateBefore, do: schemaValue},
	{prop: "conditional", native: "conditional_bit", gate: gateBefore, do: schemaValue, back: toBool},
	{prop: "enabled", native: "enabled_bit", gate: gateBefore, do: schemaValue, back: toBool},
	{prop: "occupied", native: "occupied_bit", gate: gateBefore, do: schemaValue, back: toBool},
	{prop: "part", native: "head_piece_bit", gate: gateBefore, do: schemaValue},
	{prop: "disarmed", native: "disarmed_bit", gate: gateBefore, do: schemaValue, back: toBool},
	{prop: "axis", native: "pillar_axis", gate: gateBefore, do: schemaValue, back: toSame},
	{prop: "eye", native: "end_portal_eye_bit", gate: gateBefore, do: schemaValue, back: toBool},
	{prop: "charges", native: "respawn_anchor_charge", gate: gateBefore, do: schemaValue, back: toInt},
	{canonical: blocks("tnt"), prop: "unstable", native: "explode_bit", back: toBool},
	{native: "explode_bit", back: drop},
	{prop: "unstable", native: "explode_bit", gate: gateBefore, do: schemaValue},
	{prop: "dusted", native: "brushed_progress", gate: gateBefore, do: schemaValue, back: toInt},
	{prop: "drag", native: "drag_down", gate: gateBefore, do: schemaValue, back: toBool},
	{canonical: blocks("suspicious_sand", "suspicious_gravel"), native: "hanging", back: drop},
	{native: "hanging", prop: "hanging", back: toBool},
	{native: "lit", prop: "lit", back: toBool},
	{backKeys: []string{"can_summon", "natural", "ominous"}, back: func(c ruleCtx, value any) error {
		c.out[c.target] = nativeBoolValue(value)
		return nil
	}},
	// Native metadata with no Java counterpart: Bedrock's update scheduling and
	// flower-pot refresh flags, snow cover, transient growth and attachment,
	// support checks, bloom animation, stalk thickness and combustion.
	{backKeys: []string{"update_bit", "covered_bit", "suspended_bit", "stability_check", "bloom", "bamboo_stalk_thickness", "infiniburn_bit"}, back: drop},
}
