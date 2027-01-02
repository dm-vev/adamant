package builtin

import (
	"strings"
	"sync"

	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/player/chat"
	"github.com/dm-vev/adamant/server/world"
)

// executeStep is one branch of an execute chain as its modifiers work on it:
// the source and the context they narrow and the words that are left of the
// chain. A modifier takes the words it needs off the front of words.
type executeStep struct {
	src       cmd.Source
	ctx       cmd.ExecutionContext
	eyeHeight float64
	stores    []*storeScope
	words     []string
	out       *cmd.Output
	tx        *world.Tx
	forks     *executeForks
	outcome   *executeOutcome
	depth     int
}

// executeOutcome tracks whether an /execute invocation ran any branch (via run
// or a trailing condition) or recorded output. When all branches terminate
// silently without producing output, it suppresses the empty default-success
// Output and notifies enclosing output interceptors with a failed zero-result
// Output.
type executeOutcome struct {
	mu     sync.Mutex
	active int
	ran    bool
	src    cmd.Source
	out    *cmd.Output
}

func (o *executeOutcome) add() {
	if o == nil {
		return
	}
	o.mu.Lock()
	o.active++
	o.mu.Unlock()
}

func (o *executeOutcome) markRan() {
	if o == nil {
		return
	}
	o.mu.Lock()
	o.ran = true
	o.mu.Unlock()
}

func (o *executeOutcome) done() {
	if o == nil {
		return
	}
	o.mu.Lock()
	o.active--
	finish := o.active == 0 && !o.ran
	out, src := o.out, o.src
	o.mu.Unlock()
	if !finish {
		return
	}
	if out != nil {
		out.SuppressEmpty()
	}
	failed := &cmd.Output{}
	failed.Error("execute failed")
	for src != nil {
		if ic, ok := src.(interface{ OnCommandOutput(*cmd.Output) }); ok {
			ic.OnCommandOutput(failed)
		}
		w, ok := src.(cmd.Wrapper)
		if !ok {
			break
		}
		src = w.Unwrap()
	}
}

// executeModifier works on the step at the keyword that is the first of its
// words, as one of Java's execute subcommands does. It reports whether the
// chain goes on with the words and the context the step has now: false means
// the modifier ran or scheduled the rest of the chain, or failed, and this
// loop ends.
type executeModifier func(s *executeStep) bool

// executeModifiers are the modifiers of the chain by keyword. They are set in
// init, as the chain they run for each branch looks them up.
var executeModifiers map[string]executeModifier

func init() {
	executeModifiers = map[string]executeModifier{
		"as":         executeAs,
		"at":         executeAt,
		"positioned": executePositioned,
		"rotated":    executeRotated,
		"facing":     executeFacing,
		"align":      executeAlign,
		"anchored":   executeAnchored,
		"in":         executeIn,
		"on":         executeOn,
		"summon":     executeSummon,
		"store":      executeStore,
		"if":         func(s *executeStep) bool { return executeConditional(s, false) },
		"unless":     func(s *executeStep) bool { return executeConditional(s, true) },
		"run":        executeRun,
	}
}

// executeChain evaluates the remaining modifiers for one context branch.
// The caller must supply a tx belonging to ctx.World.
func executeChain(src cmd.Source, ctx cmd.ExecutionContext, eyeHeight float64, stores []*storeScope, words []string, out *cmd.Output, tx *world.Tx, forks *executeForks) {
	executeChainDepth(src, ctx, eyeHeight, stores, words, out, tx, forks, 0)
}

func executeChainDepth(src cmd.Source, ctx cmd.ExecutionContext, eyeHeight float64, stores []*storeScope, words []string, out *cmd.Output, tx *world.Tx, forks *executeForks, depth int) {
	outcome := &executeOutcome{src: src, out: out, active: 1}
	defer outcome.done()
	executeChainStep(src, ctx, eyeHeight, stores, words, out, tx, forks, depth, outcome)
}

func executeChainStep(src cmd.Source, ctx cmd.ExecutionContext, eyeHeight float64, stores []*storeScope, words []string, out *cmd.Output, tx *world.Tx, forks *executeForks, depth int, outcome *executeOutcome) {
	if forks.isExceeded() {
		return
	}
	s := &executeStep{src: src, ctx: ctx, eyeHeight: eyeHeight, stores: stores, words: words, out: out, tx: tx, forks: forks, outcome: outcome, depth: depth}
	for len(s.words) > 0 {
		if forks.isExceeded() {
			return
		}
		modifier, ok := executeModifiers[s.words[0]]
		if !ok {
			s.errorf("Unknown execute subcommand '%s'", s.words[0])
			return
		}
		if !modifier(s) {
			return
		}
	}
	s.error("execute chain must end in run or a condition")
}

// at is the source with the context of the step.
func (s *executeStep) at() cmd.Source { return cmd.WithContext(s.src, s.ctx) }

func (s *executeStep) markRan() { s.outcome.markRan() }

func (s *executeStep) suppressEmpty() {
	if s.out != nil {
		s.out.SuppressEmpty()
	}
}

func (s *executeStep) error(err any) {
	s.markRan()
	markRanStores(s.stores)
	s.forks.mu.Lock()
	s.out.Error(err)
	s.forks.mu.Unlock()
}

func (s *executeStep) errorf(format string, a ...any) {
	s.markRan()
	markRanStores(s.stores)
	s.forks.mu.Lock()
	s.out.Errorf(format, a...)
	s.forks.mu.Unlock()
}

func (s *executeStep) errort(t chat.Translation, a ...any) {
	s.markRan()
	markRanStores(s.stores)
	s.forks.mu.Lock()
	s.out.Errort(t, a...)
	s.forks.mu.Unlock()
}

func (s *executeStep) printf(format string, a ...any) {
	s.markRan()
	s.forks.mu.Lock()
	s.out.Printf(format, a...)
	s.forks.mu.Unlock()
}

func (s *executeStep) setResult(v int) {
	s.markRan()
	s.forks.mu.Lock()
	s.out.SetResult(v)
	s.forks.mu.Unlock()
}

// executeRun is `run <command>`: the command runs in the context world's
// transaction with the context and store interceptors of the step.
func executeRun(s *executeStep) bool {
	if len(s.words) < 2 {
		s.error("execute run requires a command")
		return false
	}
	command, ok := cmd.ByAlias(strings.TrimPrefix(s.words[1], "/"))
	if !ok {
		s.errort(cmd.MessageUnknown, s.words[1])
		return false
	}
	line := strings.Join(s.words[2:], " ")
	runSrc := s.src
	for _, st := range s.stores {
		runSrc = &storeSource{Source: runSrc, store: st.sink}
	}
	runSrc = executeStateSource{Source: runSrc, forks: s.forks, depth: s.depth + 1}
	s.markRan()
	markRanStores(s.stores)
	s.suppressEmpty()
	command.Execute(line, cmd.WithContext(runSrc, s.ctx), s.tx)
	return false
}
