package builtin

import (
	"slices"
	"sync"

	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/world"
)

// storeScope wraps a single /execute store sink with reference counting so
// that a failing sibling branch after a fork does not overwrite a passing
// branch's stored result with (false, 0). It invokes sink(false, 0) only once
// all descendant branches have completed and none reached run or a trailing
// condition.
type storeScope struct {
	mu     sync.Mutex
	active int
	ran    bool
	sink   func(success bool, result int)
}

func newStoreScope(sink func(success bool, result int)) *storeScope {
	return &storeScope{active: 1, sink: sink}
}

func (sc *storeScope) add() {
	if sc == nil {
		return
	}
	sc.mu.Lock()
	sc.active++
	sc.mu.Unlock()
}

func (sc *storeScope) markRan() {
	if sc == nil {
		return
	}
	sc.mu.Lock()
	sc.ran = true
	sc.mu.Unlock()
}

func (sc *storeScope) call(success bool, result int) {
	if sc == nil || sc.sink == nil {
		return
	}
	sc.markRan()
	sc.sink(success, result)
}

func (sc *storeScope) done() {
	if sc == nil {
		return
	}
	sc.mu.Lock()
	sc.active--
	fail := sc.active == 0 && !sc.ran
	sink := sc.sink
	sc.mu.Unlock()
	if fail && sink != nil {
		sink(false, 0)
	}
}

func addStores(stores []*storeScope) {
	for _, st := range stores {
		st.add()
	}
}

func markRanStores(stores []*storeScope) {
	for _, st := range stores {
		st.markRan()
	}
}

func doneStores(stores []*storeScope) {
	for i := len(stores) - 1; i >= 0; i-- {
		stores[i].done()
	}
}

// executeStore is `store (result|success) <destination>`: the output of what
// the chain ends in is stored.
func executeStore(s *executeStep) bool {
	baseCtx := stripExecuteEntity(s.ctx)
	eyeHeight := s.eyeHeight
	stores := slices.Clone(s.stores)
	words := slices.Clone(s.words)
	forks := s.forks
	outcome := s.outcome
	depth := s.depth
	out := s.out
	outcome.add()
	addStores(stores)
	resolveExecuteStoreSink(words[1:], s.src, s.ctx, s.out, s.tx, func(sink func(bool, int), used int, err error, nextSrc cmd.Source, nextTx *world.Tx) {
		defer outcome.done()
		defer doneStores(stores)
		if err != nil {
			outcome.markRan()
			forks.mu.Lock()
			out.Error(err)
			forks.mu.Unlock()
			return
		}
		sc := newStoreScope(sink)
		defer sc.done()
		nextStores := append(slices.Clone(stores), sc)
		executeChainStep(nextSrc, resolveExecuteCtx(baseCtx, nextTx), eyeHeight, nextStores, words[1+used:], out, nextTx, forks, depth, outcome)
	})
	return false
}
