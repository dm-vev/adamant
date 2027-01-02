package overworld

import (
	"fmt"
	"log/slog"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/generator/advanced/internal/structure"
)

// ModernFeatureSource supplies the immutable terrain and biome view used by Java placed features.
// Feature writes are applied only to the chunk being generated, while source reads may cross its border.
type ModernFeatureSource interface {
	BiomeAt(x, y, z int32) string
	NoiseBiomeAt(quartX, quartY, quartZ int32) string
	BaseHeight(x, z int32, oceanFloor bool) int32
	SeaLevel() int32
	BaseBlock(x, y, z int32) world.Block
	FeatureBiomeNames() []string
	BaseState(x, y, z int32) world.NativeState
	UseLegacyRandomSource() bool
	HasSkyLight() bool
	GenerationDepth() int32
	FluidTickDelay(name string) int32
	PlaceStructureStep(pos world.ChunkPos, step int, env structure.ProcessorEnvironment, emit func(structure.Placement))
}

// baseTopSource is a ModernFeatureSource that knows the top of its base
// terrain columns, which heightmap scans of a column start below.
type baseTopSource interface {
	// BaseTop returns a height at or above the highest non-air base state of
	// the column.
	BaseTop(x, z int32) int32
}

type resolvedCarver struct {
	name        string
	typeName    string
	config      map[string]any
	probability float64
}

type modernBiomeFeatures struct {
	stages            [][]string
	carvers           []string
	resolvedCarvers   []resolvedCarver
	frozenTemperature bool
	hasPrecipitation  bool
}

type modernFeaturePlacement struct {
	feature   string
	modifiers []map[string]any
}

type modernFeatureConfig struct {
	typeName string
	config   map[string]any
}

// ModernFeatures is an immutable, fully linked view of Java's biome decoration graph.
// Resolving it once up front ensures malformed/missing data-pack references cannot silently turn into air.
type ModernFeatures struct {
	seed         int64
	source       ModernFeatureSource
	biomes       map[string]modernBiomeFeatures
	placed       map[string]modernFeaturePlacement
	configured   map[string]modernFeatureConfig
	carvers      map[string]modernFeatureConfig
	temperatures map[string]float64
	featureRanks [][]map[string]int
	// origins caches what the features of each origin chunk write, shared by
	// the chunks around it that are decorated with them and by higher-color
	// successor origins.
	origins originRecordCache
	// parallel is true if the records a chunk owns are computed at once.
	parallel atomic.Bool
	// prefetchSem bounds concurrent parallel origin prefetch goroutines; when
	// full, callers fall back inline so recursive DAG prefetch cannot deadlock.
	prefetchSem atomic.Pointer[chan struct{}]
	// heightmaps caches the heightmap predicates of each native state.
	heightmaps sync.Map
	// oreTargets caches resolved ore target specs by configured feature name
	// for world.DefaultBlockRegistry.
	oreTargets sync.Map
	// biomeByIndex caches biome feature data indexed by vanilla Overworld biome index.
	biomeByIndex     [vanilla.OverworldBiomeCount]modernBiomeFeatures
	biomeByIndexOnce sync.Once
	// log is where the structures log; slog.Default() if nil.
	log *slog.Logger
}

// SetLog sets where the structures the features place log. It must be called
// before the first chunk is generated.
func (f *ModernFeatures) SetLog(log *slog.Logger) { f.log = log }

