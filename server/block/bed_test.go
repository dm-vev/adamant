package block

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/player/chat"
	"github.com/dm-vev/adamant/server/world"
	"github.com/google/uuid"
)

func TestBedOccupancyFollowsPairedHalf(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	footPos, headPos := cube.Pos{0, 64, 0}, cube.Pos{0, 64, 1}
	foot := Bed{Facing: cube.South, Colour: item.ColourRed()}
	head := foot
	head.Head = true
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(footPos, foot, nil)
		tx.SetBlock(headPos, head, nil)
	})
	w.AdvanceTick()
	for _, occupied := range []bool{true, false} {
		head.Occupied = occupied
		<-w.Exec(func(tx *world.Tx) { tx.SetBlock(headPos, head, nil) })
		w.AdvanceTick()
		<-w.Exec(func(tx *world.Tx) {
			got := tx.Block(footPos).(Bed)
			if got.Occupied != occupied || got.Head || got.Colour != foot.Colour || got.Sleeper != nil {
				t.Fatalf("paired bed occupancy transition lost state: %#v", got)
			}
			if tx.Block(headPos).(Bed).Occupied != occupied {
				t.Fatal("foot update reversed head occupancy")
			}
		})
	}
	<-w.Exec(func(tx *world.Tx) {
		head.Occupied = true
		tx.SetBlock(headPos, head, nil)
		head.NeighbourUpdateTick(headPos, headPos.Side(cube.FaceUp), tx)
		if !tx.Block(headPos).(Bed).Occupied {
			t.Fatal("unrelated neighbour overwrote occupied head from stale foot")
		}
	})
}

// TestBedCanonicalStateKeepsItsColour checks the Java state of a bed names
// its colour, which Bedrock keeps in the block actor, so the bed is in the
// #beds tag.
func TestBedCanonicalStateKeepsItsColour(t *testing.T) {
	t.Parallel()
	bed := Bed{Facing: cube.East, Colour: item.ColourLightBlue(), Head: true}
	state, err := world.CanonicalStateOf(bed)
	if err != nil {
		t.Fatal(err)
	}
	if state.Name != "minecraft:light_blue_bed" || state.Properties["facing"] != "east" || state.Properties["part"] != "head" {
		t.Fatalf("bed has Java state %v, want a light blue head facing east", state)
	}
	if in, err := gamedata.BlockTagContains("minecraft:beds", state.Name); err != nil || !in {
		t.Fatalf("%s is not in #beds: %v", state.Name, err)
	}
	back, err := bed.WithCanonicalState(state.Name, state.Properties)
	if err != nil || back.(Bed).Colour != bed.Colour || back.(Bed).Facing != bed.Facing || !back.(Bed).Head {
		t.Fatalf("bed state %v did not round trip: %v, %v", state, back, err)
	}
}

type testSleeper struct {
	chiseledBookshelfUser
}

func (*testSleeper) Name() string                      { return "tester" }
func (*testSleeper) UUID() uuid.UUID                   { return uuid.Nil }
func (*testSleeper) Messaget(chat.Translation, ...any) {}
func (*testSleeper) SendSleepingIndicator(int, int)    {}
func (*testSleeper) Sleep(cube.Pos)                    {}
func (*testSleeper) Sleeping() (cube.Pos, bool)        { return cube.Pos{}, false }
func (*testSleeper) Wake()                             {}

func TestBedSafeSpawnAndRespawnAnchorReturn(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Dim: world.Overworld}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		footPos, headPos := cube.Pos{0, 64, 0}, cube.Pos{0, 64, 1}
		foot := Bed{Facing: cube.South}
		head := Bed{Facing: cube.South, Head: true}
		tx.SetBlock(footPos, foot, nil)
		tx.SetBlock(headPos, head, nil)
		// Give each spawn candidate a solid floor and block its headroom.
		for x := -2; x <= 2; x++ {
			for z := -2; z <= 3; z++ {
				tx.SetBlock(cube.Pos{x, 63, z}, Stone{}, nil)
				tx.SetBlock(cube.Pos{x, 65, z}, Stone{}, nil)
			}
		}
		if pos, ok := foot.SafeSpawn(footPos, tx); ok {
			t.Fatalf("SafeSpawn accepted blocked y+1 position %v", pos)
		}
		// Glass at foot level blocks spawning even with headroom.
		tx.SetBlock(cube.Pos{1, 64, 0}, Glass{}, nil)
		tx.SetBlock(cube.Pos{1, 65, 0}, Air{}, nil)
		if pos, ok := foot.SafeSpawn(footPos, tx); ok {
			t.Fatalf("SafeSpawn accepted solid Glass at %v", pos)
		}
		// Clearing the candidate makes it safe.
		tx.SetBlock(cube.Pos{1, 64, 0}, Air{}, nil)
		if pos, ok := foot.SafeSpawn(footPos, tx); !ok || pos != (cube.Pos{1, 64, 0}) {
			t.Fatalf("SafeSpawn = (%v, %v), want ({1 64 0}, true)", pos, ok)
		}

		// An exploding anchor still counts as an activation.
		anchorPos := cube.Pos{10, 64, 0}
		tx.SetBlock(anchorPos, RespawnAnchor{Charge: 1}, nil)
		u := &testSleeper{}
		if !tx.Block(anchorPos).(RespawnAnchor).Activate(anchorPos, cube.FaceUp, tx, u, &item.UseContext{}) {
			t.Fatal("RespawnAnchor explosion in Overworld returned false")
		}
	})
}
