package overworld

import (
	"fmt"
	"math"
	"strings"

	"github.com/dm-vev/adamant/internal/faultcheck"
	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/generator/advanced/internal/structure"
)

type modernStructureBuildInput struct {
	seed           int64
	name           string
	chunkX, chunkZ int32
	config         map[string]any
	source         ModernFeatureSource
	random         *vanilla.Random
}

type modernStructureBuilder func(modernStructureBuildInput) (modernStructureStart, bool, error)

var modernStructureBuilders = map[string]modernStructureBuilder{
	"jigsaw": buildModernJigsawStructure,
}

func registerModernStructureBuilder(kind string, builder modernStructureBuilder) {
	if kind == "" || builder == nil {
		panic("overworld: invalid modern structure builder")
	}
	if _, exists := modernStructureBuilders[kind]; exists {
		panic("overworld: duplicate modern structure builder " + kind)
	}
	modernStructureBuilders[kind] = builder
}

func (s *modernStructures) buildStart(set modernStructureSet, cx, cz int32) (start modernStructureStart, valid bool, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			faultcheck.Report("overworld structure build", recovered)
			start = modernStructureStart{}
			valid = false
			err = fmt.Errorf("overworld: structure build at %d,%d failed: %v", cx, cz, recovered)
		}
	}()
	if len(set.structures) == 1 {
		return s.buildStructure(set.structures[0].name, cx, cz)
	}
	var total int32
	for _, entry := range set.structures {
		total += entry.weight
	}
	if total <= 0 {
		return modernStructureStart{}, false, nil
	}
	// Selection has its own stream; each attempted structure starts with a fresh
	// generation stream, including retries after biome rejection.
	random := largeFeatureRandom(s.seed, cx, cz)
	var rejected []bool
	for remaining := len(set.structures); remaining > 0; remaining-- {
		choice := random.NextInt(total)
		for i, entry := range set.structures {
			if rejected != nil && rejected[i] {
				continue
			}
			choice -= entry.weight
			if choice >= 0 {
				continue
			}
			start, valid, err = s.buildStructure(entry.name, cx, cz)
			if valid || err != nil {
				return start, valid, err
			}
			total -= entry.weight
			if remaining > 1 {
				if rejected == nil {
					rejected = make([]bool, len(set.structures))
				}
				rejected[i] = true
			}
			break
		}
	}
	return modernStructureStart{}, false, nil
}

func (s *modernStructures) buildStructure(name string, cx, cz int32) (start modernStructureStart, valid bool, err error) {
	config, ok := s.structureConfigs[name]
	if !ok {
		config, err = gamedata.LoadJSON("structure", strings.TrimPrefix(name, "minecraft:"))
		if err != nil {
			return modernStructureStart{}, false, err
		}
	}
	kind := normalizeResource(stringValue(config["type"]))
	builder, ok := modernStructureBuilders[kind]
	if !ok {
		biome := normalizeResource(s.source.NoiseBiomeAt(cx*4+2, 0, cz*4+2))
		if !strings.Contains(biome, ":") {
			biome = "minecraft:" + biome
		}
		allowed, err := gamedata.BiomeTagContains(stringValue(config["biomes"]), biome)
		if err != nil {
			return modernStructureStart{}, false, err
		}
		if !allowed {
			return modernStructureStart{}, false, nil
		}
		return modernStructureStart{}, false, fmt.Errorf("overworld: structure %q has unsupported type %q", name, kind)
	}
	if allowed, err := sourceHeightmapStructureAllowed(s.source, kind, config, cx, cz); err != nil {
		return modernStructureStart{}, false, err
	} else if !allowed {
		return modernStructureStart{}, false, nil
	}
	random := largeFeatureRandom(s.seed, cx, cz)
	start, valid, err = builder(modernStructureBuildInput{
		seed: s.seed, name: name, chunkX: cx, chunkZ: cz,
		config: config, source: s.source, random: &random,
	})
	if err != nil {
		return modernStructureStart{}, false, fmt.Errorf("overworld: build structure %s at %d,%d: %w", name, cx, cz, err)
	}
	if valid {
		stepName := normalizeResource(stringValue(config["step"]))
		step, ok := decorationStepOrdinals[stepName]
		if !ok {
			return modernStructureStart{}, false, fmt.Errorf("overworld: unknown structure decoration step %q", stepName)
		}
		start.name, start.step = name, step
	}
	return start, valid, nil
}

type modernJigsawPiece struct {
	piece   structure.JigsawPiece
	palette int
	seed    int64
}

func (p modernJigsawPiece) Bounds() structure.Box { return p.piece.Bounds }
func (p modernJigsawPiece) Place(clip structure.Bounds, env structure.ProcessorEnvironment) (structure.Placement, error) {
	return p.piece.PlaceWithEnvironment(p.palette, clip, p.seed, env)
}

