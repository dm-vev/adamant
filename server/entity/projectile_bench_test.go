package entity

import (
	"testing"

	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func BenchmarkArrowTick(b *testing.B)    { benchmarkProjectileFlight(b, NewArrow) }
func BenchmarkSnowballTick(b *testing.B) { benchmarkProjectileFlight(b, NewSnowball) }

// Measure a full Ent.Tick, including the trace and movement send. Replay eight
// consecutive air ticks in one loaded chunk so even long runs stay in flight.
func benchmarkProjectileFlight(b *testing.B, spawn func(world.EntitySpawnOpts, world.Entity) *world.EntityHandle) {
	world.DefaultBlockRegistry.Finalize()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: DefaultRegistry}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{2.25, 72.25, 5.25}, Velocity: mgl64.Vec3{1.125, .23, .375}}
		e := tx.AddEntity(spawn(opts, nil)).(*Ent)
		for i := range 8 {
			e.Tick(tx, int64(i))
		}
		b.ReportAllocs()
		b.ResetTimer()
		for i := range b.N {
			if i%8 == 0 {
				e.data.Pos, e.data.Vel = opts.Position, opts.Velocity
			}
			e.Tick(tx, int64(i+8))
		}
		b.StopTimer()
		p := e.Behaviour().(*ProjectileBehaviour)
		if e.H().Closed() || p.close || p.collided || len(p.collidedEntities) != 0 || e.Position()[0] <= opts.Position[0] {
			b.Errorf("projectile left flight at %v", e.Position())
		}
	})
}
