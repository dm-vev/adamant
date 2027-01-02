package overworld

import (
	"sync"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
)

type frozenOceanSource struct{}

func (frozenOceanSource) PreliminarySurfaceHeight(_, _ int32) int32 { return 48 }
func (frozenOceanSource) BiomeAt(_, _, _ int32) string              { return "minecraft:frozen_ocean" }
func (frozenOceanSource) OreVein(_, _, _ int32) (float32, float32, float32, float32) {
	return 0, 0, 0, 0
}

func TestSurfaceFrozenOceanShortChunk(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	s := newModernSurface(12345)
	c := chunk.New(world.DefaultBlockRegistry, cube.Range{0, 63})
	blocks := s.blocksFor(c.BlockRegistry())
	for x := range uint8(16) {
		for z := range uint8(16) {
			c.SetBlock(x, 62, z, 0, blocks[surfaceWater])
		}
	}
	s.Apply(world.ChunkPos{16, 0}, c, frozenOceanSource{})
	for x := range uint8(16) {
		for z := range uint8(16) {
			if c.Block(x, 63, z, 0) == blocks[surfacePackedIce] {
				return
			}
		}
	}
	t.Fatal("expected the iceberg to reach the top of the chunk")
}

func TestSurfaceFlatMatchesApply(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	g := NewOverworld(12345)
	for _, pos := range []world.ChunkPos{{-151, 42}, {0, 0}} {
		work, c := baseTerrainForTest(g, pos)
		// A solid block at the top puts the biome query one past the build
		// height, while the first material rule must still run at max Y.
		c.SetBlock(15, modernMaxY, 15, 0, g.stoneRID)
		work.setFlatBlock(23, 4095, g.stoneRID, g.airRID)
		work.heights[16][16] = modernMaxY + 1
		g.modernSurface.Apply(pos, c, &work.lattice)
		g.modernSurface.applyFlat(pos, work, c.BlockRegistry(), g.airRID, g.waterRID, g.lavaRID)
		for x := range 16 {
			for z := range 16 {
				if got, want := int(work.heights[x+1][z+1]), surfaceHeight(c, x, z, modernMinY, modernMaxY, g.airRID); got != want {
					t.Fatalf("chunk %v column %d,%d flat height = %d, Apply = %d", pos, x, z, got, want)
				}
				for y := modernMinY; y <= modernMaxY; y++ {
					got := work.blocks[(y-modernMinY)>>4][x<<8|z<<4|(y&15)]
					if want := c.Block(uint8(x), int16(y), uint8(z), 0); got != want {
						t.Fatalf("chunk %v at %d,%d,%d flat block = %d, Apply = %d", pos, x, y, z, got, want)
					}
				}
			}
		}
	}
}

// Start with a cold block cache on the shared surface. Each worker owns its
// chunk and lattice, including the lattice's lazy biome lookups.
func TestSurfaceApplyConcurrent(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	const seed = 12345
	g := NewOverworld(seed)
	shared := newModernSurface(seed)
	start := make(chan struct{})
	var workers sync.WaitGroup
	for _, pos := range []world.ChunkPos{{-151, 42}, {0, 0}, {32, -17}, {-3, 7}} {
		work, c := baseTerrainForTest(g, pos)
		reference := c.Clone()
		g.modernSurface.Apply(pos, reference, &work.lattice)
		want := hashChunkOutput(reference, world.GenerationResult{}, reference.Range())
		workers.Go(func() {
			<-start
			shared.Apply(pos, c, &work.lattice)
			if got := hashChunkOutput(c, world.GenerationResult{}, c.Range()); got != want {
				t.Errorf("chunk %v concurrent surface = %x, sequential = %x", pos, got, want)
			}
		})
	}
	close(start)
	workers.Wait()
}
