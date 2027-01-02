package cmd

import (
	"time"

	"github.com/dm-vev/adamant/server/world"
)

func forEachEntities[R any](
	src Source, o *Output, tx *world.Tx, ctxWorld *world.World, s *entitySelector,
	each func(*world.Tx, Target) R,
	then func(Source, *Output, *world.Tx, []Result[R]),
) {
	w, ok := installedWorlds()
	if !ok {
		var results []Result[R]
		if tx != nil {
			results = evalLocalTargets(tx, s, txCandidates(tx, true), each)
		}
		if then != nil {
			then(src, o, tx, results)
		}
		return
	}
	ws := w.Worlds()
	if len(ws) == 0 || (tx != nil && len(ws) == 1 && ws[0] == tx.World()) {
		var results []Result[R]
		if tx != nil {
			results = evalLocalTargets(tx, s, txCandidates(tx, true), each)
		}
		if then != nil {
			then(src, o, tx, results)
		}
		return
	}
	if !s.bounded() {
		forEachEntitiesUnbounded(src, o, tx, ctxWorld, s, ws, each, then)
		return
	}
	forEachEntitiesBounded(src, o, tx, ctxWorld, s, ws, each, then)
}

func forEachEntitiesUnbounded[R any](
	src Source, o *Output, tx *world.Tx, ctxWorld *world.World, s *entitySelector,
	ws []*world.World,
	each func(*world.Tx, Target) R,
	then func(Source, *Output, *world.Tx, []Result[R]),
) {
	var localResults []orderedResult[R]
	if tx != nil {
		for wIdx, rw := range ws {
			if rw != tx.World() {
				continue
			}
			lIdx := 0
			for e := range tx.Entities() {
				if s.matchesTarget(tx, e) {
					localResults = append(localResults, orderedResult[R]{
						worldIdx: wIdx,
						localIdx: lIdx,
						res:      evalTarget(tx, e, each),
					})
				}
				lIdx++
			}
		}
	}
	ref := captureSource(src)
	o.acquire(src)
	j := newJoiner(func(items []orderedResult[R], timedOut int, panicked bool) {
		finishAsync(ctxWorld, ref, o, unwrapOrdered(items), timedOut, panicked, then)
	})
	j.record(localResults...)
	for wIdx, rw := range ws {
		if tx != nil && rw == tx.World() {
			continue
		}
		j.spawn(rw.Name(), 1, func() *world.Task {
			return rw.Do(func(rtx *world.Tx) {
				var batch []orderedResult[R]
				lIdx := 0
				for e := range rtx.Entities() {
					if s.matchesTarget(rtx, e) {
						batch = append(batch, orderedResult[R]{
							worldIdx: wIdx,
							localIdx: lIdx,
							res:      evalTarget(rtx, e, each),
						})
					}
					lIdx++
				}
				j.record(batch...)
			})
		})
	}
	j.ready(getCrossWorldTimeout())
}

func forEachEntitiesBounded[R any](
	src Source, o *Output, tx *world.Tx, ctxWorld *world.World, s *entitySelector,
	ws []*world.World,
	each func(*world.Tx, Target) R,
	then func(Source, *Output, *world.Tx, []Result[R]),
) {
	var localCands []selectedCandidate
	if tx != nil {
		for wIdx, rw := range ws {
			if rw != tx.World() {
				continue
			}
			lIdx := 0
			for e := range tx.Entities() {
				if s.matchesTarget(tx, e) {
					localCands = append(localCands, selectedCandidate{
						worldIdx: wIdx,
						localIdx: lIdx,
						handle:   e.H(),
						pos:      e.Position(),
					})
				}
				lIdx++
			}
		}
	}
	deadline := time.Now().Add(getCrossWorldTimeout())
	ref := captureSource(src)
	o.acquire(src)
	j := newJoiner(func(cands []selectedCandidate, timedOut int, panicked bool) {
		dispatchRound2(ctxWorld, ref, o, s, cands, timedOut, panicked, deadline, each, then)
	})
	j.record(localCands...)
	for wIdx, rw := range ws {
		if tx != nil && rw == tx.World() {
			continue
		}
		j.spawn(rw.Name(), 1, func() *world.Task {
			return rw.Do(func(rtx *world.Tx) {
				var batch []selectedCandidate
				lIdx := 0
				for e := range rtx.Entities() {
					if s.matchesTarget(rtx, e) {
						batch = append(batch, selectedCandidate{
							worldIdx: wIdx,
							localIdx: lIdx,
							handle:   e.H(),
							pos:      e.Position(),
						})
					}
					lIdx++
				}
				j.record(batch...)
			})
		})
	}
	j.ready(time.Until(deadline))
}
