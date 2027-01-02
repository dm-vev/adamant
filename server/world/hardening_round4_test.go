package world

import (
	"log/slog"
	"math"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dm-vev/adamant/internal/faultcheck"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/event"
	"github.com/dm-vev/adamant/server/player/chat"
	"github.com/dm-vev/adamant/server/world/chunk"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

func TestConcurrentRegionRNGNoRace(t *testing.T) {
	t.Parallel()
	w := Config{Provider: NopProvider{}, RandomTickSpeed: -1, Log: slog.New(slog.DiscardHandler)}.New()
	defer func() { _ = w.Close() }()

	r1 := &region{index: 0, columns: map[ChunkPos]*Column{}}
	r2 := &region{index: 1, columns: map[ChunkPos]*Column{}}
	tx1 := &Tx{w: w, region: r1}
	tx2 := &Tx{w: w, region: r2}

	var wg sync.WaitGroup
	for _, tx := range []*Tx{tx1, tx2} {
		wg.Add(1)
		go func(tx *Tx) {
			defer wg.Done()
			for range 500 {
				_ = tx.RandomUint32()
				_ = tx.RandomFloat32()
				_ = tx.RandomGaussianFloat32()
			}
		}(tx)
	}
	wg.Wait()
}

func TestPOIClaimReleaseCopyOnWriteNoRace(t *testing.T) {
	t.Parallel()
	w := Config{Provider: NopProvider{}, RandomTickSpeed: -1, Log: slog.New(slog.DiscardHandler)}.New()
	defer func() { _ = w.Close() }()

	pos := cube.Pos{4, 64, 4}
	<-w.Exec(func(tx *Tx) {
		w.setPOI(pos, POI{Kind: Meeting, Type: "minecraft:bell", Capacity: 32})
	})

	r1 := &region{index: 0, columns: map[ChunkPos]*Column{}}
	r2 := &region{index: 1, columns: map[ChunkPos]*Column{}}
	tx1 := &Tx{w: w, region: r1}
	tx2 := &Tx{w: w, region: r2}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for range 200 {
			id := uuid.New()
			tx1.POIs().Claim(pos, id)
			tx1.POIs().Release(pos, id)
		}
	}()
	go func() {
		defer wg.Done()
		for range 200 {
			if poi, ok := tx2.POIs().At(pos); ok {
				for _, owner := range poi.Owners {
					_ = owner
				}
			}
		}
	}()
	wg.Wait()
}

type round4TestEntity struct {
	h   *EntityHandle
	pos mgl64.Vec3
}

func (e *round4TestEntity) H() *EntityHandle        { return e.h }
func (e *round4TestEntity) Position() mgl64.Vec3    { return e.pos }
func (e *round4TestEntity) Rotation() cube.Rotation { return cube.Rotation{} }
func (e *round4TestEntity) Close() error            { return nil }

type round4EntityType struct{ id string }

func (t round4EntityType) EncodeEntity() string                  { return t.id }
func (t round4EntityType) BBox(Entity) cube.BBox                 { return cube.Box(-0.3, 0, -0.3, 0.3, 1.8, 0.3) }
func (t round4EntityType) DecodeNBT(map[string]any, *EntityData) {}
func (t round4EntityType) EncodeNBT(*EntityData) map[string]any  { return nil }
func (t round4EntityType) Open(tx *Tx, h *EntityHandle, data *EntityData) Entity {
	return &round4TestEntity{h: h, pos: data.Pos}
}

