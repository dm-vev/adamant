package builtin

import (
	"strings"
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func worldTestCommand(name string, runnables ...cmd.Runnable) cmd.Command {
	return cmd.New(name, "", nil, runnables...)
}

func TestSetBlockFillAndCloneCommands(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		_ = tx.Block(cube.Pos{1, 64, 1})
		_ = tx.Block(cube.Pos{20, 60, 20})
		setblock := worldTestCommand("setblock", setBlockCommand{})
		fill := worldTestCommand("fill", fillCommand{}, fillReplaceCommand{})
		clone := worldTestCommand("clone", cloneCommand{})
		runTestCommand(setblock, "1 64 1 minecraft:stone", tx)
		runTestCommand(fill, "2 64 1 3 64 1 minecraft:dirt", tx)
		if out := runTestCommand(clone, "1 64 1 3 64 1 8 64 8", tx); out.ErrorCount() != 0 {
			t.Fatalf("clone errors: %v", out.Errors())
		}
		for _, tc := range []struct {
			pos  cube.Pos
			name string
		}{
			{cube.Pos{1, 64, 1}, "minecraft:stone"}, {cube.Pos{2, 64, 1}, "minecraft:dirt"}, {cube.Pos{3, 64, 1}, "minecraft:dirt"},
			{cube.Pos{8, 64, 8}, "minecraft:stone"}, {cube.Pos{9, 64, 8}, "minecraft:dirt"}, {cube.Pos{10, 64, 8}, "minecraft:dirt"},
		} {
			if name, _ := tx.Block(tc.pos).EncodeBlock(); name != tc.name {
				t.Errorf("block at %v = %q, want %q", tc.pos, name, tc.name)
			}
		}
		if out := runTestCommand(clone, "1 64 1 3 64 1 2 64 1", tx); out.ErrorCount() == 0 {
			t.Fatal("normal clone accepted overlapping source and destination")
		}
		if out := runTestCommand(fill, "0 0 0 40 40 40 minecraft:stone", tx); out.ErrorCount() == 0 {
			t.Fatal("fill accepted a volume above the Java block limit")
		}
		runTestCommand(fill, "20 60 20 22 62 22 minecraft:stone hollow", tx)
		if name, _ := tx.Block(cube.Pos{21, 61, 21}).EncodeBlock(); name != "minecraft:air" {
			t.Fatalf("hollow fill interior = %s, want air", name)
		}
		if name, _ := tx.Block(cube.Pos{20, 61, 21}).EncodeBlock(); name != "minecraft:stone" {
			t.Fatalf("hollow fill shell = %s, want stone", name)
		}
		runTestCommand(fill, "20 60 20 22 62 22 minecraft:glass replace minecraft:stone", tx)
		if name, _ := tx.Block(cube.Pos{20, 61, 21}).EncodeBlock(); name != "minecraft:glass" {
			t.Fatalf("filtered replace = %s, want glass", name)
		}
	})
}

func TestRelativeAndLocalCoordinates(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		_ = tx.Block(cube.Pos{10, 65, -8})
		_ = tx.Block(cube.Pos{1, 70, 3})
		setblock := worldTestCommand("setblock", setBlockCommand{})
		out := &cmd.Output{}
		src := consoleTestSource{pos: mgl64.Vec3{10.5, 64, -5.5}, out: out}
		setblock.Execute("~ ~1 ~-2 minecraft:stone", src, tx)
		if name, _ := tx.Block(cube.Pos{10, 65, -8}).EncodeBlock(); name != "minecraft:stone" {
			t.Fatalf("relative setblock missed {10 65 -8}: %v", out.Errors())
		}
		// With zero rotation, ^ forwards is +Z and ^ left is +X, as in Java.
		ctx := cmd.WithContext(src, cmd.ExecutionContext{Position: mgl64.Vec3{0.5, 70, 0.5}})
		setblock.Execute("^1 ^ ^3 minecraft:dirt", ctx, tx)
		if name, _ := tx.Block(cube.Pos{1, 70, 3}).EncodeBlock(); name != "minecraft:dirt" {
			t.Fatalf("local setblock missed {1 70 3}: %v", out.Errors())
		}
		out = &cmd.Output{}
		setblock.Execute("^1 ~ ^3 minecraft:dirt", consoleTestSource{out: out}, tx)
		if out.ErrorCount() == 0 {
			t.Fatal("mixed local and world coordinates were accepted")
		}
	})
}

