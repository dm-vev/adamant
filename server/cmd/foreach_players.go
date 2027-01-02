package cmd

import (
	"time"

	"github.com/dm-vev/adamant/server/world"
)

func forEachPlayers[R any](
	src Source, o *Output, tx *world.Tx, ctxWorld *world.World, s *entitySelector,
	each func(*world.Tx, Target) R,
	then func(Source, *Output, *world.Tx, []Result[R]),
) {
	w, ok := installedWorlds()
	if !ok {
		var results []Result[R]
		if tx != nil {
			results = evalLocalTargets(tx, s, txCandidates(tx, false), each)
		}
		if then != nil {
			then(src, o, tx, results)
		}
		return
	}
	part := partitionPlayers(tx, w.Online(), nil)
	if len(part.remoteGroups) == 0 && len(part.remoteHandles) == 0 {
		var results []Result[R]
		if tx != nil {
			results = evalLocalTargets(tx, s, part.localTargets(), each)
		}
		if then != nil {
			then(src, o, tx, results)
		}
		return
	}
	forEachPlayerPartition(src, o, tx, ctxWorld, s, part, each, then)
}

func forEachPlayerPartition[R any](
	src Source, o *Output, tx *world.Tx, ctxWorld *world.World, s *entitySelector,
	part playerPartition,
	each func(*world.Tx, Target) R,
	then func(Source, *Output, *world.Tx, []Result[R]),
) {
	if !s.bounded() {
		forEachPlayersUnbounded(src, o, tx, ctxWorld, s, part, each, then)
		return
	}
	forEachPlayersBounded(src, o, tx, ctxWorld, s, part, each, then)
}

func forEachPlayersUnbounded[R any](
	src Source, o *Output, tx *world.Tx, ctxWorld *world.World, s *entitySelector,
	part playerPartition,
	each func(*world.Tx, Target) R,
	then func(Source, *Output, *world.Tx, []Result[R]),
) {
	// Evaluate local players inline before acquiring o or spawning remote tasks.
	localResults := make([]orderedResult[R], 0, len(part.local))
	for _, lp := range part.local {
		if s.matchesTarget(tx, lp.entity) {
			localResults = append(localResults, orderedResult[R]{
				localIdx: lp.order,
				res:      evalTarget(tx, lp.entity, each),
			})
		}
	}
	ref := captureSource(src)
	o.acquire(src)
	j := newJoiner(func(items []orderedResult[R], timedOut int, panicked bool) {
		finishAsync(ctxWorld, ref, o, unwrapOrdered(items), timedOut, panicked, then)
	})
	j.record(localResults...)
	for rw, grp := range part.remoteGroups {
		j.spawn(rw.Name(), len(grp), func() *world.Task {
			return rw.Do(func(rtx *world.Tx) {
				var batch []orderedResult[R]
				for _, p := range grp {
					if e, ok := handleEntityInTx(p.handle, rtx); ok {
						if s.matchesTarget(rtx, e) {
							batch = append(batch, orderedResult[R]{localIdx: p.order, res: evalTarget(rtx, e, each)})
						}
						continue
					}
					resendHandleEffect(j, p, s, each)
				}
				j.record(batch...)
			})
		})
	}
	for _, p := range part.remoteHandles {
		resendHandleEffect(j, p, s, each)
	}
	j.ready(getCrossWorldTimeout())
}

func forEachPlayersBounded[R any](
	src Source, o *Output, tx *world.Tx, ctxWorld *world.World, s *entitySelector,
	part playerPartition,
	each func(*world.Tx, Target) R,
	then func(Source, *Output, *world.Tx, []Result[R]),
) {
	localCands := make([]selectedCandidate, 0, len(part.local))
	for _, lp := range part.local {
		if s.matchesTarget(tx, lp.entity) {
			localCands = append(localCands, selectedCandidate{
				localIdx: lp.order,
				handle:   lp.entity.H(),
				pos:      lp.entity.Position(),
			})
		}
	}
	deadline := time.Now().Add(getCrossWorldTimeout())
	ref := captureSource(src)
	o.acquire(src)
	j := newJoiner(func(cands []selectedCandidate, timedOut int, panicked bool) {
		dispatchRound2(ctxWorld, ref, o, s, cands, timedOut, panicked, deadline, each, then)
	})
	j.record(localCands...)
	for rw, grp := range part.remoteGroups {
		j.spawn(rw.Name(), len(grp), func() *world.Task {
			return rw.Do(func(rtx *world.Tx) {
				var batch []selectedCandidate
				for _, p := range grp {
					if e, ok := handleEntityInTx(p.handle, rtx); ok {
						if s.matchesTarget(rtx, e) {
							batch = append(batch, selectedCandidate{
								localIdx: p.order,
								handle:   p.handle,
								pos:      e.Position(),
							})
						}
						continue
					}
					resendHandleSelect(j, p, s)
				}
				j.record(batch...)
			})
		})
	}
	for _, p := range part.remoteHandles {
		resendHandleSelect(j, p, s)
	}
	j.ready(time.Until(deadline))
}

func resendHandleEffect[R any](j *joiner[orderedResult[R]], p orderedHandle, s *entitySelector, each func(*world.Tx, Target) R) {
	j.spawn(handleWorldName(p.handle), 1, func() *world.Task {
		return p.handle.Do(func(rtx *world.Tx, e world.Entity) {
			if s.matchesTarget(rtx, e) {
				j.record(orderedResult[R]{localIdx: p.order, res: evalTarget(rtx, e, each)})
			}
		})
	})
}

func resendHandleSelect(j *joiner[selectedCandidate], p orderedHandle, s *entitySelector) {
	j.spawn(handleWorldName(p.handle), 1, func() *world.Task {
		return p.handle.Do(func(rtx *world.Tx, e world.Entity) {
			if s.matchesTarget(rtx, e) {
				j.record(selectedCandidate{localIdx: p.order, handle: p.handle, pos: e.Position()})
			}
		})
	})
}

type orderedEntity struct {
	order  int
	entity world.Entity
}

type playerPartition struct {
	local         []orderedEntity
	remoteGroups  map[*world.World][]orderedHandle
	remoteHandles []orderedHandle
}

func (p playerPartition) localTargets() []Target {
	out := make([]Target, len(p.local))
	for i, lp := range p.local {
		out[i] = lp.entity
	}
	return out
}

// partitionPlayers splits online player handles into those directly accessible
// in tx, those grouped by another world, and those that must be reached via
// EntityHandle.Do (in transfer or in another region during a region phase).
// If onlyWorld is non-nil, players in worlds other than onlyWorld are ignored.
func partitionPlayers(tx *world.Tx, handles []*world.EntityHandle, onlyWorld *world.World) playerPartition {
	var p playerPartition
	var txWorld *world.World
	if tx != nil {
		txWorld = tx.World()
	}
	for idx, h := range handles {
		rw := h.World()
		if tx != nil && rw == txWorld {
			if e, ok := h.Entity(tx); ok {
				if onlyWorld == nil || txWorld == onlyWorld {
					p.local = append(p.local, orderedEntity{order: idx, entity: e})
				}
				continue
			}
		}
		if onlyWorld != nil && rw != onlyWorld {
			continue
		}
		if rw != nil && rw != txWorld {
			if p.remoteGroups == nil {
				p.remoteGroups = make(map[*world.World][]orderedHandle)
			}
			p.remoteGroups[rw] = append(p.remoteGroups[rw], orderedHandle{order: idx, handle: h})
			continue
		}
		p.remoteHandles = append(p.remoteHandles, orderedHandle{order: idx, handle: h})
	}
	return p
}