func TestRaidConcurrentAccessNoRace(t *testing.T) {
	t.Parallel()
	w := Config{Provider: NopProvider{}, RandomTickSpeed: -1, Log: slog.New(slog.DiscardHandler)}.New()
	defer func() { _ = w.Close() }()

	raid := &Raid{
		id:      1,
		center:  cube.Pos{0, 64, 0},
		status:  RaidOngoing,
		active:  true,
		members: make(map[uuid.UUID]struct{}),
		heroes:  make(map[uuid.UUID]struct{}),
	}
	w.raids[1] = raid

	typ := round4EntityType{id: "minecraft:pillager"}
	var entities []Entity
	<-w.Exec(func(tx *Tx) {
		for range 16 {
			h := EntitySpawnOpts{Position: mgl64.Vec3{1, 64, 1}}.New(typ, testEntityConfig{})
			entities = append(entities, tx.AddEntity(h))
		}
	})

	r1 := &region{index: 0, columns: map[ChunkPos]*Column{}}
	r2 := &region{index: 1, columns: map[ChunkPos]*Column{}}
	tx1 := &Tx{w: w, region: r1}
	tx2 := &Tx{w: w, region: r2}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for range 100 {
			for _, e := range entities {
				tx1.Raids().RegisterRaider(1, e)
				tx1.Raids().RaiderDied(e)
			}
		}
	}()
	go func() {
		defer wg.Done()
		for range 100 {
			_ = raid.Active()
			_ = raid.Stopped()
			_ = raid.Victory()
			_ = raid.Loss()
			_ = raid.Center()
			_ = raid.Status()
			for _, e := range entities {
				_ = raid.Contains(e)
			}
			_ = tx2.Raids().At(cube.Pos{0, 64, 0})
		}
	}()
	wg.Wait()
}

type recursiveDespawnHandler struct {
	NopHandler
	calls atomic.Int32
}

func (h *recursiveDespawnHandler) HandleEntityDespawn(tx *Tx, e Entity) {
	if h.calls.Add(1) <= 3 {
		tx.RemoveEntity(e)
	}
}

func TestRemoveEntityPreventsRecursiveStackOverflow(t *testing.T) {
	t.Parallel()
	w := Config{Provider: NopProvider{}, Synchronous: true, RandomTickSpeed: -1, Log: slog.New(slog.DiscardHandler)}.New()
	defer func() { _ = w.Close() }()

	h := &recursiveDespawnHandler{}
	w.Handle(h)

	typ := round4EntityType{id: "minecraft:pig"}
	<-w.Exec(func(tx *Tx) {
		ent := tx.AddEntity(EntitySpawnOpts{Position: mgl64.Vec3{0, 64, 0}}.New(typ, testEntityConfig{}))
		if tx.RemoveEntity(ent) == nil {
			t.Fatal("first RemoveEntity returned nil")
		}
		if got := h.calls.Load(); got != 1 {
			t.Fatalf("HandleEntityDespawn called %d times, want 1", got)
		}
		if _, ok := tx.EntityChunk(nil); ok {
			t.Fatal("EntityChunk(nil) returned true")
		}
	})
}

func TestPendingRegionOwnershipIsolation(t *testing.T) {
	t.Parallel()
	w := Config{Provider: NopProvider{}, Synchronous: true, RandomTickSpeed: -1, Log: slog.New(slog.DiscardHandler)}.New()
	defer func() { _ = w.Close() }()

	r1 := &region{index: 0, columns: map[ChunkPos]*Column{}}
	r2 := &region{index: 1, columns: map[ChunkPos]*Column{}}
	w.regions.cells = map[regionCellPos]*region{
		regionCellOf(ChunkPos{0, 0}):  r1,
		regionCellOf(ChunkPos{20, 0}): r2,
	}
	tx1 := &Tx{w: w, region: r1}
	typ := round4EntityType{id: "minecraft:arrow"}
	handle := EntitySpawnOpts{Position: mgl64.Vec3{20 * 16, 64, 0}}.New(typ, testEntityConfig{})
	_ = tx1.AddEntity(handle)

	if !r1.ownsEntity(w, handle) {
		t.Fatal("spawning region r1 should own pending entity")
	}
	if r2.ownsEntity(w, handle) {
		t.Fatal("foreign region r2 must not own pending entity spawned by r1")
	}
	<-w.Exec(func(tx *Tx) {
		w.placeEntity(tx, handle, handle.state)
	})
	if handle.state.pendingRegion != nil {
		t.Fatal("pendingRegion not cleared after placeEntity")
	}
}

