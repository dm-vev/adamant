package overworld

import (
	"testing"

	"github.com/dm-vev/adamant/server/world"
)

func TestRawBaseHeightMatchesChunkHeight(t *testing.T) {
	t.Parallel()
	g := NewOverworld(0)
	positions := []world.ChunkPos{
		{0, 0}, {1, 0}, {-2, 3}, {5, -4}, {12, 8},
	}
	for _, pos := range positions {
		// Cold rawCache path first.
		g.rawCache.clear()
		g.rawHeights.clear()
		var coldNoFloor, coldFloor [16][16]int32
		for x := range uint8(16) {
			for z := range uint8(16) {
				coldNoFloor[x][z] = g.rawBaseHeight(pos, x, z, false)
				coldFloor[x][z] = g.rawBaseHeight(pos, x, z, true)
			}
		}
		// Warm rawCache chunk height path.
		c := g.terrainColumn(pos, true).c
		for x := range uint8(16) {
			for z := range uint8(16) {
				if got, want := coldNoFloor[x][z], g.chunkHeight(c, x, z, false); got != want {
					t.Fatalf("chunk %v (%d,%d) oceanFloor=false: rawBaseHeight=%d, chunkHeight=%d", pos, x, z, got, want)
				}
				if got, want := coldFloor[x][z], g.chunkHeight(c, x, z, true); got != want {
					t.Fatalf("chunk %v (%d,%d) oceanFloor=true: rawBaseHeight=%d, chunkHeight=%d", pos, x, z, got, want)
				}
			}
		}
	}
}
