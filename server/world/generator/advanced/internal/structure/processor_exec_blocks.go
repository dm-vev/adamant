package structure

import (
	"fmt"
	"log/slog"
	"reflect"
	"strings"

	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
)

func compileGravity(config map[string]any, env ProcessorEnvironment) (Processor, error) {
	offset := asInt32(config["offset"])
	heightmap, _ := config["heightmap"].(string)
	oceanFloor := strings.Contains(strings.ToLower(heightmap), "ocean_floor")
	return processor(func(ctx ProcessContext, b Block) (Block, bool, error) {
		if env.BaseHeight == nil {
			return b, false, fmt.Errorf("gravity processor requires base-height queries")
		}
		height := env.BaseHeight(b.Pos[0], b.Pos[2], oceanFloor)
		b.Pos[1] = height + offset + ctx.RelativePosition[1]
		return b, true, nil
	}), nil
}

func compileBlockIgnore(config map[string]any) (Processor, error) {
	values, ok := config["blocks"].([]any)
	if !ok {
		return Processor{}, fmt.Errorf("block_ignore has no blocks")
	}
	ignored := make(map[string]struct{}, len(values))
	for _, v := range values {
		if name, ok := v.(string); ok {
			ignored[name] = struct{}{}
		}
	}
	return processor(func(_ ProcessContext, b Block) (Block, bool, error) {
		_, drop := ignored[b.State.Name]
		return b, !drop, nil
	}), nil
}

func compileBlockRot(config map[string]any, env ProcessorEnvironment) (Processor, error) {
	probability := asFloat32(config["integrity"])
	tag := ""
	var names map[string]struct{}
	selection, restricted := config["rottable_blocks"]
	switch values := selection.(type) {
	case nil:
	case string:
		if value, isTag := strings.CutPrefix(values, "#"); isTag {
			tag = value
		} else {
			names = map[string]struct{}{world.NormaliseBlockName(values): {}}
		}
	case []any:
		names = make(map[string]struct{}, len(values))
		for _, value := range values {
			name, ok := value.(string)
			if !ok {
				return Processor{}, fmt.Errorf("block-rot holder is not a block identifier")
			}
			names[world.NormaliseBlockName(name)] = struct{}{}
		}
	default:
		return Processor{}, fmt.Errorf("invalid block-rot holder set %T", selection)
	}
	return processor(func(ctx ProcessContext, block Block) (Block, bool, error) {
		if tag != "" {
			match, err := gamedata.BlockTagContains(tag, block.State.Name)
			if err != nil {
				return block, false, err
			}
			if !match {
				return block, true, nil
			}
		}
		if restricted && tag == "" {
			if _, ok := names[block.State.Name]; !ok {
				return block, true, nil
			}
		}
		var positional vanilla.Random
		random := processorRandom(env.SettingsRandom, ctx.Position, &positional)
		return block, random.NextFloat() <= probability, nil
	}), nil
}