type panickingSleeper struct {
	round4TestEntity
}

func (s *panickingSleeper) Name() string                      { return "sleeper" }
func (s *panickingSleeper) UUID() uuid.UUID                   { return s.h.UUID() }
func (s *panickingSleeper) Messaget(chat.Translation, ...any) {}
func (s *panickingSleeper) SendSleepingIndicator(int, int)    {}
func (s *panickingSleeper) Sleep(cube.Pos)                    {}
func (s *panickingSleeper) Wake()                             {}
func (s *panickingSleeper) Sleeping() (cube.Pos, bool) {
	panic(faultcheck.Expected{Why: "test: sleeper panic"})
}

type panickingSleeperType struct{}

func (panickingSleeperType) EncodeEntity() string                  { return "minecraft:player" }
func (panickingSleeperType) BBox(Entity) cube.BBox                 { return cube.Box(-0.3, 0, -0.3, 0.3, 1.8, 0.3) }
func (panickingSleeperType) DecodeNBT(map[string]any, *EntityData) {}
func (panickingSleeperType) EncodeNBT(*EntityData) map[string]any  { return nil }
func (panickingSleeperType) Open(_ *Tx, h *EntityHandle, data *EntityData) Entity {
	return &panickingSleeper{round4TestEntity: round4TestEntity{h: h, pos: data.Pos}}
}

func TestWorldTickEventAndSleeperPanicRecovered(t *testing.T) {
	t.Parallel()
	var sink faultSink
	rec := newFaultRecorder()
	w := sink.configure(Config{Provider: NopProvider{}, Synchronous: true, RandomTickSpeed: -1}, rec).New()
	defer func() { _ = w.Close() }()

	var tickEventCalls atomic.Int32
	w.SetTime(18000)
	event.On(w.Events(), event.PriorityNormal, func(*WorldTickEvent) {
		tickEventCalls.Add(1)
		panic(faultcheck.Expected{Why: "test: world tick event panic"})
	})
	<-w.Exec(func(tx *Tx) {
		tx.AddEntity(EntitySpawnOpts{Position: mgl64.Vec3{0, 64, 0}}.New(panickingSleeperType{}, testEntityConfig{}))
	})
	for range 3 {
		w.SetTime(18000)
		w.SetRequiredSleepDuration(time.Second / 20)
		w.AdvanceTick()
	}
	if len(sink.fatals()) != 0 {
		t.Fatalf("unexpected fatal faults: %v", sink.fatals())
	}
	if tickEventCalls.Load() != 3 {
		t.Fatalf("WorldTickEvent fired %d times, want 3", tickEventCalls.Load())
	}
	if len(sink.all(FaultPlayer))+len(sink.all(FaultEntity)) == 0 {
		t.Fatal("expected entity/player fault for panicking sleeper")
	}
}

