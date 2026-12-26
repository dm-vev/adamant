package world

import (
	"errors"
	"testing"

	"github.com/df-mc/goleveldb/leveldb"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world/chunk"
	"github.com/google/uuid"
)

func TestFillChunkRIDMarksModifiedWhenOnlyMissingBlockStatesCleared(t *testing.T) {
	w := Config{Provider: NopProvider{}, Generator: NopGenerator{}, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	airRID := w.conf.Blocks.BlockRuntimeID(w.conf.Blocks.Air())
	pos := ChunkPos{0, 0}
	target := cube.Pos{2, 64, 3}

	<-w.Exec(func(tx *Tx) {
		col := tx.chunk(pos)
		col.markReady()
		col.modified.Store(false)
		col.missingBlockStates = map[cube.Pos]pendingMissingBlockState{
			target: {properties: []string{"facing"}},
		}

		changed := tx.FillRID(target, target, airRID)
		if changed != 0 {
			t.Fatalf("FillRID changed = %d, want 0", changed)
		}
		if _, stillPending := col.missingBlockStates[target]; stillPending {
			t.Fatalf("expected missingBlockStates entry at %v to be cleared", target)
		}
		if !col.modified.Load() {
			t.Fatalf("expected column to be marked modified after clearing missingBlockStates")
		}
	})
}

type actorOverlayTestProvider struct {
	NopProvider
	base *chunk.Column
	err  error
}

func (p *actorOverlayTestProvider) LoadColumn(ChunkPos, Dimension) (*chunk.Column, error) {
	if p.err != nil {
		return nil, p.err
	}
	if p.base == nil {
		return nil, leveldb.ErrNotFound
	}
	return p.base, nil
}

func TestReadColumnRecoversActorOnlyCommittingEntry(t *testing.T) {
	pos := ChunkPos{9, 10}

	t.Run("overlays_actors_onto_provider_base", func(t *testing.T) {
		prov := &actorOverlayTestProvider{}
		w := Config{Provider: prov, Generator: NopGenerator{}, Synchronous: true, RandomTickSpeed: -1}.New()
		t.Cleanup(func() { _ = w.Close() })
		w.saver = newChunkSaver(w)
		t.Cleanup(func() { _ = w.saver.close() })

		baseChunk := chunk.New(w.conf.Blocks, w.Range())
		prov.base = &chunk.Column{
			Chunk:          baseChunk,
			InhabitedTime:  10,
			PostProcessing: [][]uint16{{7}},
		}

		actorOnly := &chunk.Column{
			Entities:       []chunk.Entity{{Data: map[string]any{"identifier": "minecraft:pig"}}},
			BlockEntities:  []chunk.BlockEntity{{Pos: cube.Pos{1, 64, 1}, Data: map[string]any{"id": "Chest"}}},
			ScheduledTicks: []chunk.SavedScheduledTick{{ScheduledTick: chunk.ScheduledTick{Pos: cube.Pos{2, 64, 2}}, Delay: 5}},
			InhabitedTime:  99,
			Components:     map[string]any{"test:comp": "ok"},
		}
		fc := &failingCommit{loadErr: errors.New("commit: committed or discarded already")}

		w.saver.mu.Lock()
		w.saver.inCommit[pos] = fc
		w.saver.committing[fc] = []pendingColumn{
			{pos: pos, col: actorOnly, saved: 2},
		}
		w.saver.mu.Unlock()

		got, staged, err := w.readColumn(pos)
		if err != nil {
			t.Fatalf("readColumn error: %v", err)
		}
		if !staged || got == nil {
			t.Fatalf("readColumn = (col=%v, staged=%v), want non-nil staged column", got, staged)
		}
		if got.Chunk != baseChunk {
			t.Fatalf("expected base Chunk to be preserved")
		}
		if got.InhabitedTime != 99 {
			t.Fatalf("InhabitedTime = %d, want 99", got.InhabitedTime)
		}
		if len(got.Entities) != 1 || len(got.BlockEntities) != 1 || len(got.ScheduledTicks) != 1 {
			t.Fatalf("actors not overlaid: entities=%d be=%d ticks=%d", len(got.Entities), len(got.BlockEntities), len(got.ScheduledTicks))
		}
		if got.Components["test:comp"] != "ok" {
			t.Fatalf("Components = %v, want test:comp=ok", got.Components)
		}
	})

	t.Run("returns_non_notfound_base_load_error", func(t *testing.T) {
		baseErr := errors.New("disk read failed")
		prov := &actorOverlayTestProvider{err: baseErr}
		w := Config{Provider: prov, Generator: NopGenerator{}, Synchronous: true, RandomTickSpeed: -1}.New()
		t.Cleanup(func() { _ = w.Close() })
		w.saver = newChunkSaver(w)
		t.Cleanup(func() { _ = w.saver.close() })

		fc := &failingCommit{loadErr: errors.New("commit: committed or discarded already")}
		w.saver.mu.Lock()
		w.saver.inCommit[pos] = fc
		w.saver.committing[fc] = []pendingColumn{
			{pos: pos, col: &chunk.Column{InhabitedTime: 5}, saved: 1},
		}
		w.saver.mu.Unlock()

		got, staged, err := w.readColumn(pos)
		if !errors.Is(err, baseErr) {
			t.Fatalf("err = %v, want %v", err, baseErr)
		}
		if got != nil || staged {
			t.Fatalf("got = (%v, %v), want (nil, false)", got, staged)
		}
	})
}

type round4PowerSourceBlock struct{}

func (round4PowerSourceBlock) EncodeBlock() (string, map[string]any) {
	return "adamant:round4_power_source", map[string]any{}
}
func (round4PowerSourceBlock) Hash() (uint64, uint64)                           { return 0x40405050, 1 }
func (round4PowerSourceBlock) Model() BlockModel                                { return solidTestModel{} }
func (round4PowerSourceBlock) RedstonePower(cube.Pos, *Tx, cube.Face) int       { return 15 }
func (round4PowerSourceBlock) RedstoneStrongPower(cube.Pos, *Tx, cube.Face) int { return 15 }
func (round4PowerSourceBlock) RedstoneWeaklyPowersBlocks() bool                 { return true }
func (round4PowerSourceBlock) RedstoneConductor(cube.Pos, *Tx) bool             { return true }

func TestRedstoneQueriesRespectRegionIsolation(t *testing.T) {
	blocks := testBlockRegistry(round4PowerSourceBlock{})
	blocks.Finalize()
	srcRID := blocks.BlockRuntimeID(round4PowerSourceBlock{})

	w := Config{Provider: NopProvider{}, Generator: NopGenerator{}, Blocks: blocks, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	ownedPos := ChunkPos{0, 0}
	unownedPos := ChunkPos{1, 0}
	ownedBlockPos := cube.Pos{15, 64, 0}
	unownedBlockPos := cube.Pos{16, 64, 0}

	var ownedCol *Column
	<-w.Exec(func(tx *Tx) {
		ownedCol = tx.chunk(ownedPos)
		ownedCol.Chunk.SetBlock(15, 64, 0, 0, srcRID)
		ownedCol.markReady()
		ownedCol.settled = true

		unownedCol := tx.chunk(unownedPos)
		unownedCol.Chunk.SetBlock(0, 64, 0, 0, srcRID)
		unownedCol.markReady()
		unownedCol.settled = true
	})

	r := &region{columns: map[ChunkPos]*Column{ownedPos: ownedCol}}
	rtx := &Tx{w: w, region: r}
	r.tx = rtx
	e := newRedstoneEngine(0)

	// From ownedPos looking East into unownedPos: must NOT see power source in unowned chunk.
	if p := e.directPowerFrom(ownedBlockPos, rtx, cube.FaceEast); p != 0 {
		t.Fatalf("directPowerFrom unowned chunk = %d, want 0", p)
	}
	if p := e.strongPowerFrom(ownedBlockPos, rtx, cube.FaceEast); p != 0 {
		t.Fatalf("strongPowerFrom unowned chunk = %d, want 0", p)
	}
	if p := e.conductedStrongPowerFrom(ownedBlockPos, rtx, cube.FaceEast); p != 0 {
		t.Fatalf("conductedStrongPowerFrom unowned chunk = %d, want 0", p)
	}
	if p := e.weakBlockPowerFrom(ownedBlockPos, rtx, cube.FaceEast); p != 0 {
		t.Fatalf("weakBlockPowerFrom unowned chunk = %d, want 0", p)
	}
	if p := e.conductedWeakPowerFrom(ownedBlockPos, rtx, cube.FaceEast); p != 0 {
		t.Fatalf("conductedWeakPowerFrom unowned chunk = %d, want 0", p)
	}
	if p := e.conductivePowerTo(unownedBlockPos, rtx); p != 0 {
		t.Fatalf("conductivePowerTo unowned chunk = %d, want 0", p)
	}
	if !e.acceptsDirectSourcePower(unownedBlockPos, rtx) {
		t.Fatalf("acceptsDirectSourcePower unowned chunk = false, want true (treated as unloaded)")
	}
	if !e.acceptsWeakConductedPower(unownedBlockPos, rtx) {
		t.Fatalf("acceptsWeakConductedPower unowned chunk = false, want true (treated as unloaded)")
	}
	if p := e.sourcePower(unownedBlockPos, rtx); p != 0 {
		t.Fatalf("sourcePower unowned chunk = %d, want 0", p)
	}
	if p := e.powerFrom(ownedBlockPos, rtx, cube.FaceEast); p != 0 {
		t.Fatalf("powerFrom unowned chunk = %d, want 0", p)
	}
	// Sanity: owned block is still visible through tx.blockLoaded.
	if p := e.sourcePower(ownedBlockPos, rtx); p != 15 {
		t.Fatalf("sourcePower owned chunk = %d, want 15", p)
	}
}

type testOmenPlayer struct {
	*testEntity
	pos   cube.Pos
	level int
}

func (p testOmenPlayer) RaidOmenPosition() cube.Pos { return p.pos }
func (p testOmenPlayer) RaidOmenLevel() int         { return p.level }

func TestRaidBonusWaveDoesNotInstantWin(t *testing.T) {
	reg := EntityRegistryConfig{
		RaidSpawner: func(opts EntitySpawnOpts, _ string, _ int64, _ int, _ bool) *EntityHandle {
			return opts.New(testEntityType{}, testEntityConfig{})
		},
	}.New([]EntityType{testEntityType{}})

	blocks := testBlockRegistry(testSolidBlock{})
	blocks.Finalize()
	solidRID := blocks.BlockRuntimeID(testSolidBlock{})

	w := Config{
		Provider:        NopProvider{},
		Generator:       NopGenerator{},
		Blocks:          blocks,
		Entities:        reg,
		Synchronous:     true,
		RandomTickSpeed: -1,
	}.New()
	t.Cleanup(func() { _ = w.Close() })

	center := cube.Pos{8, 64, 8}
	<-w.Exec(func(tx *Tx) {
		for cx := int32(-4); cx <= 4; cx++ {
			for cz := int32(-4); cz <= 4; cz++ {
				col := tx.chunk(ChunkPos{cx, cz})
				for x := uint8(0); x < 16; x++ {
					for z := uint8(0); z < 16; z++ {
						col.Chunk.SetBlock(x, 63, z, 0, solidRID)
					}
				}
				col.markReady()
			}
		}
		owner := uuid.New()
		w.pois = map[ChunkPos]map[cube.Pos]POI{
			chunkPosFromBlockPos(center): {
				center: {Kind: Home, Type: "minecraft:bed", Owners: []uuid.UUID{owner}, Owner: owner, HasOwner: true, Capacity: 1},
			},
		}
		r := &Raid{
			id:            1,
			center:        center,
			status:        RaidOngoing,
			active:        true,
			started:       true,
			omenLevel:     1,
			groupCount:    3,
			groupsSpawned: 3,
			postRaidTicks: 40,
			cooldown:      0,
			members:       make(map[uuid.UUID]struct{}),
			heroes:        make(map[uuid.UUID]struct{}),
		}
		w.raids[1] = r
		w.nextRaidID = 1

		if !tx.Raids().TryApplyRaidOmen(testOmenPlayer{pos: center, level: 1}) {
			t.Fatalf("expected TryApplyRaidOmen to extend ongoing raid")
		}
		if r.omenLevel != 2 {
			t.Fatalf("omenLevel = %d, want 2", r.omenLevel)
		}
		if r.postRaidTicks != 0 {
			t.Fatalf("postRaidTicks after TryApplyRaidOmen = %d, want 0", r.postRaidTicks)
		}

		// Simulate stale postRaidTicks still at 40 right before bonus wave spawns.
		r.postRaidTicks = 40
		tx.tickRaids()

		if r.status != RaidOngoing {
			t.Fatalf("raid status = %d after bonus wave spawn, want RaidOngoing (%d)", r.status, RaidOngoing)
		}
		if r.groupsSpawned != 4 {
			t.Fatalf("groupsSpawned = %d, want 4", r.groupsSpawned)
		}
		if len(r.members) == 0 {
			t.Fatalf("expected bonus wave raiders registered")
		}
		if r.postRaidTicks != 0 {
			t.Fatalf("postRaidTicks after spawnRaidWave = %d, want 0", r.postRaidTicks)
		}
	})
}

func TestTxLightAndBlockLightRespectRegionIsolation(t *testing.T) {
	w := Config{Provider: NopProvider{}, Generator: NopGenerator{}, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	ownedPos := ChunkPos{0, 0}
	unownedPos := ChunkPos{1, 0}
	ownedBlockPos := cube.Pos{2, 64, 2}
	unownedBlockPos := cube.Pos{18, 64, 2}

	var ownedCol *Column
	<-w.Exec(func(tx *Tx) {
		ownedCol = tx.chunk(ownedPos)
		ownedCol.SubChunk(64).SetBlockLight(2, 0, 2, 11)
		ownedCol.markReady()
		ownedCol.settled = true
		ownedCol.lightReady.Store(true)

		unownedCol := tx.chunk(unownedPos)
		unownedCol.SubChunk(64).SetBlockLight(2, 0, 2, 13)
		unownedCol.SubChunk(64).SetSkyLight(2, 0, 2, 15)
		unownedCol.markReady()
		unownedCol.settled = true
		unownedCol.lightReady.Store(true)
	})

	r := &region{columns: map[ChunkPos]*Column{ownedPos: ownedCol}}
	rtx := &Tx{w: w, region: r}
	r.tx = rtx

	if got := rtx.blockLight(unownedBlockPos); got != 0 {
		t.Fatalf("blockLight unowned chunk = %d, want 0", got)
	}
	if got := rtx.light(unownedBlockPos); got != 0 {
		t.Fatalf("light unowned chunk = %d, want 0", got)
	}
	if got := rtx.blockLight(ownedBlockPos); got != 11 {
		t.Fatalf("blockLight owned chunk = %d, want 11", got)
	}
	if got := rtx.light(ownedBlockPos); got < 11 {
		t.Fatalf("light owned chunk = %d, want >= 11", got)
	}
}
