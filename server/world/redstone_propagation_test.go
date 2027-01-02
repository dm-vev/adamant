package world

import (
	"testing"

	"github.com/dm-vev/adamant/internal/faultcheck"
	"github.com/dm-vev/adamant/server/block/cube"
)

type cancelFirstRedstoneSource struct {
	redstoneRecordingHandler
}

func (h *cancelFirstRedstoneSource) HandleRedstoneUpdate(ctx *Context, update RedstoneUpdate) {
	if update.Pos == h.pos && len(h.updates) == 0 {
		ctx.Cancel()
	}
	h.redstoneRecordingHandler.HandleRedstoneUpdate(ctx, update)
}

func TestRedstoneCancelledSourceRetriesOnNextTick(t *testing.T) {
	w := Config{Synchronous: true, Blocks: redstoneCancellationTestRegistry()}.New()
	defer w.Close()
	source := cube.Pos{8, 64, 8}
	west, sink := source.Side(cube.FaceWest), source.Side(cube.FaceEast)
	handler := &cancelFirstRedstoneSource{redstoneRecordingHandler{pos: source}}
	w.Handle(handler)

	runWorld(w, func(tx *Tx) {
		opts := &SetOpts{DisableRedstoneUpdates: true}
		tx.SetBlock(source, redstoneCancellationSource{Power: 15}, opts)
		tx.SetBlock(sink, redstoneCancellationConsumer{}, opts)
		for tick := int64(1); tick <= 2; tick++ {
			// The source is equidistant from both dirty positions. West
			// wins the coordinate tie regardless of map iteration order.
			for _, pos := range []cube.Pos{sink, west} {
				w.redstone.invalidate(pos, redstoneDirty{changed: pos, hasChanged: true}, tx.Range())
			}
			w.redstone.tick(tx, tick)
			if got := len(handler.updates); got != int(tick) {
				t.Fatalf("tick %d recorded %d total source updates, want %d", tick, got, tick)
			}
			if update := handler.updates[tick-1]; !update.HasChangedNeighbour || update.ChangedNeighbour != west {
				t.Fatalf("tick %d changed neighbour = %v, want %v", tick, update.ChangedNeighbour, west)
			}
			if got, want := tx.Block(sink).(redstoneCancellationConsumer).Powered, tick == 2; got != want {
				t.Fatalf("tick %d powered = %t, want %t", tick, got, want)
			}
		}
	})
}

func TestRedstoneDirtyIndexAcrossTicks(t *testing.T) {
	engine := newRedstoneEngine(0)
	oldChange, newChange := cube.Pos{0, 64, 0}, cube.Pos{32, 64, 0}
	oldPos, newPos := cube.Pos{16, 64, 0}, cube.Pos{17, 64, 0}
	engine.invalidate(oldPos, redstoneDirty{changed: oldChange, hasChanged: true}, Overworld.Range())
	snapshot := engine.swapDirty()
	engine.invalidate(newPos, redstoneDirty{changed: newChange, hasChanged: true}, Overworld.Range())
	engine.releaseDirty(snapshot)

	engine.removeChunk(chunkPosFromBlockPos(oldChange))
	if _, ok := engine.dirty[newPos]; !ok {
		t.Fatal("previous tick's chunk removal discarded a pending update")
	}
	if positions := engine.dirtyByChanged[chunkPosFromBlockPos(newChange)]; len(positions) != 1 {
		t.Fatalf("new chunk indexed %d dirty positions, want 1", len(positions))
	}
	engine.removeChunk(chunkPosFromBlockPos(newChange))
	if len(engine.dirty) != 0 {
		t.Fatal("pending update survived removal of its changed chunk")
	}
}

