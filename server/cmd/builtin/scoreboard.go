package builtin

import (
	"slices"
	"strings"

	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/scoreboard"
	"github.com/dm-vev/adamant/server/world"
)

// Objective subcommands follow Java syntax: scoreboard objectives add|remove|list.
type scoreboardObjectiveAdd struct {
	gameMaster
	Objectives cmd.SubCommand       `cmd:"objectives"`
	Add        cmd.SubCommand       `cmd:"add"`
	Name       string               `cmd:"objective"`
	Criteria   scoreboardCriteria   `cmd:"criteria"`
	Display    cmd.Optional[string] `cmd:"displayName"`
}
type scoreboardObjectiveRemove struct {
	gameMaster
	Objectives cmd.SubCommand    `cmd:"objectives"`
	Remove     cmd.SubCommand    `cmd:"remove"`
	Name       objectiveNameEnum `cmd:"objective"`
}
type scoreboardObjectiveList struct {
	gameMaster
	Objectives cmd.SubCommand `cmd:"objectives"`
	List       cmd.SubCommand `cmd:"list"`
}
type scoreboardScoreSet struct {
	gameMaster
	Players   cmd.SubCommand    `cmd:"players"`
	Set       cmd.SubCommand    `cmd:"set"`
	Holder    string            `cmd:"targets"`
	Objective objectiveNameEnum `cmd:"objective"`
	Value     int               `cmd:"score"`
}
type scoreboardScoreAdd struct {
	gameMaster
	Players   cmd.SubCommand    `cmd:"players"`
	Add       cmd.SubCommand    `cmd:"add"`
	Holder    string            `cmd:"targets"`
	Objective objectiveNameEnum `cmd:"objective"`
	Value     int               `cmd:"score"`
}
type scoreboardScoreRemove struct {
	gameMaster
	Players   cmd.SubCommand    `cmd:"players"`
	Remove    cmd.SubCommand    `cmd:"remove"`
	Holder    string            `cmd:"targets"`
	Objective objectiveNameEnum `cmd:"objective"`
	Value     int               `cmd:"score"`
}
type scoreboardScoreGet struct {
	gameMaster
	Players   cmd.SubCommand    `cmd:"players"`
	Get       cmd.SubCommand    `cmd:"get"`
	Holder    string            `cmd:"target"`
	Objective objectiveNameEnum `cmd:"objective"`
}
type scoreboardScoreReset struct {
	gameMaster
	Players   cmd.SubCommand                  `cmd:"players"`
	Reset     cmd.SubCommand                  `cmd:"reset"`
	Holder    string                          `cmd:"targets"`
	Objective cmd.Optional[objectiveNameEnum] `cmd:"objective"`
}
type scoreboardScoreList struct {
	gameMaster
	Players cmd.SubCommand       `cmd:"players"`
	List    cmd.SubCommand       `cmd:"list"`
	Holder  cmd.Optional[string] `cmd:"target"`
}
type scoreboardScoreEnable struct {
	gameMaster
	Players   cmd.SubCommand    `cmd:"players"`
	Enable    cmd.SubCommand    `cmd:"enable"`
	Holder    string            `cmd:"targets"`
	Objective objectiveNameEnum `cmd:"objective"`
}
type scoreboardScoreOperation struct {
	gameMaster
	Players         cmd.SubCommand      `cmd:"players"`
	Operation       cmd.SubCommand      `cmd:"operation"`
	Target          string              `cmd:"targets"`
	TargetObjective objectiveNameEnum   `cmd:"targetObjective"`
	Operator        scoreboardOperation `cmd:"operator"`
	Source          string              `cmd:"source"`
	SourceObjective objectiveNameEnum   `cmd:"sourceObjective"`
}
type scoreboardCriteria string

func (scoreboardCriteria) Type() string { return "scoreboard_criteria" }
func (scoreboardCriteria) Options(cmd.Source) []string {
	out := make([]string, len(scoreboard.CriteriaNames))
	for i, c := range scoreboard.CriteriaNames {
		out[i] = string(c)
	}
	return out
}

type scoreboardOperation string

func (scoreboardOperation) Type() string { return "scoreboard_operation" }
func (scoreboardOperation) Options(cmd.Source) []string {
	return []string{"=", "+=", "-=", "*=", "/=", "%=", "<", ">", "><"}
}

func (c scoreboardObjectiveAdd) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	m := scoreboardModel(tx)
	if m == nil {
		o.Error("world unavailable")
		return
	}
	// Java uses the objective name as display name when none is given.
	if err := m.AddObjective(c.Name, c.Display.LoadOr(c.Name), scoreboard.Criteria(c.Criteria)); err != nil {
		o.Errorf("cannot add objective: %v", err)
		return
	}
	refreshScoreboard(tx, m)
	o.Printf("Added objective %s.", c.Name)
}
func (c scoreboardObjectiveRemove) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	m := scoreboardModel(tx)
	if m == nil {
		o.Error("world unavailable")
		return
	}
	if !m.RemoveObjective(string(c.Name)) {
		o.Error("objective not found")
		return
	}
	refreshScoreboard(tx, m)
	o.Printf("Removed objective %s.", string(c.Name))
}
func (scoreboardObjectiveList) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	m := scoreboardModel(tx)
	if m == nil {
		o.Error("world unavailable")
		return
	}
	o.Printf("Objectives: %v", m.ObjectiveNames())
}

