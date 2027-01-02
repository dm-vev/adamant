package builtin

import (
	"strings"
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/world"
)

// TestPlaceTemplateRotatesAroundItsPosition checks /place template: unlike a
// structure block, it turns the template around the position given, as
// Java's PlaceCommand does, and reports unknown templates.
func TestPlaceTemplateRotatesAroundItsPosition(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	place := cmd.New("place", "", nil, placeTemplateCommand{})
	<-w.Exec(func(tx *world.Tx) {
		src := cube.Pos{0, 70, 0}
		tx.SetBlock(src, block.Stone{}, nil)
		tx.SetBlock(src.Add(cube.Pos{2, 0, 0}), block.Gold{}, nil)
		tx.SetBlock(src.Add(cube.Pos{0, 0, 1}), block.Lapis{}, nil)
		if err := w.SaveStructureTemplate("row", tx.CaptureStructure(src, [3]int{3, 1, 2}, false), false); err != nil {
			t.Fatal(err)
		}
		if out := runTestCommand(place, "template row 10 70 10 clockwise_90", tx); out.ErrorCount() != 0 {
			t.Fatalf("placing the row failed: %v", out.Errors())
		}
		// Clockwise around (10, 70, 10), +X turns into +Z and +Z into -X.
		for pos, want := range map[cube.Pos]world.Block{{10, 70, 10}: block.Stone{}, {10, 70, 12}: block.Gold{}, {9, 70, 10}: block.Lapis{}} {
			if got := tx.Block(pos); got != want {
				t.Errorf("block at %v is %T, want %T", pos, got, want)
			}
		}
		if out := runTestCommand(place, "template missing 10 70 10", tx); out.ErrorCount() == 0 {
			t.Fatal("placing a template that does not exist succeeded")
		}
	})
}

func TestPlaceTemplateChecksTransformedBoundsAndExactEdge(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	place := cmd.New("place", "", nil, placeTemplateCommand{})
	<-w.Exec(func(tx *world.Tx) {
		// Load only chunk (0, 0).
		tx.SetBlock(cube.Pos{0, 70, 0}, block.Stone{}, nil)

		// Exact 16-wide template at (0, 70, 0) fits completely in chunk (0, 0) [0..15].
		edge := world.NewStructureTemplate([3]int{16, 1, 1})
		for x := range 16 {
			edge.SetBlock(cube.Pos{x, 0, 0}, block.Stone{}, nil, nil)
		}
		if err := w.SaveStructureTemplate("edge16", edge, false); err != nil {
			t.Fatal(err)
		}
		if out := runTestCommand(place, "template edge16 0 70 0", tx); out.ErrorCount() != 0 {
			t.Fatalf("exact 16-wide template in chunk (0,0) failed: %v", out.Errors())
		}

		// 1x1x2 template rotated clockwise_90 at (0, 70, 0) extends to (-1, 70, 0),
		// which is in unloaded chunk (-1, 0).
		pair := world.NewStructureTemplate([3]int{1, 1, 2})
		pair.SetBlock(cube.Pos{0, 0, 0}, block.Stone{}, nil, nil)
		pair.SetBlock(cube.Pos{0, 0, 1}, block.Gold{}, nil, nil)
		if err := w.SaveStructureTemplate("pair_z", pair, false); err != nil {
			t.Fatal(err)
		}
		out := runTestCommand(place, "template pair_z 0 70 0 clockwise_90", tx)
		if out.ErrorCount() == 0 || !strings.Contains(out.Errors()[0].Error(), "not loaded") {
			t.Fatalf("rotated template extending into unloaded chunk (-1,0) got errors %v, want not loaded", out.Errors())
		}

		// Zero-size template at unloaded chunk must report not loaded without panicking.
		empty := world.NewStructureTemplate([3]int{0, 0, 0})
		if err := w.SaveStructureTemplate("empty_tmpl", empty, false); err != nil {
			t.Fatal(err)
		}
		out = runTestCommand(place, "template empty_tmpl 64 70 64", tx)
		if out.ErrorCount() == 0 || !strings.Contains(out.Errors()[0].Error(), "not loaded") {
			t.Fatalf("zero-size template at unloaded chunk got errors %v, want not loaded", out.Errors())
		}
	})
}
