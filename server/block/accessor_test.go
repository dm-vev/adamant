package block

import (
	"reflect"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

// Restoring the original field must recover the entire value, even for
// combinations that have no palette entry (such as a vertical portal).
func TestAccessorRoundTrips(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	for _, b := range world.Blocks() {
		if v, ok := b.(HasFacing); ok {
			for _, dir := range cube.Directions() {
				got := v.WithFacing(dir).(HasFacing)
				if got.FacingDirection() != dir || !reflect.DeepEqual(got.WithFacing(v.FacingDirection()), b) {
					t.Fatalf("WithFacing(%d) did not round-trip %T", dir, b)
				}
			}
		}
		if v, ok := b.(HasAxis); ok {
			for _, axis := range cube.Axes() {
				got := v.WithAxis(axis).(HasAxis)
				if got.PillarAxis() != axis || !reflect.DeepEqual(got.WithAxis(v.PillarAxis()), b) {
					t.Fatalf("WithAxis(%d) did not round-trip %T", axis, b)
				}
			}
		}
		if v, ok := b.(HasColour); ok {
			for _, colour := range item.Colours() {
				got := v.WithColour(colour).(HasColour)
				if got.DyeColour() != colour || !reflect.DeepEqual(got.WithColour(v.DyeColour()), b) {
					t.Fatalf("WithColour(%v) did not round-trip %T", colour, b)
				}
			}
		}
	}
}

func TestAccessorColourStorage(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	// Bed colour lives in the block entity. Pane colour selects a block state.
	bed := Bed{Head: true, Occupied: true, Sleeper: &world.EntityHandle{}}
	blue := bed.WithColour(item.ColourBlue()).(Bed)
	if blue.Colour != item.ColourBlue() || blue.Sleeper != bed.Sleeper || !blue.Head || !blue.Occupied || bed.Colour != item.ColourWhite() {
		t.Fatal("WithColour changed the original bed or lost its occupied head data")
	}
	if world.BlockRuntimeID(blue) != world.BlockRuntimeID(bed) {
		t.Fatal("bed colour changed the runtime ID")
	}
	pane := StainedGlassPane{NorthConnection: true, WestConnection: true}
	dyed := pane.WithColour(item.ColourBlack()).(StainedGlassPane)
	if world.BlockRuntimeID(dyed) == world.BlockRuntimeID(pane) || !dyed.NorthConnection || !dyed.WestConnection {
		t.Fatal("pane colour must change the runtime ID and preserve connections")
	}
}

// The generated setters copy fields without validation or normalisation.
// Only a registered combination may be passed to BlockRuntimeID.
func TestAccessorRawValues(t *testing.T) {
	stairs := Stairs{UpsideDown: true}
	for _, dir := range []cube.Direction{-1, 99} {
		got := stairs.WithFacing(dir).(Stairs)
		if got.FacingDirection() != dir || got.Block != nil || !got.UpsideDown || stairs.Facing != cube.North {
			t.Fatalf("WithFacing(%d) on stairs with nil material returned %+v", dir, got)
		}
	}
	if got := (Log{Stripped: true}).WithAxis(-1).(Log); got.PillarAxis() != -1 || !got.Stripped {
		t.Fatalf("WithAxis(-1) returned %+v", got)
	}
	if got := (Candle{}).WithColour(item.ColourRed()).(Candle); got.Coloured || got.DyeColour() != item.ColourRed() {
		t.Fatalf("WithColour set the separate Coloured flag or lost the colour: %+v", got)
	}
	if got := (Ladder{legacyFacing: true}).WithFacing(cube.East).(Ladder); !got.legacyFacing || got.Facing != cube.East {
		t.Fatalf("WithFacing changed the legacy flag or lost the direction: %+v", got)
	}
}

func TestAccessorChainFallback(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	// Chain uses the state lookup sentinel and encodes as IronChain.
	for _, axis := range cube.Axes() {
		chain := (Chain{}).WithAxis(axis)
		if got, ok := world.BlockByRuntimeID(world.BlockRuntimeID(chain)); !ok || got != (IronChain{Axis: axis}) {
			t.Fatalf("Chain with axis %d looked up as %+v", axis, got)
		}
	}
}
