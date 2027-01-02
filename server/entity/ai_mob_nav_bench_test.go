package entity

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/block/model"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// TestNavigationGroundYMatchesModel compares every slab, stair and snow
// state at the same waypoint against the block model's highest collision box.
func TestNavigationGroundYMatchesModel(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: DefaultRegistry}.New()
	defer w.Close()
	w.Do(func(tx *world.Tx) {
		m := testSpawnMob(t, tx, NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 64, .5}}))
		below := cube.Pos{1, 63, 0}
		target := below.Side(cube.FaceUp).Vec3Centre()
		check := func(b world.Block) {
			t.Helper()
			tx.SetBlock(below, b, &world.SetOpts{DisableBlockUpdates: true})
			if rid, ok := tx.BlockRID(below); !ok || rid != w.BlockRegistry().BlockRuntimeID(b) {
				t.Fatalf("failed to place %+v below waypoint", b)
			}
			// A single snow layer has no boxes, leaving the block base as ground.
			top := 0.0
			for _, box := range b.Model().BBox(below, tx) {
				top = max(top, box.Max()[1])
			}
			want := float64(below.Y()) + top
			if got := m.Navigation().groundY(m, target); got != want {
				t.Errorf("groundY above %+v = %v, want %v", b, got, want)
			}
		}

		for _, base := range block.SlabBlocks() {
			for _, top := range []bool{false, true} {
				for _, double := range []bool{false, true} {
					check(block.Slab{Block: base, Top: top, Double: double})
				}
			}
		}
		for _, base := range block.StairsBlocks() {
			for _, facing := range cube.Directions() {
				for _, upsideDown := range []bool{false, true} {
					for corner := model.StairCornerNone; corner <= model.StairCornerOuterRight; corner++ {
						check(block.Stairs{Block: base, Facing: facing, UpsideDown: upsideDown, Corner: corner})
					}
				}
			}
		}
		for layers := uint8(1); layers <= 8; layers++ {
			for _, covered := range []bool{false, true} {
				check(block.SnowLayer{Layers: layers, Covered: covered})
			}
		}
	})
}

// BenchmarkMobAI keeps a cow strolling on a straight, precomputed
// path. Replay the middle of the walk so no timed tick has to plan a route.
func BenchmarkMobAI(b *testing.B) {
	benchmarkWalkingSurfaces(b, false)
}

// BenchmarkNavigation isolates waypoint following on the same warmed path.
func BenchmarkNavigation(b *testing.B) {
	benchmarkWalkingSurfaces(b, true)
}

func benchmarkWalkingSurfaces(b *testing.B, navigationOnly bool) {
	for _, tc := range []struct {
		name  string
		floor world.Block
	}{
		{"Grass", block.Grass{}},
		{"Slab", block.Slab{Block: block.Stone{}, Top: true}},
		{"Stairs", block.Stairs{Block: block.Stone{}, UpsideDown: true}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			benchmarkWalkingTick(b, tc.floor, navigationOnly)
		})
	}
}

func benchmarkWalkingTick(b *testing.B, floor world.Block, navigationOnly bool) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: DefaultRegistry, Seed: 7}.New()
	defer w.Close()
	w.Do(func(tx *world.Tx) {
		fillFlatFloor(tx, -4, 20, -4, 4, 63, floor)
		m, cow := benchSpawnMob(b, tx, NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 64, .5}}))
		// Let gravity settle the cow on the floor before starting the goal.
		ai := m.AI
		ai.Tick(m.Ent, cow, nil).releaseViewers()
		stroll := newRandomStrollGoal(1)
		stroll.Position = func(*Mob) (mgl64.Vec3, bool) { return mgl64.Vec3{14.5, 64, .5}, true }
		stroll.Trigger()
		m.AddGoal(1, stroll)
		for range 12 {
			ai.Tick(m.Ent, cow, nil).releaseViewers()
		}
		if ai.nav.IsDone() || m.data.Pos[0] <= 1 || !m.OnGround() {
			b.Fatalf("cow did not start walking: pos=%v ground=%v done=%v", m.data.Pos, m.OnGround(), ai.nav.IsDone())
		}
		pos, next := m.data.Pos, ai.nav.path.next
		b.ReportAllocs()
		if navigationOnly {
			// Replay one waypoint without physics moving the mob.
			for b.Loop() {
				ai.nav.path.next = next
				ai.nav.lastStuckCheck = ai.nav.tick
				ai.nav.tickNavigation(m)
			}
			return
		}
		for b.Loop() {
			if m.data.Pos[0] >= 10 {
				m.data.Pos, ai.prevPos = pos, pos
				ai.nav.path.next = next
				ai.nav.lastStuckCheck = ai.nav.tick
			}
			ai.Tick(m.Ent, cow, nil).releaseViewers()
		}
		if ai.nav.IsDone() || m.data.Pos[0] <= pos[0] {
			b.Fatal("cow stopped walking")
		}
	})
}