func TestInfiniteLoopAndHugeBoundsHardening(t *testing.T) {
	t.Parallel()
	w := Config{Provider: NopProvider{}, Synchronous: true, RandomTickSpeed: -1, Log: slog.New(slog.DiscardHandler)}.New()
	defer func() { _ = w.Close() }()

	typ := round4EntityType{id: "minecraft:pig"}
	<-w.Exec(func(tx *Tx) {
		tx.AddEntity(EntitySpawnOpts{Position: mgl64.Vec3{5, 64, 5}}.New(typ, testEntityConfig{}))
		tx.AddEntity(EntitySpawnOpts{Position: mgl64.Vec3{5, 64, 5}}.New(round4EntityType{id: "minecraft:player"}, testEntityConfig{}))

		// PlayersNear with NaN/Inf and MaxInt32 coordinates must return quickly.
		for range tx.PlayersNear(mgl64.Vec3{math.NaN(), 0, 0}, 10) {
			t.Fatal("unexpected player for NaN pos")
		}
		for range tx.PlayersNear(mgl64.Vec3{0, 0, 0}, math.Inf(1)) {
			t.Fatal("unexpected player for +Inf radius")
		}
		for range tx.PlayersNear(mgl64.Vec3{math.MaxInt32 * 64, 0, math.MaxInt32 * 64}, 100) {
		}

		// Huge entity queries must take the column-snapshot path and still find the pig.
		found := 0
		huge := cube.Box(-1e9, -100, -1e9, 1e9, 300, 1e9)
		for range tx.EntitiesWithin(huge) {
			found++
		}
		if found != 2 {
			t.Fatalf("EntitiesWithin(huge) found %d, want 2", found)
		}
		pigs := 0
		for range tx.EntitiesOfTypesWithin(huge, []string{"minecraft:pig"}) {
			pigs++
		}
		if pigs != 1 {
			t.Fatalf("EntitiesOfTypesWithin(huge) found %d, want 1", pigs)
		}

		// Huge LoadArea, FillRID, MayContainLiquid must not hang or OOM.
		<-tx.LoadArea(cube.Pos{-1 << 24, 0, -1 << 24}, cube.Pos{1 << 24, 0, 1 << 24})
		if n := tx.FillRID(cube.Pos{-1 << 24, 0, -1 << 24}, cube.Pos{1 << 24, 10, 1 << 24}, w.conf.Blocks.AirRuntimeID()); n != 0 {
			t.Fatalf("FillRID huge returned %d, want 0", n)
		}
		if !tx.MayContainLiquid(cube.Pos{-1 << 24, 0, -1 << 24}, cube.Pos{1 << 24, 10, 1 << 24}) {
			t.Fatal("MayContainLiquid huge should conservatively return true")
		}
		rv := &ReadView{w: w, locals: make(map[any]any)}
		if !rv.MayContainLiquid(cube.Pos{-1 << 24, 0, -1 << 24}, cube.Pos{1 << 24, 10, 1 << 24}) {
			t.Fatal("ReadView.MayContainLiquid huge should conservatively return true")
		}
		// Walk vibration ray with Inf must return false without hanging.
		if walkVibrationRay(mgl64.Vec3{math.Inf(1), 0, 0}, mgl64.Vec3{0, 0, 0}, func(cube.Pos) bool { return true }) {
			t.Fatal("walkVibrationRay with Inf should return false")
		}
	})
}

func TestCaptureStructureLimitAndBorderNonFiniteAndNilWeather(t *testing.T) {
	t.Parallel()
	w := Config{Provider: NopProvider{}, Synchronous: true, RandomTickSpeed: -1, Log: slog.New(slog.DiscardHandler)}.New()
	defer func() { _ = w.Close() }()

	<-w.Exec(func(tx *Tx) {
		tmpl := tx.CaptureStructure(cube.Pos{0, 64, 0}, [3]int{512, 512, 512}, false)
		if tmpl.Size() != ([3]int{}) {
			t.Fatalf("oversized CaptureStructure size = %v, want zero", tmpl.Size())
		}
	})

	before := w.Border()
	w.SetBorderSize(math.NaN(), 0)
	w.SetBorderSize(math.Inf(1), 0)
	w.AddBorderSize(math.NaN(), 10)
	w.SetBorderDamage(math.Inf(-1))
	w.SetBorderSafeZone(math.NaN())
	if got := w.Border(); got != before {
		t.Fatalf("border mutated by non-finite input: got %+v, want %+v", got, before)
	}

	var nilWorldTx Tx
	if nilWorldTx.thunderingAt(cube.Pos{0, 64, 0}) {
		t.Fatal("nil world thunderingAt returned true")
	}
}

type panickingReleaser struct{ NopGenerator }

func (panickingReleaser) ReleaseGenerationCaches() {
	panic(faultcheck.Expected{Why: "test: release cache panic"})
}

