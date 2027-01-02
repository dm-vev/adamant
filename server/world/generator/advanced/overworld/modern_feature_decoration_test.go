package overworld

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
	"github.com/dm-vev/adamant/server/world/generator/advanced/internal/structure"
)

type oneRegionSource struct{ rootSystemSourceTerrain }

func (oneRegionSource) PlaceStructureStep(pos world.ChunkPos, step int, env structure.ProcessorEnvironment, emit func(structure.Placement)) {
	if step != 0 || env.TransientStructureState {
		return
	}
	localX := pos[0] & 15
	x, z := pos[0]*16+localX, pos[1]*16+8
	emit(structure.Placement{
		Blocks: []structure.Block{{
			Pos:   [3]int32{x, 8, z},
			State: world.BlockState{Name: "minecraft:chest"},
			NBT: map[string]any{
				"id": "minecraft:chest", "LootTable": "minecraft:chests/ruined_portal",
				"LootTableSeed": env.LevelRandom.NextLong(),
			},
		}},
		PostProcessing: []cube.Pos{{int(x), 8, int(z)}},
	})
}

// All nine origins write stone and schedule a tick. Only the target gets a chest.
func oneRegionFeatures() *ModernFeatures {
	air := world.DefaultBlockRegistry.AirRuntimeID()
	source := oneRegionSource{rootSystemSourceTerrain{air: world.NativeState{Block: air, Liquid: air}}}
	f := &ModernFeatures{
		seed: 42, source: source,
		biomes: map[string]modernBiomeFeatures{"plains": {stages: [][]string{{"stone"}}}},
		placed: map[string]modernFeaturePlacement{"stone": {feature: "stone"}},
		configured: map[string]modernFeatureConfig{
			"stone": {typeName: "simple_block", config: map[string]any{
				"to_place": map[string]any{"id": "minecraft:stone"}, "schedule_tick": true,
			}},
		},
	}
	f.buildFeatureRanks()
	return f
}

// The overlay cache retains returned buffers across GC. These tests run
// serially so that no other decoration borrows a buffer between checks.
func cachedOverlayBuffers() int {
	freeOverlayStates.Lock()
	defer freeOverlayStates.Unlock()
	return len(freeOverlayStates.slices)
}

type panickingStructureSource struct{ oneRegionSource }

func (s panickingStructureSource) PlaceStructureStep(pos world.ChunkPos, step int, env structure.ProcessorEnvironment, emit func(structure.Placement)) {
	s.oneRegionSource.PlaceStructureStep(pos, step, env, emit)
	panic("placeStructures")
}

func TestDecorateReleasesRegionOnPanic(t *testing.T) {
	for _, phase := range []string{"placeStructures", "apply", "wait"} {
		t.Run(phase, func(t *testing.T) {
			f := oneRegionFeatures()
			if phase == "placeStructures" {
				f.source = panickingStructureSource{f.source.(oneRegionSource)}
			}
			// Prime the cache so only the target borrows overlay storage. At
			// (0,0) the target runs first, writing a chest before every panic.
			pos := world.ChunkPos{}
			origins := coloredDecorationOrigins(pos)
			for i, origin := range origins {
				entry, _ := f.origins.acquire(origin)
				record := &originRecord{steps: make([]originStep, 1)}
				if i == 0 && phase == "apply" {
					record.steps[0].entities = []recordedEntity{{spawn: func() *world.EntityHandle { panic("apply") }}}
				}
				if i == 1 && phase == "wait" {
					// Simulate a failed sibling after the first record completed.
					entry.failure = "wait"
				}
				f.origins.fill(entry, func() *originRecord { return record })
				f.origins.abandon(entry)
			}
			c := chunk.New(world.DefaultBlockRegistry, cube.Range{0, 15})
			before := cachedOverlayBuffers()
			func() {
				defer func() {
					if got := recover(); got != phase {
						t.Fatalf("panic = %v, want %q", got, phase)
					}
				}()
				f.Decorate(pos, c, world.GenerationContext{})
			}()
			if c.Block(0, 8, 8, 0) == world.DefaultBlockRegistry.AirRuntimeID() {
				t.Fatal("expected a target write before the panic")
			}
			if after := cachedOverlayBuffers(); after != max(1, before) {
				t.Errorf("overlay buffers before panic = %d, after = %d", before, after)
			}
			for i, origin := range origins {
				wantUses := 0
				if phase == "wait" && i == 0 {
					wantUses = 1
				}
				entry := f.origins.entries[origin]
				if entry.active != 0 || entry.uses != wantUses {
					t.Errorf("origin %v: active=%d uses=%d, want 0 and %d", origin, entry.active, entry.uses, wantUses)
				}
			}
		})
	}
}

func TestDecorateInOneRegionReuse(t *testing.T) {
	f := oneRegionFeatures()
	positions := [...]world.ChunkPos{{-1, 0}, {0, 0}}
	// Keep every result alive through more calls than the overlay cache can
	// hold. A leaking region would exhaust even a completely full cache.
	var results [maxFreeOverlayStates + 2]world.GenerationResult
	var chunks [len(results)]*chunk.Chunk
	for i := range results {
		chunks[i] = chunk.New(world.DefaultBlockRegistry, cube.Range{0, 15})
		results[i] = f.DecorateInOneRegion(positions[i%len(positions)], chunks[i], world.GenerationContext{})
	}
	if cachedOverlayBuffers() == 0 {
		t.Fatal("DecorateInOneRegion did not release its overlay storage")
	}
	stone := countLayerNativeState(t, "stone")
	for i, result := range results {
		pos := positions[i%len(positions)]
		x := int(pos[0]) * 16
		if got := world.NativeStateAt(chunks[i], 0, 0, 0); got != stone {
			t.Fatalf("call %d: stone state = %v, want %v", i, got, stone)
		}
		tick := chunk.ScheduledTick{Pos: cube.Pos{x, 0, 0}, Kind: chunk.BlockTick, Type: "minecraft:stone"}
		if len(result.ScheduledTicks) != 1 || result.ScheduledTicks[0] != tick || !result.HasScheduledTick(tick.Pos, tick.Kind, tick.Type) {
			t.Fatalf("call %d: scheduled ticks = %v, want %v", i, result.ScheduledTicks, tick)
		}
		localX := int(pos[0] & 15)
		chest := cube.Pos{x + localX, 8, 8}
		random := regionRandomFactory(f.seed, false).At(int32(x), 0, 0)
		if len(result.BlockEntities) != 1 || result.BlockEntities[0].Pos != chest || result.BlockEntities[0].Data["LootTableSeed"] != random.NextLong() {
			t.Fatalf("call %d: unexpected chest at %v: %v", i, chest, result.BlockEntities)
		}
		markers := result.PostProcessing
		if len(markers) != 1 || len(markers[0]) != 1 || markers[0][0] != uint16(localX|8<<4|8<<8) {
			t.Fatalf("call %d: unexpected markers for %v: %v", i, chest, markers)
		}
	}
}

func BenchmarkDecorateInOneRegion(b *testing.B) {
	f := oneRegionFeatures()
	decorate := func() {
		c := chunk.New(world.DefaultBlockRegistry, cube.Range{0, 15})
		result := f.DecorateInOneRegion(world.ChunkPos{}, c, world.GenerationContext{})
		if len(result.ScheduledTicks) != 1 || len(result.BlockEntities) != 1 {
			b.Fatal("missing decoration outputs")
		}
	}
	decorate() // Resolve block states and warm the pools before timing.
	b.ReportAllocs()
	for b.Loop() {
		decorate()
	}
}
