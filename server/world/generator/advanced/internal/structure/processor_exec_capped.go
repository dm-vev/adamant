package structure

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/dm-vev/adamant/server/internal/vanilla"
)

func compileCappedProcessor(config map[string]any, env ProcessorEnvironment) (Processor, error) {
	delegateConfig, ok := config["delegate"].(map[string]any)
	if !ok {
		return Processor{}, fmt.Errorf("capped processor has no delegate")
	}
	processorType, _ := delegateConfig["processor_type"].(string)
	processorType = strings.TrimPrefix(processorType, "minecraft:")
	delegateConfig = mergeConfigWithoutType(delegateConfig)
	compiled, err := compileProcessor(ProcessorSpec{Type: processorType, Config: delegateConfig}, env)
	if err != nil {
		return Processor{}, err
	}
	return Processor{
		EvaluatesEntirePieceState: true,
		finalize: func(ctx ProcessContext, original []Block, originalIndices []int, blocks []Block) ([]Block, error) {
			if len(blocks) == 0 || len(originalIndices) != len(blocks) {
				return blocks, nil
			}
			randomSource := vanilla.NewLegacyRandom(env.WorldSeed)
			origin := ctx.Origin
			random := randomSource.ForkPositional().At(origin[0], origin[1], origin[2])
			limit := cappedLimit(config["limit"], &random)
			if limit < 0 {
				return nil, fmt.Errorf("capped processor has negative limit %d", limit)
			}
			limit = min(limit, len(blocks))
			if limit == 0 || compiled.Process == nil {
				return blocks, nil
			}
			indices := make([]int, len(blocks))
			for index := range indices {
				indices[index] = index
			}
			for index := len(indices) - 1; index > 0; index-- {
				swap := int(random.NextInt(int32(index + 1)))
				indices[index], indices[swap] = indices[swap], indices[index]
			}
			replaced := 0
			for _, index := range indices {
				before := blocks[index]
				ctx.BlockIndex = originalIndices[index]
				ctx.RelativePosition = original[ctx.BlockIndex].Pos
				ctx.Position = before.Pos
				after, keep, err := compiled.Process(ctx, before)
				if err != nil {
					return nil, err
				}
				if keep && (before.Pos != after.Pos || before.State.Name != after.State.Name || !equalProperties(before.State.Properties, after.State.Properties) || !reflect.DeepEqual(before.NBT, after.NBT)) {
					blocks[index] = after
					replaced++
					if replaced == limit {
						break
					}
				}
			}
			return blocks, nil
		},
	}, nil
}

func cappedLimit(value any, random *vanilla.Random) int {
	switch provider := value.(type) {
	case float64:
		return int(provider)
	case int:
		return provider
	case int32:
		return int(provider)
	case map[string]any:
		kind := strings.TrimPrefix(stringConfigValue(provider["type"]), "minecraft:")
		if kind != "uniform" {
			return intConfigValue(provider["value"])
		}
		minimum := int32(intConfigValue(provider["min_inclusive"]))
		maximum := int32(intConfigValue(provider["max_inclusive"]))
		width := int64(maximum) - int64(minimum) + 1
		if width <= 0 || width > 1<<31 {
			// Wider ranges necessarily have a negative minimum, which the
			// finalizer rejects before shuffling.
			return int(minimum)
		}
		if width == 1<<31 {
			// NextInt cannot take 2^31. Its power-of-two path would use
			// all 31 high bits of one legacy draw for this bound.
			return int(minimum) + int(uint32(random.NextInt32())>>1)
		}
		return int(minimum + random.NextInt(int32(width)))
	default:
		return 0
	}
}

func mergeConfigWithoutType(config map[string]any) map[string]any {
	out := make(map[string]any, max(0, len(config)-1))
	for key, value := range config {
		if key != "processor_type" {
			out[key] = value
		}
	}
	return out
}
