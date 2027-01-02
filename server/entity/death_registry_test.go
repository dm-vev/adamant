package entity

import (
	"sync"
	"testing"

	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestDeathRegistryPerWorldFIFO(t *testing.T) {
	t.Parallel()
	w1 := world.Config{Synchronous: true}.New()
	w2 := world.Config{Synchronous: true}.New()
	t.Cleanup(func() {
		_ = w1.Close()
		_ = w2.Close()
	})
	var id1, id2 = NewCow(world.EntitySpawnOpts{}).UUID(), NewCow(world.EntitySpawnOpts{}).UUID()
	mustDo(t, w1, func(tx *world.Tx) {
		cow := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}}))
		id1 = cow.H().UUID()
		recordDeath(tx, cow)
		if _, ok := recentDeath(tx, id1); !ok {
			t.Fatal("expected recorded death in w1")
		}
	})
	mustDo(t, w2, func(tx *world.Tx) {
		if _, ok := recentDeath(tx, id1); ok {
			t.Fatal("death recorded in w1 leaked into w2")
		}
		cow := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}}))
		id2 = cow.H().UUID()
		recordDeath(tx, cow)
		if _, ok := recentDeath(tx, id2); !ok {
			t.Fatal("expected recorded death in w2")
		}
	})
}

func TestDeathRegistryConcurrentRace(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	var entities []world.Entity
	mustDo(t, w, func(tx *world.Tx) {
		for range 8 {
			entities = append(entities, tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}})))
		}
	})
	var baseTx *world.Tx
	<-w.Exec(func(tx *world.Tx) {
		baseTx = tx
		// Concurrent lookups must share the same per-world registry.
		var wg sync.WaitGroup
		for i, e := range entities {
			wg.Add(2)
			id := e.H().UUID()
			go func(ent world.Entity) {
				defer wg.Done()
				for range 50 {
					recordDeath(baseTx, ent)
				}
			}(e)
			go func(idx int) {
				defer wg.Done()
				for range 50 {
					recentDeath(baseTx, id)
				}
			}(i)
		}
		wg.Wait()
	})
}
