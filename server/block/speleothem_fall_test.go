package block_test

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/world"
)

func TestDripstoneFallingTipDamage(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		length int
		want   float32
	}{
		{"single tip", 1, 6},
		{"long column", 8, 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
			t.Cleanup(func() { _ = w.Close() })
			w.Do(func(tx *world.Tx) {
				// Leave a standing tip below the hanging column at the build limit.
				floor := cube.Pos{8, tx.Range().Min(), 8}
				tx.SetBlock(floor, block.PointedDripstone{}, nil)
				for i := 1; i <= tc.length; i++ {
					thickness := block.SpeleothemMiddle
					switch i {
					case 1:
						thickness = block.SpeleothemTip
					case 2:
						thickness = block.SpeleothemFrustum
					case tc.length:
						thickness = block.SpeleothemBase
					}
					tx.SetBlock(floor.Add(cube.Pos{0, i, 0}), block.PointedDripstone{Hanging: true, Thickness: thickness}, nil)
				}
				root := floor.Add(cube.Pos{0, tc.length, 0})
				tx.Block(root).(block.PointedDripstone).ScheduledTick(root, tx, nil)
				if got := tx.Block(floor); got != (block.PointedDripstone{}) {
					t.Errorf("fall removed the standing tip: %v", got)
				}
				falling, damaging := 0, 0
				for e := range tx.Entities() {
					if e.H().Type() != entity.FallingBlockType {
						continue
					}
					falling++
					data := entity.FallingBlockType.EncodeNBT(&world.EntityData{Data: e.(*entity.Ent).Behaviour()})
					if data["HurtEntities"] == byte(1) {
						damaging++
						if e.Position() != floor.Side(cube.FaceUp).Vec3Middle() || data["FallHurtAmount"] != tc.want || data["FallHurtMax"] != int32(40) {
							t.Errorf("falling tip at %v has damage %v, cap %v", e.Position(), data["FallHurtAmount"], data["FallHurtMax"])
						}
					}
				}
				if falling != tc.length || damaging != 1 {
					t.Errorf("falling segments=%d damaging=%d, want %d and 1", falling, damaging, tc.length)
				}
			})
		})
	}
}
