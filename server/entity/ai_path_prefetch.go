package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// mobPrefetch holds what the parallel phase read for a mob.
type mobPrefetch struct {
	fluidOK   bool
	fluidBox  cube.BBox
	fluid     fluidContact
	fluidCols columnVersions

	collisions collisionPrefetch
	path       pathPrefetch
}

// prepareMovement makes the world's path cache available before worker reads.
func (*MobAI) prepareMovement(tx *world.Tx) {
	ensureSharedPathCache(tx)
}

// prefetch reads the fluids and collision boxes around the mob for its next
// tick.
func (ai *MobAI) prefetch(e *Ent, self world.Entity, v *world.ReadView) {
	p := &ai.pre
	p.fluidOK, p.collisions.ok = false, false

	vel := e.data.Vel
	stationary := vel[0] == 0 && vel[2] == 0 && (vel[1] == 0 || ai.onGround) && !ai.nav.InProgress() && ai.xxa == 0 && ai.zza == 0
	needFluid := !stationary || ai.waterHeight > 0 || ai.lavaHeight > 0
	if needFluid || !stationary {
		box := self.H().Type().BBox(self).Translate(e.data.Pos)
		if needFluid {
			// updateFluids measures the fluids around the box the mob starts
			// its tick with. Only prefetch fluids when moving or already in
			// liquid and surrounding subchunks may contain liquid; otherwise
			// the owner's fast MayContainLiquid check is cheaper.
			shrunk := box.Grow(-.001)
			minX, minY, minZ := int(math.Floor(shrunk.Min()[0])), int(math.Floor(shrunk.Min()[1])), int(math.Floor(shrunk.Min()[2]))
			maxX, maxY, maxZ := int(math.Ceil(shrunk.Max()[0]))-1, int(math.Ceil(shrunk.Max()[1]))-1, int(math.Ceil(shrunk.Max()[2]))-1
			fLo, fHi := cube.Pos{minX, minY, minZ}, cube.Pos{maxX, maxY, maxZ}
			v.Reset()
			if v.MayContainLiquid(fLo, fHi) {
				fluid := measureFluidsRange(v, box.Min()[1], shrunk.Min()[1], minX, minY, minZ, maxX, maxY, maxZ, true)
				lo, hi := fLo, fHi
				if fluid.waterHeight > 0 || fluid.lavaHeight > 0 {
					lo, hi = fluidReadRange(box)
				}
				if !v.Missed() && p.fluidCols.record(v, lo, hi) {
					p.fluid, p.fluidBox, p.fluidOK = fluid, box, true
				}
			}
		}

		// Only prefetch collision boxes when the mob is moving or navigating.
		if !stationary {
			horizontal := .55 + math.Max(math.Abs(vel[0]), math.Abs(vel[2]))
			down := .40 + math.Abs(vel[1])
			step := ai.StepHeight
			if ai.ridden {
				step = math.Max(step, 1)
			}
			up := math.Max(step, .45) + .35 + math.Abs(vel[1])
			area := cube.Box(box.Min()[0]-horizontal, box.Min()[1]-down, box.Min()[2]-horizontal, box.Max()[0]+horizontal, box.Max()[1]+up, box.Max()[2]+horizontal)
			v.Reset()
			p.collisions.read(v, area)
		}
	}

	ai.prefetchPath(e, self, v)
}

// prefetchedFluids returns the fluids prefetched for box if they are
// current.
func (p *mobPrefetch) prefetchedFluids(tx *world.Tx, box cube.BBox) (fluidContact, bool) {
	if !p.fluidOK || p.fluidBox != box {
		return fluidContact{}, false
	}
	p.fluidOK = false
	if !p.fluidCols.current(tx) {
		return fluidContact{}, false
	}
	return p.fluid, true
}

// asMeleeAttackGoal returns the goal itself, also through goals embedding it.
func (g *meleeAttackGoal) asMeleeAttackGoal() *meleeAttackGoal { return g }

