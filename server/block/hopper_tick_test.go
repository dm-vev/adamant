package block

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

func TestHopperTransferDoesNotLoadNeighbourChunks(t *testing.T) {
	t.Parallel()
	settings := (world.NopProvider{}).Settings()
	settings.CurrentTick = 1 // World.New performs the initial tick, reaching 2.
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Provider: world.NopProvider{Set: settings}}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		if tx.CurrentTick() != 2 {
			t.Fatal("expected an even hopper transfer step")
		}
		pos := cube.Pos{15, 65, 8}
		h := NewHopper()
		h.Facing = cube.FaceEast
		below := NewHopper()
		below.Facing = cube.FaceEast
		tx.SetBlock(pos, h, nil)
		tx.SetBlock(pos.Side(cube.FaceDown), below, nil)
		if loaded, _ := tx.ChunkState(world.ChunkPos{1, 0}); loaded {
			t.Fatal("neighbour chunk was already loaded")
		}
		h.Tick(tx.CurrentTick(), pos, tx)
		if loaded, _ := tx.ChunkState(world.ChunkPos{1, 0}); loaded {
			t.Fatal("hopper transfer or recursive neighbour lookup loaded an absent chunk")
		}
	})
}

func TestHopperRecursiveTransferHonoursNativeDepthLimit(t *testing.T) {
	t.Parallel()
	settings := (world.NopProvider{}).Settings()
	settings.CurrentTick = 1
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Provider: world.NopProvider{Set: settings}}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		if tx.CurrentTick() != 2 {
			t.Fatal("expected an even hopper transfer step")
		}
		head := cube.Pos{8, 100, 8}
		for depth := 0; depth < 52; depth++ {
			pos := head.Add(cube.Pos{0, -depth, 0})
			h := NewHopper()
			h.Facing = cube.FaceWest
			if err := h.inventory.SetItem(0, item.NewStack(item.Diamond{}, 1)); err != nil {
				t.Fatal(err)
			}
			tx.SetBlock(pos, h, nil)
			tx.SetBlock(pos.Side(cube.FaceWest), NewBarrel(), nil)
		}
		tx.Block(head).(Hopper).Tick(tx.CurrentTick(), head, tx)
		// Original HopperBlockActor::tick starts with a recursion budget of
		// 50. Depth zero still processes its own actor, giving 51 visits.
		for depth, want := range map[int]int{50: 1, 51: 0} {
			pos := head.Add(cube.Pos{0, -depth, 0}).Side(cube.FaceWest)
			stack, _ := tx.Block(pos).(Barrel).Inventory(tx, pos).Item(0)
			if stack.Count() != want {
				h := tx.Block(head.Add(cube.Pos{0, -depth, 0})).(Hopper)
				t.Errorf("depth %d destination count=%d, want %d; hopper tick=%d cooldown=%d inventory=%v", depth, stack.Count(), want, h.runtime.lastTransferTick, h.TransferCooldown, h.inventory.Items())
			}
		}
		total := 0
		for depth := 0; depth < 52; depth++ {
			pos := head.Add(cube.Pos{0, -depth, 0})
			for _, p := range []cube.Pos{pos, pos.Side(cube.FaceWest)} {
				for _, stack := range tx.Block(p).(Container).Inventory(tx, p).Slots() {
					total += stack.Count()
				}
			}
		}
		if total != 52 {
			t.Fatalf("recursive transfer lost or duplicated items: %d", total)
		}
	})
}

