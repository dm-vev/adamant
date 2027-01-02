package entity

import (
	"math"
	"slices"
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/block/model"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

type physicsScene struct {
	name            string
	pos, vel, input mgl64.Vec3
	ground          bool
}

var physicsScenes = []physicsScene{
	{"Stationary", mgl64.Vec3{8.5, 64, 8.5}, mgl64.Vec3{}, mgl64.Vec3{}, true},
	{"Walking", mgl64.Vec3{8.5, 64, 8.5}, mgl64.Vec3{.22, -.0784, 0}, mgl64.Vec3{.5, 0, 0}, true},
	{"Step", mgl64.Vec3{8.5, 64, 8.5}, mgl64.Vec3{.22, -.0784, 0}, mgl64.Vec3{.5, 0, 0}, true},
	{"WallSlide", mgl64.Vec3{8.5, 64, 8.5}, mgl64.Vec3{.22, -.0784, .16}, mgl64.Vec3{.5, 0, .5}, true},
	{"Falling", mgl64.Vec3{8.5, 70.25, 8.5}, mgl64.Vec3{.03, -.61, -.09}, mgl64.Vec3{}, false},
	{"Water", mgl64.Vec3{8.875, 64.25, 8.875}, mgl64.Vec3{.12, -.04, .03}, mgl64.Vec3{.5, 0, .5}, false},
	{"Lava", mgl64.Vec3{8.875, 64.25, 8.875}, mgl64.Vec3{.12, -.04, .03}, mgl64.Vec3{.5, 0, .5}, false},
	{"Crowd", mgl64.Vec3{8.5, 64, 8.5}, mgl64.Vec3{.22, -.0784, 0}, mgl64.Vec3{}, true},
	{"Entity", mgl64.Vec3{8.5, 64, 8.5}, mgl64.Vec3{.22, -.0784, 0}, mgl64.Vec3{}, true},
}

func (s physicsScene) run(t testing.TB, f func(*Mob)) {
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		for x := 7; x <= 10; x++ {
			for z := 7; z <= 10; z++ {
				tx.SetBlock(cube.Pos{x, 63, z}, block.Stone{}, nil)
				depth := 8 - (x - 7) - (z-7)/2
				switch s.name {
				case "Water", "Shallow", "StackedWater":
					tx.SetLiquid(cube.Pos{x, 64, z}, block.Water{Depth: depth})
					if s.name == "StackedWater" {
						tx.SetLiquid(cube.Pos{x, 65, z}, block.Water{Depth: depth})
					}
				case "Lava", "StackedLava":
					tx.SetLiquid(cube.Pos{x, 64, z}, block.Lava{Depth: depth})
					if s.name == "StackedLava" {
						tx.SetLiquid(cube.Pos{x, 65, z}, block.Lava{Depth: depth})
					}
				}
			}
		}
		switch s.name {
		case "Step":
			tx.SetBlock(cube.Pos{9, 64, 8}, block.Slab{Block: block.Stone{}}, nil)
		case "WallSlide":
			for z := 7; z <= 10; z++ {
				tx.SetBlock(cube.Pos{9, 64, z}, block.Stone{}, nil)
			}
		case "Stairs":
			tx.SetBlock(cube.Pos{9, 64, 8}, block.Stairs{Block: block.Stone{}, Facing: cube.East}, nil)
		case "Carpet":
			tx.SetBlock(cube.Pos{9, 64, 8}, block.Carpet{}, nil)
		case "Fence":
			tx.SetBlock(cube.Pos{9, 64, 8}, block.WoodFence{Wood: block.OakWood()}, nil)
		case "Farmland":
			tx.SetBlock(cube.Pos{9, 64, 8}, block.Farmland{}, nil)
		case "Crowd":
			// The closest collider arrives after the eight stack slots fill.
			for range 8 {
				tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: s.pos.Add(mgl64.Vec3{1.04, 0, 0})}))
			}
			fallthrough
		case "Entity":
			tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: s.pos.Add(mgl64.Vec3{.94, 0, 0})}))
		}
		cow := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: s.pos})).(*Cow)
		m := cow.MobAI().Mob(cow.Ent, cow)
		m.AI.start(m)
		m.AI.speed = .2
		f(m)
	})
}

func (s physicsScene) computer() MovementComputer {
	return MovementComputer{Gravity: .08, Drag: .02, onGround: s.ground, CollideEntities: s.name == "Entity" || s.name == "Crowd"}
}

