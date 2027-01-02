package builtin

import (
	"fmt"
	"strings"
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

func TestExecuteChainDepthBoundary(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	defer w.Close()
	execute, ok := cmd.ByAlias("execute")
	if !ok {
		execute = cmd.New("execute", "", nil, executeCommand{})
		cmd.Register(execute)
	}
	<-w.Exec(func(tx *world.Tx) {
		tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{1, 64, 0}}))
		m := w.Scoreboard()
		if err := m.AddObjective("obj", "obj", scoreboard.Dummy); err != nil {
			t.Fatal(err)
		}
		// Only run execute consumes depth. The last allowed invocation must
		// retain that depth through a store, a fork and a conditional.
		prefix := strings.Repeat("run execute ", maxExecuteDepth-1) +
			"store success score Stored obj as @e if entity @s "
		for _, tc := range []struct {
			tail string
			want int
		}{
			{"if entity @s", 1},
			{"run execute if entity @s", 0},
		} {
			if err := m.SetScore("obj", "Stored", -1); err != nil {
				t.Fatal(err)
			}
			src := &spyCommandSource{}
			execute.Execute(prefix+tc.tail, src, tx)
			if src.sent != 1 {
				t.Fatalf("%q: delivered %d outputs, want 1", tc.tail, src.sent)
			}
			out := src.lastSent
			if tc.want == 0 {
				wantErr := fmt.Sprintf("Maximum execute depth (%d) reached", maxExecuteDepth)
				if errs := out.Errors(); len(errs) != 1 || errs[0].Error() != wantErr {
					t.Errorf("depth errors = %v, want %q", errs, wantErr)
				}
			}
			stored, ok := m.Score("obj", "Stored")
			if !ok || stored != tc.want || out.Result() != tc.want || out.Success() != (tc.want == 1) {
				t.Errorf("%q: stored = %d/%v, result = %d, errors = %v", tc.tail, stored, ok, out.Result(), out.Errors())
			}
		}
	})
}

func TestExecuteChainStoreConditions(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	defer w.Close()
	execute := cmd.New("execute", "", nil, executeCommand{})
	<-w.Exec(func(tx *world.Tx) {
		for x := 1; x <= 2; x++ {
			tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{float64(x), 64, 0}}))
		}
		m := w.Scoreboard()
		if err := m.AddObjective("obj", "obj", scoreboard.Dummy); err != nil {
			t.Fatal(err)
		}
		if err := m.SetScore("obj", "A", 3); err != nil {
			t.Fatal(err)
		}
		if err := m.SetScore("obj", "B", 2); err != nil {
			t.Fatal(err)
		}
		const prefix = "store result score Result obj store success score Success obj "
		const invalidLimit = "The minimum number allowed is 1"
		// Seed both destinations with -1 to distinguish an untouched
		// score from a store that explicitly wrote zero.
		for _, tc := range []struct {
			tail            string
			result, success int
			sent            int
			err             string
		}{
			{"if score A obj > B obj unless score B obj matches 3.. if entity @e", 2, 1, 1, ""},
			{"unless entity @e[type=pig]", 1, 1, 1, ""},
			{"unless entity @e[type=cow]", 0, 0, 1, "Test failed"},
			{"if score A obj = B obj if entity @e", 0, 0, 0, ""},
			{"as @e[type=pig] if entity @e", 0, 0, 0, ""},
			{"as @e[limit=0] if entity @e", -1, -1, 1, invalidLimit},
			{"positioned as @e[limit=0] if entity @e", 0, 0, 0, ""},
			{"if entity @e[limit=0] if entity @e", 0, 0, 0, ""},
			{"unless entity @e[limit=0] if entity @e", 2, 1, 1, ""},
			{"store result score @e[limit=0] obj if entity @e", 0, 0, 1, invalidLimit},
			{"if score A obj > B", -1, -1, 1, errExecuteSyntax.Error()},
			{"run", -1, -1, 1, "execute run requires a command"},
		} {
			for _, holder := range []string{"Result", "Success"} {
				if err := m.SetScore("obj", holder, -1); err != nil {
					t.Fatal(err)
				}
			}
			src := &spyCommandSource{}
			execute.Execute(prefix+tc.tail, src, tx)
			result, hasResult := m.Score("obj", "Result")
			success, hasSuccess := m.Score("obj", "Success")
			if !hasResult || !hasSuccess || result != tc.result || success != tc.success {
				t.Errorf("%q: stored (%d, %d), want (%d, %d)", tc.tail, result, success, tc.result, tc.success)
			}
			if src.sent != tc.sent {
				t.Errorf("%q: sent %d outputs, want %d", tc.tail, src.sent, tc.sent)
				continue
			}
			if tc.sent == 0 {
				continue
			}
			out := src.lastSent
			if tc.err != "" {
				if errs := out.Errors(); len(errs) != 1 || errs[0].Error() != tc.err || out.Result() != 0 {
					t.Errorf("%q: errors = %v, result = %d, want %q and 0", tc.tail, errs, out.Result(), tc.err)
				}
			} else if !out.Success() || out.Result() != tc.result {
				t.Errorf("%q: result = %d, errors = %v, want %d", tc.tail, out.Result(), out.Errors(), tc.result)
			}
		}
	})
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

func BenchmarkExecuteChainConditions(b *testing.B) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	defer w.Close()
	execute := cmd.New("execute", "", nil, executeCommand{})
	<-w.Exec(func(tx *world.Tx) {
		tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{1, 64, 0}}))
		src := executeTestSource{}
		b.ReportAllocs()
		for b.Loop() {
			execute.Execute("as @e[type=cow] at @s unless entity @e[type=pig] if entity @s", src, tx)
		}
	})
}
