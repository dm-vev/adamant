package world

import (
	"math"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/google/uuid"
)

func TestNativePOITransitions(t *testing.T) {
	t.Parallel()
	registry := NewBlockRegistry()
	registry.Finalize()
	w := Config{Blocks: registry, Dim: End, Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *Tx) {
		pos := cube.Pos{-1, 255, -17}
		put := func(name string, properties map[string]any) {
			rid, ok := registry.StateToRuntimeID(name, properties)
			if !ok {
				t.Fatalf("unknown native state %s %v", name, properties)
			}
			tx.SetBlock(pos, registry.BlockByRuntimeIDOrAir(rid), nil)
		}
		put("minecraft:bed", map[string]any{"head_piece_bit": false})
		if _, ok := tx.POIs().At(pos); ok {
			t.Fatal("bed foot registered as home")
		}
		put("minecraft:bed", map[string]any{"head_piece_bit": true})
		if poi, ok := tx.POIs().At(pos); !ok || poi.Kind != Home {
			t.Fatalf("bed head: %+v, found=%v", poi, ok)
		}
		chunkPos := chunkPosFromBlockPos(pos)
		w.indexPOIChunk(chunkPos, tx.chunk(chunkPos))
		if _, ok := tx.POIs().At(pos); !ok {
			t.Fatal("reindex lost home at inclusive upper boundary")
		}
		for _, workstation := range []string{"blast_furnace", "smoker"} {
			put("minecraft:"+workstation, nil)
			owner := uuid.UUID{1}
			if !tx.POIs().Claim(pos, owner) {
				t.Fatalf("could not claim %s", workstation)
			}
			put("minecraft:lit_"+workstation, nil)
			poi, ok := tx.POIs().At(pos)
			if !ok || poi.Kind != Workstation || poi.Type != "minecraft:"+workstation || !poi.HasOwner || poi.Owner != owner {
				t.Fatalf("lighting %s lost its claim: %+v, found=%v", workstation, poi, ok)
			}
			if tx.POIs().Claim(pos, uuid.UUID{2}) {
				t.Fatal("claimed occupied workstation")
			}
			tx.SetBlock(pos, nil, nil)
			if _, ok := tx.POIs().At(pos); ok {
				t.Fatal("air retained a POI")
			}
		}
		put("minecraft:stonecutter_block", nil)
		if poi, ok := tx.POIs().At(pos); !ok || poi.Kind != Workstation || poi.Type != "minecraft:stonecutter" {
			t.Fatalf("native stonecutter: %+v, found=%v", poi, ok)
		}
	})
}

// TestReadingLoadedChunkDoesNotRescanPOIs checks reading a block of a loaded
// chunk does no work per read, such as indexing the POIs of the chunk again:
// it allocates nothing, even in a chunk holding a POI.
func TestReadingLoadedChunkDoesNotRescanPOIs(t *testing.T) {
	registry := NewBlockRegistry()
	registry.Finalize()
	w := Config{Blocks: registry, Dim: End, Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *Tx) {
		pos := cube.Pos{3, 64, 3}
		rid, ok := registry.StateToRuntimeID("minecraft:stonecutter_block", nil)
		if !ok {
			t.Fatal("unknown stonecutter state")
		}
		tx.SetBlock(pos, registry.BlockByRuntimeIDOrAir(rid), nil)
		if _, ok := tx.POIs().At(pos); !ok {
			t.Fatal("the stonecutter is no POI")
		}
		beside := pos.Side(cube.FaceEast)
		if allocs := testing.AllocsPerRun(100, func() { tx.Block(beside) }); allocs != 0 {
			t.Fatalf("reading a block of a loaded chunk allocated %v times", allocs)
		}
		if _, ok := tx.POIs().At(pos); !ok {
			t.Fatal("reading blocks lost the POI")
		}
	})
}