// NewModernFeatures loads the actual embedded Java biome, placed-feature, configured-feature and carver data.
func NewModernFeatures(seed int64, source ModernFeatureSource) *ModernFeatures {
	if source == nil {
		panic("overworld: nil feature source")
	}
	f := &ModernFeatures{
		seed: seed, source: source,
		biomes:       make(map[string]modernBiomeFeatures),
		placed:       make(map[string]modernFeaturePlacement),
		configured:   make(map[string]modernFeatureConfig),
		carvers:      make(map[string]modernFeatureConfig),
		temperatures: make(map[string]float64),
	}
	sem := make(chan struct{}, max(16, runtime.GOMAXPROCS(0)*2))
	f.prefetchSem.Store(&sem)
	biomeNames := requireResourceNames("biome")
	for _, name := range biomeNames {
		data := requireJSON("biome", name)
		if temperature, ok := data["temperature"].(float64); ok {
			f.temperatures[name] = temperature
		}
		stages, ok := data["features"].([]any)
		if !ok {
			panic(fmt.Sprintf("biome %q has no feature stages", name))
		}
		modifier, _ := data["temperature_modifier"].(string)
		precipitation, _ := data["has_precipitation"].(bool)
		biome := modernBiomeFeatures{stages: make([][]string, len(stages)), frozenTemperature: modifier == "frozen", hasPrecipitation: precipitation}
		for stage, entries := range stages {
			values, err := resourceReferences(entries)
			if err != nil {
				panic(fmt.Sprintf("biome %q feature stage %d: %v", name, stage, err))
			}
			biome.stages[stage] = values
		}
		if rawCarvers, exists := data["carvers"]; exists {
			values, err := resourceReferences(rawCarvers)
			if err != nil {
				panic(fmt.Sprintf("biome %q carvers: %v", name, err))
			}
			biome.carvers = values
		}
		f.biomes[name] = biome
	}

	for _, name := range requireResourceNames("placed_feature") {
		data := requireJSON("placed_feature", name)
		feature, ok := data["feature"].(string)
		if !ok {
			panic(fmt.Sprintf("placed feature %q has no configured feature", name))
		}
		modifiers, ok := data["placement"].([]any)
		if !ok {
			panic(fmt.Sprintf("placed feature %q has no placement list", name))
		}
		p := modernFeaturePlacement{feature: normalizeResource(feature), modifiers: make([]map[string]any, 0, len(modifiers))}
		for i, value := range modifiers {
			modifier, ok := value.(map[string]any)
			if !ok {
				panic(fmt.Sprintf("placed feature %q modifier %d is malformed", name, i))
			}
			p.modifiers = append(p.modifiers, modifier)
		}
		f.placed[name] = p
	}
	for _, name := range requireResourceNames("configured_feature") {
		data := requireJSON("configured_feature", name)
		typeName, ok := data["type"].(string)
		if !ok {
			panic(fmt.Sprintf("configured feature %q has no type", name))
		}
		normalizedType := normalizeResource(typeName)
		f.configured[name] = modernFeatureConfig{typeName: normalizedType, config: data}
	}
	for _, name := range requireResourceNames("configured_carver") {
		data := requireJSON("configured_carver", name)
		typeName, ok := data["type"].(string)
		if !ok {
			panic(fmt.Sprintf("configured carver %q has no type", name))
		}
		delete(data, "type")
		f.carvers[name] = modernFeatureConfig{typeName: normalizeResource(typeName), config: data}
	}
	f.validateReferences()
	f.buildFeatureRanks()
	return f
}

func (f *ModernFeatures) validateReferences() {
	for biomeName, biome := range f.biomes {
		for _, stage := range biome.stages {
			for _, placed := range stage {
				p, ok := f.placed[placed]
				if !ok {
					panic(fmt.Sprintf("biome %q references missing placed feature %q", biomeName, placed))
				}
				if _, ok := f.configured[p.feature]; !ok {
					panic(fmt.Sprintf("placed feature %q references missing configured feature %q", placed, p.feature))
				}
			}
		}
		for _, carver := range biome.carvers {
			if _, ok := f.carvers[carver]; !ok {
				panic(fmt.Sprintf("biome %q references missing configured carver %q", biomeName, carver))
			}
		}
	}
}

type featureOrderNode struct{ step, index int }

