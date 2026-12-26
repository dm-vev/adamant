package builtin

import (
	"testing"

	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/scoreboard"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

type spyCommandSource struct {
	pos      mgl64.Vec3
	out      *cmd.Output
	sent     int
	lastSent *cmd.Output
}

func (s *spyCommandSource) Position() mgl64.Vec3 { return s.pos }
func (s *spyCommandSource) SendCommandOutput(o *cmd.Output) {
	s.sent++
	s.lastSent = o
	if s.out != nil {
		s.out.CopyFrom(o)
	}
}

type testReturnSource struct {
	pos       mgl64.Vec3
	out       *cmd.Output
	returned  bool
	retValue  int
	retOK     bool
	ranCmd    string
	runResult int
	runOK     bool
}

func (s *testReturnSource) Position() mgl64.Vec3 { return s.pos }
func (s *testReturnSource) SendCommandOutput(o *cmd.Output) {
	if s.out != nil {
		s.out.CopyFrom(o)
	}
}
func (s *testReturnSource) ReturnCommand(result int, success bool) {
	s.returned = true
	s.retValue = result
	s.retOK = success
}
func (s *testReturnSource) RunReturnCommand(command string) (int, bool) {
	s.ranCmd = command
	return s.runResult, s.runOK
}

func TestNestedExecuteEarlyTerminationDoesNotReportSuccessOne(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	defer w.Close()

	prevServer := commandServer
	prev := map[string]cmd.Command{}
	for _, name := range []string{"execute", "time", "setblock"} {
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
	execute := cmd.New("execute", "", nil, executeCommand{})
	cmd.Register(execute)

	<-w.Exec(func(tx *world.Tx) {
		tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{1, 64, 1}}))
		tx.AddEntity(entity.NewZombie(world.EntitySpawnOpts{Position: mgl64.Vec3{5, 64, 1}}))
		m := tx.World().Scoreboard()
		if err := m.AddObjective("obj", "obj", scoreboard.Dummy); err != nil {
			t.Fatal(err)
		}
		if err := m.AddObjective("obj2", "obj2", scoreboard.Dummy); err != nil {
			t.Fatal(err)
		}
		src := &spyCommandSource{pos: mgl64.Vec3{0, 64, 0}, out: &cmd.Output{}}

		cases := []struct {
			name string
			cmd  string
			init int
		}{
			{"store_result_failing_if_entity", "store result score Fake obj run execute if entity @e[type=pig] run setblock 0 64 0 minecraft:stone", 7},
			{"store_success_failing_if_entity", "store success score Fake obj run execute if entity @e[type=pig] run setblock 0 64 0 minecraft:stone", 9},
			{"store_result_failing_unless_entity", "store result score Fake obj run execute unless entity @e[type=cow] run setblock 0 64 0 minecraft:stone", 7},
			{"store_result_empty_as", "store result score Fake obj run execute as @e[type=pig] run setblock 0 64 0 minecraft:stone", 7},
			{"store_success_empty_as", "store success score Fake obj run execute as @e[type=pig] run setblock 0 64 0 minecraft:stone", 9},
			{"store_result_empty_positioned_as_bad", "store result score Fake obj run execute positioned as @e[bad=1] run setblock 0 64 0 minecraft:stone", 7},
			{"store_result_empty_on", "store result score Fake obj run execute as @e[type=cow] on vehicle run setblock 0 64 0 minecraft:stone", 7},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if err := m.SetScore("obj", "Fake", tc.init); err != nil {
					t.Fatal(err)
				}
				src.sent = 0
				src.out = &cmd.Output{}
				execute.Execute(tc.cmd, src, tx)
				if v, ok := m.Score("obj", "Fake"); !ok || v != 0 {
					t.Fatalf("%s: score = %d/%v, want 0/true", tc.name, v, ok)
				}
				if src.sent != 0 {
					t.Fatalf("%s: expected no silent error/empty output delivered, got sent=%d errs=%v res=%d", tc.name, src.sent, src.out.Errors(), src.out.Result())
				}
			})
		}

		// Double-nested store must store 0 in both objectives.
		_ = m.SetScore("obj", "Fake", 11)
		_ = m.SetScore("obj2", "Fake", 13)
		execute.Execute("store result score Fake obj run execute store result score Fake obj2 run execute if entity @e[type=pig] run setblock 0 64 0 minecraft:stone", src, tx)
		if v, ok := m.Score("obj", "Fake"); !ok || v != 0 {
			t.Fatalf("double-nested outer score = %d/%v, want 0/true", v, ok)
		}
		if v, ok := m.Score("obj2", "Fake"); !ok || v != 0 {
			t.Fatalf("double-nested middle score = %d/%v, want 0/true", v, ok)
		}

		// Mixed branches: failing zombie branch must not overwrite passing cow branch.
		w.SetTime(1234)
		_ = m.SetScore("obj", "Fake", 0)
		execute.Execute("store result score Fake obj run execute as @e if entity @s[type=cow] run time query daytime", src, tx)
		if v, ok := m.Score("obj", "Fake"); !ok || v != 1234 {
			t.Fatalf("mixed branches score = %d/%v, want 1234/true", v, ok)
		}

		// Direct silent failure must not deliver default (true, 1) Output.
		direct := &spyCommandSource{pos: mgl64.Vec3{0, 64, 0}, out: &cmd.Output{}}
		execute.Execute("if entity @e[type=pig] run setblock 0 64 0 minecraft:stone", direct, tx)
		if direct.sent != 0 {
			t.Fatalf("direct silent failing execute delivered output: sent=%d errs=%v res=%d", direct.sent, direct.out.Errors(), direct.out.Result())
		}
	})
}