func TestRedstoneScratchAfterBurst(t *testing.T) {
	w := Config{Synchronous: true, Blocks: redstoneSignalLossTestRegistry()}.New()
	defer w.Close()
	runWorld(w, func(tx *Tx) {
		e := w.redstone
		opts := &SetOpts{DisableRedstoneUpdates: true}
		for i := range maxRedstoneScratch + 1 {
			pos := cube.Pos{i % 64, 64, i / 64}
			tx.SetBlock(pos, redstoneLossRelayer{}, opts)
			e.invalidate(pos, redstoneDirty{cause: RedstoneUpdateCauseCompilerRebuild}, tx.Range())
		}
		e.tick(tx, 1)
		if e.dirtyScratch != nil || e.scratchSeen != nil || e.scratchIndex != nil || e.scratchNodes != nil {
			t.Fatal("retained oversized dirty or graph storage")
		}
		if e.scratchCandidates != nil || e.scratchDirtyList != nil || e.scratchEdges != nil || e.scratchPowers != nil {
			t.Fatal("retained oversized propagation buffers")
		}

		// An unloaded candidate must survive the early return, independently
		// of the dirty snapshot that was just released.
		unloaded := cube.Pos{128, 64, 128}
		e.invalidate(unloaded, redstoneDirty{hasChanged: true, changed: unloaded}, tx.Range())
		e.tick(tx, 2)
		if _, ok := e.dirty[unloaded]; !ok || len(e.dirtyScratch) != 0 {
			t.Fatal("unloaded update missing or present in released scratch")
		}
		tx.SetBlock(unloaded, redstoneLossSource{Power: 15}, opts)
		sink := unloaded.Side(cube.FaceEast)
		tx.SetBlock(sink, redstoneLossConsumer{}, opts)
		e.tick(tx, 3)
		if got := tx.Block(sink).(redstoneLossConsumer).Power; got != 15 {
			t.Fatalf("power after rebuild and reload = %d, want 15", got)
		}
		if len(e.scratchSeen)+len(e.scratchIndex)+len(e.scratchNodes) != 0 {
			t.Fatal("completed graph still has live entries")
		}
	})
}

type redstoneGraphPanicSource struct{ redstoneVerticalSource }

func (redstoneGraphPanicSource) RedstonePower(pos cube.Pos, tx *Tx, _ cube.Face) int {
	// Let the source pass complete, then panic with both graph interface
	// buffers populated and new invalidations waiting for the next tick.
	if tx.World().redstone.output[pos] != 0 {
		panic(faultcheck.Expected{Why: "test: graph propagation"})
	}
	return 15
}

func TestRedstoneGraphPanicReleasesScratch(t *testing.T) {
	var sink faultSink
	reg := testBlockRegistry(redstoneGraphPanicSource{}, redstoneLossRelayer{})
	w := sink.configure(Config{Synchronous: true, Blocks: reg, RandomTickSpeed: -1}, newFaultRecorder()).New()
	defer w.Close()
	runWorld(w, func(tx *Tx) {
		tx.SetBlock(cube.Pos{8, 64, 8}, redstoneGraphPanicSource{}, nil)
		tx.SetBlock(cube.Pos{9, 64, 8}, redstoneLossRelayer{}, nil)
	})
	advance(t, w)
	e := w.redstone
	if len(e.dirty)+len(e.dirtyScratch)+len(e.dirtyByChanged)+len(e.scratchSeen)+len(e.scratchIndex)+len(e.scratchNodes) != 0 {
		t.Fatal("panic left dirty updates or graph entries behind")
	}
	for _, source := range e.scratchSources[:cap(e.scratchSources)] {
		if source != nil {
			t.Fatal("panic retained a source block")
		}
	}
	for _, relayer := range e.scratchRelayers[:cap(e.scratchRelayers)] {
		if relayer != nil {
			t.Fatal("panic retained a relayer block")
		}
	}
	advance(t, w)
	if faults := sink.all(FaultSubsystem); len(faults) != 1 || faults[0].Value != expectedPanic("test: graph propagation") {
		t.Fatalf("got %v, want one propagation panic", faults)
	}
}