func TestWeatherAndBorderCommands(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		o := &cmd.Output{}
		(weatherCommand{Mode: "thunder"}).Run(nil, o, tx)
		if !tx.Thundering() {
			t.Fatal("thunder command did not enable thunder")
		}
		(borderCommand{Action: "set", Values: "32"}).Run(nil, o, tx)
		if got := tx.World().Border().Size; got != 32 {
			t.Fatalf("border size=%v, want 32", got)
		}
		(borderCommand{Action: "add", Values: "8 20"}).Run(nil, o, tx)
		if got := tx.World().Border(); got.Size != 32 || got.LerpTarget != 40 || got.LerpTime != 400 {
			t.Fatalf("border add transition = %+v, want size/target/time 32/40/400", got)
		}
		(borderCommand{Action: "damage", Values: "amount 1.5"}).Run(nil, o, tx)
		(borderCommand{Action: "damage", Values: "buffer 7"}).Run(nil, o, tx)
		(borderCommand{Action: "warning", Values: "distance 12"}).Run(nil, o, tx)
		(borderCommand{Action: "warning", Values: "time 30"}).Run(nil, o, tx)
		got := tx.World().Border()
		if got.DamagePerBlock != 1.5 || got.SafeZone != 7 || got.WarningBlocks != 12 || got.WarningTime != 30 {
			t.Fatalf("border settings=%+v", got)
		}
	})
}

func TestSummonCommand(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		before := tx.World().EntityCount()
		runTestCommand(worldTestCommand("summon", summonCommand{}), "minecraft:pig 0.5 64 0.5", tx)
		if got := tx.World().EntityCount(); got != before+1 {
			t.Fatalf("entity count=%d, want %d", got, before+1)
		}
	})
}

// TestSetBlockAndFillCreateBlockEntities checks placed block entity blocks get
// their own block entity, as Java's newBlockEntity gives every placed block:
// a set furnace can tick and filled furnaces do not share an inventory.
func TestSetBlockAndFillCreateBlockEntities(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		_ = tx.Block(cube.Pos{1, 64, 1})
		setblock := worldTestCommand("setblock", setBlockCommand{})
		fill := worldTestCommand("fill", fillCommand{}, fillReplaceCommand{})
		if out := runTestCommand(setblock, "1 64 1 minecraft:furnace", tx); out.ErrorCount() != 0 {
			t.Fatalf("setblock furnace: %v", out.Errors())
		}
		set := cube.Pos{1, 64, 1}
		tx.Block(set).(block.Furnace).Tick(0, set, tx)
		if out := runTestCommand(setblock, "1 64 1 minecraft:furnace", tx); out.ErrorCount() == 0 {
			t.Fatal("setblock replaced a furnace with the same furnace state")
		}

		if out := runTestCommand(fill, "3 64 1 4 64 1 minecraft:furnace", tx); out.ErrorCount() != 0 {
			t.Fatalf("fill furnace: %v", out.Errors())
		}
		a, b := cube.Pos{3, 64, 1}, cube.Pos{4, 64, 1}
		if _, err := tx.Block(a).(block.Furnace).Inventory(tx, a).AddItem(item.NewStack(item.Coal{}, 1)); err != nil {
			t.Fatal(err)
		}
		if !tx.Block(b).(block.Furnace).Inventory(tx, b).Empty() {
			t.Fatal("filled furnaces share one inventory")
		}
	})
}