// Each iteration starts at the same box and velocity. Measure the current
// separately and apply its impulse once to the input of each movement path.
func BenchmarkCorePhysicsTickMovement(b *testing.B) {
	for _, s := range physicsScenes {
		b.Run(s.name, func(b *testing.B) {
			s.run(b, func(m *Mob) {
				c := s.computer()
				vel := measureFluids(m.tx, m.BBox(), true).push(m.tx, s.vel)
				b.ReportAllocs()
				for b.Loop() {
					c.onGround = s.ground
					c.TickMovement(m.Self, s.pos, vel, cube.Rotation{}, cube.Rotation{}, m.tx).releaseViewers()
				}
			})
		})
	}
}

func BenchmarkCorePhysicsMeasureFluids(b *testing.B) {
	scenes := slices.Clone(physicsScenes)
	for _, name := range []string{"Shallow", "StackedWater", "StackedLava"} {
		scenes = append(scenes, physicsScene{name: name, pos: mgl64.Vec3{8.875, 64.25, 8.875}})
	}
	for _, s := range scenes {
		switch s.name {
		case "Step", "WallSlide", "Entity", "Crowd":
			continue
		}
		b.Run(s.name, func(b *testing.B) {
			s.run(b, func(m *Mob) {
				box := m.BBox()
				if s.name == "Shallow" {
					box = cube.Box(8.425, 64.45, 8.425, 9.325, 64.95, 9.325)
				}
				b.ReportAllocs()
				for b.Loop() {
					measureFluids(m.tx, box, true)
				}
			})
		})
	}
}

func BenchmarkCorePhysicsTravel(b *testing.B) {
	scenes := slices.Clone(physicsScenes)
	for _, name := range []string{"Stairs", "Carpet", "Fence", "Farmland"} {
		scenes = append(scenes, physicsScene{name, mgl64.Vec3{8.5, 64, 8.5}, mgl64.Vec3{.22, -.0784, 0}, mgl64.Vec3{.5, 0, 0}, true})
	}
	for _, s := range scenes {
		if s.name == "Entity" || s.name == "Crowd" {
			continue
		}
		b.Run(s.name, func(b *testing.B) {
			s.run(b, func(m *Mob) {
				m.data.Vel = s.vel
				m.AI.updateFluids(m)
				vel := m.data.Vel
				b.ReportAllocs()
				for b.Loop() {
					m.data.Pos, m.data.Vel, m.AI.onGround = s.pos, vel, s.ground
					m.AI.travel(m, s.input)
				}
			})
		})
	}
}

type physicsResult struct {
	pos, vel                     mgl64.Vec3
	ground, horizontal, vertical bool
	fall                         float64
}

func samePhysicsVec(a, b mgl64.Vec3) bool {
	for axis := range 3 {
		if math.Float64bits(a[axis]) != math.Float64bits(b[axis]) {
			return false
		}
	}
	return true
}

func (want physicsResult) check(t *testing.T, path string, m *Mob, mv *Movement, horizontal, vertical bool) {
	t.Helper()
	m.data.Pos, m.data.OnGround = mv.pos, mv.onGround
	m.tickFall(m.tx, mv)
	got := physicsResult{mv.pos, mv.vel, mv.onGround, horizontal, vertical, m.FallDistance()}
	if !samePhysicsVec(got.pos, want.pos) || !samePhysicsVec(got.vel, want.vel) ||
		got.ground != want.ground || got.horizontal != want.horizontal || got.vertical != want.vertical ||
		math.Float64bits(got.fall) != math.Float64bits(want.fall) {
		t.Errorf("%s got %+v, want %+v", path, got, want)
	}
	mv.releaseViewers()
}

