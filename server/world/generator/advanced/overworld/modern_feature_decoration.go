package overworld

import (
	"math"
	"sort"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
	"github.com/dm-vev/adamant/server/world/generator/advanced/internal/structure"
)

// Decorate places the structures and features of the chunk at pos and the
// features of its neighbours that reach into it. The features of every
// origin chunk come from one record, computed once against its lower-color
// neighbours in the 4-color DAG, so a feature crossing a chunk border is the
// same in every chunk it reaches. The structures of the chunk are placed as it
// decorates, since their pieces keep state from chunk to chunk.
func (f *ModernFeatures) Decorate(pos world.ChunkPos, c *chunk.Chunk, context world.GenerationContext) world.GenerationResult {
	result := world.GenerationResult{}
	region := newFeatureRegion(f, c, pos, &result)
	defer region.release()
	origins := coloredDecorationOrigins(pos)
	// The records other chunks are computing are waited for only after this
	// chunk computed those it took on.
	var records [len(origins)]*originRecordEntry
	released := 0
	defer func() {
		for i := released; i < len(records); i++ {
			if records[i] != nil {
				f.origins.abandon(records[i])
			}
		}
	}()
	for i, origin := range origins {
		records[i] = f.originRecord(origin, c.BlockRegistry(), c.Range(), context)
	}
	for i, origin := range origins {
		record := records[i].wait()
		region.SetOrigin(origin[0], origin[1])
		for step := range record.steps {
			if origin == pos {
				f.placeStructures(region, origin, step, context, false)
			}
			record.steps[step].apply(region)
		}
		f.origins.release(records[i], originUsers(origin))
		released = i + 1
	}
	return result
}

// DecorateInOneRegion decorates the chunk at pos by running the nine origins
// around it one after another in a single region, as one Java WorldGenRegion
// applying applyBiomeDecoration for each of them does. The features of the
// neighbours then depend on the chunk being decorated, so generators use
// Decorate. This is the composition Java decoration captures are taken in.
func (f *ModernFeatures) DecorateInOneRegion(pos world.ChunkPos, c *chunk.Chunk, context world.GenerationContext) world.GenerationResult {
	result := world.GenerationResult{}
	region := newFeatureRegion(f, c, pos, &result)
	defer region.release()
	for _, origin := range decorationOrigins(pos) {
		f.decorateOrigin(region, origin, context, origin != pos, nil)
	}
	return result
}

// generationSteps returns the number of decoration steps of an origin.
func (f *ModernFeatures) generationSteps() int {
	return max(len(f.featureRanks), 11)
}

// decorateOrigin runs every decoration step of origin in region: its
// structures, which only read shared piece state if transient, then its
// features. The features are recorded into record if it is not nil.
func (f *ModernFeatures) decorateOrigin(region *featureRegion, origin world.ChunkPos, context world.GenerationContext, transient bool, record *originRecord) {
	region.SetOrigin(origin[0], origin[1])
	possible := f.possibleBiomes(region, origin)
	for step := range f.generationSteps() {
		if record != nil {
			region.structureRecording = &record.steps[step]
		}
		f.placeStructures(region, origin, step, context, transient)
		region.structureRecording = nil
		if record != nil {
			region.recording = &record.steps[step]
		}
		f.placeFeatures(region, origin, step, possible)
		region.recording = nil
		if record != nil {
			record.steps[step].written.release()
		}
	}
}

