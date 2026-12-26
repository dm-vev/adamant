package builtin

import (
	"math"
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/player"
	"github.com/dm-vev/adamant/server/scoreboard"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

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

func TestExecuteOutcomeNotifiesInterceptingSourceOnCrossWorldSilentFail(t *testing.T) {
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
	type storeCall struct {
		success bool
		result  int
	}
	ch := make(chan storeCall, 2)
	<-overworld.Exec(func(tx *world.Tx) {
		p := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 64, 0}}.New(player.Type, player.Config{
			Name:     "CrossWorldFailPlayer",
			Position: mgl64.Vec3{0, 64, 0},
			GameMode: world.GameModeCreative,
		})).(*player.Player)
		stored := &storeSource{Source: p, store: func(success bool, result int) {
			ch <- storeCall{success: success, result: result}
		}}
		// Cross-world hop turns storeSource into cmd.interceptingSource; silent
		// failure of `as @e[type=zombie]` must notify it with (false, 0).
		execute.Execute("in minecraft:the_nether as @e[type=zombie] run time query daytime", stored, tx)
	})
	select {
	case got := <-ch:
		if got.success || got.result != 0 {
			t.Fatalf("interceptingSource got (%v, %d), want (false, 0)", got.success, got.result)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for interceptingSource notification on cross-world silent fail")
	}
}

func TestExecuteStoreBeforeForkPreservesPassingBranchResult(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	defer w.Close()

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
	commandServer = executeDimensionAdapter{world: w}
	cmd.Register(cmd.New("time", "", nil, timeQueryCommand{}))
	execute := cmd.New("execute", "", nil, executeCommand{})
	cmd.Register(execute)

	w.SetTime(777)
	<-w.Exec(func(tx *world.Tx) {
		// Spawn both a passing entity (cow) and failing sibling (zombie) in @e.
		tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{1, 64, 1}}))
		tx.AddEntity(entity.NewZombie(world.EntitySpawnOpts{Position: mgl64.Vec3{2, 64, 2}}))

		m := tx.World().Scoreboard()
		if err := m.AddObjective("obj", "obj", scoreboard.Dummy); err != nil {
			t.Fatal(err)
		}
		src := consoleTestSource{out: &cmd.Output{}}

		// Passing branch followed by or preceded by failing sibling branch must keep 777.
		execute.Execute("store result score Fake obj as @e if entity @s[type=cow] run time query daytime", src, tx)
		if v, ok := m.Score("obj", "Fake"); !ok || v != 777 {
			t.Fatalf("store result before fork = %d/%v, want 777/true", v, ok)
		}

		// Trailing condition after fork: passing branch must keep 1.
		_ = m.SetScore("obj", "Fake", 99)
		execute.Execute("store success score Fake obj as @e if entity @s[type=cow]", src, tx)
		if v, ok := m.Score("obj", "Fake"); !ok || v != 1 {
			t.Fatalf("store success trailing condition before fork = %d/%v, want 1/true", v, ok)
		}

		// When all branches fail, store must record 0.
		_ = m.SetScore("obj", "Fake", 99)
		execute.Execute("store result score Fake obj as @e if entity @s[type=pig] run time query daytime", src, tx)
		if v, ok := m.Score("obj", "Fake"); !ok || v != 0 {
			t.Fatalf("store result when all branches fail = %d/%v, want 0/true", v, ok)
		}
	})
}

func TestExperienceCommandMaxInt32Bounds(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		p := tx.AddEntity(world.EntitySpawnOpts{}.New(player.Type, player.Config{Name: "XPMaxTarget"})).(*player.Player)
		xp := newExperienceCommand()
		if out := runTestCommand(xp, "set @a 2147483648 levels", tx); out.ErrorCount() == 0 {
			t.Fatal("xp set > MaxInt32 levels unexpectedly succeeded")
		}
		if out := runTestCommand(xp, "add @a 2147483648 levels", tx); out.ErrorCount() != 0 {
			t.Fatalf("xp add > MaxInt32 levels returned errors: %v", out.Errors())
		}
		if p.Experience() != math.MaxInt {
			t.Fatalf("xp add clamp: experience=%d, want %d", p.Experience(), math.MaxInt)
		}
	})
}

func TestTitleTimesValidationAndCrossWorldSpectateRaceFree(t *testing.T) {
	overworld := world.Config{RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	nether := world.Config{Dim: world.Nether, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	defer overworld.Close()
	defer nether.Close()

	prevServer := commandServer
	commandServer = executeDimensionAdapter{world: overworld, nether: nether}
	defer func() { commandServer = prevServer }()
	playersAtLevel(t, cmd.LevelGameMaster)

	titleCmd := newTextCommand(commandServer)
	<-overworld.Exec(func(tx *world.Tx) {
		tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 64, 0}}.New(player.Type, player.Config{
			Name:     "TitlePlayer",
			Position: mgl64.Vec3{0, 64, 0},
			GameMode: world.GameModeSpectator,
		}))
		for _, bad := range []string{
			"@a times -1 10 10",
			"@a times 10 -1 10",
			"@a times 10 10 -1",
			"@a times 2147483648 10 10",
		} {
			if out := runTestCommand(titleCmd, bad, tx); out.ErrorCount() == 0 {
				t.Fatalf("title %q unexpectedly succeeded", bad)
			}
		}
		if out := runTestCommand(titleCmd, "@a times 10 20 30", tx); out.ErrorCount() != 0 {
			t.Fatalf("title valid times returned errors: %v", out.Errors())
		}
	})

	// Cross-world spectate check under -race.
	var target *world.EntityHandle
	<-nether.Exec(func(tx *world.Tx) {
		target = tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 64, 0}})).H()
	})
	_ = target
	spec := cmd.New("spectate", "", nil, spectateCommand{})
	<-overworld.Exec(func(tx *world.Tx) {
		out := runTestCommand(spec, "@e[type=cow] TitlePlayer", tx)
		_ = out
	})
}
