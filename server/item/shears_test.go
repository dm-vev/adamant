package item_test

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestShearsCarvePumpkinOnVerticalFacesWithNilUser(t *testing.T) {
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	for _, face := range []cube.Face{cube.FaceUp, cube.FaceDown} {
		w.Do(func(tx *world.Tx) {
			pos := cube.Pos{0, 64, 0}
			tx.SetBlock(pos, block.Pumpkin{}, nil)
			ctx := &item.UseContext{}
			if !(item.Shears{}).UseOnBlock(pos, face, mgl64.Vec3{}, tx, nil, ctx) {
				t.Fatalf("Shears.UseOnBlock with nil user on %v returned false", face)
			}
			pumpkin, ok := tx.Block(pos).(block.Pumpkin)
			if !ok || !pumpkin.Carved {
				t.Fatalf("block after carving with nil user on %v = %#v, want carved pumpkin", face, tx.Block(pos))
			}
		})
	}
}
