package trace

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestTraverseBlocksStepCap(t *testing.T) {
	steps := 0
	TraverseBlocks(mgl64.Vec3{0, 64, 0}, mgl64.Vec3{1_000_000, 64, 0}, func(cube.Pos) bool {
		steps++
		return true
	})
	if steps != maxTraverseSteps {
		t.Fatalf("TraverseBlocks ran %d steps, want cap %d", steps, maxTraverseSteps)
	}
}

func TestPerformStopsAtUnloadedChunk(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		_ = tx.Block(cube.Pos{0, 64, 0})
		Perform(mgl64.Vec3{0.5, 64.5, 0.5}, mgl64.Vec3{100.5, 64.5, 0.5}, tx, cube.Box(0, 0, 0, 0, 0, 0), nil, CollisionShape)
		if tx.ChunkLoaded(world.ChunkPos{2, 0}) {
			t.Fatal("trace.Perform loaded unloaded chunk (2, 0)")
		}
	})
}