func (f *ModernFeatures) buildFeatureRanks() {
	names := f.source.FeatureBiomeNames()
	maxSteps := 0
	for _, name := range names {
		biome, ok := f.biomes[normalizeResource(name)]
		if !ok {
			panic("overworld: feature biome list references unknown biome " + name)
		}
		if len(biome.stages) > maxSteps {
			maxSteps = len(biome.stages)
		}
	}
	ids := make(map[string]int)
	edges := make(map[featureOrderNode]map[featureOrderNode]struct{})
	for _, name := range names {
		biome := f.biomes[normalizeResource(name)]
		sequence := make([]featureOrderNode, 0)
		for step, features := range biome.stages {
			for _, feature := range features {
				index, ok := ids[feature]
				if !ok {
					index = len(ids)
					ids[feature] = index
				}
				node := featureOrderNode{step, index}
				if _, ok := edges[node]; !ok {
					edges[node] = make(map[featureOrderNode]struct{})
				}
				sequence = append(sequence, node)
			}
		}
		for i := 0; i+1 < len(sequence); i++ {
			edges[sequence[i]][sequence[i+1]] = struct{}{}
		}
	}
	nodes := make([]featureOrderNode, 0, len(edges))
	for node := range edges {
		nodes = append(nodes, node)
	}
	less := func(a, b featureOrderNode) bool {
		if a.step != b.step {
			return a.step < b.step
		}
		return a.index < b.index
	}
	sort.Slice(nodes, func(i, j int) bool { return less(nodes[i], nodes[j]) })
	discovered, visiting := make(map[featureOrderNode]bool), make(map[featureOrderNode]bool)
	reverseTopological := make([]featureOrderNode, 0, len(nodes))
	var visit func(featureOrderNode)
	visit = func(node featureOrderNode) {
		if discovered[node] {
			return
		}
		if visiting[node] {
			panic("overworld: cyclic biome feature ordering")
		}
		visiting[node] = true
		children := make([]featureOrderNode, 0, len(edges[node]))
		for child := range edges[node] {
			children = append(children, child)
		}
		sort.Slice(children, func(i, j int) bool { return less(children[i], children[j]) })
		for _, child := range children {
			visit(child)
		}
		delete(visiting, node)
		discovered[node] = true
		reverseTopological = append(reverseTopological, node)
	}
	for _, node := range nodes {
		visit(node)
	}
	for left, right := 0, len(reverseTopological)-1; left < right; left, right = left+1, right-1 {
		reverseTopological[left], reverseTopological[right] = reverseTopological[right], reverseTopological[left]
	}
	f.featureRanks = make([][]map[string]int, maxSteps)
	for step := range f.featureRanks {
		f.featureRanks[step] = []map[string]int{make(map[string]int)}
	}
	namesByID := make([]string, len(ids))
	for name, index := range ids {
		namesByID[index] = name
	}
	for _, node := range reverseTopological {
		name := namesByID[node.index]
		if _, exists := f.featureRanks[node.step][0][name]; !exists {
			f.featureRanks[node.step][0][name] = len(f.featureRanks[node.step][0])
		}
	}
}

// Tune sizes the record caches for workers generating chunks at once and
// sets whether the records a chunk owns are computed in parallel. It may be
// called concurrently with chunk decoration.
func (f *ModernFeatures) Tune(workers int, parallel bool) {
	f.parallel.Store(parallel)
	f.origins.setCapacity(max(originRecordCacheSize, 64*workers))
	budget := max(originRecordCacheMaxBytes, int64(workers)*originRecordCacheBytesPerWorker)
	if budget > originRecordCacheBudgetCap {
		budget = originRecordCacheBudgetCap
	}
	f.origins.setMaxBytes(budget)
	semCap := max(16, workers*2)
	sem := make(chan struct{}, semCap)
	f.prefetchSem.Store(&sem)
}

func (f *ModernFeatures) biomeHasFeature(biomeName, placedName string) bool {
	biome, ok := f.biomes[biomeName]
	if !ok {
		return false
	}
	for _, stage := range biome.stages {
		for _, name := range stage {
			if name == placedName {
				return true
			}
		}
	}
	return false
}

func requireJSON(kind, name string) map[string]any {
	data, err := gamedata.LoadJSON(kind, name)
	if err != nil {
		panic(err)
	}
	return data
}

func requireResourceNames(kind string) []string {
	names, err := gamedata.ResourceNames(kind)
	if err != nil {
		panic(err)
	}
	return names
}

// Java holder-set codecs accept either one reference or an ordered list.
func resourceReferences(raw any) ([]string, error) {
	switch values := raw.(type) {
	case string:
		return []string{normalizeResource(values)}, nil
	case []any:
		names := make([]string, len(values))
		for i, value := range values {
			name, ok := value.(string)
			if !ok {
				return nil, fmt.Errorf("resource reference %d is not a string", i)
			}
			names[i] = normalizeResource(name)
		}
		return names, nil
	default:
		return nil, fmt.Errorf("resource references must be a string or list, got %T", raw)
	}
}

func normalizeResource(name string) string {
	return strings.TrimPrefix(name, "minecraft:")
}
