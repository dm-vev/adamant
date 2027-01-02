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
