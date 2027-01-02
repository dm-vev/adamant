package entity

import (
	"testing"

	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestRaidSpawnerInitializesMembershipBeforeInsertion(t *testing.T) {
	w := world.Config{Synchronous: true, Entities: DefaultRegistry}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		spawn := w.EntityRegistry().Config().RaidSpawner
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{1, 64, 1}, SpawnReason: "event"}
		const raidID = 1<<40 + 3
		for _, tc := range []struct {
			id     string
			health float64
		}{
			{"minecraft:pillager", 24}, {"minecraft:evoker", 24}, {"minecraft:vindicator", 24},
			{"minecraft:ravager", 100}, {"minecraft:witch", 26},
		} {
			leader := tc.id == "minecraft:pillager"
			h := spawn(opts, tc.id, raidID, 4, leader)
			if h == nil || h.Type().EncodeEntity() != tc.id {
				t.Errorf("missing or incorrect raid type for %s", tc.id)
				continue
			}
			check := func(e world.Entity) {
				t.Helper()
				r := e.(interface {
					Health() float64
					RaidID() int64
					RaidWave() int
					IsRaidLeader() bool
				})
				if r.RaidID() != raidID || r.RaidWave() != 4 || r.IsRaidLeader() != leader || r.Health() != tc.health {
					t.Errorf("%s: raid=%d wave=%d leader=%v health=%g", tc.id, r.RaidID(), r.RaidWave(), r.IsRaidLeader(), r.Health())
				}
			}
			check(h.WorldlessEntity(tx))
			check(tx.AddEntity(h))
		}
		for _, id := range []string{"minecraft:zombie", "minecraft:vex", "minecraft:unknown"} {
			if spawn(opts, id, raidID, 4, false) != nil {
				t.Errorf("accepted non-raider %s", id)
			}
		}
	})
}
