package builtin

import (
	"math"
	"slices"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/world"
)

// executePositioned is `positioned <x> <y> <z>` and `positioned as <targets>`.
func executePositioned(s *executeStep) bool {
	if len(s.words) >= 3 && s.words[1] == "as" {
		return s.forkTargets(s.words[2], true, s.words[3:], func(next *cmd.ExecutionContext, _ *float64, r cmd.Result[executeTargetSnap]) bool {
			next.Position = r.Value.pos
			return true
		})
	}
	if len(s.words) < 4 {
		s.error(errExecuteSyntax)
		return false
	}
	pos, err := cmd.ResolveCoordinates(s.words[1:4], s.at())
	if err != nil {
		s.error(err)
		return false
	}
	s.ctx.Position, s.ctx.Anchor = pos, cmd.Feet
	s.words = s.words[4:]
	return true
}

// executeRotated is `rotated <yaw> <pitch>` and `rotated as <targets>`.
func executeRotated(s *executeStep) bool {
	if len(s.words) >= 3 && s.words[1] == "as" {
		return s.forkTargets(s.words[2], true, s.words[3:], func(next *cmd.ExecutionContext, _ *float64, r cmd.Result[executeTargetSnap]) bool {
			if !r.Value.isEntity {
				return false
			}
			next.Rotation = r.Value.rot
			return true
		})
	}
	if len(s.words) < 3 {
		s.error(errExecuteSyntax)
		return false
	}
	yaw, pitch, err := parseRotation(s.words[1:3], s.ctx.Rotation)
	if err != nil {
		s.error(err)
		return false
	}
	s.ctx.Rotation = cube.Rotation{yaw, pitch}
	s.words = s.words[3:]
	return true
}

// executeFacing is `facing <x> <y> <z>` and `facing entity <targets>
// (feet|eyes)`.
func executeFacing(s *executeStep) bool {
	if len(s.words) >= 4 && s.words[1] == "entity" {
		anchor := s.words[3]
		origin := anchorPosition(s.ctx, s.eyeHeight)
		return s.forkTargets(s.words[2], true, s.words[4:], func(next *cmd.ExecutionContext, _ *float64, r cmd.Result[executeTargetSnap]) bool {
			look := r.Value.pos
			if anchor == "eyes" {
				look[1] += r.Value.eyeHeight
			}
			next.Rotation = rotationTowards(origin, look)
			return true
		})
	}
	if len(s.words) < 4 {
		s.error(errExecuteSyntax)
		return false
	}
	pos, err := cmd.ResolveCoordinates(s.words[1:4], s.at())
	if err != nil {
		s.error(err)
		return false
	}
	s.ctx.Rotation = rotationTowards(anchorPosition(s.ctx, s.eyeHeight), pos)
	s.words = s.words[4:]
	return true
}

// executeAlign is `align <axes>`: it floors the position on the axes.
func executeAlign(s *executeStep) bool {
	if len(s.words) < 2 {
		s.error(errExecuteSyntax)
		return false
	}
	for _, axis := range s.words[1] {
		if axis < 'x' || axis > 'z' {
			s.error("invalid align axis")
			return false
		}
		s.ctx.Position[axis-'x'] = math.Floor(s.ctx.Position[axis-'x'])
	}
	s.words = s.words[2:]
	return true
}

// executeAnchored is `anchored (feet|eyes)`.
func executeAnchored(s *executeStep) bool {
	if len(s.words) < 2 || s.words[1] != "eyes" && s.words[1] != "feet" {
		s.error("execute anchored requires feet or eyes")
		return false
	}
	s.ctx.Anchor = cmd.Feet
	if s.words[1] == "eyes" {
		s.ctx.Anchor = cmd.Eyes
	}
	s.words = s.words[2:]
	return true
}

// executeIn is `in <dimension>`: the context moves to the dimension, which
// scales the position as Java's withLevel does.
func executeIn(s *executeStep) bool {
	if len(s.words) < 2 {
		s.error(errExecuteSyntax)
		return false
	}
	target, ok := dimensionWorld(s.words[1])
	if !ok {
		s.errorf("Unknown dimension '%s'", s.words[1])
		return false
	}
	if target == s.ctx.World && s.tx != nil && s.tx.World() == target {
		s.words = s.words[2:]
		return true
	}
	// CommandSourceStack.withLevel scales X/Z by the coordinate scales.
	scale := dimensionScale(s.ctx.World.Dimension()) / dimensionScale(target.Dimension())
	next := stripExecuteEntity(s.ctx)
	next.Position[0], next.Position[2] = next.Position[0]*scale, next.Position[2]*scale
	next.World = target
	rest := slices.Clone(s.words[2:])
	stores := slices.Clone(s.stores)
	eyeHeight := s.eyeHeight
	forks := s.forks
	outcome := s.outcome
	depth := s.depth
	outcome.add()
	addStores(stores)
	cmd.InWorld(s.src, s.out, s.tx, target, func(wSrc cmd.Source, wOut *cmd.Output, wTx *world.Tx) {
		defer outcome.done()
		defer doneStores(stores)
		executeChainStep(unwrapContextSource(wSrc), resolveExecuteCtx(next, wTx), eyeHeight, stores, rest, wOut, wTx, forks, depth, outcome)
	})
	return false
}
