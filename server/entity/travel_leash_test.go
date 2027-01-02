package entity

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func auditWorld(t testing.TB, dim world.Dimension) *world.World {
	t.Helper()
	w := world.Config{Dim: dim, Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	return w
}

func TestPortalDelayAndCooldownTransitions(t *testing.T) {
	a, b := auditWorld(t, world.Nether), auditWorld(t, world.End)
	tc := NewPortalTravelComputer()
	if tc.enterPortalDestination(time.Second, a) {
		t.Fatal("skipped initial delay")
	}
	tc.start = time.Now().Add(-time.Minute)
	tc.StopPortalContact()
	if tc.enterPortalDestination(time.Second, b) {
		t.Error("transferred elapsed delay to another destination")
	}
	tc.start = time.Now().Add(-time.Minute)
	if !tc.enterPortalDestination(time.Second, b) {
		t.Error("did not finish second delay")
	}
	tc.pending = b
	tc.SetPortalCooldown()
	if tc.pending != nil || tc.enterPortalDestination(0, a) {
		t.Error("pending travel bypassed cooldown")
	}
	tc.cooldownUntil = time.Time{}
	tc.beginTravel()
	tc.StopPortalContact()
	tc.StopPortalContact()
	if tc.enterPortalDestination(0, b) {
		t.Error("started overlapping travel")
	}
	tc.resetFailedTravel()
	if !tc.enterPortalDestination(0, b) {
		t.Error("failed travel left computer stuck")
	}
}

func TestPortalNonFinite(t *testing.T) {
	src, dst := auditWorld(t, world.End), auditWorld(t, world.Overworld)
	h := NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{1, 65, 1}})
	mustDo(t, src, func(tx *world.Tx) { tx.AddEntity(h) })
	release, err := world.HoldTransfers(t.Context(), []*world.World{src})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	for i, v := range []float64{math.NaN(), math.Inf(-1), math.Inf(1)} {
		bad := mgl64.Vec3{1, 65, 1}
		bad[i] = v
		tc := &PortalTravelComputer{SpawnPoint: func(*world.Tx) mgl64.Vec3 { return bad }}
		mustDo(t, dst, func(tx *world.Tx) {
			if _, ok := tc.destinationSpawn(tx, world.End, cube.Pos{}); ok {
				t.Errorf("accepted invalid spawn %v", bad)
			}
		})
		mustDo(t, src, func(tx *world.Tx) {
			e, _ := h.Entity(tx)
			cow := e.(*Cow)
			pos := cow.Position()
			cow.data.Pos = bad
			tc.DestinationWorld = func(*world.Tx, world.Dimension) *world.World { return dst }
			tc.Delay = func(*world.Tx, world.Dimension) time.Duration { return time.Second }
			tc.EnterPortal(cow, tx, world.End)
			if !tc.idlePortalContact() {
				t.Errorf("invalid position %v started portal contact", bad)
			}
			tc.Delay = nil
			tc.EnterPortal(cow, tx, world.End)
			if tc.travelling || tc.timedOut || tc.awaitingTravel {
				t.Errorf("invalid origin %v started queued travel", bad)
			}
			tc.queuePortalTravel(tx, world.End)
			if tc.pending != dst || tc.finishPendingPortalTravel(cow, tx) || tc.pending != nil || tc.awaitingTravel {
				t.Errorf("invalid origin reached transfer probe: %v", bad)
			}
			cow.data.Pos = pos
			tc.Teleport = func(Traveller, mgl64.Vec3, cube.Rotation, mgl64.Vec3) { t.Error("teleported with non-finite rotation") }
			if tc.finishTravel(cow, pos, world.End, world.Overworld, cube.Rotation{v, 0}, true) {
				t.Error("accepted invalid rotation")
			}
		})
	}
	release()
	// The entity may move after the original position was used to preload chunks.
	mustDo(t, src, func(tx *world.Tx) {
		e, _ := h.Entity(tx)
		e.(*Cow).data.Vel[2] = math.NaN()
	})
	if removed, _, _ := removeForTransfer(h, src, portalTravelOrigin{}); removed != nil {
		_ = removed.Close()
		t.Error("invalid latest velocity left source world")
	}
}

