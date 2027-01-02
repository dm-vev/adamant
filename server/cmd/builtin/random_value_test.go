package builtin

import (
	"math"
	"testing"

	"github.com/dm-vev/adamant/server/cmd"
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
