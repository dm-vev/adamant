package block

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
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