func compileBlackstoneReplace() (Processor, error) {
	replacements := map[string]string{
		"minecraft:cobblestone":              "minecraft:blackstone",
		"minecraft:mossy_cobblestone":        "minecraft:blackstone",
		"minecraft:stone":                    "minecraft:polished_blackstone",
		"minecraft:stone_bricks":             "minecraft:polished_blackstone_bricks",
		"minecraft:mossy_stone_bricks":       "minecraft:polished_blackstone_bricks",
		"minecraft:cobblestone_stairs":       "minecraft:blackstone_stairs",
		"minecraft:mossy_cobblestone_stairs": "minecraft:blackstone_stairs",
		"minecraft:stone_stairs":             "minecraft:polished_blackstone_stairs",
		"minecraft:stone_brick_stairs":       "minecraft:polished_blackstone_brick_stairs",
		"minecraft:mossy_stone_brick_stairs": "minecraft:polished_blackstone_brick_stairs",
		"minecraft:cobblestone_slab":         "minecraft:blackstone_slab",
		"minecraft:mossy_cobblestone_slab":   "minecraft:blackstone_slab",
		"minecraft:smooth_stone_slab":        "minecraft:polished_blackstone_slab",
		"minecraft:stone_slab":               "minecraft:polished_blackstone_slab",
		"minecraft:stone_brick_slab":         "minecraft:polished_blackstone_brick_slab",
		"minecraft:mossy_stone_brick_slab":   "minecraft:polished_blackstone_brick_slab",
		"minecraft:stone_brick_wall":         "minecraft:polished_blackstone_brick_wall",
		"minecraft:mossy_stone_brick_wall":   "minecraft:polished_blackstone_brick_wall",
		"minecraft:cobblestone_wall":         "minecraft:blackstone_wall",
		"minecraft:mossy_cobblestone_wall":   "minecraft:blackstone_wall",
		"minecraft:chiseled_stone_bricks":    "minecraft:chiseled_polished_blackstone",
		"minecraft:cracked_stone_bricks":     "minecraft:cracked_polished_blackstone_bricks",
		"minecraft:iron_bars":                "minecraft:iron_chain",
	}
	return processor(func(_ ProcessContext, b Block) (Block, bool, error) {
		name, ok := replacements[b.State.Name]
		if !ok {
			return b, true, nil
		}
		properties := make(map[string]any)
		for key, value := range b.State.Properties {
			if strings.Contains(b.State.Name, "stairs") && (key == "facing" || key == "half" || key == "shape") || strings.Contains(b.State.Name, "slab") && key == "type" {
				properties[key] = value
			}
		}
		b.State = world.BlockState{Name: name, Properties: properties}
		return b, true, nil
	}), nil
}

func compileJigsawReplace(log *slog.Logger) (Processor, error) {
	if log == nil {
		log = slog.Default()
	}
	return processor(func(ctx ProcessContext, b Block) (Block, bool, error) {
		if b.State.Name != "minecraft:jigsaw" {
			return b, true, nil
		}
		if b.NBT == nil {
			log.Warn("jigsaw block is missing NBT", "position", ctx.Position)
			return b, true, nil
		}
		finalState, ok := b.NBT["final_state"].(string)
		if !ok {
			finalState = "minecraft:air"
		}
		state, err := world.ParseBlockState(finalState)
		if err != nil {
			log.Error("Invalid jigsaw final_state", "state", finalState, "position", ctx.Position, "error", err)
			return b, false, nil
		}
		if state.Name == "minecraft:structure_void" {
			return b, false, nil
		}
		b.State = state
		b.NBT = nil
		return b, true, nil
	}), nil
}

// baseBlockNameOrEmpty treats a missing block, including a typed nil pointer
// inside world.Block, as a non-match for protection and lava checks.
func baseBlockNameOrEmpty(base world.Block) string {
	if v := reflect.ValueOf(base); base == nil || v.Kind() == reflect.Pointer && v.IsNil() {
		return ""
	}
	name, _ := base.EncodeBlock()
	return name
}

func compileProtectedBlocks(config map[string]any, env ProcessorEnvironment) (Processor, error) {
	tag, _ := config["value"].(string)
	if tag == "" {
		return Processor{}, fmt.Errorf("protected_blocks processor missing value tag")
	}
	return processor(func(ctx ProcessContext, b Block) (Block, bool, error) {
		var base string
		switch {
		case env.BaseBlockName != nil:
			base = env.BaseBlockName(ctx.Position[0], ctx.Position[1], ctx.Position[2])
		case env.BaseBlock != nil:
			base = baseBlockNameOrEmpty(env.BaseBlock(ctx.Position[0], ctx.Position[1], ctx.Position[2]))
			if base == "" {
				return b, true, nil
			}
		default:
			return b, true, nil
		}
		protected, err := gamedata.BlockTagContains(tag, base)
		return b, !protected, err
	}), nil
}

