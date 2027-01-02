package builtin

import (
	"math"
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/world"
)

func TestTimeAddPreservesDaysAndNilTx(t *testing.T) {
	for name, fn := range map[string]func(*cmd.Output){
		"setValue":  func(o *cmd.Output) { (timeSetValueCommand{Value: 100}).Run(nil, o, nil) },
		"setPreset": func(o *cmd.Output) { (timeSetPresetCommand{Value: "day"}).Run(nil, o, nil) },
		"add":       func(o *cmd.Output) { (timeAddCommand{Value: 100}).Run(nil, o, nil) },
		"query":     func(o *cmd.Output) { (timeQueryCommand{Type: "day"}).Run(nil, o, nil) },
	} {
		o := &cmd.Output{}
		fn(o)
		if o.ErrorCount() == 0 {
			t.Errorf("time %s with nil tx produced no error", name)
		}
	}

	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		w.SetTime(23000)
		o := &cmd.Output{}
		(timeAddCommand{Value: 2000}).Run(nil, o, tx)
		if o.ErrorCount() != 0 {
			t.Fatalf("time add failed: %v", o.Errors())
		}
		if got := w.Time(); got != 25000 {
			t.Fatalf("time after add = %d, want 25000 (day counter preserved)", got)
		}
		q := &cmd.Output{}
		(timeQueryCommand{Type: "day"}).Run(nil, q, tx)
		if q.Result() != 1 {
			t.Fatalf("time query day = %d, want 1", q.Result())
		}
		o = &cmd.Output{}
		(timeAddCommand{Value: -30000}).Run(nil, o, tx)
		if w.Time() != 0 {
			t.Fatalf("time after negative underflow = %d, want 0", w.Time())
		}
		o = &cmd.Output{}
		(timeAddCommand{Value: math.MaxInt}).Run(nil, o, tx)
		if w.Time() != math.MaxInt {
			t.Fatalf("time after overflow add = %d, want %d", w.Time(), math.MaxInt)
		}
		_ = time.Second
	})
}
