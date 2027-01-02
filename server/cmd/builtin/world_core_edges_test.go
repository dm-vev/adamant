package builtin

import (
	"math"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestWorldCoreNilTransaction(t *testing.T) {
	for _, c := range []cmd.Runnable{
		setBlockCommand{}, fillCommand{}, fillReplaceCommand{}, cloneCommand{}, weatherCommand{},
		difficultyCommand{}, borderCommand{}, gameruleCommand{}, seedCommand{}, summonCommand{},
		setWorldSpawnCommand{}, defaultGameModeCommand{}, locateCommand{},
	} {
		out := &cmd.Output{}
		c.Run(nil, out, nil)
		if out.Success() || out.Result() != 0 {
			t.Errorf("%T succeeded without a world", c)
		}
	}
}

func TestWorldGameRuleCommandBoxLimit(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	rule := worldTestCommand("gamerule", gameruleCommand{})
	<-w.Exec(func(tx *world.Tx) {
		if out := runTestCommand(rule, "max_block_modifications 8", tx); !out.Success() {
			t.Fatalf("set modification limit: %v", out.Errors())
		}
		if out := runTestCommand(rule, "max_block_modifications 0", tx); out.Success() {
			t.Error("zero modification limit accepted")
		}
		if out := runTestCommand(rule, "max_block_modifications", tx); out.Result() != 8 {
			t.Errorf("modification limit after refused update = %d, want 8", out.Result())
		}
		from, to := mgl64.Vec3{0, 65, 1}, mgl64.Vec3{-0.5, 64, 0}
		out := &cmd.Output{}
		lo, hi, n, ok := commandBox(tx, from, to, out)
		if !ok || n != 8 || lo != (cube.Pos{-1, 64, 0}) || hi != (cube.Pos{0, 65, 1}) {
			t.Errorf("reversed inclusive box = %v to %v, volume %d, errors %v", lo, hi, n, out.Errors())
		}
		from[0]++
		if _, _, _, ok := commandBox(tx, from, to, out); ok || out.Success() {
			t.Error("box over the configured limit was accepted")
		}
	})
	if _, ok := boxVolumeWithin(cube.Pos{}, cube.Pos{math.MaxInt32, math.MaxInt32, 3}, math.MaxInt); ok {
		t.Error("overflowing volume was accepted")
	}
}

func TestWorldBorderFailedUpdateIsAtomic(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	c := worldTestCommand("worldborder", borderCommand{})
	<-w.Exec(func(tx *world.Tx) {
		w.SetBorderSize(32, 0)
		old := w.Border()
		for _, args := range []string{
			"set NaN", "add -32", "set 10 461168601842738791", "set 10 -1",
			"damage amount Inf", "damage buffer -0.5", "warning time 2147483648",
		} {
			out := runTestCommand(c, args, tx)
			if out.Success() || w.Border() != old {
				t.Errorf("worldborder %q: errors %v, border %+v, want rejection with unchanged border", args, out.Errors(), w.Border())
			}
		}
	})
}

func TestWorldBlockCommandsCheckDestinationBeforeMove(t *testing.T) {
	w := world.Config{Dim: world.Nether, Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	set := worldTestCommand("setblock", setBlockCommand{})
	fill := worldTestCommand("fill", fillCommand{}, fillReplaceCommand{})
	clone := worldTestCommand("clone", cloneCommand{})
	<-w.Exec(func(tx *world.Tx) {
		if out := runTestCommand(fill, "1 65 1 1 64 1 minecraft:stone", tx); !out.Success() {
			t.Fatalf("prepare source: %v", out.Errors())
		}
		for _, args := range []string{"1 -1 1 minecraft:air", "1 128 1 minecraft:air", "NaN 65 1 minecraft:air", "1 65 Inf minecraft:air"} {
			if out := runTestCommand(set, args, tx); out.Success() {
				t.Errorf("setblock %q succeeded", args)
			}
		}
		// The first destination block fits, but the second is above the Nether.
		if out := runTestCommand(clone, "1 64 1 1 65 1 2 127 2 replace move", tx); out.Success() {
			t.Error("clone accepted a destination spanning the top of the dimension")
		}
		if !isAir(tx.Block(cube.Pos{2, 127, 2})) {
			t.Error("rejected clone partially wrote the destination")
		}
		for _, y := range []int{64, 65} {
			if name, _ := tx.Block(cube.Pos{1, y, 1}).EncodeBlock(); name != "minecraft:stone" {
				t.Errorf("rejected clone changed the source at y=%d to %s", y, name)
			}
		}
		if out := runTestCommand(clone, "1 64 1 1 65 1 2 126 2 replace move", tx); !out.Success() {
			t.Fatalf("clone ending at the top of the dimension: %v", out.Errors())
		}
		if !isAir(tx.Block(cube.Pos{1, 65, 1})) || isAir(tx.Block(cube.Pos{2, 127, 2})) {
			t.Error("clone did not move the top block")
		}
	})
}
