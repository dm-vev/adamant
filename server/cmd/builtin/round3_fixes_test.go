package builtin

import (
	"strings"
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/player"
	"github.com/dm-vev/adamant/server/scoreboard"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestItemReplaceAndModifyUnchestedMountNoPanic(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	defer w.Close()
	replaceCmd := cmd.New("itemreplace", "", nil, itemReplaceEntityCommand{})
	modifyCmd := cmd.New("itemmodify", "", nil, itemModifyEntityCommand{})
	<-w.Exec(func(tx *world.Tx) {
		tx.AddEntity(entity.NewDonkey(world.EntitySpawnOpts{Position: mgl64.Vec3{1, 64, 0}}))

		if out := runTestCommand(replaceCmd, "@e[type=donkey] 0 minecraft:stone", tx); out.ErrorCount() == 0 {
			t.Fatal("item replace on unchested donkey should report error")
		}
		if out := runTestCommand(modifyCmd, "@e[type=donkey] 0 Renamed", tx); out.ErrorCount() == 0 {
			t.Fatal("item modify on unchested donkey should report error")
		}
	})
}

func TestExecuteStoreConditionalFailureAndNestedExecute(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	defer w.Close()

	prevServer := commandServer
	prev := map[string]cmd.Command{}
	for _, name := range []string{"execute", "time", "setblock", "scoreboard"} {
		if c, ok := cmd.ByAlias(name); ok {
			prev[name] = c
		}
	}
	defer func() {
		commandServer = prevServer
		for _, c := range prev {
			cmd.Register(c)
		}
	}()
	commandServer = executeDimensionAdapter{world: w}
	cmd.Register(cmd.New("time", "", nil, timeQueryCommand{}))
	cmd.Register(cmd.New("setblock", "", nil, setBlockCommand{}))
	cmd.Register(cmd.New("scoreboard", "", nil, scoreboardObjectiveAdd{}, scoreboardScoreSet{}, scoreboardScoreGet{}))
	execute := cmd.New("execute", "", nil, executeCommand{})
	cmd.Register(execute)

	<-w.Exec(func(tx *world.Tx) {
		_ = tx.Block(cube.Pos{0, 64, 0})
		m := tx.World().Scoreboard()
		if err := m.AddObjective("obj", "obj", scoreboard.Dummy); err != nil {
			t.Fatal(err)
		}
		if err := m.AddObjective("obj2", "obj2", scoreboard.Dummy); err != nil {
			t.Fatal(err)
		}
		src := consoleTestSource{pos: mgl64.Vec3{0, 64, 0}, out: &cmd.Output{}}

		// (a) Failing conditional before `run` must still store (false, 0).
		if err := m.SetScore("obj", "Fake", 7); err != nil {
			t.Fatal(err)
		}
		execute.Execute("store result score Fake obj if entity @e[type=pig] run setblock 0 64 0 minecraft:stone", src, tx)
		if v, ok := m.Score("obj", "Fake"); !ok || v != 0 {
			t.Fatalf("store result after failing if before run = %d/%v, want 0/true", v, ok)
		}
		if err := m.SetScore("obj", "Fake", 9); err != nil {
			t.Fatal(err)
		}
		execute.Execute("store success score Fake obj if block 0 64 0 minecraft:diamond_block run setblock 0 64 0 minecraft:stone", src, tx)
		if v, ok := m.Score("obj", "Fake"); !ok || v != 0 {
			t.Fatalf("store success after failing if block before run = %d/%v, want 0/true", v, ok)
		}

		// (b) Nested `execute ... run execute ...` must not double-fire outer storeSource
		// with the empty inner execute Output (which would overwrite the stored result with 1).
		w.SetTime(1234)
		execute.Execute("store result score Fake obj run execute store result score Fake obj2 run time query daytime", src, tx)
		if v, ok := m.Score("obj", "Fake"); !ok || v != 1234 {
			t.Fatalf("outer store result for nested execute = %d/%v, want 1234/true", v, ok)
		}
		if v, ok := m.Score("obj2", "Fake"); !ok || v != 1234 {
			t.Fatalf("inner store result for nested execute = %d/%v, want 1234/true", v, ok)
		}
		execute.Execute("store success score Fake obj run execute store success score Fake obj2 run setblock 0 400 0 minecraft:stone", src, tx)
		if v, ok := m.Score("obj", "Fake"); !ok || v != 0 {
			t.Fatalf("outer store success for failing nested execute = %d/%v, want 0/true", v, ok)
		}
		if v, ok := m.Score("obj2", "Fake"); !ok || v != 0 {
			t.Fatalf("inner store success for failing nested execute = %d/%v, want 0/true", v, ok)
		}
	})
}

func TestExecuteStorePreservesInterceptorAcrossCrossWorldPlayerSource(t *testing.T) {
	overworld := world.Config{RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	nether := world.Config{Dim: world.Nether, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	defer overworld.Close()
	defer nether.Close()

	prevServer := commandServer
	prev := map[string]cmd.Command{}
	for _, name := range []string{"execute", "time"} {
		if c, ok := cmd.ByAlias(name); ok {
			prev[name] = c
		}
	}
	defer func() {
		commandServer = prevServer
		for _, c := range prev {
			cmd.Register(c)
		}
	}()
	commandServer = executeDimensionAdapter{world: overworld, nether: nether}
	cmd.Register(cmd.New("time", "", nil, timeQueryCommand{}))
	execute := cmd.New("execute", "", nil, executeCommand{})
	cmd.Register(execute)

	playersAtLevel(t, cmd.LevelGameMaster)
	nether.SetTime(4321)
	done := make(chan struct{}, 1)
	<-overworld.Exec(func(tx *world.Tx) {
		p := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 64, 0}}.New(player.Type, player.Config{
			Name:     "StorePlayer",
			Position: mgl64.Vec3{0, 64, 0},
			GameMode: world.GameModeCreative,
		})).(*player.Player)
		m := tx.World().Scoreboard()
		if err := m.AddObjective("obj", "obj", scoreboard.Dummy); err != nil {
			t.Errorf("AddObjective: %v", err)
			return
		}
		// Wrap the real player entity with a storeSource to simulate
		// `execute store ... in nether run time query daytime`.
		stored := &storeSource{Source: p, store: func(success bool, result int) {
			if err := m.SetScore("obj", "Fake", result); err != nil {
				t.Errorf("SetScore: %v", err)
			}
			select {
			case done <- struct{}{}:
			default:
			}
		}}
		execute.Execute("in minecraft:the_nether run time query daytime", stored, tx)
	})
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for cross-world store interceptor")
	}
	var gotVal int
	var gotOK bool
	<-overworld.Exec(func(tx *world.Tx) {
		gotVal, gotOK = tx.World().Scoreboard().Score("obj", "Fake")
	})
	if !gotOK || gotVal != 4321 {
		t.Fatalf("cross-world stored result = %d/%v, want 4321/true", gotVal, gotOK)
	}
}

func TestSpreadPlayersCapsUnloadedChunkProbes(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		start := time.Now()
		dests, ok := computeSpreadPositions(tx, mgl64.Vec3{0, 64, 0}, 1, 1_000_000, -63, 1)
		elapsed := time.Since(start)
		if ok || dests != nil {
			t.Fatalf("computeSpreadPositions unexpectedly succeeded: %v", dests)
		}
		if elapsed > 2*time.Second {
			t.Fatalf("computeSpreadPositions took %v; expected fast termination via probe cap", elapsed)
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
