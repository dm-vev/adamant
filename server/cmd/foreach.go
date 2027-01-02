package cmd

import (
	"errors"
	"strings"
	"sync/atomic"

	"github.com/dm-vev/adamant/server/world"
)

const errUnexpectedCommand = "An unexpected error occurred trying to execute that command"

// ForEach resolves sel as src sees it, runs each once per target, in a
// transaction of the world the target is in, and then runs then once, with
// what each returned in the order of the selection.
//
// If every target is in the world of tx, all of it happens before ForEach
// returns, and the output of the command is sent as that of any command.
// Otherwise ForEach returns at once: each runs on the owners of the other
// worlds, then runs later in a new transaction of the world of tx, and the
// output is sent after it. Nothing waits.
//
// each must use only tx and t and the values it captured. It must not
// capture src, o, the transaction of the command, or an entity.
// After calling ForEach, Run must return without using o: what follows
// belongs in then.
func ForEach[R any](
	src Source, o *Output, tx *world.Tx, sel Selector,
	each func(tx *world.Tx, t Target) R,
	then func(src Source, o *Output, tx *world.Tx, results []Result[R]),
) {
	s := forEachSelector(sel)
	if s == nil {
		if then != nil {
			then(src, o, tx, nil)
		}
		return
	}
	ctxWorld := contextWorld(src, tx)
	if tx == nil && ctxWorld == nil {
		if then != nil {
			then(src, o, nil, nil)
		}
		return
	}
	switch s.scope() {
	case scopeSelf:
		forEachSelf(src, o, tx, ctxWorld, s, each, then)
	case scopeNamed:
		forEachNamed(src, o, tx, ctxWorld, s, each, then)
	case scopeWorld:
		forEachWorld(src, o, tx, ctxWorld, s, each, then)
	case scopePlayers:
		forEachPlayers(src, o, tx, ctxWorld, s, each, then)
	default:
		forEachEntities(src, o, tx, ctxWorld, s, each, then)
	}
}

func forEachSelector(sel Selector) *entitySelector {
	// The selector methods have value receivers, so calling one through
	// a nil pointer would panic before the method runs.
	switch sel {
	case nil, (*Players)(nil), (*OnePlayer)(nil), (*Entities)(nil), (*OneEntity)(nil):
		return nil
	}
	s := sel.selector()
	// A quoted empty name has no selector kind, name or UUID. Letting it
	// fall through to the player scope would select the first player.
	if s != nil && s.kind == 0 && s.name == "" && !s.hasUUID {
		return nil
	}
	return s
}

// InWorld runs fn in a transaction of target. If tx already belongs to target
// (or target is nil), fn runs synchronously before InWorld returns. Otherwise
// InWorld holds o, schedules fn on target's owner without waiting, and
// delivers o once fn and any nested ForEach/InWorld calls it started complete.
func InWorld(src Source, o *Output, tx *world.Tx, target *world.World, fn func(src Source, o *Output, tx *world.Tx)) {
	if target == nil || (tx != nil && tx.World() == target) {
		fn(src, o, tx)
		return
	}
	ref := captureSource(src)
	o.acquire(src)
	var released atomic.Bool
	task := target.Do(func(rtx *world.Tx) {
		resolved := ref.resolve(rtx)
		fn(resolved, o, rtx)
		if released.CompareAndSwap(false, true) {
			o.release(rtx, resolved)
		}
	})
	task.OnDone(func(err error) {
		if !released.CompareAndSwap(false, true) {
			return
		}
		if errors.Is(err, world.ErrWorldClosed) {
			o.abort()
			return
		}
		if errors.Is(err, world.ErrTaskPanicked) {
			o.Error(errUnexpectedCommand)
		}
		o.release(nil, ref.resolve(nil))
	})
}

// contextWorld returns the execution world of src, falling back to tx's world.
func contextWorld(src Source, tx *world.Tx) *world.World {
	if ec, ok := ExecutionContextOf(src); ok && ec.World != nil {
		return ec.World
	}
	if tx != nil {
		return tx.World()
	}
	return nil
}

// evalTarget reads the target's display name and handle before invoking each,
// so commands that kill or despawn the target still report its name.
func evalTarget[R any](tx *world.Tx, t Target, each func(*world.Tx, Target) R) Result[R] {
	name := targetDisplayName(t)
	h := targetHandle(t)
	return Result[R]{Name: name, Handle: h, Value: each(tx, t)}
}

