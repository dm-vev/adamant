package builtin

import (
	"strings"
	"testing"

	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/world"
)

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
