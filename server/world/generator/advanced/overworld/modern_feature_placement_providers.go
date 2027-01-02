package overworld

import (
	"fmt"
	"math"

	"github.com/dm-vev/adamant/server/internal/vanilla"
)

func featureNumber(v any) int {
	n, ok := v.(float64)
	if !ok || n > 100000 || n < -100000 {
		panic(fmt.Sprintf("overworld: invalid feature number %v", v))
	}
	return int(n)
}

var biomeInfoNoise = func() *vanilla.SimplexNoise {
	r := vanilla.NewLegacyRandom(2345)
	return vanilla.NewSimplexNoiseWithoutOffset(&r)
}()

func sampleHeight(provider map[string]any, r *vanilla.Random, worldMinY, worldMaxY, seaLevel int32) int32 {
	bound := func(v any) int32 { return int32(featureBound(v, worldMinY, worldMaxY, seaLevel)) }
	typeName, typed := provider["type"].(string)
	if !typed {
		return bound(provider)
	}
	typeName = normalizeResource(typeName)
	switch typeName {
	case "constant":
		return bound(provider["value"])
	case "weighted_list":
		distribution, ok := provider["distribution"].([]any)
		if !ok || len(distribution) == 0 {
			panic("overworld: malformed weighted height provider")
		}
		total := int32(0)
		for _, raw := range distribution {
			entry, ok := raw.(map[string]any)
			if !ok {
				panic("overworld: malformed weighted height entry")
			}
			weight := intProviderValue(entry["weight"])
			if weight < 0 || total > int32(2147483647)-weight {
				panic("overworld: invalid height weight")
			}
			total += weight
		}
		if total == 0 {
			panic("overworld: weighted height provider has no positive weight")
		}
		choice := r.NextInt(total)
		for _, raw := range distribution {
			entry := raw.(map[string]any)
			weight := intProviderValue(entry["weight"])
			if choice < weight {
				child, ok := entry["data"].(map[string]any)
				if !ok {
					panic("overworld: weighted height entry has no provider")
				}
				return sampleHeight(child, r, worldMinY, worldMaxY, seaLevel)
			}
			choice -= weight
		}
		panic("overworld: weighted height selection escaped its total")
	case "uniform", "trapezoid", "biased_to_bottom", "very_biased_to_bottom":
		minY, maxY := bound(provider["min_inclusive"]), bound(provider["max_inclusive"])
		switch typeName {
		case "uniform":
			if minY > maxY {
				return minY
			}
			return minY + r.NextInt(maxY-minY+1)
		case "trapezoid":
			if minY > maxY {
				return minY
			}
			plateau := int32(0)
			if value, exists := provider["plateau"]; exists {
				plateau = intProviderValue(value)
			}
			width := maxY - minY
			if plateau >= width {
				return minY + r.NextInt(width+1)
			}
			plateauStart := (width - plateau) / 2
			plateauEnd := width - plateauStart
			return minY + r.NextInt(plateauEnd+1) + r.NextInt(plateauStart+1)
		}
		inner := int32(1)
		if value, exists := provider["inner"]; exists {
			inner = intProviderValue(value)
		}
		if inner < 1 {
			panic("overworld: height inner must be positive")
		}
		extent := maxY - minY - inner + 1
		if extent <= 0 {
			return minY
		}
		if typeName == "biased_to_bottom" {
			limit := r.NextInt(extent)
			return minY + r.NextInt(limit+inner)
		}
		upper := heightNextInt(r, minY+inner, maxY)
		biasedUpper := heightNextInt(r, minY, upper-1)
		return heightNextInt(r, minY, biasedUpper-1+inner)
	default:
		panic("overworld: unsupported height provider " + typeName)
	}
}

// heightNextInt matches Mth.nextInt, which unlike randomBetweenInclusive
// consumes no draw when its endpoints coincide or are inverted.
func heightNextInt(r *vanilla.Random, minimum, maximum int32) int32 {
	if minimum >= maximum {
		return minimum
	}
	return minimum + r.NextInt(maximum-minimum+1)
}

func noiseBasedCount(p featurePos, modifier map[string]any) int {
	factor, ok := modifier["noise_factor"].(float64)
	if !ok || factor == 0 {
		panic("overworld: invalid noise_based_count factor")
	}
	ratio := featureNumber(modifier["noise_to_count_ratio"])
	offset, ok := modifier["noise_offset"].(float64)
	if !ok {
		offset = 0
	}
	noise := biomeInfoNoise.Sample2D(float64(p.x)/factor, float64(p.z)/factor)
	return int(math.Ceil((noise + offset) * float64(ratio)))
}

func noiseThresholdCount(p featurePos, modifier map[string]any) int {
	level, ok := modifier["noise_level"].(float64)
	if !ok {
		panic("overworld: malformed noise_threshold_count noise_level")
	}
	below, ok := modifier["below_noise"].(float64)
	if !ok {
		panic("overworld: malformed noise_threshold_count below_noise")
	}
	above, ok := modifier["above_noise"].(float64)
	if !ok {
		panic("overworld: malformed noise_threshold_count above_noise")
	}
	noise := biomeInfoNoise.Sample2D(float64(p.x)/200.0, float64(p.z)/200.0)
	if noise < level {
		return int(below)
	}
	return int(above)
}

// featureBound resolves a vertical anchor; worldMaxY is exclusive.
func featureBound(v any, worldMinY, worldMaxY, seaLevel int32) float64 {
	if n, ok := v.(float64); ok {
		return n
	}
	if anchor, ok := v.(map[string]any); ok {
		if n, ok := anchor["absolute"].(float64); ok {
			return n
		}
		if n, ok := anchor["above_bottom"].(float64); ok {
			return float64(worldMinY) + n
		}
		if n, ok := anchor["below_top"].(float64); ok {
			return float64(worldMaxY-1) - n
		}
		if n, ok := anchor["relative_to_sea_level"].(float64); ok {
			return float64(seaLevel) + n
		}
	}
	panic(fmt.Sprintf("overworld: malformed height bound %v", v))
}