// possibleBiomes returns the noise biomes Java's decoration of origin
// considers: those of the quarts around the chunk at every height.
func (f *ModernFeatures) possibleBiomes(region *featureRegion, origin world.ChunkPos) map[string]struct{} {
	originX, originZ := origin[0]<<4, origin[1]<<4
	minQuartY, maxQuartY := region.MinY()>>2, region.MaxY()>>2
	minQuartX, maxQuartX := (originX>>2)-4, (originX>>2)+7
	minQuartZ, maxQuartZ := (originZ>>2)-4, (originZ>>2)+7
	possible := make(map[string]struct{})
	if source, ok := f.source.(modernTerrainSource); ok && source.generator != nil {
		// The quarts span the origin chunk and the chunks around it.
		for dz := int32(-1); dz <= 1; dz++ {
			for dx := int32(-1); dx <= 1; dx++ {
				for _, biome := range source.NoiseBiomesInChunk(world.ChunkPos{origin[0] + dx, origin[1] + dz}, minQuartY, maxQuartY) {
					name := normalizeResource(biome)
					if _, ok := f.biomes[name]; !ok {
						panic("overworld: noise biome source returned unknown biome " + name)
					}
					possible[name] = struct{}{}
				}
			}
		}
		return possible
	}
	for qy := minQuartY; qy <= maxQuartY; qy++ {
		for qz := minQuartZ; qz <= maxQuartZ; qz++ {
			for qx := minQuartX; qx <= maxQuartX; qx++ {
				name := normalizeResource(f.source.NoiseBiomeAt(qx, qy, qz))
				if _, ok := f.biomes[name]; !ok {
					panic("overworld: noise biome source returned unknown biome " + name)
				}
				possible[name] = struct{}{}
			}
		}
	}
	return possible
}

// placeStructures places the structure pieces of one decoration step of
// origin. Transient placements read shared piece state without changing it.
func (f *ModernFeatures) placeStructures(region *featureRegion, origin world.ChunkPos, step int, context world.GenerationContext, transient bool) {
	originX, originZ := origin[0]<<4, origin[1]<<4
	structureRandom := featureRandom(f.seed, originX, originZ, 0, step)
	env := structure.ProcessorEnvironment{
		Log:           f.log,
		BaseBlock:     func(x, y, z int32) world.Block { return region.Block(featurePos{x, y, z}) },
		BaseBlockName: func(x, y, z int32) string { return region.baseBlockName(featurePos{x, y, z}) },
		BiomeAt:       f.source.BiomeAt,
		BaseHeight:    region.Height,
		SeaLevel:      f.source.SeaLevel(),
		MotionBlockingNoLeavesHeight: func(x, z int32) int32 {
			return region.placementHeight(x, z, "MOTION_BLOCKING_NO_LEAVES")
		},
		BlockStateID: func(x, y, z int32) (uint32, error) {
			return region.BlockStateID(cube.Pos{int(x), int(y), int(z)})
		},
		HasChestBlockEntity: func(x, y, z int32) bool {
			return region.hasChestBlockEntity(cube.Pos{int(x), int(y), int(z)})
		},
		SetBlockEntityLootTable: func(x, y, z int32, table string, seed int64) {
			region.setBlockEntityLootTable(cube.Pos{int(x), int(y), int(z)}, table, seed)
		},
		CanWriteBlock: func(x, y, z int32) bool {
			return region.withinWriteArea(featurePos{x, y, z})
		},
		Range:                   region.Range(),
		TransientStructureState: transient,
		WorldSeed:               f.seed,
		Random:                  &structureRandom,
		LevelRandom:             region.RegionRandom(),
		GenerationContext:       context,
		PlaceFeature: func(feature any, pos [3]int32, random *vanilla.Random) bool {
			return region.PlacePlacedFeature(feature, pos, random)
		},
	}
	f.source.PlaceStructureStep(origin, step, env, func(placement structure.Placement) { f.applyStructurePlacement(region, placement) })
}

// placeFeatures places the features of one decoration step of origin in
// rank order.
func (f *ModernFeatures) placeFeatures(region *featureRegion, origin world.ChunkPos, step int, possible map[string]struct{}) {
	if step >= len(f.featureRanks) {
		return
	}
	originX, originZ := origin[0]<<4, origin[1]<<4
	ranks := f.featureRanks[step][0]
	features := make([]string, 0)
	selected := make(map[string]struct{})
	for name := range possible {
		biome := f.biomes[name]
		if step >= len(biome.stages) {
			continue
		}
		for _, feature := range biome.stages[step] {
			if _, exists := selected[feature]; !exists {
				selected[feature] = struct{}{}
				features = append(features, feature)
			}
		}
	}
	sort.Slice(features, func(i, j int) bool { return ranks[features[i]] < ranks[features[j]] })
	for _, name := range features {
		random := featureRandom(f.seed, originX, originZ, ranks[name], step)
		f.placeFeature(region, originX, originZ, name, random)
	}
}