// TestSetBlockShapesLikeJava checks /setblock places blocks as Java's
// BlockInput.place does: shaped by their neighbours, as a wall connecting to
// the stone beside it, but kept where shaping would leave air, so a lone
// door half or a torch in the air stays after the next ticks.
func TestSetBlockShapesParity(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	setblock := worldTestCommand("setblock", setBlockCommand{})
	door, torch, wall := cube.Pos{0, 64, 0}, cube.Pos{2, 70, 0}, cube.Pos{5, 64, 0}
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(door.Side(cube.FaceDown), block.Stone{}, nil)
		tx.SetBlock(wall.Side(cube.FaceWest), block.Stone{}, nil)
	})
	// Java updates neighbours at once; let the supports' updates run first.
	w.AdvanceTick()
	<-w.Exec(func(tx *world.Tx) {
		for _, args := range []string{
			"0 64 0 minecraft:iron_door[facing=east,half=lower]",
			"2 70 0 minecraft:torch",
			"5 64 0 minecraft:cobblestone_wall",
		} {
			if out := runTestCommand(setblock, args, tx); out.ErrorCount() != 0 {
				t.Fatalf("setblock %s: %v", args, out.Errors())
			}
		}
	})
	for range 3 {
		w.AdvanceTick()
	}
	<-w.Exec(func(tx *world.Tx) {
		if _, ok := tx.Block(door).(block.IronDoor); !ok {
			t.Fatalf("lone lower door half became %#v", tx.Block(door))
		}
		if _, ok := tx.Block(torch).(block.Torch); !ok {
			t.Fatalf("torch in the air became %#v", tx.Block(torch))
		}
		if _, props := tx.Block(wall).EncodeBlock(); props["wall_connection_type_west"] != "short" {
			t.Fatalf("wall next to stone has west connection %v, want short", props["wall_connection_type_west"])
		}
	})
}

// TestCloneCopiesBlockEntitiesAndShapes checks /clone copies a block entity's
// saved data rather than sharing it, as Java does, and places blocks with
// their shape known: a lone door half is copied and stays.
func TestCloneCopiesBlockEntitiesAndShapes(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	clone := worldTestCommand("clone", cloneCommand{})
	chest, door := cube.Pos{0, 64, 0}, cube.Pos{1, 64, 0}
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(chest, block.NewChest(), nil)
		tx.SetBlock(door.Side(cube.FaceDown), block.Stone{}, nil)
		tx.SetBlock(door.Side(cube.FaceDown).Add(cube.Pos{0, 0, 4}), block.Stone{}, nil)
	})
	w.AdvanceTick()
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlockKnownShape(door, block.IronDoor{Facing: cube.East})
		if _, err := tx.Block(chest).(block.Chest).Inventory(tx, chest).AddItem(item.NewStack(item.Coal{}, 1)); err != nil {
			t.Fatal(err)
		}
		if out := runTestCommand(clone, "0 64 0 1 64 0 0 64 4", tx); out.ErrorCount() != 0 {
			t.Fatalf("clone: %v", out.Errors())
		}
		copied := chest.Add(cube.Pos{0, 0, 4})
		if tx.Block(copied).(block.Chest).Inventory(tx, copied).Empty() {
			t.Fatal("cloned chest lost the original's items")
		}
		if _, err := tx.Block(chest).(block.Chest).Inventory(tx, chest).AddItem(item.NewStack(item.Coal{}, 1)); err != nil {
			t.Fatal(err)
		}
		if n := tx.Block(copied).(block.Chest).Inventory(tx, copied).Items()[0].Count(); n != 1 {
			t.Fatalf("cloned chest holds %d coal after the original got more, want 1", n)
		}
	})
	for range 3 {
		w.AdvanceTick()
	}
	<-w.Exec(func(tx *world.Tx) {
		if _, ok := tx.Block(door.Add(cube.Pos{0, 0, 4})).(block.IronDoor); !ok {
			t.Fatalf("cloned lone door half became %#v", tx.Block(door.Add(cube.Pos{0, 0, 4})))
		}
	})
}

