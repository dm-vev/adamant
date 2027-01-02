package cmd

import (
	"cmp"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/dm-vev/adamant/server/world"
)

// dispatchRound2 sorts and limits Round-1 candidates on ctxWorld, runs each
// inline for targets already in ctxWorld and via EntityHandle.Do for remote
// targets, then delivers results to then.
func dispatchRound2[R any](
	ctxWorld *world.World, ref sourceRef, o *Output, s *entitySelector,
	cands []selectedCandidate, prevTimedOut int, prevPanicked bool, deadline time.Time,
	each func(*world.Tx, Target) R,
	then func(Source, *Output, *world.Tx, []Result[R]),
) {
	t := ctxWorld.Do(func(cTx *world.Tx) {
		chosen := s.sortAndLimitCandidates(cands)
		if len(chosen) == 0 {
			src := ref.resolve(cTx)
			runThen(src, o, cTx, nil, prevTimedOut, prevPanicked, then)
			o.release(cTx, src)
			return
		}
		var (
			localResults []orderedResult[R]
			remote       []orderedHandle
		)
		for idx, c := range chosen {
			if e, ok := handleEntityInTx(c.handle, cTx); ok {
				localResults = append(localResults, orderedResult[R]{
					localIdx: idx,
					res:      evalTarget(cTx, e, each),
				})
				continue
			}
			remote = append(remote, orderedHandle{order: idx, handle: c.handle})
		}
		if len(remote) == 0 {
			src := ref.resolve(cTx)
			runThen(src, o, cTx, unwrapOrdered(localResults), prevTimedOut, prevPanicked, then)
			o.release(cTx, src)
			return
		}
		j2 := newJoiner(func(items []orderedResult[R], timedOut int, panicked bool) {
			finishAsync(ctxWorld, ref, o, unwrapOrdered(items), prevTimedOut+timedOut, prevPanicked || panicked, then)
		})
		j2.record(localResults...)
		for _, rh := range remote {
			j2.spawn(handleWorldName(rh.handle), 1, func() *world.Task {
				return rh.handle.Do(func(rtx *world.Tx, e world.Entity) {
					j2.record(orderedResult[R]{localIdx: rh.order, res: evalTarget(rtx, e, each)})
				})
			})
		}
		rem := time.Until(deadline)
		if rem <= 0 {
			rem = time.Nanosecond
		}
		j2.ready(rem)
	})
	t.OnDone(func(err error) {
		if err == nil {
			return
		}
		if errors.Is(err, world.ErrTaskPanicked) {
			o.Error(errUnexpectedCommand)
			o.release(nil, ref.resolve(nil))
			return
		}
		o.abort()
	})
}

func finishAsync[R any](
	ctxWorld *world.World, ref sourceRef, o *Output,
	results []Result[R], timedOut int, panicked bool,
	then func(Source, *Output, *world.Tx, []Result[R]),
) {
	t := ctxWorld.Do(func(cTx *world.Tx) {
		src := ref.resolve(cTx)
		runThen(src, o, cTx, results, timedOut, panicked, then)
		o.release(cTx, src)
	})
	t.OnDone(func(err error) {
		if err == nil {
			return
		}
		if errors.Is(err, world.ErrTaskPanicked) {
			o.Error(errUnexpectedCommand)
			o.release(nil, ref.resolve(nil))
			return
		}
		o.abort()
	})
}

func runThen[R any](
	src Source, o *Output, tx *world.Tx,
	results []Result[R], timedOut int, panicked bool,
	then func(Source, *Output, *world.Tx, []Result[R]),
) {
	if then != nil {
		then(src, o, tx, results)
	}
	if panicked {
		o.Error(errUnexpectedCommand)
	}
	if timedOut > 0 {
		o.Errorf("Could not reach %d targets in time", timedOut)
	}
}

type orderedHandle struct {
	order  int
	handle *world.EntityHandle
}

type orderedResult[R any] struct {
	worldIdx int
	localIdx int
	res      Result[R]
}