// resolveScoreHolders resolves a Java ScoreHolderArgument across worlds via
// cmd.ForEach when spec is an @-selector, and synchronously for `*` or literal
// fake-player names.
func resolveScoreHolders(spec string, src cmd.Source, o *cmd.Output, tx *world.Tx, m *scoreboard.Model, then func(src cmd.Source, o *cmd.Output, tx *world.Tx, holders []string, err error)) {
	switch {
	case spec == "*":
		then(src, o, tx, m.Holders(), nil)
	case strings.HasPrefix(spec, "@"):
		sel, err := cmd.ParseEntities(spec, src)
		if err != nil {
			then(src, o, tx, nil, err)
			return
		}
		cmd.ForEach(src, o, tx, sel,
			func(_ *world.Tx, t cmd.Target) string {
				return cmd.ScoreHolderName(t)
			},
			func(src cmd.Source, o *cmd.Output, tx *world.Tx, rs []cmd.Result[string]) {
				names := make([]string, 0, len(rs))
				for _, r := range rs {
					if r.Value != "" {
						names = append(names, r.Value)
					}
				}
				if len(names) == 0 {
					then(src, o, tx, nil, cmd.MessageNoTargets.F())
					return
				}
				then(src, o, tx, names, nil)
			},
		)
	default:
		then(src, o, tx, []string{spec}, nil)
	}
}

func (c scoreboardScoreSet) Run(src cmd.Source, o *cmd.Output, tx *world.Tx) {
	objective := string(c.Objective)
	updateScores(src, o, tx, c.Holder, objective, func(m *scoreboard.Model, holder string) (int, error) {
		return c.Value, m.SetScore(objective, holder, c.Value)
	})
}
func (c scoreboardScoreAdd) Run(src cmd.Source, o *cmd.Output, tx *world.Tx) {
	objective := string(c.Objective)
	updateScores(src, o, tx, c.Holder, objective, func(m *scoreboard.Model, holder string) (int, error) {
		return m.AddScore(objective, holder, c.Value)
	})
}
func (c scoreboardScoreRemove) Run(src cmd.Source, o *cmd.Output, tx *world.Tx) {
	objective := string(c.Objective)
	updateScores(src, o, tx, c.Holder, objective, func(m *scoreboard.Model, holder string) (int, error) {
		return m.AddScore(objective, holder, -c.Value)
	})
}

// updateScores applies change to each holder; the result is the last value for
// one holder or the holder count, as in Java ScoreboardCommand.
func updateScores(src cmd.Source, o *cmd.Output, tx *world.Tx, spec, objective string, change func(*scoreboard.Model, string) (int, error)) {
	m := scoreboardModel(tx)
	if m == nil {
		o.Error("world unavailable")
		return
	}
	if obj, ok := m.Objective(objective); !ok {
		o.Errorf("Unknown scoreboard objective '%s'", objective)
		return
	} else if obj.Criteria != scoreboard.Dummy && obj.Criteria != scoreboard.Trigger {
		o.Errorf("That objective is read-only and cannot be set")
		return
	}
	resolveScoreHolders(spec, src, o, tx, m, func(_ cmd.Source, o *cmd.Output, tx *world.Tx, holders []string, err error) {
		if err != nil {
			o.Error(err)
			return
		}
		last := 0
		for _, holder := range holders {
			if last, err = change(m, holder); err != nil {
				o.Errorf("cannot change score: %v", err)
				return
			}
		}
		refreshScoreboard(tx, m)
		if len(holders) == 1 {
			o.SetResult(last)
			o.Printf("Set [%s] for %s to %d", objective, holders[0], last)
			return
		}
		o.SetResult(len(holders))
		o.Printf("Set [%s] for %d entities", objective, len(holders))
	})
}

func (c scoreboardScoreGet) Run(src cmd.Source, o *cmd.Output, tx *world.Tx) {
	m := scoreboardModel(tx)
	if m == nil {
		o.Error("world unavailable")
		return
	}
	objective := string(c.Objective)
	resolveScoreHolders(c.Holder, src, o, tx, m, func(_ cmd.Source, o *cmd.Output, _ *world.Tx, holders []string, err error) {
		if err != nil {
			o.Error(err)
			return
		}
		if len(holders) != 1 {
			o.Errorf("Only one entity is allowed, but the provided selector allows more than one")
			return
		}
		v, ok := m.Score(objective, holders[0])
		if !ok {
			o.Errorf("Can't get value of %s for %s; none is set", objective, holders[0])
			return
		}
		o.SetResult(v)
		o.Printf("%s has %d [%s]", holders[0], v, objective)
	})
}

