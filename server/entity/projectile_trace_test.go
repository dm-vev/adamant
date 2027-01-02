package entity

import (
	"iter"
	"slices"
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/block/cube/trace"
	"github.com/dm-vev/adamant/server/event"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// Compare the full result (including face, box and entity) with the shared
// tracer. Supply its eligible targets independently of the projectile filter.
func TestProjectileFlightTraceMatchesSharedTracer(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: DefaultRegistry}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		start, end := mgl64.Vec3{1.5, 70.5, .5}, mgl64.Vec3{14.5, 70.5, .5}
		cow := func(x, z float64) world.Entity {
			return tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{x, 70, z}}))
		}
		owner := cow(2.5, .5)
		opts := world.EntitySpawnOpts{Position: start, Velocity: end.Sub(start)}
		arrow := tx.AddEntity(NewArrow(opts, owner)).(*Ent)
		ball := tx.AddEntity(NewSnowball(opts, owner)).(*Ent)
		check := func(name string, e *Ent, targets ...world.Entity) {
			filter := func(seq iter.Seq[world.Entity]) iter.Seq[world.Entity] {
				return func(yield func(world.Entity) bool) {
					for other := range seq {
						if slices.Contains(targets, other) && !yield(other) {
							return
						}
					}
				}
			}
			want, _ := trace.PerformProjectile(start, end, tx, e.H().Type().BBox(e).Grow(1), filter, e)
			got, part := e.Behaviour().(*ProjectileBehaviour).traceFlight(e, tx, start, end)
			if got != want || part != "" {
				t.Errorf("%s: got %+v (part %q), want %+v", name, got, part, want)
			}
		}

		miss := cow(3.5, 1.5)
		check("owner still excluded and near miss", arrow, miss)
		far, near := cow(10.5, .5), cow(6.5, .5)
		check("nearer entity added last", arrow, miss, far, near)
		tie := cow(6.5, .5)
		check("equal distance", arrow, miss, far, near, tie)

		p := arrow.Behaviour().(*ProjectileBehaviour)
		p.collidedEntities = []*world.EntityHandle{near.H(), tie.H()}
		check("already pierced", arrow, miss, far)
		p.leftOwner = true
		check("owner after leaving", arrow, owner, miss, far)
		p.leftOwner = false
		tx.SetBlock(cube.Pos{8, 70, 0}, block.Stone{}, nil)
		check("wall before target", arrow, miss, far)
		check("target before wall", ball, miss, far, near, tie)
		tx.SetBlock(cube.Pos{5, 70, 0}, block.Stone{}, nil)
		tx.SetBlock(cube.Pos{4, 70, 0}, block.Button{Type: block.WoodButton(), Facing: cube.FaceWest}, nil)
		check("arrow stops at button", arrow, miss, far)
		check("snowball passes button", ball, miss, far, near, tie)
	})
}

// A piercing arrow exercises both the open-space entity trace and the block
// trace with the same movement buffer. AllocsPerRun requires a serial test.
func TestArrowImpactsAfterOpenFlight(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: DefaultRegistry}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		stone := cube.Pos{8, 71, 8}
		tx.SetBlock(stone, block.Stone{}, nil)
		owner := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{8.5, 85, 8.5}}))
		target := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{8.5, 75, 8.5}})).(*Cow)
		health := target.Health()
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{8.5, 85.5, 8.5}, Velocity: mgl64.Vec3{0, -1, 0}}
		conf := arrowConf
		conf.Owner, conf.PiercingLevel = owner.H(), 1
		arrow := tx.AddEntity(opts.New(ArrowType, conf)).(*Ent)
		var hits []world.ProjectileHitEvent
		sub := event.On(tx.Events(), event.PriorityMonitor, func(hit *world.ProjectileHitEvent) {
			if hit.Projectile != arrow || hit.Owner != owner {
				t.Errorf("wrong projectile or owner at %v", hit.Pos)
			}
			hits = append(hits, *hit)
		})
		defer sub.Unsubscribe()

		// One warm-up and six measured ticks leave the arrow above the cow.
		var tick int64
		step := func() {
			tick++
			arrow.Tick(tx, tick)
		}
		if allocs := testing.AllocsPerRun(6, step); allocs != 0 {
			t.Errorf("open flight allocated %v times per tick, want 0", allocs)
		}
		if len(hits) != 0 || target.Health() != health {
			t.Error("arrow hit before tick 8")
		}

		// The hit event uses the exact ray intersection at the cow's top
		// plus 0.3. The arrow stores its position rounded to binary32.
		wantDamage := 2 + .97*arrow.Velocity().Len()
		step()
		if len(hits) != 1 || hits[0].HitEntity != target || hits[0].HasBlock || hits[0].Pos != (mgl64.Vec3{8.5, 76.7, 8.5}) {
			t.Errorf("tick 8 hits = %+v, want the cow at y=76.7", hits)
		}
		if arrow.Position() != (mgl64.Vec3{8.5, float64(float32(76.7)), 8.5}) {
			t.Errorf("arrow position after piercing = %v", arrow.Position())
		}
		ai := &target.behaviour().ai
		if ai.lastHurt != wantDamage || target.Health() != health-wantDamage {
			t.Errorf("damage = %v, health = %v, want %v and %v", ai.lastHurt, target.Health(), wantDamage, health-wantDamage)
		}
		if src, ok := ai.lastDamage.(ProjectileDamageSource); !ok || src.Projectile != arrow || src.Owner != owner {
			t.Error("cow's damage source did not identify the arrow and shooter")
		}

		for range 4 {
			step()
		}
		top := mgl64.Vec3{8.5, 72, 8.5}
		if len(hits) != 2 || !hits[1].HasBlock || hits[1].BlockPos != stone || hits[1].HitEntity != nil || hits[1].Pos != top {
			t.Errorf("tick 12 hits = %+v, want the stone at %v after the cow", hits, top)
		}
		if arrow.Position() != top || arrow.Velocity() != (mgl64.Vec3{}) || target.Health() != health-wantDamage {
			t.Error("arrow did not stop on the stone with exactly one damaging hit")
		}
	})
}

func TestProjectileOutstandingMovement(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: DefaultRegistry}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{1.5, 70, 1.5}, Velocity: mgl64.Vec3{1, .25, .5}}
		e := tx.AddEntity(NewSnowball(opts, nil)).(*Ent)
		p := e.Behaviour().(*ProjectileBehaviour)
		first := p.Tick(e, tx)
		firstPos, firstVel := e.Position(), e.Velocity()
		second := p.Tick(e, tx)
		if first == second || first.Position() != firstPos || first.Velocity() != firstVel {
			t.Error("second tick overwrote an outstanding movement")
		}
		first.Send()
		second.Send()
	})
}