func featureRandom(seed int64, chunkX, chunkZ int32, index, stage int) vanilla.Random {
	r := vanilla.NewWorldgenRandom(seed)
	decorationSeed := r.SetDecorationSeed(seed, chunkX, chunkZ)
	r.SetFeatureSeed(decorationSeed, int32(index), int32(stage))
	return r
}

func (f *ModernFeatures) placeFeature(region *featureRegion, originX, originZ int32, name string, random vanilla.Random) bool {
	placed, ok := f.placed[name]
	if !ok {
		panic("overworld: missing placed feature " + name)
	}
	return f.placeWithModifiers(region, placed.feature, placed.modifiers, featurePos{x: originX, z: originZ}, &random, name)
}

type featurePos struct{ x, y, z int32 }

func featureInsideTarget(pos world.ChunkPos, p featurePos) bool {
	return p.x>>4 == int32(pos[0]) && p.z>>4 == int32(pos[1])
}

// applyStructurePlacement adapts Java descriptors, applies allowed blocks, and publishes target metadata.
func (f *ModernFeatures) applyStructurePlacement(region *featureRegion, placement structure.Placement) {
	// The writes of a piece its origin chunk places beyond itself reach the
	// chunks around through the origin's record, as feature writes do.
	if placement.BeyondChunk && region.structureRecording != nil && region.recording == nil {
		region.recording, region.recordBeyondOrigin = region.structureRecording, true
		defer func() { region.recording, region.recordBeyondOrigin = nil, false }()
	}
	sourceBlockCount := len(placement.Blocks)
	// List pool elements share a descriptor slice, but each source template
	// completes its own fluid pass before the next one replaces any blocks.
	for first := 0; first < sourceBlockCount; {
		end := first + 1
		for end < sourceBlockCount && !placement.Blocks[end].TemplateStart {
			end++
		}
		payloadBlocks, written := applyTemplateFluidsForStructureWrites(
			region, placement.Blocks[first:end], placement.StructurePieceWrites, templatePlacementFlags(placement),
		)
		for _, entry := range payloadBlocks {
			region.recordTemplateActor(entry)
		}
		if end == sourceBlockCount {
			for _, tick := range placement.ScheduledTicks {
				region.reserveTick(tick)
			}
		}
		if placement.TemplateUpdateFlags != 0 && !placement.TemplateKnownShape {
			world.UpdateTemplateShapes(region, written, placement.TemplateUpdateFlags)
		}
		first = end
	}
	if sourceBlockCount == 0 {
		for _, tick := range placement.ScheduledTicks {
			region.reserveTick(tick)
		}
	}
	if len(placement.Entities) != 0 {
		var err error
		placement, err = placement.AdaptItemFrameEntities()
		if err != nil {
			panic(err)
		}
	}
	frameBlocks := placement.Blocks[sourceBlockCount:]
	applyTemplateProjectionBlocks(region, frameBlocks, 18)
	applyTemplatePostShapeBlocks(region, placement.PostShapeBlocks, templatePlacementFlags(placement))
	placement.Entities = append(placement.Entities, placement.PostShapeEntities...)
	for _, pos := range placement.PostProcessing {
		if region.inTarget(featurePos{int32(pos[0]), int32(pos[1]), int32(pos[2])}) {
			region.result.MarkForPostProcessing(pos, region.c.Range())
		}
	}
	entities := make([]structure.Entity, 0, len(placement.Entities))
	for _, record := range placement.Entities {
		x, z := int32(math.Floor(record.Pos[0])), int32(math.Floor(record.Pos[2]))
		if region.inTarget(featurePos{x: x, z: z}) {
			entities = append(entities, record)
		}
	}
	if len(entities) != 0 {
		handles, err := (structure.Placement{Entities: entities}).NewEntityHandles(entity.NewFromStructureNBT)
		if err != nil {
			panic(err)
		}
		region.result.Entities = append(region.result.Entities, handles...)
	}
}

func templatePlacementFlags(placement structure.Placement) int {
	if placement.TemplateUpdateFlags != 0 {
		return placement.TemplateUpdateFlags
	}
	return 3
}
