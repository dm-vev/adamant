package world

import (
	"sync"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
)

func TestRedstoneTransactionConcurrentRegionSafety(t *testing.T) {
	w := Config{Provider: NopProvider{}, Generator: NopGenerator{}, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	pos := cube.Pos{0, 64, 0}
	w.redstone.producers = map[cube.Pos]redstoneProducer{
		pos: {power: 5},
	}

	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := &region{}
			tx := &Tx{w: w, region: r}
			r.tx = tx
			red := tx.Redstone()
			for i := range 20 {
				red.SetProducerStrength(pos, i%16)
				_, _ = red.ProducerStrength(pos)
				_, _ = red.ConsumerPower(pos)
				red.SampleAnalogInput(pos)
			}
			// A non-owning region must defer SetProducerBlock without mutating the live map.
			red.SetProducerBlock(pos, nil)
			if len(r.deferred) != 1 {
				t.Errorf("SetProducerBlock on non-owning region deferred %d callbacks, want 1", len(r.deferred))
			}
		}()
	}
	wg.Wait()
}

type regionPowerSourceBlock struct{}

func (regionPowerSourceBlock) EncodeBlock() (string, map[string]any) {
	return "adamant:region_power_source", map[string]any{}
}
func (regionPowerSourceBlock) Hash() (uint64, uint64)                           { return 0x40405050, 1 }
func (regionPowerSourceBlock) Model() BlockModel                                { return solidTestModel{} }
func (regionPowerSourceBlock) RedstonePower(cube.Pos, *Tx, cube.Face) int       { return 15 }
func (regionPowerSourceBlock) RedstoneStrongPower(cube.Pos, *Tx, cube.Face) int { return 15 }
func (regionPowerSourceBlock) RedstoneWeaklyPowersBlocks() bool                 { return true }
func (regionPowerSourceBlock) RedstoneConductor(cube.Pos, *Tx) bool             { return true }

func TestRedstoneQueriesRespectRegionIsolation(t *testing.T) {
	blocks := testBlockRegistry(regionPowerSourceBlock{})
	blocks.Finalize()
	srcRID := blocks.BlockRuntimeID(regionPowerSourceBlock{})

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

	// A query across the eastern boundary cannot see the unowned power source.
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
	// The owned block remains visible.
	if p := e.sourcePower(ownedBlockPos, rtx); p != 15 {
		t.Fatalf("sourcePower owned chunk = %d, want 15", p)
	}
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