// evalLocalTargets filters, sorts, limits and evaluates local targets synchronously.
func evalLocalTargets[R any](tx *world.Tx, s *entitySelector, candidates []Target, each func(*world.Tx, Target) R) []Result[R] {
	matched := make([]Target, 0, len(candidates))
	for _, t := range candidates {
		if s.matchesTarget(tx, t) {
			matched = append(matched, t)
		}
	}
	chosen := s.sortAndLimitTargets(matched)
	results := make([]Result[R], len(chosen))
	for i, t := range chosen {
		results[i] = evalTarget(tx, t, each)
	}
	return results
}

func forEachSelf[R any](
	src Source, o *Output, tx *world.Tx, ctxWorld *world.World, s *entitySelector,
	each func(*world.Tx, Target) R,
	then func(Source, *Output, *world.Tx, []Result[R]),
) {
	if ec, ok := ExecutionContextOf(src); ok {
		h := ec.EntityHandle()
		if h == nil {
			if then != nil {
				then(src, o, tx, nil)
			}
			return
		}
		if live, ok := handleEntityInTx(h, tx); ok {
			var results []Result[R]
			if s.matchesTarget(tx, live) {
				results = []Result[R]{evalTarget(tx, live, each)}
			}
			if then != nil {
				then(src, o, tx, results)
			}
			return
		}
		forEachSingleHandle(src, o, ctxWorld, h, s, each, then)
		return
	}
	self, ok := executor(src)
	if !ok || self == nil {
		if then != nil {
			then(src, o, tx, nil)
		}
		return
	}
	if e, ok := self.(world.Entity); ok {
		h := e.H()
		if live, ok := handleEntityInTx(h, tx); ok {
			var results []Result[R]
			if s.matchesTarget(tx, live) {
				results = []Result[R]{evalTarget(tx, live, each)}
			}
			if then != nil {
				then(src, o, tx, results)
			}
			return
		}
		forEachSingleHandle(src, o, ctxWorld, h, s, each, then)
		return
	}
	var results []Result[R]
	if s.matchesTarget(tx, self) {
		results = []Result[R]{evalTarget(tx, self, each)}
	}
	if then != nil {
		then(src, o, tx, results)
	}
}

func forEachNamed[R any](
	src Source, o *Output, tx *world.Tx, ctxWorld *world.World, s *entitySelector,
	each func(*world.Tx, Target) R,
	then func(Source, *Output, *world.Tx, []Result[R]),
) {
	if s.hasUUID {
		forEachUUID(src, o, tx, ctxWorld, s, each, then)
		return
	}
	if w, ok := installedWorlds(); ok {
		h, found := w.PlayerByName(s.name)
		if !found || h == nil {
			if then != nil {
				then(src, o, tx, nil)
			}
			return
		}
		if e, ok := handleEntityInTx(h, tx); ok {
			var results []Result[R]
			if s.matchesTarget(tx, e) {
				results = []Result[R]{evalTarget(tx, e, each)}
			}
			if then != nil {
				then(src, o, tx, results)
			}
			return
		}
		forEachSingleHandle(src, o, ctxWorld, h, s, each, then)
		return
	}
	var results []Result[R]
	if tx != nil {
		for p := range tx.Players() {
			if named, ok := p.(NamedTarget); ok && strings.EqualFold(named.Name(), s.name) {
				if s.matchesTarget(tx, p) {
					results = []Result[R]{evalTarget(tx, p, each)}
				}
				break
			}
		}
	}
	if then != nil {
		then(src, o, tx, results)
	}
}

func forEachUUID[R any](
	src Source, o *Output, tx *world.Tx, ctxWorld *world.World, s *entitySelector,
	each func(*world.Tx, Target) R,
	then func(Source, *Output, *world.Tx, []Result[R]),
) {
	if tx != nil {
		for e := range tx.Entities() {
			if e.H().UUID() == s.entityUUID {
				var results []Result[R]
				if s.matchesTarget(tx, e) {
					results = []Result[R]{evalTarget(tx, e, each)}
				}
				if then != nil {
					then(src, o, tx, results)
				}
				return
			}
		}
	}
	w, ok := installedWorlds()
	if !ok {
		if then != nil {
			then(src, o, tx, nil)
		}
		return
	}
	var remote []*world.World
	for _, rw := range w.Worlds() {
		if tx == nil || rw != tx.World() {
			remote = append(remote, rw)
		}
	}
	if len(remote) == 0 {
		if then != nil {
			then(src, o, tx, nil)
		}
		return
	}
	ref := captureSource(src)
	o.acquire(src)
	j := newJoiner(func(items []orderedResult[R], timedOut int, panicked bool) {
		finishAsync(ctxWorld, ref, o, unwrapOrdered(items), timedOut, panicked, then)
	})
	for idx, rw := range remote {
		j.spawn(rw.Name(), 1, func() *world.Task {
			return rw.Do(func(rtx *world.Tx) {
				for e := range rtx.Entities() {
					if e.H().UUID() == s.entityUUID {
						if s.matchesTarget(rtx, e) {
							j.record(orderedResult[R]{worldIdx: idx, res: evalTarget(rtx, e, each)})
						}
						return
					}
				}
			})
		})
	}
	j.ready(getCrossWorldTimeout())
}

