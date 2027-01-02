package entity

import (
	"math"
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

func TestRabbitSupportsCrops(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	for _, b := range world.DefaultBlockRegistry.Blocks() {
		if got, want := rabbitSupportsCrops(b), blockInTag(b, "minecraft:supports_crops"); got != want {
			t.Fatalf("supports_crops for %T = %t, want %t", b, got, want)
		}
	}
}

// The same wrapper has to be used by the goals and the world even when
// a new transaction binds it for the next tick.
func TestAnimalTickReusesWorldEntity(t *testing.T) {
	for _, spawn := range []func(world.EntitySpawnOpts) *world.EntityHandle{NewCat, NewPanda, NewParrot, NewRabbit} {
		w := world.Config{Synchronous: true, Seed: 20, Entities: DefaultRegistry}.New()
		t.Cleanup(func() { _ = w.Close() })
		h := spawn(world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 64, .5}})
		mustDo(t, w, func(tx *world.Tx) {
			tx.SetBlock(cube.Pos{0, 63, 0}, block.Grass{}, nil)
			tx.AddEntity(h)
		})
		for tick := range int64(2) {
			mustDo(t, w, func(tx *world.Tx) {
				e, ok := h.Entity(tx)
				if !ok {
					t.Fatal("missing animal")
				}
				e.(world.TickerEntity).Tick(tx, tick)
				m, ok := mobOf(e)
				if !ok || m != &m.AI.mob || m.Self != e || m.tx != tx {
					t.Fatalf("%T did not reuse the world entity on tick %d", e, tick)
				}
			})
		}
	}
}

// BenchmarkAnimalTick keeps one adult in a grass pen. Only its Tick runs
// after warm-up, with fixed world and entity random streams.
func BenchmarkAnimalTick(b *testing.B) {
	for _, mob := range []struct {
		name  string
		spawn func(world.EntitySpawnOpts) *world.EntityHandle
	}{
		{"Cat", NewCat},
		{"Panda", NewPanda},
		{"Rabbit", NewRabbit},
		{"Cow", NewCow},
	} {
		b.Run(mob.name, func(b *testing.B) {
			w := world.Config{Synchronous: true, Seed: 20, RandomTickSpeed: -1, Entities: DefaultRegistry}.New()
			defer w.Close()
			<-w.Exec(func(tx *world.Tx) {
				const r = mobTickBenchPen
				fillFlatFloor(tx, -r, r, -r, r, 63, block.Grass{})
				for k := -r; k <= r; k++ {
					for y := 64; y < 67; y++ {
						for _, pos := range []cube.Pos{{k, y, -r}, {k, y, r}, {-r, y, k}, {r, y, k}} {
							tx.SetBlock(pos, block.Stone{}, nil)
						}
					}
				}
				random := vanilla.NewXoroshiroRandom(20)
				opts := world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 64, .5}, ID: uuid.UUID{15: 20}, EntityRandom: &random}
				e := tx.AddEntity(mob.spawn(opts)).(world.TickerEntity)
				var tick int64
				for ; tick < 100; tick++ {
					e.Tick(tx, tick)
				}
				b.ReportAllocs()
				for b.Loop() {
					e.Tick(tx, tick)
					tick++
				}
				pos := e.Position()
				if _, ok := e.H().Entity(tx); !ok || pos[1] < 63.99 || max(math.Abs(pos[0]), math.Abs(pos[2])) > r {
					b.Fatalf("%s left the pen at %v", mob.name, pos)
				}
			})
		})
	}
}

func TestPandaGroundFood(t *testing.T) {
	w := world.Config{Synchronous: true, Seed: 20, Entities: DefaultRegistry}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		p := tx.AddEntity(NewPanda(world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 64, .5}})).(*Panda)
		m := p.b().ai.Mob(p.Ent, p)
		g := pandaSitGoal{panda: p.b()}
		drop := func(x float64, food world.Item) *Ent {
			opts := world.EntitySpawnOpts{Position: mgl64.Vec3{x, 64, .5}}
			return tx.AddEntity(NewItem(opts, item.NewStack(food, 1))).(*Ent)
		}
		// All drops are in one column, in insertion order. The first bamboo
		// still has its pickup delay, and the second is outside CanUse's box.
		delayed := drop(1, block.Bamboo{})
		drop(2, item.Wheat{}).SetItemPickupDelay(0)
		far := drop(8, block.Bamboo{})
		far.SetItemPickupDelay(0)
		if g.CanUse(m) {
			t.Fatal("panda started for delayed, ineligible or distant food")
		}
		cake := drop(5, block.Cake{})
		cake.SetItemPickupDelay(0)
		drop(3, block.Bamboo{}).SetItemPickupDelay(0)
		if !g.CanUse(m) || pandaGroundFood(m, 6) != cake || pandaGroundFood(m, 8) != far {
			t.Fatal("each search should select its first eligible drop even when a later drop is closer")
		}
		delayed.SetItemPickupDelay(0)
		if pandaGroundFood(m, 8) != delayed {
			t.Fatal("newly eligible bamboo was missed on rescan")
		}
	})
}

// BenchmarkPandaSitGoal measures repeated food searches without letting
// the panda pick up the items or the items merge.
func BenchmarkPandaSitGoal(b *testing.B) {
	w := world.Config{Synchronous: true, Seed: 20, Entities: DefaultRegistry}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		p := tx.AddEntity(NewPanda(world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 64, .5}})).(*Panda)
		m := p.b().ai.Mob(p.Ent, p)
		g := pandaSitGoal{panda: p.b()}
		for i := range 4 {
			opts := world.EntitySpawnOpts{Position: mgl64.Vec3{float64(i) + 2, 64, .5}}
			tx.AddEntity(NewItem(opts, item.NewStack(block.Bamboo{}, 1))).(*Ent).SetItemPickupDelay(0)
		}
		b.ReportAllocs()
		for b.Loop() {
			if !g.CanUse(m) {
				b.Fatal("panda could not find bamboo")
			}
		}
	})
}
