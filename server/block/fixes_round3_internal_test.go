package block

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

type round3ClosingViewer struct {
	ContainerViewer
	closed int
}

func (v *round3ClosingViewer) ViewSlotChange(int, item.Stack) {}
func (v *round3ClosingViewer) CloseMenu(bool)                 { v.closed++ }

func TestFixesRound3PistonDetachFurnacesAndBrewingStand(t *testing.T) {
	pos := cube.Pos{0, 64, 0}

	checkSmelter := func(name string, b world.Block, s *smelter) {
		t.Run(name, func(t *testing.T) {
			_ = s.inventory.SetItem(0, item.NewStack(item.IronIngot{}, 4))
			s.storedXP = 12
			v := &round3ClosingViewer{}
			s.AddViewer(v, nil, pos)
			detachAndClearMovedContainer(pos, b, nil, nil)
			if !s.inventory.Empty() {
				t.Fatalf("%s inventory not cleared", name)
			}
			if got := s.Experience(); got != 0 {
				t.Fatalf("%s stored XP = %d, want 0", name, got)
			}
			if len(s.viewers) != 0 || v.closed != 1 {
				t.Fatalf("%s viewers=%d closed=%d, want 0 and 1", name, len(s.viewers), v.closed)
			}
		})
	}

	f := NewFurnace(cube.North)
	checkSmelter("furnace", f, f.smelter)

	bf := NewBlastFurnace(cube.North)
	checkSmelter("blast_furnace", bf, bf.smelter)

	sm := NewSmoker(cube.North)
	checkSmelter("smoker", sm, sm.smelter)

	t.Run("brewing_stand", func(t *testing.T) {
		bs := NewBrewingStand()
		_ = bs.inventory.SetItem(0, item.NewStack(item.BlazePowder{}, 3))
		v := &round3ClosingViewer{}
		bs.AddViewer(v, nil, pos)
		detachAndClearMovedContainer(pos, bs, nil, nil)
		if !bs.inventory.Empty() {
			t.Fatal("brewing stand inventory not cleared")
		}
		if len(bs.viewers) != 0 || v.closed != 1 {
			t.Fatalf("brewing stand viewers=%d closed=%d, want 0 and 1", len(bs.viewers), v.closed)
		}
	})
}

func TestFixesRound3PistonTwoBlockPoppedNoDupe(t *testing.T) {
	var dropped []item.Stack
	typ := dispenserTestEntityType{}
	w := world.Config{
		Synchronous:     true,
		RandomTickSpeed: -1,
		Entities: world.EntityRegistryConfig{
			Item: func(opts world.EntitySpawnOpts, it any) *world.EntityHandle {
				if s, ok := it.(item.Stack); ok {
					dropped = append(dropped, s)
				}
				return opts.New(typ, dispenserTestEntityConfig{})
			},
		}.New([]world.EntityType{typ}),
	}.New()
	t.Cleanup(func() { _ = w.Close() })

	<-w.Exec(func(tx *world.Tx) {
		pistonPos := cube.Pos{0, 64, 0}
		p := Piston{Facing: cube.FaceEast, Sticky: true}
		tx.SetBlock(pistonPos, p, nil)
		tx.SetBlock(cube.Pos{1, 64, 0}, Slime{}, nil)
		tx.SetBlock(cube.Pos{1, 65, 0}, Slime{}, nil)
		tx.SetBlock(cube.Pos{2, 64, 0}, DoubleFlower{Type: RoseBush(), UpperPart: false}, nil)
		tx.SetBlock(cube.Pos{2, 65, 0}, DoubleFlower{Type: RoseBush(), UpperPart: true}, nil)

		if !p.doMove(pistonPos, tx, true) {
			t.Fatal("expected piston push to succeed")
		}
		if len(dropped) != 1 {
			t.Fatalf("piston pushed 2-block flower dropped %d items (%v), want 1", len(dropped), dropped)
		}
		df, ok := dropped[0].Item().(DoubleFlower)
		if !ok || df != (DoubleFlower{Type: RoseBush()}) {
			t.Fatalf("dropped item = %#v, want clean RoseBush", dropped[0].Item())
		}
	})
}

func TestFixesRound3BeaconIgnoresInvalidSavedEffects(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	<-w.Exec(func(tx *world.Tx) {
		pos := cube.Pos{0, 64, 0}
		b := Beacon{Primary: effect.Regeneration, Secondary: effect.Regeneration, level: 4}
		// Ensure broadcastBeaconEffects does not panic and clears invalid state cleanly.
		b.broadcastBeaconEffects(pos, tx)
	})
}
