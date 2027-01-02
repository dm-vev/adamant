package overworld

import (
	"fmt"
	"math"

	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
)

// ModernCarverAquifer supplies Java aquifer and surface-material decisions during carving.
type ModernCarverAquifer interface {
	CarveSubstance(x, y, z int32, density float32) (material world.Block, scheduleFluidTick bool)
	CarveTopMaterial(x, y, z int32, hasFluid bool) (material world.Block, ok bool)
}

func (f *ModernFeatures) initBiomeCarvers() {
	f.biomeByIndexOnce.Do(func() {
		for i := range f.biomeByIndex {
			name := normalizeResource(vanilla.OverworldBiomeName(uint8(i)))
			b, ok := f.biomes[name]
			if !ok {
				continue
			}
			resolved := make([]resolvedCarver, 0, len(b.carvers))
			for _, cname := range b.carvers {
				cfg, ok := f.carvers[cname]
				if !ok {
					panic("overworld: missing configured carver " + cname)
				}
				prob, ok := cfg.config["probability"].(float64)
				if !ok {
					panic("overworld: malformed carver probability " + cname)
				}
				resolved = append(resolved, resolvedCarver{name: cname, typeName: cfg.typeName, config: cfg.config, probability: prob})
			}
			b.resolvedCarvers = resolved
			f.biomeByIndex[i] = b
		}
	})
}

// Carve applies each biome's configured Java carvers from the full 17x17 source-chunk neighborhood.
func (f *ModernFeatures) Carve(pos world.ChunkPos, c *chunk.Chunk, aquifer ModernCarverAquifer) world.GenerationResult {
	if aquifer == nil {
		panic("overworld: nil carver aquifer")
	}
	minY, maxY := int32(c.Range()[0])+1, int32(c.Range()[1])-7
	mask := acquireCarvingMask(minY, maxY)
	defer releaseCarvingMask(mask)
	result := world.GenerationResult{}
	var seedCache [8]struct {
		ready bool
		x, z  int64
	}
	src, hasFastSource := f.source.(modernTerrainSource)
	hasFastSource = hasFastSource && src.generator != nil
	if hasFastSource {
		f.initBiomeCarvers()
	}
	for dx := int32(-8); dx <= 8; dx++ {
		for dz := int32(-8); dz <= 8; dz++ {
			sourceX, sourceZ := int32(pos[0])+dx, int32(pos[1])+dz
			if hasFastSource {
				idx := src.generator.chunkBiomes.originBiome(world.ChunkPos{sourceX, sourceZ}, src.generator.noise)
				biome := &f.biomeByIndex[idx]
				for index := range biome.resolvedCarvers {
					rc := &biome.resolvedCarvers[index]
					f.applyCarverAt(c, pos, sourceX, sourceZ, index, rc.typeName, rc.config, rc.probability, minY, maxY, mask, &seedCache)
				}
				continue
			}
			biomeName := normalizeResource(f.source.NoiseBiomeAt(sourceX<<2, 0, sourceZ<<2))
			biome, ok := f.biomes[biomeName]
			if !ok {
				panic("overworld: noise biome source returned unknown carver biome " + biomeName)
			}
			for index, name := range biome.carvers {
				cfg, ok := f.carvers[name]
				if !ok {
					panic("overworld: missing configured carver " + name)
				}
				probability, ok := cfg.config["probability"].(float64)
				if !ok {
					panic("overworld: malformed carver probability " + name)
				}
				f.applyCarverAt(c, pos, sourceX, sourceZ, index, cfg.typeName, cfg.config, probability, minY, maxY, mask, &seedCache)
			}
		}
	}
	mask.apply(pos, c, aquifer, &result)
	return result
}

func (f *ModernFeatures) applyCarverAt(c *chunk.Chunk, pos world.ChunkPos, sourceX, sourceZ int32, index int, typeName string, config map[string]any, probability float64, minY, maxY int32, mask *carvingMask, seedCache *[8]struct {
	ready bool
	x, z  int64
}) {
	var r vanilla.Random
	seed := f.seed + int64(index)
	if index < len(seedCache) {
		entry := &seedCache[index]
		if !entry.ready {
			tmp := vanilla.NewLegacyRandom(seed)
			entry.x, entry.z = tmp.NextLong(), tmp.NextLong()
			entry.ready = true
		}
		r = vanilla.NewLegacyRandom(int64(sourceX)*entry.x ^ int64(sourceZ)*entry.z ^ seed)
	} else {
		r = largeFeatureRandom(seed, sourceX, sourceZ)
	}
	if float64(r.NextFloat()) > probability {
		return
	}
	switch typeName {
	case "cave":
		f.carveCave(c, pos, config, sourceX, sourceZ, &r, minY, maxY, mask)
	case "canyon":
		f.carveCanyon(c, pos, config, sourceX, sourceZ, &r, minY, maxY, mask)
	default:
		panic("overworld: unsupported configured carver " + typeName)
	}
}