func TestFillRIDPOIIndex(t *testing.T) {
	w := Config{Provider: NopProvider{}, Generator: NopGenerator{}, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	stoneRID, stoneOK := w.conf.Blocks.StateToRuntimeID("minecraft:stone", nil)
	if !stoneOK {
		t.Fatal("minecraft:stone not registered")
	}
	var bellRID uint32
	bellOK := false
	for rid, b := range w.conf.Blocks.Blocks() {
		name, _ := b.EncodeBlock()
		if name == "minecraft:bell" {
			bellRID, bellOK = uint32(rid), true
			break
		}
	}
	if !bellOK {
		t.Fatal("minecraft:bell not registered")
	}

	cp := ChunkPos{0, 0}
	inBox := cube.Pos{1, 10, 1}
	outBox := cube.Pos{5, 10, 5}
	owner := uuid.New()
	<-w.Exec(func(tx *Tx) {
		_ = tx.chunk(cp)
		w.pois = map[ChunkPos]map[cube.Pos]POI{
			cp: {
				inBox:  {Kind: Meeting, Type: "minecraft:bell", Owners: []uuid.UUID{owner}, Owner: owner, HasOwner: true, Capacity: 32},
				outBox: {Kind: Meeting, Type: "minecraft:bell", Owners: []uuid.UUID{owner}, Owner: owner, HasOwner: true, Capacity: 32},
			},
		}
		w.savedPOIs = map[ChunkPos]map[cube.Pos]POI{
			cp: {
				inBox:  {Kind: Meeting, Type: "minecraft:bell"},
				outBox: {Kind: Meeting, Type: "minecraft:bell"},
			},
		}
		// Stone removes only the POIs inside the fill bounds from both indexes.
		tx.FillRID(inBox, inBox, stoneRID)
		if _, ok := w.pois[cp][inBox]; ok {
			t.Errorf("inBox POI was not removed by FillRID(stone)")
		}
		if _, ok := w.savedPOIs[cp][inBox]; ok {
			t.Errorf("inBox savedPOI was not removed by FillRID(stone)")
		}
		if _, ok := w.pois[cp][outBox]; !ok {
			t.Errorf("outBox POI was wrongly removed by FillRID(stone)")
		}
		if _, ok := w.savedPOIs[cp][outBox]; !ok {
			t.Errorf("outBox savedPOI was wrongly removed by FillRID(stone)")
		}
		// Filling with a POI block preserves the owners of matching POIs.
		tx.FillRID(inBox, inBox, bellRID)
		gotPOI, ok := w.pois[cp][inBox]
		if !ok || gotPOI.Type != "minecraft:bell" {
			t.Errorf("inBox POI after FillRID(bell) = (%+v, %v), want minecraft:bell", gotPOI, ok)
		}
		// Re-seed owner and fill a neighboring block with bell; owner at inBox must be preserved.
		gotPOI.Owners = []uuid.UUID{owner}
		gotPOI.Owner = owner
		gotPOI.HasOwner = true
		w.pois[cp][inBox] = gotPOI
		tx.FillRID(cube.Pos{2, 10, 1}, cube.Pos{2, 10, 1}, bellRID)
		if preserved, ok := w.pois[cp][inBox]; !ok || preserved.Owner != owner {
			t.Errorf("inBox POI owner after FillRID(bell) = (%+v, %v), want owner %v", preserved, ok, owner)
		}
	})
}

func TestForPOIsInChunksLargeRangeAndClamp(t *testing.T) {
	minCX, maxCX := chunkRange(0, math.MaxInt)
	if minCX != math.MinInt32 || maxCX != math.MaxInt32 {
		t.Fatalf("chunkRange(0, MaxInt) = (%d, %d), want (%d, %d)", minCX, maxCX, math.MinInt32, math.MaxInt32)
	}
	minCX, maxCX = chunkRange(100, math.MaxInt32)
	if minCX > maxCX {
		t.Fatalf("chunkRange wraparound: minCX=%d > maxCX=%d", minCX, maxCX)
	}

	w := Config{Provider: NopProvider{}, Generator: NopGenerator{}, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	target := cube.Pos{16, 64, 16}
	outside := cube.Pos{5000, 64, 5000}
	w.pois = map[ChunkPos]map[cube.Pos]POI{
		{1, 1}:     {target: {Type: "minecraft:home"}},
		{312, 312}: {outside: {Type: "minecraft:home"}},
	}
	var seen []cube.Pos
	w.forPOIsInChunks(-100, -100, 100, 100, true, func(pos cube.Pos, _ POI) bool {
		seen = append(seen, pos)
		return true
	})
	if len(seen) != 1 || seen[0] != target {
		t.Fatalf("forPOIsInChunks saw %v, want [%v]", seen, target)
	}
}

func TestVillageQueriesOverflowSafe(t *testing.T) {
	w := Config{Provider: NopProvider{}, Generator: NopGenerator{}, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	target := cube.Pos{16, 64, 16}
	owner := uuid.New()
	w.pois = map[ChunkPos]map[cube.Pos]POI{
		{1, 1}: {target: {Kind: Home, Type: "minecraft:bed", Owners: []uuid.UUID{owner}, Owner: owner, HasOwner: true, Capacity: 1}},
	}
	<-w.Exec(func(tx *Tx) {
		pois := tx.POIs()
		countSquare := 0
		for range pois.InSquare(cube.Pos{}, math.MaxInt, "minecraft:bed") {
			countSquare++
		}
		if countSquare != 1 {
			t.Fatalf("InSquare(MaxInt) yielded %d POIs, want 1", countSquare)
		}
		countRange := 0
		for range pois.InRange(cube.Pos{}, math.MaxInt) {
			countRange++
		}
		if countRange != 1 {
			t.Fatalf("InRange(MaxInt) yielded %d POIs, want 1", countRange)
		}
		gotPos, _, ok := pois.Nearest(cube.Pos{}, Home, math.MaxInt32, nil)
		if !ok || gotPos != target {
			t.Fatalf("Nearest(MaxInt32) = (%v, %v), want (%v, true)", gotPos, ok, target)
		}
		sections := pois.VillageSections(cube.Pos{}, math.MaxInt)
		if len(sections) != 1 || sections[0] != (cube.Pos{16, 64, 16}) {
			t.Fatalf("VillageSections(MaxInt) = %v, want [{16 64 16}]", sections)
		}
		if dist := pois.VillageDistance(target); dist != 0 {
			t.Fatalf("VillageDistance(target) = %d, want 0", dist)
		}
	})
}
