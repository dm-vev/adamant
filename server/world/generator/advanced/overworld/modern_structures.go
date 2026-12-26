package overworld

import (
	"container/list"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"

	"github.com/dm-vev/adamant/internal/faultcheck"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"

	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world/generator/advanced/internal/structure"
)

// modernStructureStartCacheCap bounds the decoded structure start graphs kept
// by modernStructures. Evicting a start only drops its cached graph; mutable
// postProcess piece flags live independently in pieceStates.
const (
	modernStructureStartCacheCap    = 512
	modernStructureNegCacheCap      = 1024
	modernStructureStartCacheShards = 16
)

type modernStructureStartCacheShard struct {
	mu       sync.Mutex
	posCap   int
	negCap   int
	posCache map[modernStructureStartKey]*list.Element
	posOrder *list.List
	negCache map[modernStructureStartKey]*list.Element
	negOrder *list.List
	flights  map[modernStructureStartKey]*modernStructureStartFlight
}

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

type modernJigsawPiece struct {
	piece   structure.JigsawPiece
	palette int
	seed    int64
}

func (p modernJigsawPiece) Bounds() structure.Box { return p.piece.Bounds }
func (p modernJigsawPiece) Place(clip structure.Bounds, env structure.ProcessorEnvironment) (structure.Placement, error) {
	return p.piece.PlaceWithEnvironment(p.palette, clip, p.seed, env)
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

var decorationStepOrdinals = map[string]int{
	"raw_generation": 0, "lakes": 1, "local_modifications": 2, "underground_structures": 3,
	"surface_structures": 4, "strongholds": 5, "underground_ores": 6,
	"underground_decoration": 7, "fluid_springs": 8, "vegetal_decoration": 9,
	"top_layer_modification": 10,
}

type modernStructureContext struct {
	seed           int64
	starts         []modernStructureStart
	structureSteps map[int][]modernStructureStepEntry
	beardifier     *structure.Beardifier
	pieceStates    *modernStructureStateStore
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
	posPerShard := max((modernStructureStartCacheCap+modernStructureStartCacheShards-1)/modernStructureStartCacheShards, 1)
	negPerShard := max((modernStructureNegCacheCap+modernStructureStartCacheShards-1)/modernStructureStartCacheShards, 1)
	for i := range s.startShards {
		s.startShards[i] = modernStructureStartCacheShard{
			posCap:   posPerShard,
			negCap:   negPerShard,
			posCache: make(map[modernStructureStartKey]*list.Element),
			posOrder: list.New(),
			negCache: make(map[modernStructureStartKey]*list.Element),
			negOrder: list.New(),
			flights:  make(map[modernStructureStartKey]*modernStructureStartFlight),
		}
	}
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

type structurePrepCandidate struct {
	x, z   int32
	setIdx int
}

func (s *modernStructures) Prepare(pos world.ChunkPos) *modernStructureContext {
	ctx := &modernStructureContext{seed: s.seed, structureSteps: s.structureSteps, pieceStates: &s.pieceStates}
	minX, maxX := int32(pos[0])-8, int32(pos[0])+8
	minZ, maxZ := int32(pos[1])-8, int32(pos[1])+8
	var candBuf [16]structurePrepCandidate
	cands := candBuf[:0]
	for setIdx := range s.sets {
		set := &s.sets[setIdx]
		if !set.parsed.valid {
			for dz := int32(-8); dz <= 8; dz++ {
				for dx := int32(-8); dx <= 8; dx++ {
					startX, startZ := int32(pos[0])+dx, int32(pos[1])+dz
					if cand, ok := s.candidate(*set, startX, startZ); ok {
						cands = append(cands, structurePrepCandidate{x: cand[0], z: cand[1], setIdx: setIdx})
					}
				}
			}
			continue
		}
		switch set.parsed.kind {
		case placementKindConcentricRings:
			for _, rc := range set.parsed.ringCoords {
				if rc[0] >= minX && rc[0] <= maxX && rc[1] >= minZ && rc[1] <= maxZ {
					cands = append(cands, structurePrepCandidate{x: rc[0], z: rc[1], setIdx: setIdx})
				}
			}
		case placementKindRandomSpread:
			sp := set.parsed.spacing
			if sp <= 0 {
				continue
			}
			rx0, rx1 := floorDiv32(minX, sp), floorDiv32(maxX, sp)
			rz0, rz1 := floorDiv32(minZ, sp), floorDiv32(maxZ, sp)
			for rz := rz0; rz <= rz1; rz++ {
				for rx := rx0; rx <= rx1; rx++ {
					cand, err := structure.PotentialChunk(s.seed, rx*sp, rz*sp, set.parsed.salt, sp, set.parsed.separation, set.parsed.spreadType)
					if err != nil {
						panic(fmt.Sprintf("overworld: structure set %s: %v", set.name, err))
					}
					if cand[0] >= minX && cand[0] <= maxX && cand[1] >= minZ && cand[1] <= maxZ {
						if s.frequencyAllows(*set, cand[0], cand[1]) && !s.exclusionForbids(*set, cand[0], cand[1]) {
							cands = append(cands, structurePrepCandidate{x: cand[0], z: cand[1], setIdx: setIdx})
						}
					}
				}
			}
		}
	}
	if len(cands) > 1 {
		slices.SortFunc(cands, func(a, b structurePrepCandidate) int {
			if a.z != b.z {
				if a.z < b.z {
					return -1
				}
				return 1
			}
			if a.x != b.x {
				if a.x < b.x {
					return -1
				}
				return 1
			}
			return a.setIdx - b.setIdx
		})
	}
	for _, cand := range cands {
		start, ok := s.makeStart(s.sets[cand.setIdx], cand.x, cand.z)
		if ok && intersectsChunk(start.box, pos) {
			ctx.starts = append(ctx.starts, start)
		}
	}
	if len(ctx.starts) > 0 {
		var pieces []structure.RigidPiece
		var junctions []structure.Junction
		for _, start := range ctx.starts {
			pieces = append(pieces, start.rigid...)
			junctions = append(junctions, start.junctions...)
		}
		ctx.beardifier = structure.NewChunkBeardifier(pos[0], pos[1], pieces, junctions)
	}
	return ctx
}

func (s *modernStructures) candidate(set modernStructureSet, x, z int32) ([2]int32, bool) {
	if set.parsed.valid {
		switch set.parsed.kind {
		case placementKindConcentricRings:
			_, ok := s.rings[set.name][[2]int32{x, z}]
			return [2]int32{x, z}, ok
		case placementKindRandomSpread:
			cand := s.randomSpreadChunk(set, x, z)
			if cand != [2]int32{x, z} {
				return [2]int32{}, false
			}
			return cand, s.frequencyAllows(set, x, z) && !s.exclusionForbids(set, x, z)
		default:
			return [2]int32{}, false
		}
	}
	placement := set.placement
	kind := normalizeResource(stringValue(placement["type"]))
	if kind == "concentric_rings" {
		_, ok := s.rings[set.name][[2]int32{x, z}]
		return [2]int32{x, z}, ok
	}
	if kind != "random_spread" {
		return [2]int32{}, false
	}
	candidate := s.randomSpreadChunk(set, x, z)
	if candidate != [2]int32{x, z} {
		return [2]int32{}, false
	}
	return candidate, s.frequencyAllows(set, x, z) && !s.exclusionForbids(set, x, z)
}

// isStructureChunk ports StructurePlacement.isStructureChunk.
func (s *modernStructures) isStructureChunk(set modernStructureSet, x, z int32) bool {
	_, ok := s.candidate(set, x, z)
	return ok
}

// exclusionForbids ports ExclusionZone.isPlacementForbidden: a placement
// chunk of the other set within chunk_count chunks forbids this one, whether
// or not a structure starts there.
func (s *modernStructures) exclusionForbids(set modernStructureSet, x, z int32) bool {
	if set.parsed.valid {
		if !set.parsed.hasExclusion {
			return false
		}
		other := s.sets[set.parsed.excludeSet]
		count := set.parsed.excludeCount
		for testX := x - count; testX <= x+count; testX++ {
			for testZ := z - count; testZ <= z+count; testZ++ {
				if s.isStructureChunk(other, testX, testZ) {
					return true
				}
			}
		}
		return false
	}
	zone, ok := set.placement["exclusion_zone"].(map[string]any)
	if !ok {
		return false
	}
	other, ok := s.setByName(stringValue(zone["other_set"]))
	if !ok {
		panic(fmt.Sprintf("overworld: structure set %s excludes unknown set %v", set.name, zone["other_set"]))
	}
	count := int32(number(zone["chunk_count"]))
	for testX := x - count; testX <= x+count; testX++ {
		for testZ := z - count; testZ <= z+count; testZ++ {
			if s.isStructureChunk(other, testX, testZ) {
				return true
			}
		}
	}
	return false
}

func (s *modernStructures) setByName(name string) (modernStructureSet, bool) {
	name = normalizeResource(name)
	for _, set := range s.sets {
		if normalizeResource(set.name) == name {
			return set, true
		}
	}
	return modernStructureSet{}, false
}

// randomSpreadChunk projects any chunk in a placement region onto its candidate.
// Generation still uses candidate to require an exact match with the input chunk.
func (s *modernStructures) randomSpreadChunk(set modernStructureSet, x, z int32) [2]int32 {
	if set.parsed.valid {
		candidate, err := structure.PotentialChunk(s.seed, x, z, set.parsed.salt, set.parsed.spacing, set.parsed.separation, set.parsed.spreadType)
		if err != nil {
			panic(fmt.Sprintf("overworld: structure set %s: %v", set.name, err))
		}
		return candidate
	}
	placement := set.placement
	spacing := int32(number(placement["spacing"]))
	separation := int32(number(placement["separation"]))
	salt := int32(number(placement["salt"]))
	distribution := structure.Linear
	if normalizeResource(stringValue(placement["spread_type"])) == "triangular" {
		distribution = structure.Triangular
	}
	candidate, err := structure.PotentialChunk(s.seed, x, z, salt, spacing, separation, distribution)
	if err != nil {
		panic(fmt.Sprintf("overworld: structure set %s: %v", set.name, err))
	}
	return candidate
}

func (s *modernStructures) frequencyAllows(set modernStructureSet, x, z int32) bool {
	if set.parsed.valid {
		return set.parsed.frequency == 0 || structure.FrequencyApplies(s.seed, set.parsed.salt, x, z, set.parsed.frequency, set.parsed.freqMethod)
	}
	placement := set.placement
	probability := float32(number(placement["frequency"]))
	method := frequencyMethod(stringValue(placement["frequency_reduction_method"]))
	salt := int32(number(placement["salt"]))
	return probability == 0 || structure.FrequencyApplies(s.seed, salt, x, z, probability, method)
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

func (s *modernStructures) startShard(key modernStructureStartKey) *modernStructureStartCacheShard {
	h := uint32(key.x)*0x9e3779b1 ^ uint32(key.z)*0x85ebca77
	for i := 0; i < len(key.set); i++ {
		h = h*31 + uint32(key.set[i])
	}
	return &s.startShards[(h^(h>>15))%modernStructureStartCacheShards]
}

func (s *modernStructures) makeStart(set modernStructureSet, cx, cz int32) (modernStructureStart, bool) {
	key := modernStructureStartKey{set: set.name, x: cx, z: cz}
	sh := s.startShard(key)
	sh.mu.Lock()
	if elem, ok := sh.posCache[key]; ok {
		sh.posOrder.MoveToFront(elem)
		result := elem.Value.(*modernStructureStartCacheEntry).result
		sh.mu.Unlock()
		if result.err != nil {
			panic(result.err)
		}
		return result.start, result.valid
	}
	if elem, ok := sh.negCache[key]; ok {
		sh.negOrder.MoveToFront(elem)
		result := elem.Value.(*modernStructureStartCacheEntry).result
		sh.mu.Unlock()
		if result.err != nil {
			panic(result.err)
		}
		return result.start, result.valid
	}
	if flight, ok := sh.flights[key]; ok {
		sh.mu.Unlock()
		<-flight.done
		result := flight.result
		if result.err != nil {
			panic(result.err)
		}
		return result.start, result.valid
	}
	flight := &modernStructureStartFlight{done: make(chan struct{})}
	sh.flights[key] = flight
	sh.mu.Unlock()

	start, valid, err := s.buildStart(set, cx, cz)
	start.key = key
	start.mutablePieces = hasMutableStructurePieceState(start.pieces)
	result := modernStructureStartResult{start: start, valid: valid, err: err}
	sh.mu.Lock()
	sh.storeStartLocked(key, result)
	delete(sh.flights, key)
	flight.result = result
	close(flight.done)
	sh.mu.Unlock()
	if err != nil {
		panic(err)
	}
	return start, valid
}

func (sh *modernStructureStartCacheShard) storeStartLocked(key modernStructureStartKey, result modernStructureStartResult) {
	if result.valid && result.err == nil {
		if sh.posOrder == nil {
			sh.posOrder = list.New()
		}
		if sh.posCache == nil {
			sh.posCache = make(map[modernStructureStartKey]*list.Element)
		}
		if elem, ok := sh.posCache[key]; ok {
			elem.Value.(*modernStructureStartCacheEntry).result = result
			sh.posOrder.MoveToFront(elem)
			return
		}
		elem := sh.posOrder.PushFront(&modernStructureStartCacheEntry{key: key, result: result})
		sh.posCache[key] = elem
		limit := sh.posCap
		if limit <= 0 {
			limit = max((modernStructureStartCacheCap+modernStructureStartCacheShards-1)/modernStructureStartCacheShards, 1)
		}
		for sh.posOrder.Len() > limit {
			tail := sh.posOrder.Back()
			if tail == nil {
				break
			}
			sh.posOrder.Remove(tail)
			delete(sh.posCache, tail.Value.(*modernStructureStartCacheEntry).key)
		}
		return
	}
	if sh.negOrder == nil {
		sh.negOrder = list.New()
	}
	if sh.negCache == nil {
		sh.negCache = make(map[modernStructureStartKey]*list.Element)
	}
	if elem, ok := sh.negCache[key]; ok {
		elem.Value.(*modernStructureStartCacheEntry).result = result
		sh.negOrder.MoveToFront(elem)
		return
	}
	elem := sh.negOrder.PushFront(&modernStructureStartCacheEntry{key: key, result: result})
	sh.negCache[key] = elem
	limit := sh.negCap
	if limit <= 0 {
		limit = max((modernStructureNegCacheCap+modernStructureStartCacheShards-1)/modernStructureStartCacheShards, 1)
	}
	for sh.negOrder.Len() > limit {
		tail := sh.negOrder.Back()
		if tail == nil {
			break
		}
		sh.negOrder.Remove(tail)
		delete(sh.negCache, tail.Value.(*modernStructureStartCacheEntry).key)
	}
}

func (s *modernStructures) clearStartCache() {
	if s == nil {
		return
	}
	for i := range s.startShards {
		sh := &s.startShards[i]
		sh.mu.Lock()
		sh.posOrder = list.New()
		sh.posCache = make(map[modernStructureStartKey]*list.Element)
		sh.negOrder = list.New()
		sh.negCache = make(map[modernStructureStartKey]*list.Element)
		sh.mu.Unlock()
	}
}

type modernStructureStartKey struct {
	set string
	x   int32
	z   int32
}

type modernStructureStartCacheEntry struct {
	key    modernStructureStartKey
	result modernStructureStartResult
}

type modernStructureStartResult struct {
	start modernStructureStart
	valid bool
	err   error
}

type modernStructureStartFlight struct {
	done   chan struct{}
	result modernStructureStartResult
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

// PlaceStep emits the starts belonging to one Java decoration step in registry order.
func (c *modernStructureContext) PlaceStep(pos world.ChunkPos, bounds cube.Range, step int, env structure.ProcessorEnvironment, emit func(structure.Placement)) {
	if emit == nil {
		panic("overworld: nil structure placement emitter")
	}
	minX, minZ := int32(pos[0])*16, int32(pos[1])*16
	clip := structure.Bounds{
		Min: [3]int32{minX, int32(bounds[0]), minZ},
		Max: [3]int32{minX + 15, int32(bounds[1]), minZ + 15},
	}
	env.WorldSeed = c.seed
	env.SkipEntities = false
	env.SourceDimension = "minecraft:overworld"
	env.CatsSpawnAsBlackAt = c.catsSpawnAsBlackAt
	for _, entry := range c.structureSteps[step] {
		random := vanilla.NewWorldgenRandom(c.seed)
		decorationSeed := random.SetDecorationSeed(c.seed, minX, minZ)
		random.SetFeatureSeed(decorationSeed, entry.index, int32(step))
		env.Random = &random
		for _, start := range c.starts {
			if start.name != entry.name || start.step != step {
				continue
			}
			c.placeStart(start, clip, env, emit)
		}
	}
}

func (c *modernStructureContext) catsSpawnAsBlackAt(x, y, z int32) bool {
	for _, start := range c.starts {
		if start.name != "minecraft:swamp_hut" {
			continue
		}
		state := c.pieceStates.lookup(start.key)
		if state != nil {
			state.mu.Lock()
			if err := state.prepare(start); err != nil {
				state.mu.Unlock()
				panic(err)
			}
		}
		found := false
		for index, piece := range start.pieces {
			var flags *structure.StructurePieceState
			if state != nil {
				flags = &state.pieces[index]
			}
			box := mutableStructurePieceBounds(piece, flags)
			if x >= box.Min[0] && x <= box.Max[0] && y >= box.Min[1] && y <= box.Max[1] && z >= box.Min[2] && z <= box.Max[2] {
				found = true
				break
			}
		}
		if state != nil {
			state.mu.Unlock()
		}
		if found {
			return true
		}
	}
	return false
}

func (c *modernStructureContext) placeStart(start modernStructureStart, clip structure.Bounds, env structure.ProcessorEnvironment, emit func(structure.Placement)) {
	if len(start.pieces) == 0 {
		return
	}
	var state *modernStructureStartState
	if start.mutablePieces {
		if env.TransientStructureState {
			state = c.pieceStates.lookup(start.key)
		} else {
			state = c.pieceStates.forStart(start)
		}
		if state != nil {
			state.mu.Lock()
			defer state.mu.Unlock()
			if err := state.prepare(start); err != nil {
				panic(err)
			}
		}
	}
	var referenceFlags *structure.StructurePieceState
	if state != nil {
		referenceFlags = &state.pieces[0]
	}
	reference := mutableStructurePieceBounds(start.pieces[0], referenceFlags)
	env.StartPos = [3]int32{
		reference.Min[0] + (reference.Max[0]-reference.Min[0]+1)/2,
		reference.Min[1],
		reference.Min[2] + (reference.Max[2]-reference.Min[2]+1)/2,
	}
	var unusedState structure.StructurePieceState
	for index, piece := range start.pieces {
		unusedState = structure.StructurePieceState{}
		env.PieceState = &unusedState
		if state != nil {
			if env.TransientStructureState {
				unusedState = state.pieces[index]
			} else {
				env.PieceState = &state.pieces[index]
			}
		}
		box := mutableStructurePieceBounds(piece, env.PieceState)
		if box.Min[0] > clip.Max[0] || box.Max[0] < clip.Min[0] ||
			box.Min[1] > clip.Max[1] || box.Max[1] < clip.Min[1] ||
			box.Min[2] > clip.Max[2] || box.Max[2] < clip.Min[2] {
			continue
		}
		placement, err := piece.Place(clip, env)
		if err != nil {
			panic(err)
		}
		placement.StructurePieceWrites = structurePieceUsesSetBlock(piece)
		if _, template := piece.(modernJigsawPiece); template {
			placement.TemplateUpdateFlags, placement.TemplateKnownShape = 18, true
		} else if isTemplateStructurePiece(piece) {
			placement.TemplateUpdateFlags, placement.TemplateKnownShape = 2, false
		}
		emit(placement)
		if template, ok := piece.(interface {
			AfterTemplatePlacement(structure.Bounds, structure.ProcessorEnvironment, func(structure.Placement)) error
		}); ok {
			if err := template.AfterTemplatePlacement(clip, env, func(after structure.Placement) {
				after.StructurePieceWrites = true
				emit(after)
			}); err != nil {
				panic(err)
			}
		}
	}
	if pyramid, ok := start.pieces[0].(modernDesertPyramid); ok {
		after, err := pyramid.AfterPlace(clip, env, mutableStructurePieceBounds(pyramid, env.PieceState))
		if err != nil {
			panic(err)
		}
		after.StructurePieceWrites = true
		emit(after)
	}
}

func isTemplateStructurePiece(piece modernStructurePiece) bool {
	switch piece.(type) {
	case modernIglooPiece, modernMansionPiece, modernOceanRuinPiece, modernRuinedPortal, modernShipwreckPiece, *modernShipwreckPiece:
		return true
	default:
		return false
	}
}

func structurePieceUsesSetBlock(piece modernStructurePiece) bool {
	switch piece.(type) {
	case modernSwampHutPiece, modernJungleTemple, minePiece, modernOceanMonumentPiece, modernDesertPyramid, strongholdPiece, modernBuriedTreasurePiece:
		return true
	default:
		return false
	}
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

func (c *modernStructureContext) AdjustDensity(x, y, z int32) float32 {
	return c.beardifier.AdjustDensity(x, y, z)
}

func intersectsChunk(box structure.Box, pos world.ChunkPos) bool {
	minX, minZ := int32(pos[0])*16, int32(pos[1])*16
	maxX, maxZ := minX+15, minZ+15
	return box.Max[0] >= minX && box.Min[0] <= maxX && box.Max[2] >= minZ && box.Min[2] <= maxZ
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

func frequencyMethod(name string) structure.FrequencyReduction {
	switch normalizeResource(name) {
	case "legacy_type_1":
		return structure.FrequencyLegacyType1
	case "legacy_type_2":
		return structure.FrequencyLegacyType2
	case "legacy_type_3":
		return structure.FrequencyLegacyType3
	default:
		return structure.FrequencyDefault
	}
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
func round(value float64) int32 {
	return int32(math.Floor(value + 0.5))
}
