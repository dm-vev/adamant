package block

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
)

type pistonActionRecorder struct {
	world.NopViewer
	actions []PistonAction
}

func (r *pistonActionRecorder) ViewBlockAction(_ cube.Pos, a world.BlockAction) {
	if pa, ok := a.(PistonAction); ok {
		r.actions = append(r.actions, pa)
	}
}

func TestPistonEmitsPistonActionOnStartAndFinish(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	pos := cube.Pos{0, 64, 0}
	rec := &pistonActionRecorder{}
	<-w.Exec(func(tx *world.Tx) {
		l := world.NewLoader(1, w, rec)
		l.Move(tx, pos.Vec3())
		l.Load(tx, 9)
		tx.SetBlock(pos, Piston{Facing: cube.FaceEast, Sticky: true}, nil)
	})
	w.AdvanceTick()

	// Start extending.
	<-w.Exec(func(tx *world.Tx) {
		p := tx.Block(pos).(Piston)
		if !p.doMove(pos, tx, true) {
			t.Fatal("doMove extend returned false")
		}
	})
	if len(rec.actions) != 1 {
		t.Fatalf("after extend doMove: got %d PistonActions, want 1", len(rec.actions))
	}
	wantStartExtend := PistonAction{Facing: cube.FaceEast, Sticky: true, Extending: true, Finished: false}
	if rec.actions[0] != wantStartExtend {
		t.Fatalf("extend start action = %+v, want %+v", rec.actions[0], wantStartExtend)
	}

	// Finish extending.
	<-w.Exec(func(tx *world.Tx) {
		p := tx.Block(pos).(Piston)
		p.finishMove(pos, tx)
	})
	if len(rec.actions) != 2 {
		t.Fatalf("after extend finishMove: got %d PistonActions, want 2", len(rec.actions))
	}
	wantFinishExtend := PistonAction{Facing: cube.FaceEast, Sticky: true, Extending: true, Finished: true}
	if rec.actions[1] != wantFinishExtend {
		t.Fatalf("extend finish action = %+v, want %+v", rec.actions[1], wantFinishExtend)
	}

	// Start retracting.
	<-w.Exec(func(tx *world.Tx) {
		p := tx.Block(pos).(Piston)
		if !p.doMove(pos, tx, false) {
			t.Fatal("doMove retract returned false")
		}
	})
	if len(rec.actions) != 3 {
		t.Fatalf("after retract doMove: got %d PistonActions, want 3", len(rec.actions))
	}
	wantStartRetract := PistonAction{Facing: cube.FaceEast, Sticky: true, Extending: false, Finished: false}
	if rec.actions[2] != wantStartRetract {
		t.Fatalf("retract start action = %+v, want %+v", rec.actions[2], wantStartRetract)
	}

	// Finish retracting.
	<-w.Exec(func(tx *world.Tx) {
		p := tx.Block(pos).(Piston)
		p.finishMove(pos, tx)
	})
	if len(rec.actions) != 4 {
		t.Fatalf("after retract finishMove: got %d PistonActions, want 4", len(rec.actions))
	}
	wantFinishRetract := PistonAction{Facing: cube.FaceEast, Sticky: true, Extending: false, Finished: true}
	if rec.actions[3] != wantFinishRetract {
		t.Fatalf("retract finish action = %+v, want %+v", rec.actions[3], wantFinishRetract)
	}

	// Verify Blocked extension does not emit PistonAction.
	rec.actions = nil
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(pos.Side(cube.FaceEast), Bedrock{}, nil)
		p := tx.Block(pos).(Piston)
		if p.doMove(pos, tx, true) {
			t.Fatal("expected blocked doMove to return false")
		}
	})
	if len(rec.actions) != 0 {
		t.Fatalf("blocked doMove emitted %d PistonActions, want 0", len(rec.actions))
	}
}
