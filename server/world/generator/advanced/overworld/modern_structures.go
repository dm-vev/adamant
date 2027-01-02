package overworld

import (
	"fmt"
	"slices"
	"strings"

	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/world/generator/advanced/internal/structure"
)

// modernStructures plans immutable graphs from Java structure-set assets.
// One-time postProcess flags live independently of the bounded graph cache.
type modernStructures struct {
	seed             int64
	source           ModernFeatureSource
	sets             []modernStructureSet
	spawnSets        []modernStructureSet
	rings            map[string]map[[2]int32]struct{}
	ringOrder        map[string][][2]int32
	structureSteps   map[int][]modernStructureStepEntry
	structureConfigs map[string]map[string]any
	startShards      [modernStructureStartCacheShards]modernStructureStartCacheShard
	pieceStates      modernStructureStateStore
}

type modernStructureStepEntry struct {
	name  string
	index int32
}

const (
	placementKindOther uint8 = iota
	placementKindRandomSpread
	placementKindConcentricRings
)

type parsedStructurePlacement struct {
	valid        bool
	kind         uint8
	spacing      int32
	separation   int32
	salt         int32
	spreadType   structure.SpreadType
	frequency    float32
	freqMethod   structure.FrequencyReduction
	hasExclusion bool
	excludeCount int32
	excludeSet   int
	ringCoords   [][2]int32
}

type modernStructureSet struct {
	name       string
	placement  map[string]any
	parsed     parsedStructurePlacement
	structures []modernStructureEntry
}

type modernStructureEntry struct {
	name   string
	weight int32
}

type modernStructurePiece interface {
	Bounds() structure.Box
	Place(clip structure.Bounds, env structure.ProcessorEnvironment) (structure.Placement, error)
}

type modernStructureStart struct {
	key           modernStructureStartKey
	mutablePieces bool
	name          string
	step          int
	pieces        []modernStructurePiece
	rigid         []structure.RigidPiece
	junctions     []structure.Junction
	box           structure.Box
	terrain       structure.TerrainAdjustment
}

var decorationStepOrdinals = map[string]int{
	"raw_generation": 0, "lakes": 1, "local_modifications": 2, "underground_structures": 3,
	"surface_structures": 4, "strongholds": 5, "underground_ores": 6,
	"underground_decoration": 7, "fluid_springs": 8, "vegetal_decoration": 9,
	"top_layer_modification": 10,
}

func newModernStructures(seed int64, source ModernFeatureSource) *modernStructures {
	if source == nil {
		panic("overworld: nil structure source")
	}
	s := &modernStructures{
		seed:             seed,
		source:           source,
		rings:            make(map[string]map[[2]int32]struct{}),
		ringOrder:        make(map[string][][2]int32),
		structureSteps:   make(map[int][]modernStructureStepEntry),
		structureConfigs: make(map[string]map[string]any),
	}
	s.initStartCache()
	s.loadStructureSteps()
	names, err := gamedata.ResourceNames("structure_set")
	if err != nil {
		panic(err)
	}
	var allSets []modernStructureSet
	for _, name := range names {
		data, err := gamedata.LoadJSON("structure_set", name)
		if err != nil {
			panic(err)
		}
		placement, ok := data["placement"].(map[string]any)
		if !ok {
			panic("overworld: malformed structure set placement " + name)
		}
		entries, ok := data["structures"].([]any)
		if !ok {
			panic("overworld: malformed structure set structures " + name)
		}
		set := modernStructureSet{name: name, placement: placement}
		for _, raw := range entries {
			entry, ok := raw.(map[string]any)
			if !ok {
				panic("overworld: malformed structure entry " + name)
			}
			structure, ok := entry["structure"].(string)
			if !ok {
				panic("overworld: missing structure id " + name)
			}
			if !strings.Contains(structure, ":") {
				structure = "minecraft:" + structure
			}
			weight := int32(1)
			if value, ok := entry["weight"].(float64); ok {
				weight = int32(value)
			}
			set.structures = append(set.structures, modernStructureEntry{
				name:   structure,
				weight: weight,
			})
		}
		allSets = append(allSets, set)
	}
	// Filter out structure sets whose biome tags have zero overlap with
	// Overworld biomes (e.g. nether_fossils spacing=2, nether_complexes,
	// end_cities), while retaining any set referenced by an exclusion_zone.
	keep := s.filterOverworldStructureSets(allSets)
	for _, set := range allSets {
		if !keep[normalizeResource(set.name)] {
			continue
		}
		s.sets = append(s.sets, set)
		if setContainsWanted(set, spawnOverrideStructures) {
			s.spawnSets = append(s.spawnSets, set)
		}
		if normalizeResource(stringValue(set.placement["type"])) == "concentric_rings" {
			order := s.concentricRingChunks(set.placement)
			s.ringOrder[set.name] = order
			s.rings[set.name] = make(map[[2]int32]struct{}, len(order))
			for _, chunk := range order {
				s.rings[set.name][chunk] = struct{}{}
			}
			s.sets[len(s.sets)-1].parsed.ringCoords = order
		}
	}
	s.compileSetPlacements()
	return s
}