func TestHopperTransferNotifiesSourceAndPairedChestComparators(t *testing.T) {
	t.Parallel()
	settings := (world.NopProvider{}).Settings()
	settings.CurrentTick = 1
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Provider: world.NopProvider{Set: settings}}.New()
	defer w.Close()

	hopperPos := cube.Pos{0, 65, 0}
	chestA := cube.Pos{1, 65, 0}
	chestB := cube.Pos{1, 65, 1}
	compHopper := cube.Pos{-1, 65, 0}
	compChestB := cube.Pos{2, 65, 1}

	<-w.Exec(func(tx *world.Tx) {
		for x := -2; x <= 3; x++ {
			for z := -1; z <= 2; z++ {
				tx.SetBlock(cube.Pos{x, 64, z}, Stone{}, nil)
			}
		}
		// Build a paired double chest at chestA and chestB.
		cA := NewChest()
		cB := NewChest()
		cA.Facing, cB.Facing = cube.East, cube.East
		cA.paired, cB.paired = true, true
		cA.pairX, cA.pairZ = chestB.X(), chestB.Z()
		cB.pairX, cB.pairZ = chestA.X(), chestA.Z()
		cB.inventory = cA.inventory
		tx.SetBlock(chestA, cA, nil)
		tx.SetBlock(chestB, cB, nil)

		// Put 1 diamond in hopper with a high cooldown so it doesn't auto-transfer while comparators settle (signal 1 -> 0).
		h := NewHopper()
		h.Facing = cube.FaceEast
		h.TransferCooldown = 20
		if err := h.inventory.SetItem(0, item.NewStack(item.Diamond{}, 1)); err != nil {
			t.Fatal(err)
		}
		tx.SetBlock(hopperPos, h, nil)
		tx.SetBlock(compHopper, RedstoneComparator{Facing: cube.East}, nil)
		tx.SetBlock(compChestB, RedstoneComparator{Facing: cube.West}, nil)
	})
	// Let comparators settle to initial state: hopper=1, double chest=0.
	for range 6 {
		w.AdvanceTick()
	}
	<-w.Exec(func(tx *world.Tx) {
		if got := tx.Block(compHopper).(RedstoneComparator).Output; got != 1 {
			t.Fatalf("initial hopper comparator = %d, want 1", got)
		}
		if got := tx.Block(compChestB).(RedstoneComparator).Output; got != 0 {
			t.Fatalf("initial paired chest comparator = %d, want 0", got)
		}
		// Insert from hopper into chestA (should notify hopper and paired chestB).
		h := tx.Block(hopperPos).(Hopper)
		if !h.insertItem(hopperPos, tx) {
			t.Fatal("expected insertItem into double chest to succeed")
		}
	})
	for range 6 {
		w.AdvanceTick()
	}
	<-w.Exec(func(tx *world.Tx) {
		if got := tx.Block(compHopper).(RedstoneComparator).Output; got != 0 {
			t.Fatalf("hopper comparator after insert = %d, want 0", got)
		}
		if got := tx.Block(compChestB).(RedstoneComparator).Output; got != 1 {
			t.Fatalf("paired chest comparator after insert = %d, want 1", got)
		}
	})

	// Now test extractItem from paired chest above the hopper.
	extractHopper := cube.Pos{1, 64, 0}
	extractComp := cube.Pos{0, 64, 0}
	<-w.Exec(func(tx *world.Tx) {
		eh := NewHopper()
		eh.TransferCooldown = 20
		tx.SetBlock(extractHopper, eh, nil)
		tx.SetBlock(cube.Pos{-1, 63, 0}, Stone{}, nil)
		tx.SetBlock(cube.Pos{0, 63, 0}, Stone{}, nil)
		tx.SetBlock(extractComp, RedstoneComparator{Facing: cube.East}, nil)
		h := tx.Block(extractHopper).(Hopper)
		if !h.extractItem(extractHopper, tx) {
			t.Fatal("expected extractItem from double chest to succeed")
		}
	})
	for range 6 {
		w.AdvanceTick()
	}
	<-w.Exec(func(tx *world.Tx) {
		if got := tx.Block(extractComp).(RedstoneComparator).Output; got != 1 {
			t.Fatalf("extractor hopper comparator after extract = %d, want 1", got)
		}
		if got := tx.Block(compChestB).(RedstoneComparator).Output; got != 0 {
			t.Fatalf("paired chest comparator after extract = %d, want 0", got)
		}
	})
}