// pathPrefetch is a path found in the parallel phase for a request the mob
// was expected to make in its tick, with everything the path depends on.
// takePath hands it out only for exactly that request, from the same
// state, while the columns the search read keep their block versions.
type pathPrefetch struct {
	ok            bool
	tick          int64
	path          *mobPath
	target        cube.Pos
	reach         int
	maxPathLength float64
	visited       int
	pos           mgl64.Vec3
	box           cube.BBox
	onGround      bool
	inWater       bool
	step          float64
	maxFall       int
	config        walkNodeConfig
	maluses       map[PathType]float64
	cols          []world.ChunkPos
	versions      []uint64
}

// walkNodeConfig is the configuration of a walkNodeEvaluator a path depends
// on.
type walkNodeConfig struct {
	canPassDoors, canOpenDoors, canFloat, canWalkOverFences, amphibious, prefersShallow, frog, fly bool
}

func (w *walkNodeEvaluator) config() walkNodeConfig {
	return walkNodeConfig{w.canPassDoors, w.canOpenDoors, w.canFloat, w.canWalkOverFences, w.amphibious, w.prefersShallow, w.frog, w.fly}
}

func (ai *MobAI) findMeleeAttackGoal() (*meleeAttackGoal, *wrappedGoal) {
	for _, w := range ai.Goals.goals {
		if g, ok := w.goal.(interface{ asMeleeAttackGoal() *meleeAttackGoal }); ok {
			return g.asMeleeAttackGoal(), w
		}
	}
	return nil, nil
}

func (ai *MobAI) findRangedBowAttackGoal() (*rangedBowAttackGoal, *wrappedGoal) {
	for _, w := range ai.Goals.goals {
		if g, ok := w.goal.(interface{ asRangedBowAttackGoal() *rangedBowAttackGoal }); ok {
			return g.asRangedBowAttackGoal(), w
		}
	}
	return nil, nil
}

func (ai *MobAI) findRangedAttackGoal() (*rangedAttackGoal, *wrappedGoal) {
	for _, w := range ai.Goals.goals {
		if g, ok := w.goal.(interface{ asRangedAttackGoal() *rangedAttackGoal }); ok {
			return g.asRangedAttackGoal(), w
		}
	}
	return nil, nil
}

func (ai *MobAI) meleePrefetchTarget(v *world.ReadView, tick int64, full bool) (cube.Pos, bool) {
	melee, wrapped := ai.findMeleeAttackGoal()
	if melee == nil || ai.target == nil {
		return cube.Pos{}, false
	}
	targetPos, ok := v.EntityPosition(ai.target)
	if !ok {
		return cube.Pos{}, false
	}
	if wrapped.running {
		vel, _ := v.EntityVelocity(ai.target)
		reach := 1 - (math.Hypot(vel[0], vel[2])*2 + .05)
		moving := melee.pathedTarget == (mgl64.Vec3{}) || reach <= 0 || targetPos.Sub(melee.pathedTarget).LenSqr() >= reach*reach
		if melee.ticksUntilNextPathRecalc > 1 || !moving && ai.nav.path != nil && !ai.nav.path.Done() {
			return cube.Pos{}, false
		}
	} else if !full || melee.hasLastCanUseCheck && tick-melee.lastCanUseCheck < 20 || wrapped.flags&ai.Goals.disabled != 0 || !ai.Goals.canReplaceAll(wrapped) {
		return cube.Pos{}, false
	}
	return cube.PosFromVec3(targetPos), true
}

func (ai *MobAI) rangedBowPrefetchTarget(e *Ent, v *world.ReadView, full bool) (cube.Pos, bool) {
	bow, wrapped := ai.findRangedBowAttackGoal()
	if bow == nil || ai.target == nil {
		return cube.Pos{}, false
	}
	u, ok := e.Behaviour().(mobBowUser)
	if !ok || !u.holdingBow() {
		return cube.Pos{}, false
	}
	if !wrapped.running && (!full || wrapped.flags&ai.Goals.disabled != 0 || !ai.Goals.canReplaceAll(wrapped)) {
		return cube.Pos{}, false
	}
	targetPos, ok := v.EntityPosition(ai.target)
	if !ok {
		return cube.Pos{}, false
	}
	if wrapped.running && e.data.Pos.Sub(targetPos).LenSqr() <= bow.attackRadiusSqr && bow.seeTime >= 20 {
		return cube.Pos{}, false
	}
	return cube.PosFromVec3(targetPos), true
}

