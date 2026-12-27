package builtin

import (
	"math"
	"strings"

	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/world"
)

type timeSetValueCommand struct {
	gameMaster
	Set   cmd.SubCommand `cmd:"set"`
	Value int            `cmd:"value"`
}

type timeSetPresetCommand struct {
	gameMaster
	Set   cmd.SubCommand `cmd:"set"`
	Value timeSetPreset  `cmd:"value"`
}

type timeAddCommand struct {
	gameMaster
	Add   cmd.SubCommand `cmd:"add"`
	Value int            `cmd:"value"`
}

type timeQueryCommand struct {
	gameMaster
	Query cmd.SubCommand `cmd:"query"`
	Type  timeQueryType  `cmd:"type"`
}

type timeQueryType string

func (timeQueryType) Type() string { return "timequery" }

func (timeQueryType) Options(cmd.Source) []string {
	return []string{"daytime", "gametime", "day"}
}

func newTimeCommand() cmd.Command {
	return newCommand(
		"time",
		nil,
		timeSetValueCommand{},
		timeSetPresetCommand{},
		timeAddCommand{},
		timeQueryCommand{},
	)
}

func (t timeSetValueCommand) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	if tx == nil || tx.World() == nil {
		o.Error("world unavailable")
		return
	}
	w := tx.World()
	val := t.Value % 24000
	if val < 0 {
		val += 24000
	}
	w.SetTime(val)
	o.Printf("Set time to %d.", val)
}

func (t timeSetPresetCommand) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	if tx == nil || tx.World() == nil {
		o.Error("world unavailable")
		return
	}
	w := tx.World()
	ticks, ok := presetTimeTicks[t.Value]
	if !ok {
		o.Errort(cmd.MessageParameterInvalid, string(t.Value))
		return
	}
	w.SetTime(ticks)
	o.Printf("Set time to %d.", ticks)
}

func (t timeAddCommand) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	if tx == nil || tx.World() == nil {
		o.Error("world unavailable")
		return
	}
	w := tx.World()
	current := w.Time()
	var next int
	switch {
	case t.Value > 0 && current > math.MaxInt-t.Value:
		next = math.MaxInt
	case t.Value < 0 && current < -t.Value:
		next = 0
	default:
		next = current + t.Value
	}
	if next < 0 {
		next = 0
	}
	w.SetTime(next)
	o.Printf("Set time to %d.", next)
}

func (t timeQueryCommand) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	if tx == nil || tx.World() == nil {
		o.Error("world unavailable")
		return
	}
	w := tx.World()
	var value int
	switch strings.ToLower(string(t.Type)) {
	case "daytime":
		value = w.Time() % 24000
	case "gametime":
		value = int(w.CurrentTick())
	case "day":
		value = w.Time() / 24000
	default:
		o.Errort(cmd.MessageParameterInvalid, string(t.Type))
		return
	}
	o.SetResult(value)
	o.Printf("The time is %d", value)
}

var presetTimeTicks = map[timeSetPreset]int{
	"day":      1000,
	"noon":     6000,
	"sunset":   12000,
	"night":    13000,
	"midnight": 18000,
	"sunrise":  23000,
}
