package world

import (
	"errors"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world/chunk"
	"github.com/google/uuid"
)

func TestRaidWave2SpawnsAfterWave1Cleared(t *testing.T) {
	var spawnedWaves []int
	reg := EntityRegistryConfig{
		RaidSpawner: func(opts EntitySpawnOpts, _ string, _ int64, wave int, _ bool) *EntityHandle {
			spawnedWaves = append(spawnedWaves, wave)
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
	// Pre-populate chunks around the village so spawn position search finds a loaded surface.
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
			id:         1,
			center:     center,
			status:     RaidOngoing,
			active:     true,
			omenLevel:  1,
			groupCount: 3,
			cooldown:   0,
			members:    make(map[uuid.UUID]struct{}),
			heroes:     make(map[uuid.UUID]struct{}),
		}
		w.raids[1] = r
		w.nextRaidID = 1

		// Tick once: wave 1 spawns with cooldown set to -1.
		tx.tickRaids()
		if r.groupsSpawned != 1 {
			t.Fatalf("after first tick: groupsSpawned=%d, want 1", r.groupsSpawned)
		}
		if r.cooldown != -1 {
			t.Fatalf("after wave 1 spawn: cooldown=%d, want -1", r.cooldown)
		}
		if len(r.members) == 0 {
			t.Fatalf("expected wave 1 raiders to be registered")
		}

		// While wave 1 raiders are still alive, cooldown stays -1.
		tx.tickRaids()
		if r.cooldown != -1 {
			t.Fatalf("while wave 1 alive: cooldown=%d, want -1", r.cooldown)
		}

		// Clear all wave 1 raiders.
		for id := range r.members {
			if e, ok := tx.EntityByUUID(id); ok {
				tx.Raids().RaiderDied(e)
				tx.RemoveEntity(e)
			}
		}
		if len(r.members) != 0 {
			t.Fatalf("expected all wave 1 raiders cleared, got %d", len(r.members))
		}

		// Next tick transitions cooldown from -1 to raidWaveCooldown and decrements once.
		tx.tickRaids()
		if r.cooldown != raidWaveCooldown-1 {
			t.Fatalf("first tick after clear: cooldown=%d, want %d", r.cooldown, raidWaveCooldown-1)
		}
		// Advance through remaining cooldown ticks; wave 2 must spawn instead of soft-locking.
		for i := 0; i < raidWaveCooldown; i++ {
			tx.tickRaids()
		}
		if r.groupsSpawned != 2 {
			t.Fatalf("after cooldown elapsed: groupsSpawned=%d (cooldown=%d, status=%d), want 2", r.groupsSpawned, r.cooldown, r.status)
		}
		if len(r.members) == 0 {
			t.Fatalf("expected wave 2 raiders to be registered")
		}
		if !containsInt(spawnedWaves, 2) {
			t.Fatalf("spawnedWaves=%v, want wave 2", spawnedWaves)
		}
	})
}

func containsInt(xs []int, v int) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}

type testSolidBlock struct{}

func (testSolidBlock) EncodeBlock() (string, map[string]any) {
	return "adamant:test_raid_ground", map[string]any{}
}
func (testSolidBlock) Hash() (uint64, uint64) { return 0x7e57a11d, 0 }
func (testSolidBlock) Model() BlockModel      { return solidTestModel{} }

