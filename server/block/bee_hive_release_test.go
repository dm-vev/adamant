package block_test

import (
	"math/rand/v2"
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/world"
)

func nectarNest() block.BeeNest {
	bee := map[string]any{"adamant:state": map[string]any{"HasNectar": byte(1)}}
	return block.BeeNest{Beehive: block.Beehive{Facing: cube.East, HoneyLevel: 4, Occupants: []any{
		map[string]any{"ActorIdentifier": "minecraft:bee", "TicksLeftToStay": int32(1), "SaveData": bee},
	}}}
}

func TestBeeNestNectarRelease(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		emergency bool
		wantHoney int
	}{
		{"normal", false, 5},
		{"fire at night with blocked exit", true, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
			t.Cleanup(func() { _ = w.Close() })
			pos := cube.Pos{8, 64, 8}
			w.SetTime(13000)
			w.Do(func(tx *world.Tx) {
				nest := nectarNest()
				tx.SetBlock(pos, nest, nil)
				r := rand.New(rand.NewPCG(1, 2))
				nest.ScheduledTick(pos, tx, r)
				waiting := tx.Block(pos).(block.BeeNest)
				if !waiting.HasBees() || waiting.HoneyLevel != 4 || waiting.Occupants[0].(map[string]any)["TicksLeftToStay"] != int32(20) {
					t.Errorf("bee did not wait for daylight")
					return
				}
				if nest.Occupants[0].(map[string]any)["TicksLeftToStay"] != int32(1) {
					t.Error("tick mutated the previous nest")
				}
				if tc.emergency {
					tx.SetBlock(pos.Side(cube.FaceEast), block.Stone{}, nil)
					tx.SetBlock(pos.Side(cube.FaceWest), block.Fire{Type: block.NormalFire()}, nil)
					waiting.ScheduledTick(pos, tx, r)
				} else {
					w.SetTime(1000)
					for range 20 {
						tx.Block(pos).(block.BeeNest).ScheduledTick(pos, tx, r)
					}
				}
				got := tx.Block(pos).(block.BeeNest)
				if got.HasBees() || got.HoneyLevel != tc.wantHoney {
					t.Errorf("after release: occupants=%d honey=%d, want 0 and %d", len(got.Occupants), got.HoneyLevel, tc.wantHoney)
				}
				bees := 0
				for e := range tx.Entities() {
					if bee, ok := e.(*entity.Bee); ok {
						bees++
						if bee.HasNectar() != tc.emergency {
							t.Errorf("released bee has nectar = %v, want %v", bee.HasNectar(), tc.emergency)
						}
					}
				}
				if bees != 1 {
					t.Errorf("released %d bees, want 1", bees)
				}
			})
		})
	}
}

func TestBeeNestFailedReleaseRetainsOccupant(t *testing.T) {
	t.Parallel()
	reg := world.EntityRegistryConfig{
		SpawnMobFromNBT: func(world.EntityRegistry, string, world.EntitySpawnOpts, map[string]any) *world.EntityHandle {
			return nil
		},
	}.New(nil)
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: reg}.New()
	t.Cleanup(func() { _ = w.Close() })
	w.Do(func(tx *world.Tx) {
		pos := cube.Pos{8, 64, 8}
		r := rand.New(rand.NewPCG(1, 2))
		nest := nectarNest()
		tx.SetBlock(pos, nest, nil)
		check := func(reason string) {
			t.Helper()
			got := tx.Block(pos).(block.BeeNest)
			if len(got.Occupants) != 1 || got.HoneyLevel != 4 {
				t.Errorf("%s lost occupant or changed honey", reason)
				return
			}
			data := got.Occupants[0].(map[string]any)["SaveData"].(map[string]any)
			state := data["adamant:state"].(map[string]any)
			if state["HasNectar"] != byte(1) || state["hive_pos"] != nil {
				t.Errorf("%s modified the stored bee", reason)
			}
		}
		nest.ScheduledTick(pos, tx, r)
		check("normal release")
		tx.Block(pos).(block.BeeNest).EmergencyRelease(pos, tx)
		check("emergency release")
		tx.Block(pos).(block.BeeNest).HoneyHarvested(pos, tx, nil)
		check("harvest")
		tx.SetBlock(pos.Side(cube.FaceWest), block.Fire{Type: block.NormalFire()}, nil)
		tx.Block(pos).(block.BeeNest).ScheduledTick(pos, tx, r)
		check("nearby fire")
	})
}