func largeFeatureRandom(seed int64, chunkX, chunkZ int32) vanilla.Random {
	r := vanilla.NewLegacyRandom(seed)
	x, z := r.NextLong(), r.NextLong()
	return vanilla.NewLegacyRandom(int64(chunkX)*x ^ int64(chunkZ)*z ^ seed)
}

func intProviderValue(value any) int32 {
	n, ok := value.(float64)
	if !ok || n < -2147483648 || n > 2147483647 || n != math.Trunc(n) {
		panic(fmt.Sprintf("overworld: malformed IntProvider integer %v", value))
	}
	return int32(n)
}

func intProviderField(provider map[string]any, field string) int32 {
	value, exists := provider[field]
	if !exists {
		panic("overworld: IntProvider has no " + field)
	}
	return intProviderValue(value)
}

// intProviderBounds retains Source minInclusive/maxInclusive, including
// zero-weight entries and clamped providers' intersection with their source.
func intProviderBounds(provider any) (int32, int32) {
	if _, ok := provider.(float64); ok {
		value := intProviderValue(provider)
		return value, value
	}
	p, ok := provider.(map[string]any)
	if !ok {
		panic("overworld: malformed IntProvider")
	}
	typeName, ok := p["type"].(string)
	if !ok {
		panic("overworld: IntProvider has no type")
	}
	switch normalizeResource(typeName) {
	case "constant":
		value := intProviderField(p, "value")
		return value, value
	case "uniform", "biased_to_bottom", "very_biased_to_bottom", "clamped_normal":
		return intProviderField(p, "min_inclusive"), intProviderField(p, "max_inclusive")
	case "trapezoid":
		return intProviderField(p, "min"), intProviderField(p, "max")
	case "clamped":
		minimum, maximum := intProviderBounds(p["source"])
		return max(minimum, intProviderField(p, "min_inclusive")), min(maximum, intProviderField(p, "max_inclusive"))
	case "weighted_list":
		distribution, ok := p["distribution"].([]any)
		if !ok || len(distribution) == 0 {
			panic("overworld: malformed weighted IntProvider")
		}
		minimum, maximum := int32(math.MaxInt32), int32(math.MinInt32)
		for _, raw := range distribution {
			entry, ok := raw.(map[string]any)
			if !ok {
				panic("overworld: malformed weighted IntProvider entry")
			}
			entryMin, entryMax := intProviderBounds(entry["data"])
			minimum, maximum = min(minimum, entryMin), max(maximum, entryMax)
		}
		return minimum, maximum
	default:
		panic("overworld: unsupported IntProvider " + normalizeResource(typeName))
	}
}

func sampleIntOrUniform(provider any, minimum, maximum int, random *vanilla.Random) int32 {
	if provider != nil {
		return sampleInt(provider, random)
	}
	if minimum == maximum {
		return int32(minimum)
	}
	return int32(minimum) + random.NextInt(int32(maximum-minimum+1))
}

