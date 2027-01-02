package structure

import (
	"fmt"
	"log/slog"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
)

// ProcessorEnvironment supplies world queries and placement context used by Java processors.
type ProcessorEnvironment struct {
	// Log is where the processors log; slog.Default() if nil.
	Log           *slog.Logger
	BaseBlock     func(x, y, z int32) world.Block
	BaseBlockName func(x, y, z int32) string
	BiomeAt       func(x, y, z int32) string
	BaseHeight    func(x, z int32, oceanFloor bool) int32
	SeaLevel      int32
	// MotionBlockingNoLeavesHeight queries the live post-decoration heightmap,
	// not the frozen *_WG terrain height used by BaseHeight.
	MotionBlockingNoLeavesHeight func(x, z int32) int32
	// BlockStateID preserves source properties not represented by the native block model.
	BlockStateID func(x, y, z int32) (uint32, error)
	// Template marker callbacks query the live actor after template placement.
	HasChestBlockEntity func(x, y, z int32) bool
	// SetBlockEntityLootTable changes actor NBT without writing the block again.
	SetBlockEntityLootTable func(x, y, z int32, table string, seed int64)
	// CanWriteBlock applies WorldGenRegion's write radius in addition to Range.
	CanWriteBlock func(x, y, z int32) bool
	Range         cube.Range
	// PieceState holds the source piece's persisted postProcess flags.
	// Its owner serializes accesses across chunk render sessions.
	PieceState *StructurePieceState
	// TransientStructureState marks an uncommitted neighbour-decoration preview.
	// It reads persisted flags but must not consume one-time placements.
	TransientStructureState bool
	WorldSeed               int64
	StartPos                [3]int32
	BlockCount              int
	Random                  *vanilla.Random
	// LevelRandom is WorldGenRegion.getRandom(), independent of postProcess Random.
	LevelRandom *vanilla.Random
	// GenerationContext is the owner-thread snapshot of Source level inputs.
	GenerationContext world.GenerationContext
	// SourceDimension is the Java registry key used by GlobalPos memories.
	SourceDimension string
	// CatsSpawnAsBlackAt mirrors StructureManager.getStructureWithPieceAt.
	CatsSpawnAsBlackAt func(x, y, z int32) bool
	// SettingsRandom is StructurePlaceSettings.random; Random is the supplied feature/decorator stream.
	SettingsRandom *vanilla.Random
	SkipEntities   bool
	PlaceFeature   func(feature any, pos [3]int32, random *vanilla.Random) bool
}

// StructurePieceState holds the mutable source state of a postProcess piece.
type StructurePieceState struct {
	ChestPlaced   bool
	SpawnerPlaced bool
	// Scattered pieces retain the vertical move made by their first ground query.
	// Negative HPos values are moved but sampled again by the source.
	GroundHeightSet bool
	GroundHeight    int32
	// BoundingBoxMinY retains a source piece's move separately from HPos.
	// Pyramid offsets and template-piece moves need not equal ground height.
	BoundingBoxYSet bool
	BoundingBoxMinY int32
	// TemplatePositionY tracks TP independently of the bounding box. Shipwreck
	// constructor adjustments deliberately leave the constructor box unmoved.
	TemplatePositionYSet bool
	TemplatePositionY    int32
	// HeightAdjusted is ShipwreckPiece's persisted height_adjusted flag.
	HeightAdjusted bool
	// LootPlaced holds up to four independently placed chest/dispenser slots.
	LootPlaced uint8
	// EntitiesSpawned holds the one-shot witch/cat slots of a swamp hut.
	EntitiesSpawned uint8
	// Pyramid is unpersisted source runtime state. Source NBT deliberately
	// omits archaeology candidates and the collapsed-roof position.
	Pyramid *PyramidPieceRuntimeState
}

// PyramidPieceRuntimeState belongs to the live source piece, not its saved NBT.
type PyramidPieceRuntimeState struct {
	SandPositions [][3]int32
	RoofPosition  [3]int32
}

// LoadProcessors resolves named vanilla processor lists and inline processors into executable processors.
func LoadProcessors(names []string, inline []ProcessorSpec, env ProcessorEnvironment) ([]Processor, error) {
	var specs []ProcessorSpec
	for _, name := range names {
		list, err := LoadProcessorList(name)
		if err != nil {
			return nil, err
		}
		specs = append(specs, list...)
	}
	specs = append(specs, inline...)
	out := make([]Processor, 0, len(specs))
	for _, spec := range specs {
		p, err := compileProcessor(spec, env)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

func compileProcessor(spec ProcessorSpec, env ProcessorEnvironment) (Processor, error) {
	switch spec.Type {
	case "nop":
		return processor(func(_ ProcessContext, b Block) (Block, bool, error) { return b, true, nil }), nil
	case "rule":
		return compileRuleProcessor(spec.Config, env)
	case "block_ignore":
		return compileBlockIgnore(spec.Config)
	case "gravity":
		return compileGravity(spec.Config, env)
	case "block_rot":
		return compileBlockRot(spec.Config, env)
	case "blackstone_replace":
		return compileBlackstoneReplace()
	case "jigsaw_replacement":
		return compileJigsawReplace(env.Log)
	case "protected_blocks":
		return compileProtectedBlocks(spec.Config, env)
	case "block_age":
		return compileBlockAge(spec.Config, env)
	case "lava_submerged_block":
		return compileLavaSubmerged(env)
	case "capped":
		return compileCappedProcessor(spec.Config, env)
	default:
		return Processor{}, fmt.Errorf("unsupported structure processor %q", spec.Type)
	}
}

func blockPositionSeed(pos [3]int32) int64 {
	seed := int64(pos[0]*3129871) ^ int64(pos[2])*116129781 ^ int64(pos[1])
	seed = seed*seed*42317861 + seed*11
	return seed >> 16
}

func processorRandom(settings *vanilla.Random, pos [3]int32, positional *vanilla.Random) *vanilla.Random {
	if settings != nil {
		return settings
	}
	*positional = vanilla.NewLegacyRandom(blockPositionSeed(pos))
	return positional
}

func equalProperties(a, b map[string]any) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func asFloat32(v any) float32 {
	switch n := v.(type) {
	case float64:
		return float32(n)
	case float32:
		return n
	case int:
		return float32(n)
	case int32:
		return float32(n)
	}
	return 0
}

func stringConfigValue(value any) string { s, _ := value.(string); return s }

func intConfigValue(value any) int {
	switch n := value.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int32:
		return int(n)
	}
	return 0
}
