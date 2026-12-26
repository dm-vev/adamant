package cmd

import (
	"fmt"
	"sync"
	"testing"
)

type leveledTestSource struct {
	testSource
	level Level
}

func (s leveledTestSource) PermissionLevel() Level { return s.level }

func TestSelectorRestrictionsAndNBTCap(t *testing.T) {
	nonOp := leveledTestSource{level: LevelAll}
	for _, sel := range []string{"@a", "@e", "@p", "@r", "@n", "@s[nbt={}]"} {
		if _, err := parseSelector(sel, nonOp); err == nil {
			t.Errorf("non-op selector %q was accepted", sel)
		}
	}
	if _, err := parseSelector("@s", nonOp); err != nil {
		t.Errorf("bare @s rejected for non-op: %v", err)
	}
	op := leveledTestSource{level: LevelGameMaster}
	if _, err := parseSelector("@e[nbt={a:1},nbt={b:2},nbt={c:3},nbt={d:4}]", op); err != nil {
		t.Errorf("4 nbt filters rejected for op: %v", err)
	}
	if _, err := parseSelector("@e[nbt={a:1},nbt={b:2},nbt={c:3},nbt={d:4},nbt={e:5}]", op); err == nil {
		t.Errorf("5 nbt filters accepted")
	}
}

func TestOutputConcurrentWrites(t *testing.T) {
	out := &Output{}
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := range 20 {
				out.Printf("msg %d-%d", i, j)
				out.Errorf("err %d-%d", i, j)
				out.SetResult(i*20 + j)
				_ = out.MessageCount()
				_ = out.ErrorCount()
				_ = out.Messages()
				_ = out.Errors()
				_ = out.Result()
				_ = out.Success()
			}
		}(i)
	}
	wg.Wait()
	if out.MessageCount() != 16*20 || out.ErrorCount() != 16*20 {
		t.Fatalf("counts = %d/%d, want %d/%d", out.MessageCount(), out.ErrorCount(), 16*20, 16*20)
	}
	cp := out.WithoutMessages()
	if cp.MessageCount() != 0 || cp.ErrorCount() != 16*20 {
		t.Fatalf("WithoutMessages counts = %d/%d", cp.MessageCount(), cp.ErrorCount())
	}
	_ = fmt.Sprint(cp.Messages())
}
