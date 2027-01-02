package overworld

import (
	"math"
	"strings"
	"sync"

	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/internal/vanilla"
)

// concentricRingChunks returns the ring chunks in Java's index order.
func (s *modernStructures) concentricRingChunks(placement map[string]any) [][2]int32 {
	count := int(number(placement["count"]))
	distance := int(number(placement["distance"]))
	spread := int(number(placement["spread"]))
	out := make([][2]int32, 0, max(count, 0))
	if count <= 0 {
		return out
	}
	random := vanilla.NewLegacyRandom(s.seed)
	angle := random.NextDouble() * 2 * math.Pi
	positionInCircle, circle := 0, 0
	preferredBiomes := stringValue(placement["preferred_biomes"])
	for index := range count {
		dist := float64(4*distance+distance*circle*6) + (random.NextDouble()-0.5)*float64(distance)*2.5
		x := round(math.Cos(angle) * dist)
		z := round(math.Sin(angle) * dist)
		biomeRandom := vanilla.NewLegacyRandom(random.NextLong())
		if preferredBiomes != "" {
			if located, ok := s.locatePreferredBiome(x, z, preferredBiomes, &biomeRandom); ok {
				x, z = located[0], located[1]
			}
		}
		out = append(out, [2]int32{x, z})
		angle += 2 * math.Pi / float64(spread)
		positionInCircle++
		if positionInCircle == spread {
			circle++
			positionInCircle = 0
			spread += 2 * spread / (circle + 1)
			if spread > count-index {
				spread = count - index
			}
			angle += random.NextDouble() * 2 * math.Pi
		}
	}
	return out
}

type preferredBiomeSet struct {
	byIndex      [256]bool
	byName       map[string]bool
	hasOverworld bool
}

var preferredBiomeTagCache sync.Map // preferredBiomes string -> *preferredBiomeSet

func loadBiomeTagSet(preferredBiomes string) (*preferredBiomeSet, error) {
	if cached, ok := preferredBiomeTagCache.Load(preferredBiomes); ok {
		return cached.(*preferredBiomeSet), nil
	}
	set := &preferredBiomeSet{
		byName: make(map[string]bool, vanilla.OverworldBiomeCount*2),
	}
	for i := range vanilla.OverworldBiomeCount {
		full := vanilla.OverworldBiomeName(uint8(i))
		allowed, err := gamedata.BiomeTagContains(preferredBiomes, full)
		if err != nil {
			return nil, err
		}
		if allowed {
			set.hasOverworld = true
		}
		set.byIndex[i] = allowed
		set.byName[full] = allowed
		if short, ok := strings.CutPrefix(full, "minecraft:"); ok {
			set.byName[short] = allowed
		}
	}
	actual, _ := preferredBiomeTagCache.LoadOrStore(preferredBiomes, set)
	return actual.(*preferredBiomeSet), nil
}

func loadPreferredBiomeSet(preferredBiomes string) *preferredBiomeSet {
	set, err := loadBiomeTagSet(preferredBiomes)
	if err != nil {
		panic(err)
	}
	return set
}

func (s *modernStructures) locatePreferredBiome(chunkX, chunkZ int32, preferredBiomes string, random *vanilla.Random) ([2]int32, bool) {
	centerX, centerZ := chunkX*16+8, chunkZ*16+8
	quartX, quartZ := centerX>>2, centerZ>>2
	const radius int32 = 28
	tag := loadPreferredBiomeSet(preferredBiomes)
	found := int32(0)
	var selected [2]int32
	if src, ok := s.source.(modernTerrainSource); ok && src.generator != nil {
		var hint vanilla.ClimateHint
		for dz := -radius; dz <= radius; dz++ {
			for dx := -radius; dx <= radius; dx++ {
				if !tag.byIndex[src.noiseBiomeIndexAt(quartX+dx, 0, quartZ+dz, &hint)] {
					continue
				}
				if found == 0 || random.NextInt(found+1) == 0 {
					selected = [2]int32{(quartX + dx) >> 2, (quartZ + dz) >> 2}
				}
				found++
			}
		}
		return selected, found != 0
	}
	var extra map[string]bool
	for dz := -radius; dz <= radius; dz++ {
		for dx := -radius; dx <= radius; dx++ {
			raw := s.source.NoiseBiomeAt(quartX+dx, 0, quartZ+dz)
			allowed, known := tag.byName[raw]
			if !known {
				if extra != nil {
					allowed, known = extra[raw]
				}
				if !known {
					biome := normalizeResource(raw)
					if !strings.Contains(biome, ":") {
						biome = "minecraft:" + biome
					}
					var err error
					allowed, err = gamedata.BiomeTagContains(preferredBiomes, biome)
					if err != nil {
						panic(err)
					}
					if extra == nil {
						extra = make(map[string]bool)
					}
					extra[raw] = allowed
				}
			}
			if !allowed {
				continue
			}
			if found == 0 || random.NextInt(found+1) == 0 {
				selected = [2]int32{(quartX + dx) >> 2, (quartZ + dz) >> 2}
			}
			found++
		}
	}
	return selected, found != 0
}

func round(value float64) int32 {
	return int32(math.Floor(value + 0.5))
}
