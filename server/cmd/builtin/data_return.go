package builtin

import (
	"strings"

	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/world"
)

// ReturnCommandHandler is implemented by a command source executing a function.
// ReturnCommand ends the current function with its command result and whether it
// succeeded. RunReturnCommand executes a nested command and reports its result.
// A regular command source should not implement this interface.
type ReturnCommandHandler interface {
	ReturnCommand(result int, success bool)
	RunReturnCommand(command string) (result int, success bool)
}

type returnValueCommand struct {
	gameMaster
	Value int `cmd:"value"`
}

type returnFailCommand struct {
	gameMaster
	Fail cmd.SubCommand `cmd:"fail"`
}

type returnRunCommand struct {
	gameMaster
	Subcommand cmd.SubCommand `cmd:"run"`
	Command    cmd.Varargs    `cmd:"command"`
}

func newReturnCommand() cmd.Command {
	return newCommand(
		"return",
		nil,
		returnValueCommand{},
		returnFailCommand{},
		returnRunCommand{},
	)
}

func returnHandler(src cmd.Source) (ReturnCommandHandler, bool) {
	for src != nil {
		if h, ok := src.(ReturnCommandHandler); ok {
			return h, true
		}
		w, ok := src.(cmd.Wrapper)
		if !ok {
			break
		}
		src = w.Unwrap()
	}
	return nil, false
}

func (r returnValueCommand) Run(src cmd.Source, o *cmd.Output, _ *world.Tx) {
	h, ok := returnHandler(src)
	if !ok {
		o.Errorf("The return command can only be used while executing a function.")
		return
	}
	h.ReturnCommand(r.Value, true)
}

func (returnFailCommand) Run(src cmd.Source, o *cmd.Output, _ *world.Tx) {
	h, ok := returnHandler(src)
	if !ok {
		o.Errorf("The return command can only be used while executing a function.")
		return
	}
	h.ReturnCommand(0, false)
}

func (r returnRunCommand) Run(src cmd.Source, o *cmd.Output, _ *world.Tx) {
	h, ok := returnHandler(src)
	if !ok {
		o.Errorf("The return command can only be used while executing a function.")
		return
	}
	command := strings.TrimSpace(string(r.Command))
	if command == "" {
		o.Errorf("A command must be provided after 'return run'.")
		return
	}
	result, success := h.RunReturnCommand(command)
	h.ReturnCommand(result, success)
}
