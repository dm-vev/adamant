package chunk

import (
	"sync"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
)

func TestHeightMapAtSubChunkBoundaries(t *testing.T) {
	c := New(edgeLightRegistry{}, cube.Range{-64, 319})
	if got := c.HeightMap().At(15, 15); got != -64 {
		t.Fatalf("empty column height %d, want -64", got)
	}
	for _, y := range []int16{-64, -49, -48, -1, 0, 15, 16, 319} {
		index := c.SubIndex(y)
		if base := c.SubY(index); base != y&^15 || c.SubChunk(y) != c.Sub()[index] {
			t.Fatalf("y %d mapped to subchunk %d starting at %d", y, index, base)
		}
		c.SetBlock(15, y, 15, 0, 1)
		if c.HighestBlock(15, 15) != y || c.HighestLightBlocker(15, 15) != y || c.HeightMap().At(15, 15) != y+1 {
			t.Fatalf("height mismatch at y %d", y)
		}
	}
	clone := c.Clone()
	clone.SetBlock(15, 319, 15, 0, 0)
	if clone.HeightMap().At(15, 15) != 17 || c.HeightMap().At(15, 15) != 320 {
		t.Fatal("cached height map was stale or shared after clone mutation")
	}
}

// The source is frozen before the workers start. Only the independent copies
// are mutated. In particular, computing a dirty height map would be a write.
func TestCloneFromFrozenChunk(t *testing.T) {
	c := New(edgeLightRegistry{}, cube.Range{-16, 15})
	c.SetBlock(1, -1, 2, 0, 1)
	c.SetStateID(1, -1, 2, 123)
	var grid [256]uint32
	grid[0] = 42
	c.FillBiomes2D(grid[:])
	c.HeightMap()
	LightArea([]*Chunk{c}, 0, 0).Fill()

	var wg sync.WaitGroup
	for i := range 4 {
		wg.Go(func() {
			for range 8 {
				var dst *Chunk
				if i%2 == 0 {
					dst = c.Clone()
				} else {
					dst = c.CloneBlocks()
				}
				dst.SetBlock(1, -1, 2, 0, 0)
				dst.SetBiome(0, 0, 0, uint32(i))
				dst.SubChunk(0).SetSkyLight(0, 0, 0, 2)
				dst.Compact()
				if dst.StateID(1, -1, 2) != 0 || dst.HeightMap().At(1, 2) != -16 || dst.Biome(0, -1, 0) != 42 {
					t.Error("clone retained state or changed a shared biome")
					return
				}
				if rid, _, state := c.Native(1, -1, 2); rid != 1 || state != 123 || c.Biome(0, 0, 0) != 42 || c.SkyLight(0, 0, 0) != 15 {
					t.Error("source changed during clone mutation")
					return
				}
			}
		})
	}
	wg.Wait()
}