func buildModernJigsawStructure(input modernStructureBuildInput) (modernStructureStart, bool, error) {
	config := input.config
	pool := strings.TrimPrefix(stringValue(config["start_pool"]), "minecraft:")
	if pool == "" {
		return modernStructureStart{}, false, fmt.Errorf("jigsaw structure has no start_pool")
	}
	originX, originZ := input.chunkX*16, input.chunkZ*16
	startHeight, ok := config["start_height"].(map[string]any)
	if !ok {
		return modernStructureStart{}, false, fmt.Errorf("jigsaw structure has malformed start_height")
	}
	heightRange := world.Overworld.Range()
	originY := sampleHeight(startHeight, input.random, int32(heightRange.Min()), int32(heightRange.Max())+1, input.source.SeaLevel())
	terrain := terrainAdjustment(stringValue(config["terrain_adaptation"]))
	liquidSettings, err := structure.ParseLiquidSettings(config["liquid_settings"])
	if err != nil {
		return modernStructureStart{}, false, err
	}
	horizontal, vertical, err := structure.ParseJigsawDistance(config["max_distance_from_center"])
	if err != nil {
		return modernStructureStart{}, false, err
	}
	options := structure.JigsawOptions{
		Pool:                    pool,
		StartJigsaw:             strings.TrimPrefix(stringValue(config["start_jigsaw_name"]), "minecraft:"),
		Origin:                  [3]int32{originX, originY, originZ},
		MaxDepth:                int(number(config["size"])),
		MaxDistance:             horizontal,
		MaxVerticalDistance:     vertical,
		HeightRange:             heightRange,
		ExpansionHack:           config["use_expansion_hack"] == true,
		Seed:                    input.seed,
		Terrain:                 terrain,
		ProjectStartToHeightmap: config["project_start_to_heightmap"] != nil,
		HeightAt:                func(x, z int32) int32 { return input.source.BaseHeight(x, z, false) },
		LiquidSettings:          liquidSettings,
	}
	if padding, exists := config["dimension_padding"]; exists {
		options.PaddingBottom, options.PaddingTop, err = structure.ParseDimensionPadding(padding)
		if err != nil {
			return modernStructureStart{}, false, err
		}
		options.CheckBounds = true
	}
	if rawAliases, exists := config["pool_aliases"]; exists {
		aliases, err := structure.ResolvePoolAliases(rawAliases, [3]int32{originX, originY, originZ}, input.seed)
		if err != nil {
			return modernStructureStart{}, false, err
		}
		options.PoolAliases = aliases
	}
	startStub, hasStub, err := structure.PrepareJigsaw(options, input.random)
	if err != nil {
		return modernStructureStart{}, false, err
	}
	if !hasStub {
		return modernStructureStart{}, false, nil
	}
	position := startStub.Position()
	biome := normalizeResource(input.source.NoiseBiomeAt(position[0]>>2, position[1]>>2, position[2]>>2))
	if !strings.Contains(biome, ":") {
		biome = "minecraft:" + biome
	}
	allowed, err := gamedata.BiomeTagContains(stringValue(config["biomes"]), biome)
	if err != nil {
		return modernStructureStart{}, false, err
	}
	if !allowed {
		return modernStructureStart{}, false, nil
	}
	result, err := startStub.Build(input.random)
	if err != nil {
		return modernStructureStart{}, false, err
	}
	if len(result.Pieces) == 0 {
		return modernStructureStart{}, false, nil
	}
	pieces := make([]modernStructurePiece, len(result.Pieces))
	for i, piece := range result.Pieces {
		pieces[i] = modernJigsawPiece{piece: piece, palette: 0, seed: input.seed}
	}
	start := modernStructureStart{
		name: input.name, pieces: pieces, rigid: result.RigidPieces,
		junctions: result.Junctions, terrain: terrain,
		box: emptyStructureBox(),
	}
	for _, piece := range result.Pieces {
		start.box = unionStructureBox(start.box, piece.Bounds)
	}
	return start, true, nil
}

func emptyStructureBox() structure.Box {
	return structure.Box{
		Min: [3]int32{math.MaxInt32, math.MaxInt32, math.MaxInt32},
		Max: [3]int32{math.MinInt32, math.MinInt32, math.MinInt32},
	}
}

func unionStructureBox(a, b structure.Box) structure.Box {
	for axis := range 3 {
		if b.Min[axis] < a.Min[axis] {
			a.Min[axis] = b.Min[axis]
		}
		if b.Max[axis] > a.Max[axis] {
			a.Max[axis] = b.Max[axis]
		}
	}
	return a
}

func terrainAdjustment(name string) structure.TerrainAdjustment {
	switch normalizeResource(name) {
	case "bury":
		return structure.TerrainBury
	case "beard_thin":
		return structure.TerrainBeardThin
	case "beard_box":
		return structure.TerrainBeardBox
	case "encapsulate":
		return structure.TerrainEncapsulate
	default:
		return structure.TerrainNone
	}
}
