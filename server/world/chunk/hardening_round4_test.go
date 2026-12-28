package chunk

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
)

func TestSubChunkAndChunkLayer255NoInfiniteLoop(t *testing.T) {
	t.Parallel()
	const air, stone = uint32(0), uint32(1)

	sub := NewSubChunk(air)
	if got := sub.Block(0, 0, 0, 255); got != air {
		t.Fatalf("SubChunk.Block layer 255 = %d, want air %d", got, air)
	}
	st := sub.Layer(255)
	if st == nil || len(sub.storages) != 256 {
		t.Fatalf("SubChunk.Layer(255) len(storages) = %d, want 256", len(sub.storages))
	}
	sub.SetBlock(1, 2, 3, 255, stone)
	if got := sub.Block(1, 2, 3, 255); got != stone {
		t.Fatalf("SubChunk.Block(1,2,3,255) = %d, want %d", got, stone)
	}

	c := New(testBlockRegistry{}, cube.Range{0, 15})
	c.SetBlock(2, 3, 4, 255, stone)
	if got := c.Block(2, 3, 4, 255); got != stone {
		t.Fatalf("Chunk.Block(2,3,4,255) = %d, want %d", got, stone)
	}
	storage, idx1, idx2 := c.LayerStorageWithTwoRuntimeIDs(0, 255, stone, 2)
	if storage == nil || idx1 == 0 || idx2 == 0 {
		t.Fatalf("LayerStorageWithTwoRuntimeIDs(0, 255) returned storage=%v idx1=%d idx2=%d", storage, idx1, idx2)
	}
}

func TestRelightOptionsIgnoresOutOfBoundsPositions(t *testing.T) {
	t.Parallel()
	ra := cube.Range{0, 15}
	chunks := make([]*Chunk, 9)
	for i := range chunks {
		chunks[i] = New(testBlockRegistry{}, ra)
	}
	area := LightArea(chunks, 0, 0)
	area.Fill()
	// Out-of-bounds horizontal and vertical positions must not panic.
	area.RelightOptions([]cube.Pos{
		{-1000, 5, 0},
		{1000, 5, 0},
		{0, -100, 0},
		{0, 1000, 0},
		{0, 5, -1000},
		{0, 5, 1000},
		{4, 4, 4},
	}, true, true)
}

func TestSetPaletteIndexBoundsAndResize(t *testing.T) {
	t.Parallel()
	st := emptyStorage(10)
	// Out-of-bounds index must be ignored cleanly without corrupting storage.
	st.SetPaletteIndex(1, 2, 3, 99)
	if got := st.At(1, 2, 3); got != 10 {
		t.Fatalf("At after OOB SetPaletteIndex = %d, want 10", got)
	}

	// Simulate a storage whose palette has more values than current bitsPerIndex
	// can address, then write a valid high index via SetPaletteIndex.
	st.palette.values = append(st.palette.values, 20, 30)
	st.SetPaletteIndex(4, 5, 6, 2)
	if got := st.At(4, 5, 6); got != 30 {
		t.Fatalf("At after resize SetPaletteIndex = %d, want 30", got)
	}
	if got := st.At(0, 0, 0); got != 10 {
		t.Fatalf("At(0,0,0) = %d, want 10", got)
	}
}
