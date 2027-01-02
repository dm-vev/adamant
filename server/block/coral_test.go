package block

import (
	"math/rand/v2"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestCoralSurvivalAndWallFanPlacement(t *testing.T) {
	t.Parallel()
	w := newMultifaceTestWorld(t)
	r := rand.New(rand.NewPCG(1, 2))
	<-w.Exec(func(tx *world.Tx) {
		// Adjacent water alone cannot sustain coral or fans.
		for i, b := range []world.Block{
			Coral{Type: TubeCoral()},
			CoralFan{Type: BrainCoral(), Axis: cube.X},
			CoralWallFan{Type: BubbleCoral(), Facing: cube.North},
		} {
			pos := cube.Pos{i * 4, 65, 0}
			tx.SetBlock(pos.Side(cube.FaceDown), Stone{}, nil)
			tx.SetBlock(pos.Side(cube.FaceEast), Water{Depth: 8, Still: true}, nil)
			tx.SetBlock(pos, b, &world.SetOpts{DisableBlockUpdates: true})
			b.(world.ScheduledTicker).ScheduledTick(pos, tx, r)
			got := tx.Block(pos)
			switch c := got.(type) {
			case Coral:
				if !c.Dead {
					t.Fatalf("Coral stayed alive with only adjacent water: %#v", c)
				}
			case CoralFan:
				if !c.Dead {
					t.Fatalf("CoralFan stayed alive with only adjacent water: %#v", c)
				}
			case CoralWallFan:
				if !c.Dead {
					t.Fatalf("CoralWallFan stayed alive with only adjacent water: %#v", c)
				}
			default:
				t.Fatalf("unexpected block after coral ScheduledTick: %#v", got)
			}

			// Submerged coral stays alive.
			subPos := cube.Pos{i * 4, 65, 6}
			tx.SetBlock(subPos.Side(cube.FaceDown), Stone{}, nil)
			tx.SetBlock(subPos, Water{Depth: 8, Still: true}, nil)
			tx.SetBlock(subPos, b, &world.SetOpts{DisableBlockUpdates: true})
			b.(world.ScheduledTicker).ScheduledTick(subPos, tx, r)
			switch c := tx.Block(subPos).(type) {
			case Coral:
				if c.Dead {
					t.Fatalf("submerged Coral died: %#v", c)
				}
			case CoralFan:
				if c.Dead {
					t.Fatalf("submerged CoralFan died: %#v", c)
				}
			case CoralWallFan:
				if c.Dead {
					t.Fatalf("submerged CoralWallFan died: %#v", c)
				}
			}
		}

		// Placing CoralFan on a horizontal face delegates to CoralWallFan.
		wall := cube.Pos{20, 65, 0}
		tx.SetBlock(wall, Stone{}, nil)
		u := &placementTestUser{tx: tx}
		if !(CoralFan{Type: FireCoral()}).UseOnBlock(wall, cube.FaceNorth, mgl64.Vec3{}, tx, u, &item.UseContext{}) {
			t.Fatal("CoralFan on wall face failed")
		}
		if got, ok := tx.Block(wall.Side(cube.FaceNorth)).(CoralWallFan); !ok || got.Type != FireCoral() || got.Facing != cube.North {
			t.Fatalf("CoralFan on wall placed %#v, want FireCoral CoralWallFan facing North", tx.Block(wall.Side(cube.FaceNorth)))
		}
	})
}