func (s *modernStructures) filterOverworldStructureSets(allSets []modernStructureSet) map[string]bool {
	keep := make(map[string]bool, len(allSets))
	for _, set := range allSets {
		if s.structureSetHasOverworldBiome(set) {
			keep[normalizeResource(set.name)] = true
		}
	}
	changed := true
	for changed {
		changed = false
		for _, set := range allSets {
			if !keep[normalizeResource(set.name)] {
				continue
			}
			if zone, ok := set.placement["exclusion_zone"].(map[string]any); ok {
				other := normalizeResource(stringValue(zone["other_set"]))
				if other != "" && !keep[other] {
					keep[other] = true
					changed = true
				}
			}
		}
	}
	return keep
}

func (s *modernStructures) structureSetHasOverworldBiome(set modernStructureSet) bool {
	for _, entry := range set.structures {
		cfg, ok := s.structureConfigs[entry.name]
		if !ok {
			var err error
			cfg, err = gamedata.LoadJSON("structure", strings.TrimPrefix(entry.name, "minecraft:"))
			if err != nil {
				return true
			}
		}
		biomes := stringValue(cfg["biomes"])
		if biomes == "" {
			return true
		}
		tag, err := loadBiomeTagSet(biomes)
		if err != nil || tag.hasOverworld {
			return true
		}
	}
	return false
}

func (s *modernStructures) compileSetPlacements() {
	for i := range s.sets {
		set := &s.sets[i]
		p := set.placement
		parsed := parsedStructurePlacement{valid: true, excludeSet: -1}
		switch normalizeResource(stringValue(p["type"])) {
		case "concentric_rings":
			parsed.kind = placementKindConcentricRings
			parsed.ringCoords = s.ringOrder[set.name]
		case "random_spread":
			parsed.kind = placementKindRandomSpread
			parsed.spacing = int32(number(p["spacing"]))
			parsed.separation = int32(number(p["separation"]))
			parsed.salt = int32(number(p["salt"]))
			if normalizeResource(stringValue(p["spread_type"])) == "triangular" {
				parsed.spreadType = structure.Triangular
			}
			parsed.frequency = float32(number(p["frequency"]))
			parsed.freqMethod = frequencyMethod(stringValue(p["frequency_reduction_method"]))
			if zone, ok := p["exclusion_zone"].(map[string]any); ok {
				otherName := normalizeResource(stringValue(zone["other_set"]))
				idx := -1
				for j := range s.sets {
					if normalizeResource(s.sets[j].name) == otherName {
						idx = j
						break
					}
				}
				if idx < 0 {
					panic(fmt.Sprintf("overworld: structure set %s excludes unknown set %v", set.name, zone["other_set"]))
				}
				parsed.hasExclusion = true
				parsed.excludeSet = idx
				parsed.excludeCount = int32(number(zone["chunk_count"]))
			}
		default:
			parsed.kind = placementKindOther
		}
		set.parsed = parsed
	}
}

// loadStructureSteps groups the structures by decoration step in the order of
// their registry, which the index of each within its step seeds placement
// with. A server loads the registry from the vanilla data pack, sorted by
// identifier.
func (s *modernStructures) loadStructureSteps() {
	names, err := gamedata.ResourceNames("structure")
	if err != nil {
		panic(err)
	}
	names = slices.Clone(names)
	slices.Sort(names)
	for _, name := range names {
		config, err := gamedata.LoadJSON("structure", name)
		if err != nil {
			panic(err)
		}
		stepName := normalizeResource(stringValue(config["step"]))
		step, ok := decorationStepOrdinals[stepName]
		if !ok {
			panic("overworld: unknown structure decoration step " + stepName)
		}
		index := int32(len(s.structureSteps[step]))
		fullName := "minecraft:" + name
		s.structureSteps[step] = append(s.structureSteps[step], modernStructureStepEntry{name: fullName, index: index})
		s.structureConfigs[fullName] = config
	}
}

func stringValue(value any) string {
	name, _ := value.(string)
	return name
}

func number(value any) float64 {
	switch number := value.(type) {
	case float64:
		return number
	case int:
		return float64(number)
	case int32:
		return float64(number)
	case int64:
		return float64(number)
	default:
		return 0
	}
}