func forEachSingleHandle[R any](
	src Source, o *Output, ctxWorld *world.World, h *world.EntityHandle, s *entitySelector,
	each func(*world.Tx, Target) R,
	then func(Source, *Output, *world.Tx, []Result[R]),
) {
	ref := captureSource(src)
	o.acquire(src)
	j := newJoiner(func(items []orderedResult[R], timedOut int, panicked bool) {
		finishAsync(ctxWorld, ref, o, unwrapOrdered(items), timedOut, panicked, then)
	})
	j.spawn(handleWorldName(h), 1, func() *world.Task {
		return h.Do(func(rtx *world.Tx, e world.Entity) {
			if s.matchesTarget(rtx, e) {
				j.record(orderedResult[R]{res: evalTarget(rtx, e, each)})
			}
		})
	})
	j.ready(getCrossWorldTimeout())
}

func forEachWorld[R any](
	src Source, o *Output, tx *world.Tx, ctxWorld *world.World, s *entitySelector,
	each func(*world.Tx, Target) R,
	then func(Source, *Output, *world.Tx, []Result[R]),
) {
	if tx != nil && ctxWorld == tx.World() {
		if !s.includesEntities {
			if w, ok := installedWorlds(); ok {
				part := partitionPlayers(tx, w.Online(), ctxWorld)
				if len(part.remoteGroups) == 0 && len(part.remoteHandles) == 0 {
					results := evalLocalTargets(tx, s, part.localTargets(), each)
					if then != nil {
						then(src, o, tx, results)
					}
					return
				}
				forEachPlayerPartition(src, o, tx, ctxWorld, s, part, each, then)
				return
			}
		}
		results := evalLocalTargets(tx, s, txCandidates(tx, s.includesEntities), each)
		if then != nil {
			then(src, o, tx, results)
		}
		return
	}
	// Context world differs from tx.World(): single hop to ctxWorld.
	ref := captureSource(src)
	o.acquire(src)
	j := newJoiner(func(items []orderedResult[R], timedOut int, panicked bool) {
		finishAsync(ctxWorld, ref, o, unwrapOrdered(items), timedOut, panicked, then)
	})
	j.spawn(ctxWorld.Name(), 1, func() *world.Task {
		return ctxWorld.Do(func(cTx *world.Tx) {
			rs := evalLocalTargets(cTx, s, worldCandidatesInTx(cTx, s.includesEntities), each)
			batch := make([]orderedResult[R], len(rs))
			for i, r := range rs {
				batch[i] = orderedResult[R]{localIdx: i, res: r}
			}
			j.record(batch...)
		})
	})
	j.ready(getCrossWorldTimeout())
}

// handleEntityInTx opens h in tx only if h is currently owned by tx.World().
// Checking h.World() first acquires the handle's lock, avoiding a data race
// with concurrent cross-world transfers when h is in another world.
func handleEntityInTx(h *world.EntityHandle, tx *world.Tx) (world.Entity, bool) {
	if h == nil || tx == nil || h.World() != tx.World() {
		return nil, false
	}
	return h.Entity(tx)
}

func txCandidates(tx *world.Tx, includeEntities bool) []Target {
	if includeEntities {
		var out []Target
		for e := range tx.Entities() {
			out = append(out, e)
		}
		return out
	}
	var out []Target
	for p := range tx.Players() {
		out = append(out, p)
	}
	return out
}

func worldCandidatesInTx(tx *world.Tx, includeEntities bool) []Target {
	if !includeEntities {
		if w, ok := installedWorlds(); ok {
			var out []Target
			for _, h := range w.Online() {
				if e, ok := handleEntityInTx(h, tx); ok {
					out = append(out, e)
				}
			}
			return out
		}
	}
	return txCandidates(tx, includeEntities)
}