func unwrapOrdered[R any](items []orderedResult[R]) []Result[R] {
	if len(items) == 0 {
		return nil
	}
	slices.SortFunc(items, func(a, b orderedResult[R]) int {
		if c := cmp.Compare(a.worldIdx, b.worldIdx); c != 0 {
			return c
		}
		return cmp.Compare(a.localIdx, b.localIdx)
	})
	out := make([]Result[R], len(items))
	for i, it := range items {
		out[i] = it.res
	}
	return out
}

type taskEntry struct {
	task      *world.Task
	worldName string
	weight    int
	done      bool
}

type joiner[T any] struct {
	mu       sync.Mutex
	pending  int
	finished bool
	items    []T
	tasks    []*taskEntry
	timedOut int
	panicked bool
	timer    *time.Timer
	onFinish func(items []T, timedOut int, panicked bool)
}

func newJoiner[T any](onFinish func(items []T, timedOut int, panicked bool)) *joiner[T] {
	return &joiner[T]{pending: 1, onFinish: onFinish}
}

func (j *joiner[T]) record(items ...T) {
	if len(items) == 0 {
		return
	}
	j.mu.Lock()
	if !j.finished {
		j.items = append(j.items, items...)
	}
	j.mu.Unlock()
}

func (j *joiner[T]) spawn(worldName string, weight int, schedule func() *world.Task) {
	entry := &taskEntry{worldName: worldName, weight: weight}
	j.mu.Lock()
	if j.finished {
		j.mu.Unlock()
		return
	}
	j.pending++
	j.tasks = append(j.tasks, entry)
	j.mu.Unlock()

	t := schedule()

	j.mu.Lock()
	if j.finished {
		j.mu.Unlock()
		t.Cancel()
		return
	}
	entry.task = t
	j.mu.Unlock()

	t.OnDone(func(err error) { j.complete(entry, err) })
}

func (j *joiner[T]) complete(entry *taskEntry, err error) {
	j.mu.Lock()
	if entry.done {
		j.mu.Unlock()
		return
	}
	entry.done = true
	if !j.finished && err != nil {
		switch {
		case errors.Is(err, world.ErrTaskPanicked):
			j.panicked = true
		case errors.Is(err, world.ErrEntityClosed), errors.Is(err, world.ErrWorldClosed):
			slog.Debug("cross-world selector target unavailable", "world", entry.worldName, "err", err)
		}
	}
	j.pending--
	finish := !j.finished && j.pending == 0
	if finish {
		j.finished = true
	}
	timer := j.timer
	items, timedOut, panicked := j.items, j.timedOut, j.panicked
	j.mu.Unlock()
	if finish {
		if timer != nil {
			timer.Stop()
		}
		j.onFinish(items, timedOut, panicked)
	}
}

func (j *joiner[T]) ready(timeout time.Duration) {
	j.mu.Lock()
	j.pending--
	finish := !j.finished && j.pending == 0
	if finish {
		j.finished = true
	} else if !j.finished {
		if timeout <= 0 {
			timeout = time.Nanosecond
		}
		j.timer = time.AfterFunc(timeout, j.onTimeout)
	}
	items, timedOut, panicked := j.items, j.timedOut, j.panicked
	j.mu.Unlock()
	if finish {
		j.onFinish(items, timedOut, panicked)
	}
}

func (j *joiner[T]) onTimeout() {
	j.mu.Lock()
	if j.finished {
		j.mu.Unlock()
		return
	}
	j.finished = true
	var (
		toCancel []*world.Task
		names    []string
	)
	for _, e := range j.tasks {
		if !e.done {
			j.timedOut += e.weight
			if e.task != nil {
				toCancel = append(toCancel, e.task)
			}
			names = append(names, e.worldName)
		}
	}
	items, timedOut, panicked := j.items, j.timedOut, j.panicked
	j.mu.Unlock()

	for _, t := range toCancel {
		t.Cancel()
	}
	for _, name := range names {
		slog.Warn("cross-world selector timed out", "world", name)
	}
	j.onFinish(items, timedOut, panicked)
}

func handleWorldName(h *world.EntityHandle) string {
	if h != nil {
		if w := h.World(); w != nil {
			return w.Name()
		}
	}
	return "unknown"
}
