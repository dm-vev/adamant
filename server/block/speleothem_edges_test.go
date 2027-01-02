package block

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
)

func TestSpeleothemTipSearchStaysInColumn(t *testing.T) {
	t.Parallel()
	w := newMultifaceTestWorld(t)
	w.Do(func(tx *world.Tx) {
		pos := cube.Pos{8, 64, 8}
		root := PointedDripstone{Hanging: true, Thickness: SpeleothemFrustum}
		tx.SetBlock(pos, root, nil)
		tip := pos.Side(cube.FaceDown)
		for _, invalid := range []world.Block{PointedDripstone{}, SulfurSpike{Hanging: true}, Icicle{Hanging: true}} {
			tx.SetBlock(tip, invalid, nil)
			if got, ok := speleothemFindTip(root, pos, tx, 7, false); ok {
				t.Errorf("accepted %#v at %v as a dripstone tip", invalid, got)
			}
		}
		tx.SetBlock(tip, PointedDripstone{Hanging: true, Thickness: SpeleothemTipMerge}, nil)
		for _, merged := range []bool{false, true} {
			if got, ok := speleothemFindTip(root, pos, tx, 2, merged); ok != merged || ok && got != tip {
				t.Errorf("include merged=%v: tip=%v, found=%v", merged, got, ok)
			}
		}
		bottom := cube.Pos{8, tx.Range().Min(), 8}
		d := PointedDripstone{Hanging: true}
		tx.SetBlock(bottom, d, nil)
		if speleothemTipCanGrow(d, d, tx, bottom) {
			t.Error("tip can grow below the world")
		}
	})
}

func TestDripstoneDripRequiresDryPointedTip(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		tip  world.Block
		wet  bool
	}{
		{"sulfur", SulfurSpike{Hanging: true}, false},
		{"icicle", Icicle{Hanging: true}, false},
		{"waterlogged", PointedDripstone{Hanging: true}, true},
		{"merged", PointedDripstone{Hanging: true, Thickness: SpeleothemTipMerge}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newMultifaceTestWorld(t)
			w.Do(func(tx *world.Tx) {
				water := Water{Depth: 8, Still: true}
				dripstoneCave(tx, water)
				pos, pot := cube.Pos{0, 9, 0}, cube.Pos{0, 4, 0}
				tx.SetBlock(pos, tc.tip, nil)
				if tc.wet {
					tx.SetLiquid(pos, water)
				}
				tx.SetBlock(pot, Cauldron{}, nil)
				if d, ok := tc.tip.(PointedDripstone); ok {
					dripstoneTransferFluid(d, pos, tx, 0)
					if tx.HasScheduledBlockUpdate(pot, Cauldron{}) {
						t.Error("invalid tip scheduled a drip")
					}
				}
				// A previously scheduled drop must also recheck the tip on arrival.
				Cauldron{}.ScheduledTick(pot, tx, nil)
				if got := tx.Block(pot); got != (Cauldron{}) {
					t.Errorf("invalid tip filled cauldron: %#v", got)
				}
			})
		})
	}
}

func TestDripstoneCauldronDistanceLimit(t *testing.T) {
	t.Parallel()
	for _, distance := range []int{10, 11} {
		w := newMultifaceTestWorld(t)
		w.Do(func(tx *world.Tx) {
			dripstoneCave(tx, Water{Depth: 8, Still: true})
			pos, pot := cube.Pos{0, 9, 0}, cube.Pos{0, 9 - distance, 0}
			tx.SetBlock(pot, Cauldron{}, nil)
			dripstoneTransferFluid(PointedDripstone{Hanging: true}, pos, tx, 0)
			if tx.HasScheduledBlockUpdate(pot, Cauldron{}) != (distance == 10) {
				t.Errorf("unexpected drip scheduling at distance %d", distance)
			}
			tx.SetBlock(pos.Side(cube.FaceDown), Stone{}, nil)
			Cauldron{}.ScheduledTick(pot, tx, nil)
			if got := tx.Block(pot); got != (Cauldron{}) {
				t.Errorf("drip passed through a new obstruction: %#v", got)
			}
		})
	}
}