func TestDropStaleBlockEntitiesOutOfBounds(t *testing.T) {
	w := Config{Provider: NopProvider{}, Generator: NopGenerator{}, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	pos := ChunkPos{2, 3}
	r := w.Range()
	raw := &chunk.Column{
		Chunk: chunk.New(w.conf.Blocks, r),
		BlockEntities: []chunk.BlockEntity{
			{Pos: cube.Pos{32, r.Min() - 1, 48}, Data: map[string]any{"id": "Chest"}},
			{Pos: cube.Pos{32, r.Max() + 1, 48}, Data: map[string]any{"id": "Chest"}},
			{Pos: cube.Pos{0, 64, 0}, Data: map[string]any{"id": "Chest"}},
		},
	}

	col := w.columnFrom(raw, pos, true)
	if !col.modified.Load() {
		t.Fatalf("expected column with out-of-bounds block entities to be marked modified")
	}
	if len(col.BlockEntities) != 0 {
		t.Fatalf("expected out-of-bounds block entities dropped, got %d", len(col.BlockEntities))
	}

	// Defensively verify decodeBlockEntities also skips out-of-range y without panicking.
	w.decodeBlockEntities(col, raw.BlockEntities)
}

func TestReadColumnRecoversFromCommittingBeforeCommitted(t *testing.T) {
	w := Config{Provider: NopProvider{}, Generator: NopGenerator{}, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	w.saver = newChunkSaver(w)
	t.Cleanup(func() { _ = w.saver.close() })

	pos := ChunkPos{5, 6}
	ch := chunk.New(w.conf.Blocks, w.Range())
	want := &chunk.Column{
		Chunk:          ch,
		InhabitedTime:  42,
		PostProcessing: [][]uint16{{1, 2, 3}},
	}
	fc := &failingCommit{loadErr: errors.New("commit: committed or discarded already")}

	w.saver.mu.Lock()
	w.saver.inCommit[pos] = fc
	w.saver.committing[fc] = []pendingColumn{
		{pos: pos, col: want, saved: 1, blocksSaved: 1},
		{pos: pos, col: &chunk.Column{InhabitedTime: 84}, saved: 2},
	}
	w.saver.mu.Unlock()

	got, staged, err := w.readColumn(pos)
	if err != nil {
		t.Fatalf("readColumn error: %v", err)
	}
	if !staged || got == nil {
		t.Fatalf("readColumn = (col=%v, staged=%v), want non-nil staged column", got, staged)
	}
	if got.InhabitedTime != 84 {
		t.Fatalf("InhabitedTime = %d, want 84 from overlaid actor-only entry", got.InhabitedTime)
	}
	if len(got.PostProcessing) != 1 || got.PostProcessing[0][0] != 1 {
		t.Fatalf("PostProcessing = %v, want [[1 2 3]]", got.PostProcessing)
	}
	// Mutating the returned copy must not alias s.committing.
	got.PostProcessing[0][0] = 99
	if want.PostProcessing[0][0] != 1 {
		t.Fatalf("mutating recovered column PostProcessing aliased committing copy: got %d, want 1", want.PostProcessing[0][0])
	}
}

func TestWriteNowCommitClonesPostProcessing(t *testing.T) {
	w := Config{Provider: NopProvider{}, Generator: NopGenerator{}, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	s := newChunkSaver(w)
	t.Cleanup(func() { _ = s.close() })

	pos := ChunkPos{7, 8}
	commit := &stubCommit{}
	src := &chunk.Column{
		Chunk:          chunk.New(w.conf.Blocks, w.Range()),
		PostProcessing: [][]uint16{{10, 20}},
	}
	s.mu.Lock()
	s.waiting[pos] = &pendingColumn{pos: pos, col: src, saved: 1, blocksSaved: 1, commit: commit}
	s.mu.Unlock()

	got, fromMem, gotCommit, err := s.writeNow(pos)
	if err != nil || !fromMem || gotCommit != nil || got == nil {
		t.Fatalf("writeNow = (col=%v, fromMem=%v, commit=%v, err=%v), want in-memory column", got, fromMem, gotCommit, err)
	}
	got.PostProcessing[0][0] = 999

	s.mu.Lock()
	entries := s.committing[commit]
	s.mu.Unlock()
	if len(entries) != 1 {
		t.Fatalf("committing entries = %d, want 1", len(entries))
	}
	if entries[0].col.PostProcessing[0][0] != 10 {
		t.Fatalf("committing PostProcessing mutated to %d, want 10", entries[0].col.PostProcessing[0][0])
	}
}
