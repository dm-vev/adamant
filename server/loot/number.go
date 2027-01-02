package loot

import (
	"encoding/json"
	"fmt"
	"math"
)

// clampInt32NonNeg converts f to a non-negative int32, returning 0 for NaN or
// non-positive values and math.MaxInt32 when f would overflow int32.
func clampInt32NonNeg(f float64) int32 {
	if math.IsNaN(f) || f <= 0 {
		return 0
	}
	if f >= math.MaxInt32 {
		return math.MaxInt32
	}
	return int32(math.Floor(f))
}

// clampInt32Bound clamps a positive int64 bound for Random.NextInt into [1, math.MaxInt32].
func clampInt32Bound(n int64) int32 {
	if n <= 1 {
		return 1
	}
	if n > math.MaxInt32 {
		return math.MaxInt32
	}
	return int32(n)
}

func integerNumber(v any, c *Context) (int, error) {
	switch n := v.(type) {
	case nil:
		return 0, nil
	case float64:
		// The upper bound is exclusive. MaxInt rounds up to it on 64-bit
		// platforms, so comparing to float64(math.MaxInt) is insufficient.
		if math.IsNaN(n) || n < math.MinInt || n >= -float64(math.MinInt) {
			return 0, fmt.Errorf("integer loot number %g outside int range", n)
		}
		return int(math.Floor(n)), nil
	case int:
		return n, nil
	case int32:
		return int(n), nil
	case json.Number:
		x, e := n.Int64()
		return int(x), e
	case map[string]any:
		switch n["type"] {
		case "minecraft:uniform":
			lo, e := integerNumber(n["min"], c)
			if e != nil {
				return 0, e
			}
			hi, e := integerNumber(n["max"], c)
			if e != nil {
				return 0, e
			}
			if hi < lo {
				return lo, nil
			}
			span := int64(hi) - int64(lo) + 1
			if span <= 0 || span > math.MaxInt32 {
				return 0, fmt.Errorf("uniform loot range [%d, %d] exceeds int32", lo, hi)
			}
			return lo + int(c.Random.NextInt(int32(span))), nil
		case "minecraft:constant":
			return integerNumber(n["value"], c)
		case "minecraft:binomial":
			// BinomialDistributionGenerator: the successes of n trials of
			// chance p.
			trials, e := integerNumber(n["n"], c)
			if e != nil {
				return 0, e
			}
			p, e := number(n["p"], c)
			if e != nil {
				return 0, e
			}
			successes := 0
			for range trials {
				if c.Random.NextFloat() < float32(p) {
					successes++
				}
			}
			return successes, nil
		default:
			return 0, fmt.Errorf("unsupported integer loot number provider %v", n["type"])
		}
	}
	return 0, fmt.Errorf("invalid integer loot number %T", v)
}

func number(v any, c *Context) (float64, error) {
	switch n := v.(type) {
	case nil:
		return 0, nil
	case float64:
		return n, nil
	case int:
		return float64(n), nil
	case json.Number:
		x, e := n.Float64()
		return x, e
	case map[string]any:
		t := n["type"]
		if t == "minecraft:uniform" {
			lo, e := number(n["min"], c)
			if e != nil {
				return 0, e
			}
			hi, e := number(n["max"], c)
			if e != nil {
				return 0, e
			}
			return lo + float64(c.Random.NextFloat())*(hi-lo), nil
		}
		if t == "minecraft:binomial" {
			trials, e := number(n["n"], c)
			if e != nil {
				return 0, e
			}
			prob, e := number(n["p"], c)
			if e != nil {
				return 0, e
			}
			x := 0.0
			for range max(0, int(trials)) {
				if c.Random.NextFloat() < float32(prob) {
					x++
				}
			}
			return x, nil
		}
		if t == "minecraft:linear" {
			base, err := number(n["base"], c)
			if err != nil {
				return 0, err
			}
			per, err := number(n["per_level_above_first"], c)
			if err != nil {
				return 0, err
			}
			level := c.Looting
			if enchantment, ok := n["enchantment"].(string); ok {
				level = lootEnchantmentLevel(c.ToolStack, enchantment)
			}
			return base + float64(max(0, level-1))*per, nil
		}
		if t == "minecraft:enchantment_level" {
			return levelBasedValue(n["amount"], c.EnchantmentLevel)
		}
		return 0, fmt.Errorf("unsupported loot number provider %v", t)
	}
	return 0, fmt.Errorf("invalid loot number %T", v)
}

func levelBasedValue(v any, level int) (float64, error) {
	switch value := v.(type) {
	case float64:
		return value, nil
	case int:
		return float64(value), nil
	case map[string]any:
		switch value["type"] {
		case "minecraft:linear":
			base, ok := value["base"].(float64)
			if !ok {
				return 0, fmt.Errorf("invalid level value base %T", value["base"])
			}
			per, ok := value["per_level_above_first"].(float64)
			if !ok {
				return 0, fmt.Errorf("invalid level value increment %T", value["per_level_above_first"])
			}
			return base + float64(max(0, level-1))*per, nil
		case "minecraft:levels_squared":
			added, ok := value["added"].(float64)
			if !ok {
				return 0, fmt.Errorf("invalid squared-level addition %T", value["added"])
			}
			return float64(level*level) + added, nil
		default:
			return 0, fmt.Errorf("unsupported enchantment level value %v", value["type"])
		}
	default:
		return 0, fmt.Errorf("invalid enchantment level value %T", v)
	}
}
