package block_test

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

func TestZeroValueContainersDoNotPanic(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	pos := cube.Pos{0, 64, 0}

	<-w.Exec(func(tx *world.Tx) {
		var d block.Dropper
		d.AddViewer(nil, tx, pos)
		d.RemoveViewer(nil, tx, pos)
		d.BreakInfo().BreakHandler(pos, tx, nil)
		d.ScheduledTick(pos, tx, nil)

		var disp block.Dispenser
		disp.AddViewer(nil, tx, pos)
		disp.RemoveViewer(nil, tx, pos)
		disp.BreakInfo().BreakHandler(pos, tx, nil)
		disp.ScheduledTick(pos, tx, nil)

		var h block.Hopper
		h.AddViewer(nil, tx, pos)
		h.RemoveViewer(nil, tx, pos)
		h.BreakInfo().BreakHandler(pos, tx, nil)

		// Crafter firing into a zero-value container (nil inventory) must not panic.
		tx.SetBlock(pos.Side(cube.FaceEast), block.Dropper{}, nil)
		crafter := block.NewCrafter()
		crafter.Facing = cube.FaceEast
		_ = crafter.Inventory(tx, pos).SetItem(0, item.NewStack(block.Log{Wood: block.OakWood()}, 1))
		tx.SetBlock(pos, crafter, nil)
		crafter.ScheduledTick(pos, tx, nil)
	})
}

func TestZeroValueBarrelBrewingStandAndFurnaces(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	pos := cube.Pos{0, 64, 0}

	<-w.Exec(func(tx *world.Tx) {
		var br block.Barrel
		if br.Inventory(tx, pos) != nil {
			t.Fatal("zero-value barrel inventory should be nil")
		}
		br.AddViewer(nil, tx, pos)
		br.RemoveViewer(nil, tx, pos)
		br.BreakInfo().BreakHandler(pos, tx, nil)

		var bs block.BrewingStand
		bs.Tick(0, pos, tx)
		bs.BreakInfo().BreakHandler(pos, tx, nil)
		bs.AddViewer(nil, tx, pos)
		bs.RemoveViewer(nil, tx, pos)

		var f block.Furnace
		f.Tick(0, pos, tx)
		f.BreakInfo().BreakHandler(pos, tx, nil)

		var bf block.BlastFurnace
		bf.Tick(0, pos, tx)
		bf.BreakInfo().BreakHandler(pos, tx, nil)

		var sm block.Smoker
		sm.Tick(0, pos, tx)
		sm.BreakInfo().BreakHandler(pos, tx, nil)
	})
}