// These round-trip float64 literals capture the results before the S21
// optimisations. The sign of zero matters for wall restitution.
func TestCorePhysicsParity(t *testing.T) {
	want := map[string]struct{ tick, travel physicsResult }{
		"Stationary": {
			tick:   physicsResult{mgl64.Vec3{8.5, 64, 8.5}, mgl64.Vec3{0, 0, 0}, true, false, true, 0},
			travel: physicsResult{mgl64.Vec3{8.5, 64, 8.5}, mgl64.Vec3{0, -0.0784, 0}, true, false, false, 0},
		},
		"Walking": {
			tick:   physicsResult{mgl64.Vec3{8.62936, 64, 8.5}, mgl64.Vec3{0.12936, 0, 0}, true, false, true, 0},
			travel: physicsResult{mgl64.Vec3{8.82, 64, 8.5}, mgl64.Vec3{0.17472000000000001, -0.0784, 0}, true, false, true, 0},
		},
		"Step": {
			tick:   physicsResult{mgl64.Vec3{8.55, 64, 8.5}, mgl64.Vec3{0, 0, 0}, true, true, true, 0},
			travel: physicsResult{mgl64.Vec3{8.82, 64.5, 8.5}, mgl64.Vec3{0.17472000000000001, -0.0784, 0}, true, false, true, 0},
		},
		"WallSlide": {
			tick:   physicsResult{mgl64.Vec3{8.55, 64, 8.59408}, mgl64.Vec3{0, 0, 0.09408}, true, true, true, 0},
			travel: physicsResult{mgl64.Vec3{8.55, 64, 8.76}, mgl64.Vec3{math.Copysign(0, -1), -0.0784, 0.14196}, true, true, true, 0},
		},
		"Falling": {
			tick:   physicsResult{mgl64.Vec3{8.5294, 69.5738, 8.4118}, mgl64.Vec3{0.0294, -0.6761999999999999, -0.0882}, false, false, false, 0.6761999999999999},
			travel: physicsResult{mgl64.Vec3{8.53, 69.64, 8.41}, mgl64.Vec3{0.0273, -0.6761999999999999, -0.0819}, false, false, false, 0.6099999999999994},
		},
		"Water": {
			tick:   physicsResult{mgl64.Vec3{9.004871541142807, 64.1324, 8.910535770365685}, mgl64.Vec3{0.1298715411428059, -0.1176, 0.03553577036568524}, false, false, false, 0},
			travel: physicsResult{mgl64.Vec3{9.017521980757966, 64.21, 8.921260990169067}, mgl64.Vec3{0.1140175846063722, -0.037, 0.03700879213525326}, false, false, false, 0},
		},
		"Lava": {
			tick:   physicsResult{mgl64.Vec3{8.994645256857135, 64.1324, 8.90542262839428}, mgl64.Vec3{0.11964525685713431, -0.1176, 0.030422628394280872}, false, false, false, 0.1176},
			travel: physicsResult{mgl64.Vec3{9.007086996792994, 64.21, 8.91604349836151}, mgl64.Vec3{0.0660434983964971, -0.04, 0.02052174918075555}, false, false, false, 0.04000000000000625},
		},
		"Entity": {
			tick: physicsResult{mgl64.Vec3{8.540000000000001, 64, 8.5}, mgl64.Vec3{0, 0, 0}, true, true, true, 0},
		},
	}
	want["Crowd"] = want["Entity"]
	for _, s := range physicsScenes {
		t.Run(s.name, func(t *testing.T) {
			s.run(t, func(m *Mob) {
				c := s.computer()
				fc := measureFluids(m.tx, m.BBox(), true)
				vel := fc.push(m.tx, s.vel)
				s.checkFluid(t, fc, vel)
				mv := c.TickMovement(m.Self, s.pos, vel, cube.Rotation{}, cube.Rotation{}, m.tx)
				want[s.name].tick.check(t, "TickMovement", m, mv, c.collidedHorizontally, c.collidedVertically)
				if s.name == "Entity" || s.name == "Crowd" {
					return
				}
				m.data.Pos, m.data.Vel, m.AI.onGround = s.pos, s.vel, s.ground
				m.ResetFallDistance()
				m.AI.updateFluids(m)
				m.AI.travel(m, s.input)
				mv = newMobMovement(m, s.pos, s.vel, cube.Rotation{}, 0)
				want[s.name].travel.check(t, "travel", m, mv, m.AI.collidedHorizontally, m.AI.collidedVertically)
			})
		})
	}
}