func TestReturnInsideExecuteUnwrapsWrapper(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	defer w.Close()

	prev := map[string]cmd.Command{}
	for _, name := range []string{"execute", "return"} {
		if c, ok := cmd.ByAlias(name); ok {
			prev[name] = c
		}
	}
	defer func() {
		for _, c := range prev {
			cmd.Register(c)
		}
	}()
	execute := cmd.New("execute", "", nil, executeCommand{})
	ret := newReturnCommand()
	cmd.Register(execute)
	cmd.Register(ret)

	<-w.Exec(func(tx *world.Tx) {
		tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{1, 64, 1}}))

		// /execute as @e[type=cow] run return 42
		src := &testReturnSource{out: &cmd.Output{}}
		execute.Execute("as @e[type=cow] run return 42", src, tx)
		if src.out.ErrorCount() != 0 {
			t.Fatalf("return 42 inside execute errors: %v", src.out.Errors())
		}
		if !src.returned || src.retValue != 42 || !src.retOK {
			t.Fatalf("return 42 inside execute got returned=%v val=%d ok=%v, want true/42/true", src.returned, src.retValue, src.retOK)
		}

		// /execute as @e[type=cow] run return fail
		srcFail := &testReturnSource{out: &cmd.Output{}}
		execute.Execute("as @e[type=cow] run return fail", srcFail, tx)
		if srcFail.out.ErrorCount() != 0 {
			t.Fatalf("return fail inside execute errors: %v", srcFail.out.Errors())
		}
		if !srcFail.returned || srcFail.retValue != 0 || srcFail.retOK {
			t.Fatalf("return fail inside execute got returned=%v val=%d ok=%v, want true/0/false", srcFail.returned, srcFail.retValue, srcFail.retOK)
		}

		// /execute as @e[type=cow] run return run say hi
		srcRun := &testReturnSource{out: &cmd.Output{}, runResult: 7, runOK: true}
		execute.Execute("as @e[type=cow] run return run say hi", srcRun, tx)
		if srcRun.out.ErrorCount() != 0 {
			t.Fatalf("return run inside execute errors: %v", srcRun.out.Errors())
		}
		if srcRun.ranCmd != "say hi" || !srcRun.returned || srcRun.retValue != 7 || !srcRun.retOK {
			t.Fatalf("return run inside execute got cmd=%q returned=%v val=%d ok=%v", srcRun.ranCmd, srcRun.returned, srcRun.retValue, srcRun.retOK)
		}
	})
}
