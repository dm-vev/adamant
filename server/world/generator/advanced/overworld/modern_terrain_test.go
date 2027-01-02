package overworld

import (
	"crypto/sha256"
	"testing"

	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
)

// baseTerrainForTest prepares both representations of the same terrain before
// surface rules or carving, without structure density adjustments.
func baseTerrainForTest(g *Overworld, pos world.ChunkPos) (*modernTerrainScratch, *chunk.Chunk) {
	work := newModernTerrainScratch()
	x, z := pos[0]*16, pos[1]*16
	work.biomePos = pos
	g.loadQuartBiomes(pos, &work.biomeChunks)
	computeSubUniformBiomes(work)
	work.lattice.Prepare(g.noise, g.zoomSeed, x, z, work.quartBiomeFn)
	work.aquifer.Prepare(g.noise, x, z)
	c := chunk.New(world.DefaultBlockRegistry, world.Overworld.Range())
	g.fillBaseTerrain(work, c, nil, x, z, 1, 0, false, &world.GenerationResult{})
	fillChunkBiomes(c, work, x, z)
	flushBlocksToChunk(c, work, g.airRID)
	return work, c
}

func TestTerrainColumnScratchReuse(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	g := NewOverworld(-12345)
	target, other := world.ChunkPos{-3, 7}, world.ChunkPos{19, -11}
	// Bypass the preview caches so the same scratch sees full and raw terrain
	// at different positions before the target is generated a second time.
	digest := func(entry *previewCacheEntry) [sha256.Size]byte {
		result := world.GenerationResult{PostProcessing: entry.postProcessing}
		return hashChunkOutput(entry.c, result, entry.c.Range())
	}
	first := g.buildTerrainColumn(target, false)
	want := digest(first)
	g.buildTerrainColumn(other, false)
	g.buildTerrainColumn(other, true)
	if digest(first) != want {
		t.Fatal("reusing scratch changed the previously generated chunk")
	}
	if got := digest(g.buildTerrainColumn(target, false)); got != want {
		t.Fatalf("chunk %v after scratch reuse = %x, first build = %x", target, got, want)
	}
}

// Compare the bulk density and sky shortcuts to independent point samples,
// including both sides of every subchunk boundary and the lava transition.
func TestTerrainRawColumnMatchesPointSamples(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	g := NewOverworld(1)
	pos := world.ChunkPos{32, -17}
	c := g.buildTerrainColumn(pos, true).c
	x0, z0 := pos[0]*16, pos[1]*16
	var lattice vanilla.OverworldChunk
	var aquifer vanilla.OverworldAquifer
	lattice.PrepareRaw(g.noise, x0, z0)
	aquifer.Prepare(g.noise, x0, z0)
	materials := [...]uint32{g.stoneRID, g.airRID, g.waterRID, g.lavaRID}
	for x := range int32(16) {
		for z := range int32(16) {
			for y := int32(modernMinY); y <= modernMaxY; y++ {
				density := lattice.Sample(x, y, z)
				material, _ := aquifer.Substance(x0+x, y, z0+z, float64(density))
				if got, want := c.Block(uint8(x), int16(y), uint8(z), 0), materials[material]; got != want {
					t.Fatalf("block at %d,%d,%d = %d, point sample = %d", x0+x, y, z0+z, got, want)
				}
			}
		}
	}
}
