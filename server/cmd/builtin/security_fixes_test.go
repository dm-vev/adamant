package builtin

import (
	"math"
	"strings"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestComponentTextDepthAndSizeCap(t *testing.T) {
	nested := strings.Repeat(`{"extra":[`, 200) + `{"text":"x"}` + strings.Repeat(`]}`, 200)
	_ = componentText(nested)

	bigChunk := strings.Repeat("a", 4096)
	var parts []string
	for range 32 {
		parts = append(parts, `{"text":"`+bigChunk+`"}`)
	}
	bigJSON := `{"extra":[` + strings.Join(parts, ",") + `]}`
	got := componentText(bigJSON)
	if len(got) > maxComponentBytes {
		t.Fatalf("componentText output len = %d, want <= %d", len(got), maxComponentBytes)
	}
}

func TestCommandsRejectUnloadedChunks(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	setblock := worldTestCommand("setblock", setBlockCommand{})
	fill := worldTestCommand("fill", fillCommand{}, fillReplaceCommand{})
	clone := worldTestCommand("clone", cloneCommand{})
	fillbiome := worldTestCommand("fillbiome", fillBiomeCommand{})
	execute := cmd.New("execute", "", nil, executeCommand{})
	lootCmd := newLootCommand()
	dataCmd := cmd.New("data", "", nil, dataCommand{})

	<-w.Exec(func(tx *world.Tx) {
		far := world.ChunkPos{500, 500}
		cases := []struct {
			name string
			c    cmd.Command
			args string
		}{
			{"setblock", setblock, "8000 64 8000 minecraft:stone"},
			{"fill", fill, "8000 64 8000 8001 64 8001 minecraft:stone"},
			{"clone", clone, "8000 64 8000 8001 64 8001 8005 64 8005"},
			{"fillbiome", fillbiome, "8000 64 8000 8001 64 8001 minecraft:plains"},
			{"execute_if_block", execute, "if block 8000 64 8000 minecraft:air"},
			{"execute_if_biome", execute, "if biome 8000 64 8000 minecraft:plains"},
			{"execute_if_blocks", execute, "if blocks 8000 64 8000 8000 64 8000 8001 64 8001 all"},
			{"loot_insert", lootCmd, "insert 8000 64 8000 loot minecraft:chests/simple_dungeon"},
			{"data_block", dataCmd, "get block 8000 64 8000"},
		}
		for _, tc := range cases {
			out := runTestCommand(tc.c, tc.args, tx)
			if out.ErrorCount() == 0 {
				t.Errorf("%s unexpectedly succeeded on unloaded chunk", tc.name)
			}
			if tx.ChunkLoaded(far) {
				t.Fatalf("%s synchronously loaded chunk %v", tc.name, far)
			}
		}
	})
}

func TestExecuteCumulativeForkBudgetAndNilOutput(t *testing.T) {
	forks := &executeForks{limit: 4}
	if !forks.admit(nil, 10, 2) {
		t.Fatal("first admit(nil) failed")
	}
	if forks.admit(nil, 8, 2) {
		t.Fatal("cumulative admit across stages exceeded limit")
	}
	if !forks.isExceeded() {
		t.Fatal("forks.isExceeded() = false after exceeding limit")
	}

	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	defer w.Close()
	const probe = "_execute_cum_fork_probe_"
	cmd.Register(cmd.New(probe, "probe", nil, forkCountProbe{}))
	execute := cmd.New("execute", "", nil, executeCommand{})
	<-w.Exec(func(tx *world.Tx) {
		for i := range 3 {
			tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{float64(i), 64, 0}}))
		}
		if err := tx.World().SetGameRule("max_command_forks", 5); err != nil {
			t.Fatal(err)
		}
		forkCountProbeRuns = 0
		out := runTestCommand(execute, "as @e[type=cow] as @e[type=cow] run "+probe, tx)
		if out.ErrorCount() == 0 || forkCountProbeRuns >= 9 {
			t.Fatalf("cumulative fork budget did not trigger: runs=%d errs=%v", forkCountProbeRuns, out.Errors())
		}
	})
}

func TestCommandNumberAndCoordinateBounds(t *testing.T) {
	if _, err := cmd.ParseNumber("100000000000000000", 64); err == nil {
		t.Fatal("ParseNumber accepted number > 1e15")
	}
	if _, err := cmd.ResolveCoordinates([]string{"40000000", "64", "0"}, nil); err == nil {
		t.Fatal("ResolveCoordinates accepted coordinate > 30_000_000")
	}
	if _, ok := posAddNoOverflow(cube.Pos{math.MaxInt - 1, 64, 0}, cube.Pos{5, 0, 0}); ok {
		t.Fatal("posAddNoOverflow accepted overflowing int addition")
	}
	if got, ok := posAddNoOverflow(cube.Pos{-17, 64, -1}, cube.Pos{2, 0, 2}); !ok || got != (cube.Pos{-15, 64, 1}) {
		t.Fatalf("posAddNoOverflow negative = %v/%v, want (-15,64,1)/true", got, ok)
	}

	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		// Negative coordinate chunk math: -1 >> 4 == -1, -17 >> 4 == -2.
		if chunksLoaded(tx, cube.Pos{-8000, 64, -8000}, cube.Pos{-7999, 64, -7999}) {
			t.Fatal("chunksLoaded returned true for unloaded negative chunk")
		}
		// Out-of-int32 chunk coordinates must be rejected instead of wrapping.
		if chunksLoaded(tx, cube.Pos{1 << 36, 64, 0}, cube.Pos{1 << 36, 64, 0}) {
			t.Fatal("chunksLoaded wrapped out-of-int32 chunk coordinate")
		}
		if chunksLoaded(tx, cube.Pos{10, 64, 0}, cube.Pos{-10, 64, 0}) {
			t.Fatal("chunksLoaded accepted inverted X range")
		}
	})
}