func TestSetBlockAndFillAirDestroySucceed(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	defer w.Close()
	setblock := worldTestCommand("setblock", setBlockCommand{})
	fill := worldTestCommand("fill", fillCommand{}, fillReplaceCommand{})
	<-w.Exec(func(tx *world.Tx) {
		p := cube.Pos{0, 64, 0}
		tx.SetBlock(p, block.Stone{}, nil)
		out := runTestCommand(setblock, "0 64 0 minecraft:air destroy", tx)
		if out.ErrorCount() != 0 || out.Result() == 0 {
			t.Fatalf("setblock air destroy failed: errors=%v result=%d", out.Errors(), out.Result())
		}
		if !isAir(tx.Block(p)) {
			t.Fatalf("block after setblock air destroy = %v, want air", tx.Block(p))
		}
		out = runTestCommand(setblock, "0 64 0 minecraft:air destroy", tx)
		if out.ErrorCount() == 0 {
			t.Fatal("setblock air destroy on air unexpectedly succeeded")
		}

		p1, p2 := cube.Pos{2, 64, 0}, cube.Pos{3, 64, 0}
		tx.SetBlock(p1, block.Stone{}, nil)
		tx.SetBlock(p2, block.Dirt{}, nil)
		out = runTestCommand(fill, "2 64 0 3 64 0 minecraft:air destroy", tx)
		if out.ErrorCount() != 0 || out.Result() == 0 {
			t.Fatalf("fill air destroy failed: errors=%v result=%d", out.Errors(), out.Result())
		}
		if !isAir(tx.Block(p1)) || !isAir(tx.Block(p2)) {
			t.Fatalf("blocks after fill air destroy not air: %v %v", tx.Block(p1), tx.Block(p2))
		}
		if got := out.Messages()[0].String(); !strings.Contains(got, "2") {
			t.Fatalf("fill air destroy message = %q, want count 2", got)
		}
	})
}

func TestCloneMoveWaterloggedAndDryOntoWater(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	clone := worldTestCommand("clone", cloneCommand{})
	<-w.Exec(func(tx *world.Tx) {
		// Moving a waterlogged slab leaves dry air at the source.
		srcWL := cube.Pos{0, 64, 0}
		dstWL := cube.Pos{5, 64, 0}
		water := block.Water{Depth: 8, Still: true}
		slab := block.Slab{Block: block.Stone{}}
		tx.SetBlock(srcWL, slab, nil)
		tx.SetLiquid(srcWL, water)
		if out := runTestCommand(clone, "0 64 0 0 64 0 5 64 0 replace move", tx); out.ErrorCount() != 0 {
			t.Fatalf("clone move waterlogged: %v", out.Errors())
		}
		if !isAir(tx.Block(srcWL)) {
			t.Fatalf("source block after move = %v, want air", tx.Block(srcWL))
		}
		if liq, has := tx.Liquid(srcWL); has {
			t.Fatalf("source liquid after move = %v, want none", liq)
		}
		if _, has := tx.Liquid(dstWL); !has {
			t.Fatal("destination waterlogged slab lost its water")
		}

		// A dry slab stays dry when cloned onto water.
		srcDry := cube.Pos{0, 64, 2}
		dstWater := cube.Pos{5, 64, 2}
		tx.SetBlock(srcDry, slab, nil)
		tx.SetBlock(dstWater, water, nil)
		if out := runTestCommand(clone, "0 64 2 0 64 2 5 64 2", tx); out.ErrorCount() != 0 {
			t.Fatalf("clone dry onto water: %v", out.Errors())
		}
		if liq, has := tx.Liquid(dstWater); has {
			t.Fatalf("dry slab cloned onto water became waterlogged: %v", liq)
		}
	})
}

func TestWorldBorderCenterRejectsInvalidBounds(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	c := cmd.New("worldborder", "", nil, borderCommand{})
	<-w.Exec(func(tx *world.Tx) {
		w.SetBorderCenter(5, -7)
		for _, args := range []string{
			"center NaN 0",
			"center 0 Inf",
			"center 30000000 0",
			"center 0 -30000000",
		} {
			out := runTestCommand(c, args, tx)
			if out.ErrorCount() == 0 {
				t.Fatalf("worldborder %q unexpectedly succeeded", args)
			}
			b := w.Border()
			if b.CenterX != 5 || b.CenterZ != -7 {
				t.Fatalf("worldborder %q mutated center to (%v, %v)", args, b.CenterX, b.CenterZ)
			}
		}
	})
}