func compileBlockAge(config map[string]any, env ProcessorEnvironment) (Processor, error) {
	mossiness := asFloat32(config["mossiness"])
	return processor(func(ctx ProcessContext, b Block) (Block, bool, error) {
		var positional vanilla.Random
		random := processorRandom(env.SettingsRandom, ctx.Position, &positional)
		state := b.State
		switch state.Name {
		case "minecraft:stone", "minecraft:stone_bricks", "minecraft:chiseled_stone_bricks":
			if random.NextFloat() >= 0.5 {
				return b, true, nil
			}
			// Java eagerly constructs both stair alternatives before selecting
			// the replacement. Consume both pairs without allocating unused maps.
			facing, half := random.NextInt(4), random.NextInt(2)
			mossyFacing, mossyHalf := random.NextInt(4), random.NextInt(2)
			mossy := random.NextFloat() < mossiness
			choice := random.NextInt(2)
			state = world.BlockState{Name: "minecraft:cracked_stone_bricks"}
			if mossy {
				state.Name = "minecraft:mossy_stone_bricks"
			}
			if choice == 1 {
				state.Name = "minecraft:stone_brick_stairs"
				if mossy {
					state.Name = "minecraft:mossy_stone_brick_stairs"
					facing, half = mossyFacing, mossyHalf
				}
				state.Properties = map[string]any{
					"facing": [...]string{"north", "east", "south", "west"}[facing],
					"half":   [...]string{"top", "bottom"}[half],
					"shape":  "straight", "waterlogged": false,
				}
			}
		case "minecraft:obsidian":
			if random.NextFloat() < 0.15 {
				state.Name = "minecraft:crying_obsidian"
			}
		default:
			if matches, _ := gamedata.BlockTagContains("minecraft:stairs", state.Name); matches {
				if random.NextFloat() >= 0.5 {
					return b, true, nil
				}
				if random.NextFloat() < mossiness {
					if random.NextInt(2) == 0 {
						state.Name = "minecraft:mossy_stone_brick_stairs"
					} else {
						state.Name = "minecraft:mossy_stone_brick_slab"
						state.Properties = agedSlabProperties()
					}
				} else if random.NextInt(2) == 0 {
					state.Name = "minecraft:stone_slab"
					state.Properties = agedSlabProperties()
				} else {
					state.Name = "minecraft:stone_brick_slab"
					state.Properties = agedSlabProperties()
				}
			} else if matches, _ := gamedata.BlockTagContains("minecraft:slabs", state.Name); matches {
				if random.NextFloat() < mossiness {
					state.Name = "minecraft:mossy_stone_brick_slab"
				} else {
					return b, true, nil
				}
			} else if matches, _ := gamedata.BlockTagContains("minecraft:walls", state.Name); matches {
				if random.NextFloat() < mossiness {
					state.Name = "minecraft:mossy_stone_brick_wall"
				} else {
					return b, true, nil
				}
			} else {
				return b, true, nil
			}
		}
		b.State = state
		return b, true, nil
	}), nil
}

func agedSlabProperties() map[string]any {
	return map[string]any{"type": "bottom", "waterlogged": false}
}

func compileLavaSubmerged(env ProcessorEnvironment) (Processor, error) {
	return processor(func(ctx ProcessContext, b Block) (Block, bool, error) {
		if env.BaseBlock == nil {
			return b, true, fmt.Errorf("lava-submerged processor requires base-block queries")
		}
		base := env.BaseBlock(ctx.Position[0], ctx.Position[1], ctx.Position[2])
		name := baseBlockNameOrEmpty(base)
		if name != "minecraft:lava" && name != "minecraft:flowing_lava" {
			return b, true, nil
		}
		shape, err := gamedata.BlockGenerationShape(b.State.Name, b.State.Properties)
		if err != nil {
			return b, true, fmt.Errorf("resolve lava-submerged shape %q: %w", b.State.Name, err)
		}
		if shape.OutlineFull {
			return b, true, nil
		}
		b.State = world.BlockState{Name: "minecraft:lava"}
		return b, true, nil
	}), nil
}
