package world

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/google/uuid"
)

func newRaidTestWorld(t *testing.T, reg EntityRegistry) (*World, uint32) {
	t.Helper()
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
	return w, solidRID
}

// loadRaidVillage gives raiders a loaded surface to spawn on around an occupied bed.
func loadRaidVillage(tx *Tx, solidRID uint32) cube.Pos {
	w := tx.World()
	center := cube.Pos{8, 64, 8}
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
	return center
}

func TestRaidWave2SpawnsAfterWave1Cleared(t *testing.T) {
	var spawnedWaves []int
	reg := EntityRegistryConfig{
		RaidSpawner: func(opts EntitySpawnOpts, _ string, _ int64, wave int, _ bool) *EntityHandle {
			spawnedWaves = append(spawnedWaves, wave)
			return opts.New(testEntityType{}, testEntityConfig{})
		},
	}.New([]EntityType{testEntityType{}})

	w, solidRID := newRaidTestWorld(t, reg)
	<-w.Exec(func(tx *Tx) {
		center := loadRaidVillage(tx, solidRID)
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
		// Wave 2 must spawn when the cooldown expires.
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

	w, solidRID := newRaidTestWorld(t, reg)
	<-w.Exec(func(tx *Tx) {
		center := loadRaidVillage(tx, solidRID)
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

		// Stale postRaidTicks must not end the raid before the bonus wave.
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
