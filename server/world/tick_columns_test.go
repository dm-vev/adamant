package world

import (
	"slices"
	"testing"
)

// The large-area snapshot spans two callbacks that may change forced tickets.
// Nested collection must have its own storage, even when a callback panics.
func TestTickAsyncColumnSnapshot(t *testing.T) {
	t.Parallel()
	var w World
	a, b, c := ChunkPos{-1, 0}, ChunkPos{0, 0}, ChunkPos{1, 0}
	w.chunks = map[ChunkPos]*Column{a: {}, b: {}, c: {}}
	w.addActiveColumn(c, w.chunks[c])
	w.addActiveColumn(a, w.chunks[a])
	active := slices.Clone(w.activeColumns)
	w.forcedChunks = map[ChunkPos]struct{}{a: {}, b: {}, {2, 0}: {}}
	var areas blockAreaSet
	areas.reset([]loaderActiveArea{{radius: 128, square: true}})
	areas.expand()

	// An overlapping ticket appears once and an unloaded ticket is skipped.
	w.scratchRegionRefs = make([]columnRef, 0, 5)
	buffer := &w.scratchRegionRefs[:1][0]
	var visited []ChunkPos
	func() {
		outer := w.prepareAsyncBlockTickEligible(&areas)
		defer outer.release(&w)
		if !outer.ownsRefs || len(outer.refs) != 3 || &outer.refs[0] != buffer || len(outer.eligible) != 3 {
			t.Fatal("expected the detached buffer to hold the three loaded columns")
		}
		w.visitAsyncBlockAreaFallback(true, outer.refs, outer.eligible, nil, &areas, func(ref columnRef) {
			visited = append(visited, ref.pos)
			if ref.pos != a {
				return
			}
			if w.scratchRegionRefs != nil {
				t.Fatal("outer snapshot is still available to a nested visit")
			}
			func() {
				defer func() {
					if recover() != "nested visit" {
						t.Fatal("nested callback did not propagate its panic")
					}
				}()
				w.visitAsyncBlockAreaFallback(true, nil, nil, nil, &areas, func(columnRef) {
					clear(w.forcedChunks)
					panic("nested visit")
				})
			}()
			if cap(w.scratchRegionRefs) < 3 || w.scratchRegionRefs[:3][0].col != nil {
				t.Fatal("nested panic did not release the cleared buffer")
			}
		})
	}()
	if !slices.Equal(visited, []ChunkPos{a, b, c}) {
		t.Fatalf("outer visit order = %v, want %v", visited, []ChunkPos{a, b, c})
	}
	if cap(w.scratchRegionRefs) < 3 || &w.scratchRegionRefs[:1][0] != buffer || len(w.scratchEligibleColumns) != 0 {
		t.Fatal("outer snapshot was not released after the tickets changed")
	}
	for _, ref := range w.scratchRegionRefs[:3] {
		if ref.col != nil {
			t.Fatal("released buffer retained a column")
		}
	}

	// Conversely, adding a ticket while visiting borrowed refs must never
	// make the live active list eligible for clearing.
	borrowed := w.prepareAsyncBlockTickEligible(&areas)
	w.forcedChunks[b] = struct{}{}
	borrowed.release(&w)
	if borrowed.ownsRefs || !slices.Equal(w.activeColumns, active) {
		t.Fatal("releasing borrowed columns changed the live list")
	}
}

func TestTickColumnScratchLimits(t *testing.T) {
	t.Parallel()
	var w World
	const burst = maxRetainedTickColumns + 1
	refs := takeColumnRefs(&w.scratchRegionRefs, burst)
	releaseColumnRefs(&w.scratchRegionRefs, refs[:1])
	if w.scratchRegionRefs != nil {
		t.Fatal("kept an oversized column buffer after a small visit")
	}
	eligible := make(map[ChunkPos]*Column, burst)
	w.scratchSeenChunks = make(map[ChunkPos]struct{}, burst)
	for i := range burst {
		pos := ChunkPos{int32(i), 0}
		eligible[pos] = nil
		w.scratchSeenChunks[pos] = struct{}{}
	}
	asyncBlockColumns{eligible: eligible}.release(&w)
	w.scratchBlockAreaSet.chunks = w.scratchSeenChunks
	w.trimTickAreas()
	if w.scratchBlockAreaSet.chunks != nil {
		t.Fatal("kept an oversized sparse area index")
	}
	// The pending map is empty by the end of a normal pass.
	w.pendingBlockTickChunks = make(map[ChunkPos]struct{})
	w.finishBlockTickPass(burst)
	if w.scratchEligibleColumns != nil || w.scratchSeenChunks != nil || w.pendingBlockTickChunks != nil {
		t.Fatal("kept oversized block tick maps")
	}
}

func TestTickColumnGridBound(t *testing.T) {
	t.Parallel()
	var w World
	var areas blockAreaSet
	loaders := []loaderActiveArea{{}, {pos: ChunkPos{blockAreaSetMaxGridCells - 1, 0}}}
	areas.reset(loaders)
	areas.expand()
	if !areas.usesGrid || len(w.prepareAsyncBlockTickGrid(&areas)) != blockAreaSetMaxGridCells {
		t.Fatal("expected a dense grid at the cell limit")
	}
	loaders[1].pos[0]++
	areas.reset(loaders)
	areas.expand()
	if areas.usesGrid || len(areas.chunks) != 2 || cap(w.scratchEligibleGrid) > blockAreaSetMaxGridCells {
		t.Fatal("distant loaders must use the sparse path above the grid limit")
	}
}
