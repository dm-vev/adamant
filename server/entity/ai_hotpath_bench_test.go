package entity

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// Each case owns a synchronous world. Keep setup, first-use caches and
// validation outside b.Loop so the measurements cover steady-state ticks.
func benchmarkAIWorld(b *testing.B, run func(*Mob)) {
	b.Helper()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: DefaultRegistry, Seed: 7}.New()
	defer w.Close()
	w.Do(func(tx *world.Tx) {
		fillFlatFloor(tx, 0, 15, 0, 15, 63, block.Stone{})
		e := tx.AddEntity(NewCopperGolem(world.EntitySpawnOpts{Position: mgl64.Vec3{8.5, 64, 8.5}}))
		m, ok := mobOf(e)
		if !ok {
			b.Fatal("missing golem AI")
		}
		m.AI.start(m)
		m.AI.MovementSpeed = .2
		b.ReportAllocs()
		run(m)
	})
}

func BenchmarkAIHotpath(b *testing.B) {
	for _, tc := range []struct {
		name    string
		running int
	}{{"Brain", 4}, {"Brain12", 12}} {
		b.Run(tc.name, func(b *testing.B) {
			benchmarkAIWorld(b, func(m *Mob) {
				br := newBrain(hurtBySensor{}, isInWaterSensor{})
				m.Self.(*CopperGolem).b().br = br
				for i := range tc.running {
					br.addActivity(activityCore, i, &behavior{
						noTimeout: true, canStillUse: func(*Mob, int64) bool { return true },
					})
					br.addActivity(activityIdle, i, &behavior{entry: []memoryCondition{{memAttackTarget, memPresent}}})
				}
				for _, mem := range []memoryType{memAttackCoolingDown, memGazeCooldownTicks, memDigCooldown, memBreezeShoot} {
					br.register(mem)
					br.setWithExpiry(mem, true, 1<<50)
				}
				br.tick(m)
				for b.Loop() {
					br.tick(m)
				}
				if len(br.runningBuf) != tc.running {
					b.Fatal("unexpected running behaviours")
				}
			})
		})
	}
	for _, tc := range []struct {
		name string
		n    int
	}{{"Players0", 0}, {"Players8", 8}} {
		b.Run(tc.name, func(b *testing.B) {
			benchmarkAIWorld(b, func(m *Mob) {
				s := playerSensor{}
				br := newBrain(s)
				for i := range tc.n {
					opts := world.EntitySpawnOpts{Position: mgl64.Vec3{float64(i) + .5, 64, 7.5}}
					m.tx.AddEntity(opts.New(pushPlayerStubType{}, pushStubConfig{state: &pushStubState{mode: world.GameModeSurvival}}))
				}
				s.doTick(m, br)
				v, _ := br.get(memNearestPlayers)
				players, _ := v.([]*world.EntityHandle)
				if len(players) != tc.n {
					b.Fatalf("found %d of %d players", len(players), tc.n)
				}
				for b.Loop() {
					m.AI.sense.tick()
					s.doTick(m, br)
				}
			})
		})
	}
	for _, name := range []string{"Living16", "Resolve16"} {
		b.Run(name, func(b *testing.B) {
			benchmarkAIWorld(b, func(m *Mob) {
				for i := range 16 {
					m.tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{float64(i%4) + .5, 64, float64(i/4) + .5}}))
				}
				s := nearestLivingEntitySensor{}
				br := m.brain()
				s.doTick(m, br)
				if len(nearestLiving(m)) != 16 {
					b.Fatal("missing neighbours")
				}
				if name == "Resolve16" {
					for b.Loop() {
						nearestLiving(m)
					}
					return
				}
				for b.Loop() {
					s.doTick(m, br)
				}
			})
		})
	}
	b.Run("Goals", func(b *testing.B) {
		benchmarkAIWorld(b, func(m *Mob) {
			s := &m.AI.Goals
			for i := range 12 {
				s.Add(i, &stageBStaticGoal{flags: GoalMove << (i % 3), canUse: true, canContinue: true, everyTick: i%2 == 0})
			}
			s.Tick(m)
			runningCount := 0
			for i := range s.Len() {
				if _, running := s.At(i); running {
					runningCount++
				}
			}
			if runningCount != 3 {
				b.Fatal("expected three flag owners")
			}
			for b.Loop() {
				s.Tick(m)
				s.TickRunning(m, false)
			}
		})
	})
	b.Run("Controls", func(b *testing.B) {
		benchmarkAIWorld(b, func(m *Mob) {
			ai := m.AI
			for b.Loop() {
				ai.move.SetWantedPosition(12, 64, 10, 1)
				ai.look.SetLookAt(m, 11, 66, 7)
				ai.move.tick(m)
				ai.look.tick(m)
				ai.jump.tick(m)
			}
		})
	})
	for _, name := range []string{"PrefetchIdle", "PrefetchMoving"} {
		b.Run(name, func(b *testing.B) {
			benchmarkAIWorld(b, func(m *Mob) {
				cow := m.tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: m.data.Pos})).(*Cow)
				cow.Tick(m.tx, 1)
				c, _ := mobOf(cow)
				c.data.Vel = mgl64.Vec3{}
				c.AI.xxa, c.AI.zza = 0, 0
				if name == "PrefetchMoving" {
					c.data.Vel[0] = .15
				}
				v := m.tx.NewReadView()
				c.Prefetch(cow, v)
				if c.AI.Goals.Len() == 0 || c.AI.pre.collisions.ok != (name == "PrefetchMoving") {
					b.Fatal("unexpected prefetch state")
				}
				for b.Loop() {
					v.Reset()
					c.Prefetch(cow, v)
				}
			})
		})
	}
	b.Run("TransportFind", func(b *testing.B) {
		benchmarkAIWorld(b, func(m *Mob) {
			tr := transportItems{horizontal: 32, vertical: 8, source: func(bl world.Block) bool {
				_, ok := bl.(block.CopperChest)
				return ok
			}}
			pos := cube.Pos{12, 64, 8}
			m.tx.SetBlock(pos, block.NewCopperChest(), nil)
			if target, ok := tr.findTarget(m); !ok || target.pos != pos {
				b.Fatal("missing source chest")
			}
			for b.Loop() {
				tr.findTarget(m)
			}
		})
	})
	for _, name := range []string{"TransportPickup", "TransportPlace"} {
		b.Run(name, func(b *testing.B) {
			benchmarkAIWorld(b, func(m *Mob) {
				var tr transportItems
				inv := inventory.New(27, nil)
				stack := item.NewStack(block.Cobblestone{}, 4)
				if err := inv.SetItem(26, stack); err != nil {
					b.Fatal(err)
				}
				want := transportPickupItem
				if name == "TransportPlace" {
					m.Behaviour().(transportCarrier).setTransportHeld(stack)
					want = transportPlaceItem
				}
				if tr.reachedInteraction(m, inv) != want {
					b.Fatal("wrong interaction")
				}
				for b.Loop() {
					tr.reachedInteraction(m, inv)
				}
			})
		})
	}
}