func (s physicsScene) checkFluid(t *testing.T, got fluidContact, pushed mgl64.Vec3) {
	t.Helper()
	var want fluidContact
	vel := s.vel
	current := fluidCurrent{height: .5277777777777715, sum: mgl64.Vec3{3.577708787990068, 0, 1.7888543340190202}, count: 4}
	switch s.name {
	case "Water":
		want.waterHeight, want.water = current.height, current
		vel = mgl64.Vec3{.13252198075796523, -.04, .03626099016906657}
	case "Lava":
		want.lavaHeight, want.lava = current.height, current
		vel = mgl64.Vec3{.1220869967929942, -.04, .031043498361511095}
	}
	sameCurrent := func(h1, h2 float64, a, b fluidCurrent) bool {
		return math.Float64bits(h1) == math.Float64bits(h2) && math.Float64bits(a.height) == math.Float64bits(b.height) &&
			a.count == b.count && samePhysicsVec(a.sum, b.sum)
	}
	if !sameCurrent(got.waterHeight, want.waterHeight, got.water, want.water) ||
		!sameCurrent(got.lavaHeight, want.lavaHeight, got.lava, want.lava) || !samePhysicsVec(pushed, vel) {
		t.Errorf("fluid got %+v, velocity %v, want %+v, velocity %v", got, pushed, want, vel)
	}
}

func TestCorePhysicsFluidRows(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		// After the inset the box covers x=9, y=64..66 and z=7..8.
		box := cube.Box(8.999, 64, 6.999, 10.001, 67.001, 9.001)
		water := block.Water{Depth: 8, Still: true}
		lava := block.Lava{Depth: 8, Still: true}
		tx.SetLiquid(cube.Pos{9, 64, 7}, water)
		tx.SetLiquid(cube.Pos{9, 64, 8}, water)
		tx.SetLiquid(cube.Pos{9, 66, 7}, lava)
		tx.SetLiquid(cube.Pos{9, 67, 8}, water) // Outside the inset.

		check := func(name string, waters, lavas int) {
			view := tx.NewReadView()
			for _, reader := range []blockReader{tx, view} {
				got := measureFluids(reader, box, true)
				heights := measureFluids(reader, box, false)
				if got.water.count != waters || got.lava.count != lavas ||
					heights != (fluidContact{waterHeight: got.waterHeight, lavaHeight: got.lavaHeight}) {
					t.Errorf("%s %T: got %+v, heights %+v, want %d water and %d lava cells", name, reader, got, heights, waters, lavas)
				}
			}
			if view.Missed() {
				t.Errorf("%s: read view missed a loaded cell", name)
			}
		}
		check("dry gap", 2, 1)
		tx.SetLiquid(cube.Pos{9, 65, 7}, lava)
		check("different liquid above first cell", 2, 2)
		tx.SetLiquid(cube.Pos{9, 64, 7}, nil)
		check("unprobed cell above a gap", 1, 2)
		tx.SetLiquid(cube.Pos{9, 65, 8}, water)
		check("stacked water", 2, 2)
	})
}

// A single source cell lets both the baseline and candidate sweeps be
// compared with the block model, including states unavailable in a palette.
type physicsBlockSource struct {
	world.BlockSource
	b world.Block
}

func (s physicsBlockSource) Block(cube.Pos) world.Block { return s.b }

func TestCorePhysicsBlockModels(t *testing.T) {
	check := func(b world.Block) {
		t.Helper()
		source := physicsBlockSource{b: b}
		pos := cube.Pos{-3, 64, 7}
		offset := mgl64.Vec3{-3, 64, 7}
		box := cube.Box(.25, .25, .25, .75, .75, .75).Translate(offset)
		want := b.Model().BBox(pos, source)
		got := blockBBoxsAround(source, box, nil)
		if len(got) != len(want) {
			t.Errorf("%+v: got %d boxes, want %d", b, len(got), len(want))
			return
		}
		for i, local := range want {
			w := local.Translate(offset)
			if !samePhysicsVec(got[i].Min(), w.Min()) || !samePhysicsVec(got[i].Max(), w.Max()) {
				t.Errorf("%+v box %d got %v, want %v", b, i, got[i], w)
			}
		}
	}
	for _, top := range []bool{false, true} {
		check(block.Slab{Block: block.Stone{}, Top: top})
		check(block.Slab{Block: block.Stone{}, Top: top, Double: true})
		for _, facing := range cube.Directions() {
			for c := model.StairCornerNone; c <= model.StairCornerOuterRight; c++ {
				check(block.Stairs{Block: block.Stone{}, Facing: facing, Corner: c, UpsideDown: top})
			}
		}
	}
	for mask := range 16 {
		check(block.WoodFence{Wood: block.OakWood(), NorthConnection: mask&1 != 0, EastConnection: mask&2 != 0,
			SouthConnection: mask&4 != 0, WestConnection: mask&8 != 0})
	}
	check(block.Carpet{})
	check(block.Farmland{})
}