func (ai *MobAI) rangedPrefetchTarget(e *Ent, v *world.ReadView, full bool) (cube.Pos, bool) {
	ranged, wrapped := ai.findRangedAttackGoal()
	if ranged == nil {
		return cube.Pos{}, false
	}
	targetH := ai.target
	if wrapped.running {
		if ranged.target != nil {
			targetH = ranged.target
		}
	} else if !full || wrapped.flags&ai.Goals.disabled != 0 || !ai.Goals.canReplaceAll(wrapped) {
		return cube.Pos{}, false
	}
	if targetH == nil {
		return cube.Pos{}, false
	}
	targetPos, ok := v.EntityPosition(targetH)
	if !ok {
		return cube.Pos{}, false
	}
	if wrapped.running && e.data.Pos.Sub(targetPos).LenSqr() <= ranged.AttackRadius*ranged.AttackRadius && ranged.seeTime >= 5 {
		return cube.Pos{}, false
	}
	return cube.PosFromVec3(targetPos), true
}

func (ai *MobAI) brainWalkPrefetchTarget(e *Ent, v *world.ReadView) (cube.Pos, bool) {
	if ai.capsBrain == nil {
		return cube.Pos{}, false
	}
	br := ai.capsBrain.brain()
	if br == nil {
		return cube.Pos{}, false
	}
	wtVal, ok := br.get(memWalkTarget)
	if !ok {
		return cube.Pos{}, false
	}
	wt := wtVal.(walkTarget)
	var raw cube.Pos
	switch t := wt.target.(type) {
	case blockPosTracker:
		raw = t.pos
	case *entityTracker:
		pos, ok := v.EntityPosition(t.h)
		if !ok {
			return cube.Pos{}, false
		}
		raw = cube.PosFromVec3(pos)
	default:
		return cube.Pos{}, false
	}
	if !br.has(memPath) && manhattan(raw, cube.PosFromVec3(e.data.Pos)) <= wt.closeEnough {
		return cube.Pos{}, false
	}
	return raw, true
}

func (ai *MobAI) selectPrefetchTarget(e *Ent, v *world.ReadView, tick int64) (cube.Pos, int, bool) {
	next := ai.tickCount + 1
	full := (next+ai.entityID)%2 == 0 || next <= 1
	// Only a running ranged attack can retain a target of its own.
	if ai.target != nil {
		if pos, ok := ai.meleePrefetchTarget(v, tick, full); ok {
			return pos, 0, true
		}
		if pos, ok := ai.rangedBowPrefetchTarget(e, v, full); ok {
			return pos, 1, true
		}
	}
	if pos, ok := ai.rangedPrefetchTarget(e, v, full); ok {
		return pos, 1, true
	}
	if pos, ok := ai.brainWalkPrefetchTarget(e, v); ok {
		return pos, 0, true
	}
	return cube.Pos{}, 0, false
}

