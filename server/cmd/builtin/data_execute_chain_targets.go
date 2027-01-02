package builtin

import (
	"slices"
	"strings"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

type executeTargetSnap struct {
	isEntity  bool
	pos       mgl64.Vec3
	rot       cube.Rotation
	eyeHeight float64
	world     *world.World
}

// forkTargets resolves selector across worlds via cmd.ForEach, admits the
// resulting branches against max_command_forks, and continues the chain for
// each branch in its resulting context world.
func (s *executeStep) forkTargets(
	selector string, silent bool, rest []string,
	narrow func(next *cmd.ExecutionContext, nextEye *float64, r cmd.Result[executeTargetSnap]) bool,
) bool {
	if s.forks.isExceeded() {
		return false
	}
	sel, err := cmd.ParseEntities(selector, s.at())
	if err != nil {
		if !silent {
			s.error(err)
		} else {
			s.suppressEmpty()
		}
		return false
	}
	baseCtx := stripExecuteEntity(s.ctx)
	baseEye := s.eyeHeight
	stores := slices.Clone(s.stores)
	restCopy := slices.Clone(rest)
	remaining := len(s.words)
	forks := s.forks
	outcome := s.outcome
	depth := s.depth

	outcome.add()
	addStores(stores)
	cmd.ForEach(s.at(), s.out, s.tx, sel,
		func(rtx *world.Tx, t cmd.Target) executeTargetSnap {
			snap := executeTargetSnap{pos: t.Position()}
			if rtx != nil {
				snap.world = rtx.World()
			}
			if e, ok := t.(world.Entity); ok {
				snap.isEntity = true
				snap.rot = e.Rotation()
			}
			if eyed, ok := t.(interface{ EyeHeight() float64 }); ok {
				snap.eyeHeight = eyed.EyeHeight()
			}
			return snap
		},
		func(nSrc cmd.Source, out *cmd.Output, tx *world.Tx, rs []cmd.Result[executeTargetSnap]) {
			defer outcome.done()
			defer doneStores(stores)
			if len(rs) == 0 {
				if out != nil {
					out.SuppressEmpty()
				}
				return
			}
			if !forks.admit(out, remaining, len(rs)) {
				outcome.markRan()
				return
			}
			baseSrc := unwrapContextSource(nSrc)
			ranBranch := false
			for _, r := range rs {
				if forks.isExceeded() {
					break
				}
				next := baseCtx
				nextEye := baseEye
				if !narrow(&next, &nextEye, r) {
					continue
				}
				ranBranch = true
				nextClean := stripExecuteEntity(next)
				branchEye := nextEye
				outcome.add()
				addStores(stores)
				cmd.InWorld(baseSrc, out, tx, nextClean.World, func(wSrc cmd.Source, wOut *cmd.Output, wTx *world.Tx) {
					defer outcome.done()
					defer doneStores(stores)
					executeChainStep(unwrapContextSource(wSrc), resolveExecuteCtx(nextClean, wTx), branchEye, stores, restCopy, wOut, wTx, forks, depth, outcome)
				})
			}
			if !ranBranch {
				if out != nil {
					out.SuppressEmpty()
				}
			}
		},
	)
	return false
}

// executeAs is `as <targets>`: the executor becomes each of the targets.
func executeAs(s *executeStep) bool {
	if len(s.words) < 2 {
		s.error(errExecuteSyntax)
		return false
	}
	return s.forkTargets(s.words[1], false, s.words[2:], func(next *cmd.ExecutionContext, nextEye *float64, r cmd.Result[executeTargetSnap]) bool {
		if !r.Value.isEntity || r.Handle == nil {
			return false
		}
		next.Executor = nil
		next.ExecutorHandle = r.Handle
		*nextEye = r.Value.eyeHeight
		return true
	})
}

// executeAt is `at <targets>`: the position, rotation and dimension become
// those of each of the targets.
func executeAt(s *executeStep) bool {
	if len(s.words) < 2 {
		s.error(errExecuteSyntax)
		return false
	}
	return s.forkTargets(s.words[1], false, s.words[2:], func(next *cmd.ExecutionContext, _ *float64, r cmd.Result[executeTargetSnap]) bool {
		if !r.Value.isEntity {
			return false
		}
		next.Position, next.Rotation = r.Value.pos, r.Value.rot
		if r.Value.world != nil {
			next.World = r.Value.world
		}
		return true
	})
}

type relatedHandleSnap struct {
	handle    *world.EntityHandle
	eyeHeight float64
}

// executeOn is `on <relation>`: the executor becomes each of the entities
// that stand in the relation to it.
func executeOn(s *executeStep) bool {
	if len(s.words) < 2 {
		s.error(errExecuteSyntax)
		return false
	}
	relation := s.words[1]
	rest := slices.Clone(s.words[2:])
	if s.forks.isExceeded() {
		return false
	}
	if s.ctx.Executor != nil {
		related := relatedEntities(s.ctx.Executor, relation, s.tx)
		if len(related) == 0 {
			s.suppressEmpty()
			return false
		}
		if !s.forks.admit(s.out, len(s.words), len(related)) {
			s.markRan()
			return false
		}
		for _, e := range related {
			if s.forks.isExceeded() {
				break
			}
			next := s.ctx
			next.Executor, next.ExecutorHandle = e, e.H()
			addStores(s.stores)
			executeChainStep(s.src, next, executorEyeHeight(e), s.stores, rest, s.out, s.tx, s.forks, s.depth, s.outcome)
			doneStores(s.stores)
		}
		return false
	}
	if s.ctx.ExecutorHandle == nil {
		s.suppressEmpty()
		return false
	}
	sel, err := cmd.ParseEntities("@s", s.at())
	if err != nil {
		s.suppressEmpty()
		return false
	}
	baseCtx := stripExecuteEntity(s.ctx)
	stores := slices.Clone(s.stores)
	remaining := len(s.words)
	forks := s.forks
	outcome := s.outcome
	depth := s.depth
	outcome.add()
	addStores(stores)
	cmd.ForEach(s.at(), s.out, s.tx, sel,
		func(rtx *world.Tx, t cmd.Target) []relatedHandleSnap {
			e, ok := t.(world.Entity)
			if !ok {
				return nil
			}
			rel := relatedEntities(e, relation, rtx)
			snaps := make([]relatedHandleSnap, len(rel))
			for i, re := range rel {
				snaps[i] = relatedHandleSnap{handle: re.H(), eyeHeight: executorEyeHeight(re)}
			}
			return snaps
		},
		func(nSrc cmd.Source, out *cmd.Output, tx *world.Tx, rs []cmd.Result[[]relatedHandleSnap]) {
			defer outcome.done()
			defer doneStores(stores)
			if len(rs) == 0 || len(rs[0].Value) == 0 {
				if out != nil {
					out.SuppressEmpty()
				}
				return
			}
			snaps := rs[0].Value
			if !forks.admit(out, remaining, len(snaps)) {
				outcome.markRan()
				return
			}
			baseSrc := unwrapContextSource(nSrc)
			for _, snap := range snaps {
				if forks.isExceeded() {
					break
				}
				next := baseCtx
				next.Executor, next.ExecutorHandle = nil, snap.handle
				addStores(stores)
				executeChainStep(baseSrc, resolveExecuteCtx(next, tx), snap.eyeHeight, stores, rest, out, tx, forks, depth, outcome)
				doneStores(stores)
			}
		},
	)
	return false
}

// executeSummon is `summon <type>`: the executor becomes a new entity.
func executeSummon(s *executeStep) bool {
	if len(s.words) < 2 {
		s.error(errExecuteSyntax)
		return false
	}
	spawn := s.tx.World().EntityRegistry().Config().SpawnMob
	id := s.words[1]
	if !strings.Contains(id, ":") {
		id = "minecraft:" + id
	}
	if spawn == nil {
		s.errorf("Unable to summon entity")
		return false
	}
	h := spawn(id, world.EntitySpawnOpts{Position: s.ctx.Position, SpawnReason: "command"})
	if h == nil {
		s.errorf("Unable to summon entity")
		return false
	}
	ent := s.tx.AddEntity(h)
	s.ctx.Executor, s.ctx.ExecutorHandle = ent, ent.H()
	s.eyeHeight = executorEyeHeight(ent)
	s.words = s.words[2:]
	return true
}
