package builtin

import (
	"sort"
	"strings"

	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/world"
)

type helpCommand struct {
	Command cmd.Optional[commandNameEnum] `cmd:"command"`
}

func newHelpCommand() cmd.Command {
	return newCommand("help", []string{"?"}, helpCommand{})
}

func (h helpCommand) Run(src cmd.Source, o *cmd.Output, _ *world.Tx) {
	if commandName, ok := h.Command.Load(); ok {
		name := strings.ToLower(strings.TrimPrefix(string(commandName), "/"))
		command, found := cmd.ByAlias(name)
		if !found || len(command.Runnables(src)) == 0 {
			o.Errort(cmd.MessageUnknown, name)
			return
		}
		if desc := command.Description(); desc != "" {
			if translated := command.DescriptionTranslation(); !translated.Zero() {
				o.Printt(translated)
			} else {
				o.Print(desc)
			}
		}
		for _, line := range strings.Split(command.Usage(), "\n") {
			o.Print(line)
		}
		return
	}

	commands := cmd.Commands()
	names := make([]string, 0, len(commands))
	for alias, command := range commands {
		if command.Name() != alias {
			continue
		}
		if len(command.Runnables(src)) == 0 {
			continue
		}
		names = append(names, alias)
	}
	if len(names) == 0 {
		o.Print("No commands available.")
		return
	}
	sort.Strings(names)

	o.Printf("Available commands (%d):", len(names))
	for _, name := range names {
		command, _ := cmd.ByAlias(name)
		line := "/" + name
		if desc := command.Description(); desc != "" {
			if translated := command.DescriptionTranslation(); !translated.Zero() {
				o.Printt(translated.Enc(line + " - %v"))
				continue
			}
			line += " - " + desc
		}
		o.Print(line)
	}
}
