package item

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
)

func TestSpawnDropOffsetZeroWidthBox(t *testing.T) {
	stone, ok := world.BlockByName("minecraft:stone", nil)
	if !ok {
		t.Fatal("minecraft:stone is not registered")
	}
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })

	w.Do(func(tx *world.Tx) {
		tx.SetBlock(cube.Pos{2, 64, 3}, stone, nil)
		area := cube.Box(2, 64, 3, 3, 65, 4)
		// Zero-width box sitting exactly on the integer corner (2, 65, 3):
		// maxX/maxZ clamp ensures the loop bounds stay valid (no min > max skip),
		// and a point on the face boundary does not collide with the block interior.
		cornerBox := cube.Box(2, 65, 3, 2, 66, 3)
		if got := spawnDropOffset(tx, area, cornerBox, false); got != -1 {
			t.Fatalf("spawnDropOffset(zero-width at integer corner) = %v, want -1", got)
		}
		// Zero-width box centred inside the stone column settles on top of it.
		centerBox := cube.Box(2.5, 65, 3.5, 2.5, 66, 3.5)
		if got := spawnDropOffset(tx, area, centerBox, false); got != 0 {
			t.Fatalf("spawnDropOffset(zero-width at column centre) = %v, want 0", got)
		}
	})
}