func (c scoreboardScoreReset) Run(src cmd.Source, o *cmd.Output, tx *world.Tx) {
	m := scoreboardModel(tx)
	if m == nil {
		o.Error("world unavailable")
		return
	}
	objective, single := c.Objective.Load()
	resolveScoreHolders(c.Holder, src, o, tx, m, func(_ cmd.Source, o *cmd.Output, tx *world.Tx, holders []string, err error) {
		if err != nil {
			o.Error(err)
			return
		}
		for _, holder := range holders {
			if single {
				m.ResetScore(string(objective), holder)
			} else {
				m.ResetHolder(holder)
			}
		}
		refreshScoreboard(tx, m)
		o.SetResult(len(holders))
		o.Printf("Reset scores for %d entities", len(holders))
	})
}

func (c scoreboardScoreList) Run(src cmd.Source, o *cmd.Output, tx *world.Tx) {
	m := scoreboardModel(tx)
	if m == nil {
		o.Error("world unavailable")
		return
	}
	spec, ok := c.Holder.Load()
	if !ok {
		holders := m.Holders()
		o.SetResult(len(holders))
		o.Printf("There are %d tracked entities: %s", len(holders), strings.Join(holders, ", "))
		return
	}
	resolveScoreHolders(spec, src, o, tx, m, func(_ cmd.Source, o *cmd.Output, _ *world.Tx, holders []string, err error) {
		if err != nil {
			o.Error(err)
			return
		}
		for _, holder := range holders {
			scores := m.HolderScores(holder)
			names := make([]string, 0, len(scores))
			for name := range scores {
				names = append(names, name)
			}
			slices.Sort(names)
			o.SetResult(len(scores))
			o.Printf("%s has %d scores:", holder, len(scores))
			for _, name := range names {
				o.Printf("[%s]: %d", name, scores[name])
			}
		}
	})
}

func (c scoreboardScoreEnable) Run(src cmd.Source, o *cmd.Output, tx *world.Tx) {
	m := scoreboardModel(tx)
	if m == nil {
		o.Error("world unavailable")
		return
	}
	if obj, ok := m.Objective(string(c.Objective)); !ok || obj.Criteria != scoreboard.Trigger {
		o.Errorf("You can only enable trigger-objectives")
		return
	}
	objective := string(c.Objective)
	resolveScoreHolders(c.Holder, src, o, tx, m, func(_ cmd.Source, o *cmd.Output, _ *world.Tx, holders []string, err error) {
		if err != nil {
			o.Error(err)
			return
		}
		for _, holder := range holders {
			m.SetTriggerEnabledFor(objective, holder, true)
		}
		o.Printf("Enabled trigger %s for %d entities", objective, len(holders))
	})
}

func (c scoreboardScoreOperation) Run(src cmd.Source, o *cmd.Output, tx *world.Tx) {
	m := scoreboardModel(tx)
	if m == nil {
		o.Error("world unavailable")
		return
	}
	targetObj, sourceObj, op, sourceSpec := string(c.TargetObjective), string(c.SourceObjective), string(c.Operator), c.Source
	resolveScoreHolders(c.Target, src, o, tx, m, func(src cmd.Source, o *cmd.Output, tx *world.Tx, targets []string, err error) {
		if err != nil {
			o.Error(err)
			return
		}
		resolveScoreHolders(sourceSpec, src, o, tx, m, func(_ cmd.Source, o *cmd.Output, tx *world.Tx, sources []string, err error) {
			if err != nil {
				o.Error(err)
				return
			}
			for _, target := range targets {
				for _, source := range sources {
					if err := m.Operate(targetObj, target, op, sourceObj, source); err != nil {
						o.Errorf("cannot operate on scores: %v", err)
						return
					}
				}
			}
			refreshScoreboard(tx, m)
			if len(targets) == 1 {
				v, _ := m.Score(targetObj, targets[0])
				o.SetResult(v)
			}
			o.Printf("Updated [%s] for %d entities", targetObj, len(targets))
		})
	})
}
func scoreboardModel(tx *world.Tx) *scoreboard.Model {
	if tx == nil {
		return nil
	}
	return tx.World().Scoreboard()
}

func newScoreboardCommand(srv serverAdapter) cmd.Command {
	return newCommand("scoreboard", nil,
		scoreboardObjectiveAdd{},
		scoreboardObjectiveRemove{},
		scoreboardObjectiveList{},
		scoreboardSetDisplay{},
		scoreboardScoreSet{},
		scoreboardScoreAdd{},
		scoreboardScoreRemove{},
		scoreboardScoreGet{},
		scoreboardScoreReset{},
		scoreboardScoreList{},
		scoreboardScoreEnable{},
		scoreboardScoreOperation{},
	)
}