func TestRecoveredGoroutinesAndRedstoneDropDirty(t *testing.T) {
	t.Parallel()
	var sink faultSink
	rec := newFaultRecorder()
	conf := sink.configure(Config{
		Provider:        NopProvider{},
		Synchronous:     true,
		RandomTickSpeed: -1,
		Generator:       panickingReleaser{},
		StagingFull: func(*World, int) {
			panic(faultcheck.Expected{Why: "test: stagingFull panic"})
		},
	}, rec)
	w := conf.New()
	defer func() { _ = w.Close() }()
	w.releaser = panickingReleaser{}

	w.releaseIdleCaches()
	w.stagingFull(1234)
	if len(sink.all(FaultGeneration)) == 0 {
		t.Fatal("expected FaultGeneration from panicking releaseIdleCaches")
	}
	if len(sink.all(FaultSave)) == 0 {
		t.Fatal("expected FaultSave from panicking stagingFull")
	}

	w.redstone.pendingProducers = map[cube.Pos]redstoneProducer{{1, 2, 3}: {power: 15}}
	w.redstone.circuitOutputs = map[cube.Pos]Block{{1, 2, 3}: w.conf.Blocks.Air()}
	w.redstone.circuitPowerOutputs = map[cube.Pos]int{{1, 2, 3}: 15}
	w.redstone.evaluating = map[cube.Pos]struct{}{{1, 2, 3}: {}}
	w.redstone.readingCircuitOutputs = true
	w.redstone.dropDirty()
	if len(w.redstone.pendingProducers) != 0 || len(w.redstone.circuitOutputs) != 0 || len(w.redstone.circuitPowerOutputs) != 0 || len(w.redstone.evaluating) != 0 || w.redstone.readingCircuitOutputs {
		t.Fatal("dropDirty did not clear pending/active redstone queues")
	}
}

func TestScheduledTickBoundsAndLegacyBlockKind(t *testing.T) {
	t.Parallel()
	w := Config{Provider: NopProvider{}, Synchronous: true, RandomTickSpeed: -1, Log: slog.New(slog.DiscardHandler)}.New()
	defer func() { _ = w.Close() }()

	pos := ChunkPos{0, 0}
	outOfChunk := cube.Pos{64, 10, 0}
	outOfRange := cube.Pos{1, -500, 1}
	c := &chunk.Column{
		Chunk: chunk.New(w.conf.Blocks, w.Range()),
		ScheduledTicks: []chunk.SavedScheduledTick{
			{ScheduledTick: chunk.ScheduledTick{Pos: outOfChunk, Kind: chunk.FluidTick, Type: "minecraft:water"}, Delay: 1},
			{ScheduledTick: chunk.ScheduledTick{Pos: outOfRange, Kind: chunk.FluidTick, Type: "minecraft:water"}, Delay: 1},
		},
	}
	_ = w.columnFrom(c, pos, true)
	if len(w.scheduledFluidTicks.chunks) != 0 {
		t.Fatalf("out-of-bounds/wrong-chunk scheduled ticks were added: %d chunks", len(w.scheduledFluidTicks.chunks))
	}
}

func TestStructureAnimationSequentialCompletes(t *testing.T) {
	t.Parallel()
	w := Config{Provider: NopProvider{}, RandomTickSpeed: -1, Log: slog.New(slog.DiscardHandler)}.New()
	defer func() { _ = w.Close() }()

	tmpl := NewStructureTemplate([3]int{3, 1, 1})
	air := w.conf.Blocks.Air()
	tmpl.SetBlock(cube.Pos{0, 0, 0}, air, nil, nil)
	tmpl.SetBlock(cube.Pos{1, 0, 0}, air, nil, nil)
	tmpl.SetBlock(cube.Pos{2, 0, 0}, air, nil, nil)

	<-w.Exec(func(tx *Tx) {
		ok := tx.PlaceStructure(tmpl, cube.Pos{0, 64, 0}, StructurePlacement{
			Integrity:         1,
			Animation:         StructureAnimationByBlock,
			AnimationDuration: 15 * time.Millisecond,
		})
		if !ok {
			t.Fatal("PlaceStructure returned false")
		}
	})
	time.Sleep(50 * time.Millisecond)
}