func TestPortalDismount(t *testing.T) {
	for _, vehicle := range []bool{true, false} {
		name := "rider"
		if vehicle {
			name = "vehicle"
		}
		t.Run(name, func(t *testing.T) {
			w := auditWorld(t, world.Overworld)
			opts := world.EntitySpawnOpts{Position: mgl64.Vec3{1, 65, 1}}
			boat := NewBoat(opts, 0)
			riders := []*world.EntityHandle{NewCow(opts), NewCow(opts)}
			mustDo(t, w, func(tx *world.Tx) {
				v := tx.AddEntity(boat).(*Boat)
				for _, h := range riders {
					if !v.Mount(tx, tx.AddEntity(h)) {
						t.Error("unable to mount rider")
					}
				}
			})
			h := riders[0]
			if vehicle {
				h = boat
			}
			release, err := world.HoldTransfers(t.Context(), []*world.World{w})
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			if out, _, held := removeForTransfer(h, w, portalTravelOrigin{}); out != nil || !held {
				t.Fatal("ignored checkpoint")
			}
			mustDo(t, w, func(tx *world.Tx) {
				v, _ := boat.Entity(tx)
				links := v.(*Boat).Links()
				if len(links) != 2 || links[0].Rider != riders[0] || links[1].Rider != riders[1] {
					t.Error("checkpoint changed passenger seats")
				}
				for _, r := range riders {
					if p, ok := r.Entity(tx); !ok || p.(Rider).Riding() != boat {
						t.Error("checkpoint dismounted rider")
					}
				}
			})
			release()
			out, _, held := removeForTransfer(h, w, portalTravelOrigin{})
			if out != h || held {
				t.Fatal("transfer failed")
			}
			dst := auditWorld(t, world.Nether)
			mustDo(t, dst, func(tx *world.Tx) {
				arrived := tx.AddEntity(out)
				if vehicle {
					if len(arrived.(*Boat).Links()) != 0 {
						t.Error("boat transferred with stale links")
					}
				} else if arrived.(Rider).Riding() != nil {
					t.Error("rider transferred with stale vehicle")
				}
			})
			mustDo(t, w, func(tx *world.Tx) {
				if vehicle {
					for _, r := range riders {
						p, _ := r.Entity(tx)
						if p.(Rider).Riding() != nil {
							t.Error("passenger retained removed boat")
						}
					}
				} else {
					v, _ := boat.Entity(tx)
					if links := v.(*Boat).Links(); len(links) != 1 || links[0].Rider != riders[1] {
						t.Error("did not promote remaining passenger")
					}
				}
			})
		})
	}
}

func TestLeashInvalidHolders(t *testing.T) {
	w := auditWorld(t, world.Overworld)
	mustDo(t, w, func(tx *world.Tx) {
		e := tx.AddEntity(NewCow(world.EntitySpawnOpts{})).(*Cow)
		for _, holder := range []world.Entity{nil, e, &Ent{}} {
			if e.AttachLeash(holder, tx) || e.HolderLeashID() != 0 {
				t.Error("accepted invalid holder")
				e.DetachLeash(tx, false)
			}
		}
	})
}

