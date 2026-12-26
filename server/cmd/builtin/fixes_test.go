package builtin

import (
	"math"
	"strings"
	"testing"

	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/world"
)

func TestRandomValueNoOverflow(t *testing.T) {
	out := &cmd.Output{}
	(randomValue{Min: math.MinInt, Max: math.MaxInt}).Run(nil, out, nil)
	if out.ErrorCount() != 0 || out.MessageCount() != 1 {
		t.Fatalf("randomValue full range failed: errs=%v msgs=%v", out.Errors(), out.Messages())
	}
	out2 := &cmd.Output{}
	(randomValue{Min: 0, Max: math.MaxInt}).Run(nil, out2, nil)
	if out2.ErrorCount() != 0 || out2.MessageCount() != 1 {
		t.Fatalf("randomValue [0, MaxInt] failed: errs=%v msgs=%v", out2.Errors(), out2.Messages())
	}
}

func TestWorldTickAndForceloadNilTx(t *testing.T) {
	run := func(name string, fn func(*cmd.Output)) {
		t.Helper()
		o := &cmd.Output{}
		fn(o)
		if o.ErrorCount() == 0 {
			t.Errorf("%s with nil tx produced no error", name)
		}
	}
	run("tickRate", func(o *cmd.Output) { (tickRateCommand{Value: 20}).Run(nil, o, nil) })
	run("tickFreeze", func(o *cmd.Output) { (tickFreezeCommand{}).Run(nil, o, nil) })
	run("tickUnfreeze", func(o *cmd.Output) { (tickUnfreezeCommand{}).Run(nil, o, nil) })
	run("tickStep", func(o *cmd.Output) { (tickStepCommand{}).Run(nil, o, nil) })
	run("tickStepStop", func(o *cmd.Output) { (tickStepStopCommand{}).Run(nil, o, nil) })
	run("tickSprint", func(o *cmd.Output) { (tickSprintCommand{}).Run(nil, o, nil) })
	run("tickSprintStop", func(o *cmd.Output) { (tickSprintStopCommand{}).Run(nil, o, nil) })
	run("forceLoadAdd", func(o *cmd.Output) { (forceLoadAddCommand{}).Run(nil, o, nil) })
	run("forceLoadRemove", func(o *cmd.Output) { (forceLoadRemoveCommand{}).Run(nil, o, nil) })
	run("forceLoadRemoveAll", func(o *cmd.Output) { (forceLoadRemoveAllCommand{}).Run(nil, o, nil) })
	run("forceLoadQuery", func(o *cmd.Output) { (forceLoadQueryCommand{}).Run(nil, o, nil) })
}

func TestDataStorageOversizedDoesNotOverwrite(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	oversized := []byte(`{"big":"` + strings.Repeat("a", maxCommandStorageBytes) + `"}`)
	if err := w.SaveWorldData("cmd:storage:keep", oversized); err != nil {
		t.Fatal(err)
	}
	<-w.Exec(func(tx *world.Tx) {
		out := &cmd.Output{}
		dataStorageMerge(&dataCall{
			action: "merge",
			words:  []string{"merge", "storage", "keep", `{"x":1}`},
			out:    out,
			tx:     tx,
		}, dataStorageRef{namespace: "cmd:storage:keep", key: "keep", data: oversized})
		if out.ErrorCount() == 0 {
			t.Fatal("dataStorageMerge succeeded on oversized existing payload")
		}
		storeDataValueWorld(w, "keep", "x", "int", 42)
	})
	got, err := w.LoadWorldData("cmd:storage:keep")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(oversized) {
		t.Fatalf("oversized storage overwritten: len=%d, want %d", len(got), len(oversized))
	}
}
