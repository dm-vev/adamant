package overworld

import (
	"reflect"
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
)

func TestCarverEllipsoidBounds(t *testing.T) {
	const lower, upper = modernMinY + 1, modernMaxY - 7
	pos := world.ChunkPos{-2, -1}
	// A narrow, tall ellipsoid covers just the last column. The Java loop
	// excludes the lower bound and includes the top, the last bit in the mask.
	const x, z = -16.5, -0.5
	width := make([]float32, modernMaxY-modernMinY+1)
	for i := range width {
		width[i] = 1
	}
	for _, tc := range []struct {
		name  string
		carve func(*carvingMask)
		top   int
	}{
		{"cave", func(mask *carvingMask) {
			carveCaveEllipsoid(pos, x, 128, z, 0.5, 400, -1, lower, upper, mask)
		}, upper},
		{"canyon", func(mask *carvingMask) {
			carveCanyonEllipsoid(pos, x, 128, z, 0.5, 400, modernMinY, width, lower, upper, mask)
		}, upper},
		{"short canyon width", func(mask *carvingMask) {
			carveCanyonEllipsoid(pos, x, 128, z, 0.5, 400, modernMinY, width[:3], lower, upper, mask)
		}, modernMinY + 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mask := acquireCarvingMask(lower, upper)
			defer releaseCarvingMask(mask)
			tc.carve(mask)
			lastColumn := 255 * (upper - lower + 1)
			first, end := lastColumn+1, lastColumn+tc.top-lower+1
			if got := mask.nextSetBit(0); got != first {
				t.Fatalf("first bit = %d, want %d", got, first)
			}
			if got := mask.nextClearBit(first); got != end {
				t.Fatalf("first clear bit = %d, want %d", got, end)
			}
			if got := mask.nextSetBit(end); got != -1 {
				t.Fatalf("unexpected bit %d beyond the carved span", got)
			}
		})
	}
}

type boundaryAquifer struct{ sourceGeometryAquifer }

func (boundaryAquifer) CarveSubstance(_, y, _ int32, _ float32) (world.Block, bool) {
	switch y {
	case -17:
		return nil, false // Aquifer barrier. Keep the existing fluid.
	case -16:
		return block.Water{Depth: 8, Still: true}, true
	case -15:
		return block.Lava{Depth: 8, Still: true}, false
	case -14:
		return block.Air{}, true // Only fluids can receive a marker.
	default:
		panic("unexpected carver query outside the span or in bedrock")
	}
}

func TestCarverFluidProtectionAndMarkers(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	c := chunk.New(world.DefaultBlockRegistry, world.Overworld.Range())
	stone := world.BlockRuntimeID(block.Stone{})
	bedrock := world.BlockRuntimeID(block.Bedrock{})
	water := world.BlockRuntimeID(block.Water{Depth: 8, Still: true})
	lava := world.BlockRuntimeID(block.Lava{Depth: 8, Still: true})
	mask := newCarvingMask(-18, -14)
	for y := int32(-18); y <= -14; y++ {
		c.SetBlock(15, int16(y), 0, 0, stone)
		mask.set(15, y, 0)
	}
	c.SetBlock(15, -18, 0, 0, bedrock)
	c.SetBlock(15, -17, 0, 0, water)
	var got, want world.GenerationResult
	mask.apply(world.ChunkPos{-1, 2}, c, boundaryAquifer{}, &got)
	for i, expected := range []uint32{bedrock, water, water, lava, c.BlockRegistry().AirRuntimeID()} {
		y := int16(i - 18)
		if rid := c.Block(15, y, 0, 0); rid != expected {
			t.Errorf("block at y=%d = %d, want %d", y, rid, expected)
		}
	}
	want.MarkForPostProcessing(cube.Pos{-1, -16, 32}, c.Range())
	if !reflect.DeepEqual(got.PostProcessing, want.PostProcessing) {
		t.Fatalf("fluid markers = %v, want %v", got.PostProcessing, want.PostProcessing)
	}
}

// Wrapping the aquifer forces the public interface path. The generator's
// native fast path must place the same blocks and schedule the same fluids.
func TestCarverNativeMatchesInterface(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	g := NewOverworld(1)
	pos := world.ChunkPos{32, -17}
	work, native := baseTerrainForTest(g, pos)
	g.modernSurface.Apply(pos, native, &work.lattice)
	other := native.Clone()
	fluid := modernCarverFluid{
		aquifer: &work.aquifer, surface: g.modernSurface, lattice: &work.lattice, chunk: native, pos: pos,
		airRID: g.airRID, waterRID: g.waterRID, lavaRID: g.lavaRID,
	}
	before := hashChunkOutput(native, world.GenerationResult{}, native.Range())
	fast := g.modernFeatures.Carve(pos, native, fluid)
	fluid.chunk = other
	slow := g.modernFeatures.Carve(pos, other, struct{ ModernCarverAquifer }{fluid})
	got := hashChunkOutput(native, fast, native.Range())
	if got == before {
		t.Fatal("expected the carver to change the test chunk")
	}
	if want := hashChunkOutput(other, slow, other.Range()); got != want {
		t.Fatalf("native carver output = %x, interface output = %x", got, want)
	}
}
