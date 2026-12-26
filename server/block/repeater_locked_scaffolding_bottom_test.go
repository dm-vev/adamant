package block

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestRepeaterLockedSyncsWithCircuitState(t *testing.T) {
	r := RedstoneRepeater{Facing: cube.North, Delay: 0, Powered: false, Locked: false}
	cs := r.RedstoneCircuit().(repeaterCircuitState)
	cs.locked = true
	nextState, out := cs.Evaluate()
	got, ok := out.(RedstoneRepeater)
	if !ok || !got.Locked || got.Powered {
		t.Fatalf("expected locked unpowered repeater output, got %#v (%v)", out, ok)
	}
	cs = nextState.(repeaterCircuitState)
	cs.locked = false
	_, out = cs.Evaluate()
	got, ok = out.(RedstoneRepeater)
	if !ok || got.Locked {
		t.Fatalf("expected unlocked repeater output, got %#v (%v)", out, ok)
	}
	merged := RedstoneRepeater{Facing: cube.North, Delay: 2, Powered: false, Locked: false}.RedstoneCircuitOutput(RedstoneRepeater{Facing: cube.North, Delay: 0, Powered: true, Locked: true})
	m, ok := merged.(RedstoneRepeater)
	if !ok || !m.Powered || !m.Locked || m.Delay != 2 {
		t.Fatalf("RedstoneCircuitOutput = %#v, want Powered=true Locked=true Delay=2", merged)
	}
}

func TestScaffoldingBottomState(t *testing.T) {
	w := world.Config{Dim: world.Overworld}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		base := cube.Pos{0, 64, 0}
		tx.SetBlock(base, Stone{}, nil)
		supported := base.Side(cube.FaceUp)
		tx.SetBlock(supported, Scaffolding{Distance: 0}, nil)
		if scaffoldingBottom(supported, 0, tx) {
			t.Fatal("scaffolding standing on stone must not have bottom=true")
		}
		stacked := supported.Side(cube.FaceUp)
		tx.SetBlock(stacked, Scaffolding{Distance: 0}, nil)
		if scaffoldingBottom(stacked, 1, tx) {
			t.Fatal("scaffolding above scaffolding must not have bottom=true")
		}
		cantilever := supported.Side(cube.FaceEast)
		tx.SetBlock(cantilever, Scaffolding{Distance: 1}, nil)
		if !scaffoldingBottom(cantilever, 1, tx) {
			t.Fatal("cantilevered scaffolding over air must have bottom=true")
		}
		Scaffolding{Distance: 1}.ScheduledTick(cantilever, tx, nil)
		if got := tx.Block(cantilever).(Scaffolding); !got.Bottom || got.Distance != 1 {
			t.Fatalf("ScheduledTick gave %+v, want Distance=1 Bottom=true", got)
		}
	})
}

func TestScaffoldingModelBottomBBox(t *testing.T) {
	normal := Scaffolding{Bottom: false}.Model().BBox(cube.Pos{}, nil)
	if len(normal) != 1 || normal[0] != cube.Box(0, 14.0/16, 0, 1, 1, 1) {
		t.Fatalf("normal scaffolding bbox = %v, want only top slab", normal)
	}
	floating := Scaffolding{Bottom: true}.Model().BBox(cube.Pos{}, nil)
	if len(floating) != 2 || floating[0] != cube.Box(0, 0, 0, 1, 2.0/16, 1) || floating[1] != cube.Box(0, 14.0/16, 0, 1, 1, 1) {
		t.Fatalf("bottom scaffolding bbox = %v, want bottom and top slabs", floating)
	}
}

func TestRepeaterUseOnBlockInitializesLocked(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		pos := cube.Pos{0, 65, 0}
		tx.SetBlock(pos.Side(cube.FaceDown), Stone{}, nil)
		tx.SetBlock(pos.Side(cube.FaceWest).Side(cube.FaceDown), Stone{}, nil)
		// Powered side repeater pointing east into pos locks a north-facing repeater at pos.
		tx.SetBlock(pos.Side(cube.FaceWest), RedstoneRepeater{Facing: cube.West, Powered: true}, nil)
		// User facing south places a repeater with Facing = North.
		user := &pistonTestUser{pos: mgl64.Vec3{0.5, 65, 2.5}, rot: cube.Rotation{0, 0}}
		ctx := &item.UseContext{}
		RedstoneRepeater{}.UseOnBlock(pos.Side(cube.FaceDown), cube.FaceUp, mgl64.Vec3{}, tx, user, ctx)
		placed, ok := tx.Block(pos).(RedstoneRepeater)
		if !ok {
			t.Fatalf("expected repeater placed, got %#v", tx.Block(pos))
		}
		if !placed.Locked {
			t.Fatalf("expected placed repeater next to active side diode to have Locked=true, got %+v", placed)
		}
		if got := placed.circuitFacing(pos, tx); got != placed.Facing.Face() {
			t.Fatalf("circuitFacing = %v, want %v", got, placed.Facing.Face())
		}
	})
}