func sampleInt(provider any, r *vanilla.Random) int32 {
	if _, ok := provider.(float64); ok {
		return intProviderValue(provider)
	}
	p, ok := provider.(map[string]any)
	if !ok {
		panic("overworld: malformed IntProvider")
	}
	typeName, ok := p["type"].(string)
	if !ok {
		panic("overworld: IntProvider has no type")
	}
	switch normalizeResource(typeName) {
	case "constant":
		return intProviderField(p, "value")
	case "uniform", "biased_to_bottom", "very_biased_to_bottom":
		minimum := intProviderField(p, "min_inclusive")
		maximum := intProviderField(p, "max_inclusive")
		if maximum < minimum {
			panic("overworld: invalid IntProvider bounds")
		}
		width := maximum - minimum
		switch normalizeResource(typeName) {
		case "uniform":
			return minimum + r.NextInt(width+1)
		case "biased_to_bottom":
			return minimum + r.NextInt(r.NextInt(width+1)+1)
		default:
			return minimum + r.NextInt(r.NextInt(r.NextInt(width+1)+1)+1)
		}
	case "trapezoid":
		minimum := intProviderField(p, "min")
		maximum := intProviderField(p, "max")
		plateau := intProviderField(p, "plateau")
		if maximum < minimum || plateau > maximum-minimum {
			panic("overworld: invalid trapezoid IntProvider")
		}
		if plateau == 0 && maximum == -minimum {
			return r.NextInt(maximum+1) - r.NextInt(maximum+1) //nolint:staticcheck // SA4000: two draws of the random source, as Java's TrapezoidInt.sample does.
		}
		width := maximum - minimum
		if plateau == width {
			return minimum + r.NextInt(width+1)
		}
		plateauStart := (width - plateau) / 2
		plateauEnd := width - plateauStart
		return minimum + r.NextInt(plateauEnd+1) + r.NextInt(plateauStart+1)
	case "weighted_list":
		distribution, ok := p["distribution"].([]any)
		if !ok || len(distribution) == 0 {
			panic("overworld: malformed weighted IntProvider")
		}
		total := int32(0)
		for _, raw := range distribution {
			entry, ok := raw.(map[string]any)
			if !ok {
				panic("overworld: malformed weighted IntProvider entry")
			}
			weight := intProviderValue(entry["weight"])
			if weight < 0 || total > int32(2147483647)-weight {
				panic("overworld: invalid weighted IntProvider weight")
			}
			total += weight
		}
		if total == 0 {
			panic("overworld: weighted IntProvider has no positive weight")
		}
		choice := r.NextInt(total)
		for _, raw := range distribution {
			entry := raw.(map[string]any)
			weight := intProviderValue(entry["weight"])
			if choice < weight {
				value, exists := entry["data"]
				if !exists {
					panic("overworld: weighted IntProvider entry has no data")
				}
				return sampleInt(value, r)
			}
			choice -= weight
		}
		panic("overworld: weighted IntProvider selection escaped its total")
	case "clamped":
		source, exists := p["source"]
		if !exists {
			panic("overworld: clamped IntProvider has no source")
		}
		minimum := intProviderField(p, "min_inclusive")
		maximum := intProviderField(p, "max_inclusive")
		if maximum < minimum {
			panic("overworld: invalid clamped IntProvider bounds")
		}
		value := sampleInt(source, r)
		if value < minimum {
			return minimum
		}
		if value > maximum {
			return maximum
		}
		return value
	case "clamped_normal":
		mean, meanOK := p["mean"].(float64)
		deviation, deviationOK := p["deviation"].(float64)
		if !meanOK || !deviationOK {
			panic("overworld: malformed clamped_normal IntProvider")
		}
		minimum := intProviderField(p, "min_inclusive")
		maximum := intProviderField(p, "max_inclusive")
		if maximum < minimum {
			panic("overworld: invalid clamped_normal IntProvider bounds")
		}
		value := float32(mean) + float32(r.NextGaussian())*float32(deviation)
		if value < float32(minimum) {
			value = float32(minimum)
		}
		if value > float32(maximum) {
			value = float32(maximum)
		}
		return int32(value)
	default:
		panic("overworld: unsupported IntProvider " + normalizeResource(typeName))
	}
}

func sampleFloat(provider map[string]any, r *vanilla.Random) float32 {
	typeName, _ := provider["type"].(string)
	if value, ok := provider["value"].(float64); ok {
		return float32(value)
	}
	min, ok1 := provider["min_inclusive"].(float64)
	max, ok2 := provider["max_exclusive"].(float64)
	if !ok2 {
		max, _ = provider["max"].(float64)
		ok2 = true
	}
	if !ok1 {
		min, _ = provider["min"].(float64)
		ok1 = true
	}
	if !ok1 || !ok2 {
		panic("overworld: malformed FloatProvider")
	}
	switch normalizeResource(typeName) {
	case "uniform":
		return float32(min) + (float32(max)-float32(min))*r.NextFloat()
	case "trapezoid":
		plateau, _ := provider["plateau"].(float64)
		span := float32(max) - float32(min)
		lower := (span - float32(plateau)) / 2
		upper := span - lower
		return float32(min) + r.NextFloat()*upper + r.NextFloat()*lower
	case "clamped_normal":
		mean, meanOK := provider["mean"].(float64)
		deviation, deviationOK := provider["deviation"].(float64)
		if !meanOK || !deviationOK {
			panic("overworld: malformed clamped_normal FloatProvider")
		}
		value := float32(mean) + float32(r.NextGaussian())*float32(deviation)
		if value < float32(min) {
			return float32(min)
		}
		if value > float32(max) {
			return float32(max)
		}
		return value
	case "constant":
		return float32(min)
	default:
		panic("overworld: unsupported FloatProvider " + normalizeResource(typeName))
	}
}

func sampleFloatValue(value any, r *vanilla.Random) float32 {
	if n, ok := value.(float64); ok {
		return float32(n)
	}
	provider, ok := value.(map[string]any)
	if !ok {
		panic("overworld: malformed FloatProvider")
	}
	return sampleFloat(provider, r)
}
