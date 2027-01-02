package overworld

import (
	"testing"

	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
)

// Each mutating pass starts with identical terrain. Exclude input copies
// from timing and allocation counts.
func BenchmarkTerrainChunkPasses(b *testing.B) {
	world.DefaultBlockRegistry.Finalize()
	g := NewOverworld(1)
	pos := world.ChunkPos{32, -17}
	work, base := baseTerrainForTest(g, pos)
	g.modernSurface.blocksFor(base.BlockRegistry())
	b.Run("Raw", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			g.buildTerrainColumn(pos, true)
		}
	})
	b.Run("SurfaceApply", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			b.StopTimer()
			c := base.Clone()
			b.StartTimer()
			g.modernSurface.Apply(pos, c, &work.lattice)
		}
	})
	b.Run("SurfaceFlat", func(b *testing.B) {
		scratch := newModernTerrainScratch()
		b.ReportAllocs()
		for b.Loop() {
			b.StopTimer()
			*scratch = *work
			b.StartTimer()
			g.modernSurface.applyFlat(pos, scratch, base.BlockRegistry(), g.airRID, g.waterRID, g.lavaRID)
		}
	})
	b.Run("Carver", func(b *testing.B) {
		g.modernSurface.applyFlat(pos, work, base.BlockRegistry(), g.airRID, g.waterRID, g.lavaRID)
		surfaced := chunk.New(world.DefaultBlockRegistry, base.Range())
		flushBlocksToChunk(surfaced, work, g.airRID)
		fluid := modernCarverFluid{
			aquifer: &work.aquifer, surface: g.modernSurface, lattice: &work.lattice, pos: pos,
			airRID: g.airRID, waterRID: g.waterRID, lavaRID: g.lavaRID,
		}
		b.ReportAllocs()
		for b.Loop() {
			b.StopTimer()
			fluid.chunk = surfaced.Clone()
			b.StartTimer()
			g.modernFeatures.Carve(pos, fluid.chunk, fluid)
		}
	})
}