// prefetchPath finds, on a worker, the path the mob's attack goal or brain
// walk target is expected to ask for this tick. Only walking mobs whose paths
// depend on nothing but blocks and their own state are covered.
func (ai *MobAI) prefetchPath(e *Ent, self world.Entity, v *world.ReadView) {
	p := &ai.pre.path
	p.ok, p.path = false, nil
	n := &ai.nav
	if n.vehicle != nil || n.wallClimber || n.swim != nil || n.amphibious || n.eval.fly || n.eval.amphibious || n.eval.frog || n.eval.blocked != nil {
		return
	}
	if !ai.started || ai.caps&mobCapPathfindingListener != 0 {
		// The id that staggers the goals and capability flags are known once the AI has started.
		return
	}
	tick := v.World().CurrentTick()
	target, reach, ok := ai.selectPrefetchTarget(e, v, tick)
	if !ok {
		return
	}
	if _, ok := v.BlockLoaded(target); !ok {
		return
	}
	if !n.CanPathToTargetsBelowSurface {
		target = surfacePosition(v, target)
	}
	if v.Missed() {
		return
	}
	if n.path != nil && !n.path.Done() && n.targetPos != nil && *n.targetPos == target {
		// createPath keeps following the path it has.
		return
	}
	l, living := self.(Living)
	if !living {
		return
	}
	m := &Mob{Ent: e, AI: ai, Self: self}
	maxFall := 3
	if ai.target != nil {
		maxFall = 3 + max(int(l.Health()-l.MaxHealth()*.33)-(3-difficultyID(v.World().Difficulty()))*4, 0)
	}
	visited := int(float64(n.maxVisitedNodes) * n.maxVisitedNodesMultiplier)
	maxPathLength := n.maxPathLength(m)
	if _, backedOff := n.unreachableBackedOff(v, cube.PosFromVec3(e.data.Pos), target, reach, maxPathLength, tick); backedOff {
		return
	}

	v.Reset()
	v.Track()
	ev := n.eval
	ev.pw, ev.maxFall = v, maxFall
	targets := [1]cube.Pos{target}
	path := findPath(m, &ev, targets[:], float32(maxPathLength), reach, visited)
	if v.Missed() {
		return
	}
	p.cols = append(p.cols[:0], v.Tracked()...)
	p.versions = p.versions[:0]
	for _, pos := range p.cols {
		ver, ok := v.ColumnBlockVersion(pos)
		if !ok {
			return
		}
		p.versions = append(p.versions, ver)
	}
	p.ok, p.tick, p.path, p.target, p.reach, p.maxPathLength, p.visited = true, tick, path, target, reach, maxPathLength, visited
	p.pos, p.box, p.onGround, p.inWater, p.step, p.maxFall = e.data.Pos, m.BBox(), ai.onGround, ai.waterHeight > 0, ai.StepHeight, maxFall
	p.config = n.eval.config()
	if len(p.maluses) > 0 {
		clear(p.maluses)
	}
	if len(ai.maluses) > 0 {
		if p.maluses == nil {
			p.maluses = make(map[PathType]float64, len(ai.maluses))
		}
		for t, malus := range ai.maluses {
			p.maluses[t] = malus
		}
	}
}

// takePath returns the prefetched path if the request and everything it
// depends on match what it was found for, consuming it.
func (p *pathPrefetch) takePath(m *Mob, eval nodeEvaluator, targets []cube.Pos, maxPathLength float64, reach, visited int) (*mobPath, bool) {
	if !p.ok {
		return nil, false
	}
	p.ok = false
	n := &m.AI.nav
	if eval != nodeEvaluator(&n.eval) || len(targets) != 1 || targets[0] != p.target || reach != p.reach || maxPathLength != p.maxPathLength ||
		visited != p.visited || p.tick != m.tx.CurrentTick() || m.data.Pos != p.pos || m.BBox() != p.box || m.AI.onGround != p.onGround ||
		m.InWater() != p.inWater || m.AI.StepHeight != p.step || n.eval.config() != p.config || n.eval.blocked != nil || len(m.AI.maluses) != len(p.maluses) {
		return nil, false
	}
	for t, malus := range m.AI.maluses {
		if prefetched, ok := p.maluses[t]; !ok || prefetched != malus {
			return nil, false
		}
	}
	if m.maxFallDistance() != p.maxFall {
		return nil, false
	}
	for i, pos := range p.cols {
		if ver, ok := m.tx.ColumnBlockVersion(pos); !ok || ver != p.versions[i] {
			return nil, false
		}
	}
	path := p.path
	p.path = nil
	return path, true
}

// pathsIdentical reports whether two paths have the same nodes, with the
// same types, costs and distances, and the same target.
func pathsIdentical(a, b *mobPath) bool {
	if a == nil || b == nil {
		return a == b
	}
	if len(a.nodes) != len(b.nodes) || a.target != b.target || a.reached != b.reached || a.distToTarget != b.distToTarget || a.next != b.next {
		return false
	}
	for i, n := range a.nodes {
		o := b.nodes[i]
		if n.x != o.x || n.y != o.y || n.z != o.z || n.typ != o.typ || n.costMalus != o.costMalus || n.walkedDistance != o.walkedDistance || n.g != o.g || n.closed != o.closed {
			return false
		}
	}
	return true
}