func TestLeashMovementAndBreak(t *testing.T) {
	w := auditWorld(t, world.Overworld)
	mustDo(t, w, func(tx *world.Tx) {
		e := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 65, 0}})).(*Cow)
		holder := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{1, 65, 0}})).(*Cow)
		if !e.AttachLeash(holder, tx) || e.AttachLeash(holder, tx) {
			t.Error("unexpected initial or duplicate attachment")
		}
		for _, d := range []float64{0, 6, math.Nextafter(6, 7), 8, 10} {
			holder.data.Pos[0] = d
			vel := mgl64.Vec3{0, 1, .5}
			e.SetVelocity(vel)
			m := Movement{vel: vel, dvel: mgl64.Vec3{0, 0, .1}}
			tickLeash(e.Ent, tx, &m)
			want := 0.
			if d > 6 {
				want = .4
			}
			if !m.vel.ApproxEqual(mgl64.Vec3{want, 1, .5}) || e.Velocity() != m.vel || !m.dvel.ApproxEqual(mgl64.Vec3{want, 0, .1}) || e.HolderLeashID() == 0 {
				t.Errorf("distance %v: velocity %v movement %v delta %v", d, e.Velocity(), m.vel, m.dvel)
			}
		}
		for i, d := range []float64{math.Nextafter(10, 11), math.NaN(), math.Inf(1)} {
			if i > 0 {
				holder.data.Pos[0] = 1
				if !e.AttachLeash(holder, tx) || e.HolderLeashID() != holder.H().UniqueID() {
					t.Error("failed to reattach after break")
				}
			}
			holder.data.Pos[0] = d
			tickLeash(e.Ent, tx, nil)
			tickLeash(e.Ent, tx, nil)
			if e.HolderLeashID() != 0 || countLeashDrops(tx) != i+1 {
				t.Errorf("distance %v: expected one break and drop", d)
			}
		}
		holder.data.Pos[0] = 1
		if !e.AttachLeash(holder, tx) {
			t.Error("failed to reattach before holder removal")
		}
		h := tx.RemoveEntity(holder)
		defer h.Close()
		tickLeash(e.Ent, tx, nil)
		if e.HolderLeashID() != 0 || countLeashDrops(tx) != 4 {
			t.Error("missing holder did not drop exactly one lead")
		}
		next := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{1, 65, 0}}))
		if !e.AttachLeash(next, tx) {
			t.Error("could not attach replacement holder")
		}
		tickLeash(e.Ent, tx, nil)
		if e.HolderLeashID() != next.H().UniqueID() || countLeashDrops(tx) != 4 {
			t.Error("replacement holder did not survive a tick")
		}
	})
}

// Ent.Tick skips the finish/stop pair when idle and there is no movement.
func BenchmarkPortalTravelTick(b *testing.B) {
	b.Run("Idle", func(b *testing.B) {
		tc := NewPortalTravelComputer()
		b.ReportAllocs()
		for b.Loop() {
			tc.idlePortalContact()
		}
	})
	b.Run("Moving", func(b *testing.B) {
		tc := NewPortalTravelComputer()
		b.ReportAllocs()
		for b.Loop() {
			tc.finishPendingPortalTravel(nil, nil)
			tc.StopPortalContact()
		}
	})
	b.Run("EnterDelayed", func(b *testing.B) {
		src, dst := auditWorld(b, world.Overworld), auditWorld(b, world.End)
		tc := &PortalTravelComputer{
			DestinationWorld: func(*world.Tx, world.Dimension) *world.World { return dst },
			Delay:            func(*world.Tx, world.Dimension) time.Duration { return time.Hour },
		}
		err := src.Do(func(tx *world.Tx) {
			cow := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 65, 0}})).(*Cow)
			b.ReportAllocs()
			for b.Loop() {
				tc.EnterPortal(cow, tx, world.End)
				tc.StopPortalContact()
			}
		}).Wait(context.Background())
		if err != nil {
			b.Fatal(err)
		}
	})
	b.Run("Contact", func(b *testing.B) {
		w := auditWorld(b, world.Nether)
		tc := NewPortalTravelComputer()
		b.ReportAllocs()
		for b.Loop() {
			tc.enterPortalDestination(time.Hour, w)
			tc.StopPortalContact()
		}
	})
}

func BenchmarkLeashTick(b *testing.B) {
	for _, tc := range []struct {
		name string
		d    float64
	}{{"Idle", 0}, {"Slack", 4}, {"Pull", 8}} {
		b.Run(tc.name, func(b *testing.B) {
			w := auditWorld(b, world.Overworld)
			err := w.Do(func(tx *world.Tx) {
				cow := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 65, 0}})).(*Cow)
				if tc.d != 0 {
					holder := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{tc.d, 65, 0}}))
					if !cow.AttachLeash(holder, tx) {
						b.Error("attach failed")
					}
				}
				// Reuse the movement so resetting unrelated viewer and position
				// fields does not dominate the idle and slack measurements.
				var m Movement
				b.ReportAllocs()
				for b.Loop() {
					tickLeash(cow.Ent, tx, &m)
				}
				if tc.d != 0 && cow.HolderLeashID() == 0 {
					b.Error("lost the leash during the benchmark")
				}
			}).Wait(context.Background())
			if err != nil {
				b.Fatal(err)
			}
		})
	}
}

