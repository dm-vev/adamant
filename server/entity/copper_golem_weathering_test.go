package entity

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestCopperGolemTickSkipsClosedAfterWeathering(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, 65, 0.5}
		tx.SetBlock(cube.Pos{0, 64, 0}, block.Stone{}, nil)
		g := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(entityCopperGolemType, copperGolemBehaviourConfig{
			WeatherState:       3,
			NextWeatheringTick: 0,
		})).(*CopperGolem)
		// Each tick has a 0.0058 chance of statue conversion.
		converted := false
		for tick := int64(1); tick <= 5000; tick++ {
			g.Tick(tx, tick)
			if g.H().Closed() {
				converted = true
				break
			}
		}
		if !converted {
			t.Fatal("oxidized copper golem never converted to statue in 5000 ticks")
		}
		if _, ok := tx.Block(cube.PosFromVec3(g.Position())).(block.CopperGolemStatue); !ok {
			t.Fatalf("expected CopperGolemStatue at %v, got %T", cube.PosFromVec3(g.Position()), tx.Block(cube.PosFromVec3(g.Position())))
		}
		if !g.Dead() {
			t.Fatal("converted copper golem must be marked dead")
		}
		// Ticking a converted golem must be a no-op.
		g.Tick(tx, 5001)
	})
}
