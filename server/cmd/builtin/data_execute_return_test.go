package builtin

import (
	"testing"

	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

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