// A mob may be inside the search cube but outside the knot snap radius.
func BenchmarkLeashTieOutOfRange(b *testing.B) {
	w := auditWorld(b, world.Overworld)
	err := w.Do(func(tx *world.Tx) {
		pos := cube.Pos{0, 64, 0}
		tx.SetBlock(pos, block.WoodFence{}, nil)
		user := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{10, 65, .5}}))
		cow := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{14, 65, .5}})).(*Cow)
		if !cow.AttachLeash(user, tx) {
			b.Error("attach failed")
		}
		b.ReportAllocs()
		for b.Loop() {
			if tieLeashedEntities(pos, tx, user) {
				b.Error("tied a distant mob")
			}
		}
	}).Wait(context.Background())
	if err != nil {
		b.Fatal(err)
	}
}

func BenchmarkLeashAttachDetach(b *testing.B) {
	w := auditWorld(b, world.Overworld)
	err := w.Do(func(tx *world.Tx) {
		holder := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{1, 65, 0}}))
		cow := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 65, 0}})).(*Cow)
		b.ReportAllocs()
		for b.Loop() {
			if !cow.AttachLeash(holder, tx) {
				b.Error("attach failed")
				return
			}
			cow.DetachLeash(tx, false)
		}
	}).Wait(context.Background())
	if err != nil {
		b.Fatal(err)
	}
}

type leashViewer struct {
	world.NopViewer
	states []int64
}

func (v *leashViewer) ViewEntityState(e world.Entity) {
	v.states = append(v.states, e.(interface{ HolderLeashID() int64 }).HolderLeashID())
}

type leashSharedViewer struct {
	leashViewer
	broadcasts []*world.Broadcast
}

func (v *leashSharedViewer) ViewEntityStateShared(e world.Entity, b *world.Broadcast) {
	v.ViewEntityState(e)
	v.broadcasts = append(v.broadcasts, b)
}

func TestLeashMetadataViewers(t *testing.T) {
	w := auditWorld(t, world.Overworld)
	opts := world.EntitySpawnOpts{Position: mgl64.Vec3{8, 65, 8}}
	plain, a, b := &leashViewer{}, &leashSharedViewer{}, &leashSharedViewer{}
	var loaders []*world.Loader
	mustDo(t, w, func(tx *world.Tx) {
		tx.Block(cube.PosFromVec3(opts.Position))
		for _, v := range []world.Viewer{plain, a, b} {
			l := world.NewLoader(1, w, v)
			loaders = append(loaders, l)
			l.Move(tx, opts.Position)
			l.Load(tx, 1)
		}
	})
	// Chunk publication runs in a deferred transaction.
	mustDo(t, w, func(tx *world.Tx) {
		for _, l := range loaders {
			defer l.Close(tx)
		}
		cow := tx.AddEntity(NewCow(opts)).(*Cow)
		holder := tx.AddEntity(NewCow(opts))
		plain.states, a.states, b.states = nil, nil, nil
		a.broadcasts, b.broadcasts = nil, nil
		if !cow.AttachLeash(holder, tx) {
			t.Error("attach failed")
		}
		cow.DetachLeash(tx, false)
		for _, v := range []*leashViewer{plain, &a.leashViewer, &b.leashViewer} {
			if len(v.states) != 2 || v.states[0] != holder.H().UniqueID() || v.states[1] != 0 {
				t.Errorf("leash states %v", v.states)
			}
		}
		if len(a.broadcasts) != 2 || len(b.broadcasts) != 2 || a.broadcasts[0] == a.broadcasts[1] || a.broadcasts[0] != b.broadcasts[0] || a.broadcasts[1] != b.broadcasts[1] {
			t.Error("expected one shared broadcast per state change")
		}
	})
}
