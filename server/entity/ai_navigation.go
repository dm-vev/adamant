package entity

import (
	"fmt"
	"math"
	"slices"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// PathNavigation finds and follows the paths of a walking mob, ported from
// Java's PathNavigation and GroundPathNavigation, or of a swimming or flying
// one.
type PathNavigation struct {
	eval walkNodeEvaluator

	path                      *mobPath
	speedModifier             float64
	tick                      int
	lastStuckCheck            int
	lastStuckCheckPos         mgl64.Vec3
	timeoutCachedNode         cube.Pos
	timeoutTimer              int64
	lastTimeoutCheck          int64
	timeoutLimit              float64
	maxDistanceToWaypoint     float64
	hasDelayedRecomputation   bool
	timeLastRecompute         int64
	targetPos                 *cube.Pos
	reachRange                int
	maxVisitedNodesMultiplier float64
	stuck                     bool
	requiredPathLength        float64
	maxVisitedNodes           int

	// AvoidSun stops paths where they leave the shade, as zombies and
	// skeletons avoid the sun by day.
	AvoidSun bool
	// CanPathToTargetsBelowSurface keeps targets inside blocks where they
	// are instead of moving them up to the surface.
	CanPathToTargetsBelowSurface bool
	// StableDestination, if set, replaces IsStableDestination, as the
	// navigation of a bee overrides isStableDestination.
	StableDestination func(tx *world.Tx, pos cube.Pos) bool
	// Paused, if set, stops the navigation from ticking while it reports
	// true, as a bee pollinating does.
	Paused func() bool

	// wallClimber selects the navigation of Java's WallClimberNavigation:
	// without a path, the mob walks straight at the position it wanted to
	// reach and climbs what is in the way.
	wallClimber    bool
	pathToPosition *cube.Pos
	// amphibious selects the navigation of Java's AmphibiousPathNavigation:
	// the mob walks, and swims through water in every direction.
	amphibious bool
	// frog selects Frog.FrogPathNavigation: an amphibious navigation that
	// does not cut corners along the water's edge.
	frog bool
	// swim selects the navigation of Java's WaterBoundPathNavigation: the
	// mob only swims.
	swim *swimNodeEvaluator
	// flyThroughLiquids lets a flying mob head straight past liquids, as
	// HappyGhast.BabyFlyingPathNavigation does.
	flyThroughLiquids bool

	// vehicle is the mob a rider steers while its goals tick: as
	// Mob.getNavigation does, the navigation of the rider then hands each
	// call to that of its vehicle.
	vehicle *Mob

	// Unreachable-target backoff caches a target that A* could not reach so
	// repeated requests while mob, target and terrain are unchanged avoid
	// burning a full search every few ticks.
	failTarget    cube.Pos
	failFrom      cube.Pos
	failReach     int
	failMaxLen    float64
	failTick      int64
	failUntil     int64
	failStreak    int
	failFromVer   uint64
	failTargetVer uint64
	failConfig    walkNodeConfig
	failPath      *mobPath
}

func (n *PathNavigation) init(m *Mob) {
	n.eval.canPassDoors = true
	n.maxVisitedNodesMultiplier = 1
	n.requiredPathLength = 16
	n.maxDistanceToWaypoint = .5
	n.maxVisitedNodes = int(math.Floor(m.AI.FollowRange * 16))
}

// SetAmphibious makes the mob walk and swim as Java's
// AmphibiousPathNavigation moves it.
func (n *PathNavigation) SetAmphibious(v bool) { n.amphibious, n.eval.amphibious = v, v }

// SetFrog makes the mob walk and swim as Frog.FrogPathNavigation moves it.
func (n *PathNavigation) SetFrog() {
	n.SetAmphibious(true)
	n.frog, n.eval.frog, n.eval.prefersShallow = true, true, true
}

// SetWaterBound makes the mob only swim, as Java's WaterBoundPathNavigation
// moves it. A mob that breaches leaps out of the water.
func (n *PathNavigation) SetWaterBound(breaching bool) {
	n.swim = &swimNodeEvaluator{allowBreaching: breaching}
}

// SetFlying makes the mob fly through the air, as Java's FlyingPathNavigation
// moves it.
func (n *PathNavigation) SetFlying() { n.eval.fly = true }

// SetFlyThroughLiquids lets a flying mob head straight for nodes past
// liquids.
func (n *PathNavigation) SetFlyThroughLiquids() { n.flyThroughLiquids = true }

// SetBlocked blocks the positions blocked reports to paths.
func (n *PathNavigation) SetBlocked(blocked func(m *Mob, pos cube.Pos) bool) {
	n.eval.blocked = blocked
}

// SetCanFloat sets whether paths go through water the mob swims across.
func (n *PathNavigation) SetCanFloat(v bool) { n.eval.canFloat = v }

// CanFloat reports if paths go through water the mob swims across.
func (n *PathNavigation) CanFloat() bool { return n.eval.canFloat }

// SetCanOpenDoors sets whether paths go through closed wooden doors.
func (n *PathNavigation) SetCanOpenDoors(v bool) { n.eval.canOpenDoors = v }

// SetCanPassDoors sets whether paths go through open doors.
func (n *PathNavigation) SetCanPassDoors(v bool) { n.eval.canPassDoors = v }

// SetCanWalkOverFences sets whether paths jump over fences.
func (n *PathNavigation) SetCanWalkOverFences(v bool) { n.eval.canWalkOverFences = v }

// SetMaxVisitedNodesMultiplier scales the nodes a path finder visits at
// most, as PathNavigation.setMaxVisitedNodesMultiplier.
func (n *PathNavigation) SetMaxVisitedNodesMultiplier(v float64) {
	if vm := n.vehicle; vm != nil {
		vm.AI.nav.SetMaxVisitedNodesMultiplier(v)
		return
	}
	n.maxVisitedNodesMultiplier = v
}

// ResetMaxVisitedNodesMultiplier ports
// PathNavigation.resetMaxVisitedNodesMultiplier.
func (n *PathNavigation) ResetMaxVisitedNodesMultiplier() {
	if v := n.vehicle; v != nil {
		v.AI.nav.ResetMaxVisitedNodesMultiplier()
		return
	}
	n.maxVisitedNodesMultiplier = 1
}

// SetSpeedModifier sets the modifier of the speed the path is followed with.
func (n *PathNavigation) SetSpeedModifier(v float64) {
	if vm := n.vehicle; vm != nil {
		vm.AI.nav.SetSpeedModifier(v)
		return
	}
	n.speedModifier = v
}

// SetRequiredPathLength sets the least length paths may have.
func (n *PathNavigation) SetRequiredPathLength(m *Mob, length float64) {
	if v := n.vehicle; v != nil {
		v.AI.nav.SetRequiredPathLength(v, length)
		return
	}
	n.requiredPathLength = length
	n.maxVisitedNodes = int(math.Floor(n.maxPathLength(m) * 16))
}

func (n *PathNavigation) maxPathLength(m *Mob) float64 {
	return math.Max(m.AI.FollowRange, n.requiredPathLength)
}

// Path returns the path the mob follows, or nil.
func (n *PathNavigation) Path() *mobPath {
	if v := n.vehicle; v != nil {
		return v.AI.nav.Path()
	}
	return n.path
}

// TargetPos returns the position the last path was found to.
func (n *PathNavigation) TargetPos() (cube.Pos, bool) {
	if v := n.vehicle; v != nil {
		return v.AI.nav.TargetPos()
	}
	if n.targetPos == nil {
		return cube.Pos{}, false
	}
	return *n.targetPos, true
}

// ShouldRecomputePath reports if a block change at pos may change the path,
// as PathNavigation.shouldRecomputePath.
func (n *PathNavigation) ShouldRecomputePath(m *Mob, pos cube.Pos) bool {
	if n.hasDelayedRecomputation || n.path == nil || n.path.Done() || n.path.NodeCount() == 0 {
		return false
	}
	end := n.path.EndNode()
	middle := mgl64.Vec3{(float64(end.x) + m.data.Pos[0]) / 2, (float64(end.y) + m.data.Pos[1]) / 2, (float64(end.z) + m.data.Pos[2]) / 2}
	r := float64(n.path.NodeCount() - n.path.next)
	return pos.Vec3Centre().Sub(middle).LenSqr() < r*r
}

// RecomputePath finds the path to the last target again, at most once a
// second.
func (n *PathNavigation) RecomputePath(m *Mob) {
	if v := n.vehicle; v != nil {
		v.AI.nav.RecomputePath(v)
		return
	}
	if m.GameTime()-n.timeLastRecompute <= 20 || !n.canUpdatePath(m) {
		n.hasDelayedRecomputation = true
		return
	}
	if n.targetPos != nil {
		n.path = nil
		n.path = n.CreatePath(m, *n.targetPos, n.reachRange)
		n.timeLastRecompute = m.GameTime()
		n.hasDelayedRecomputation = false
	}
}

// CreatePath finds a path to a position, ported from
// GroundPathNavigation.createPath(BlockPos, int).
func (n *PathNavigation) CreatePath(m *Mob, pos cube.Pos, reachRange int) *mobPath {
	if v := n.vehicle; v != nil {
		return v.AI.nav.CreatePath(v, pos, reachRange)
	}
	if n.wallClimber {
		if n.pathToPosition == nil {
			n.pathToPosition = new(cube.Pos)
		}
		*n.pathToPosition = pos
	}
	if _, ok := m.tx.BlockLoaded(pos); !ok && !pos.OutOfBounds(m.tx.Range()) {
		return nil
	}
	if n.eval.fly {
		// FlyingPathNavigation flies to the very block passed.
		targets := [1]cube.Pos{pos}
		return n.createPath(m, targets[:], reachRange, n.maxPathLength(m))
	}
	if !n.CanPathToTargetsBelowSurface {
		pos = surfacePosition(m.tx, pos)
	}
	targets := [1]cube.Pos{pos}
	return n.createPath(m, targets[:], reachRange, n.maxPathLength(m))
}

// CreatePathWithLength finds a path to a position no longer than
// maxPathLength.
func (n *PathNavigation) CreatePathWithLength(m *Mob, pos cube.Pos, reachRange int, maxPathLength float64) *mobPath {
	if v := n.vehicle; v != nil {
		return v.AI.nav.CreatePathWithLength(v, pos, reachRange, maxPathLength)
	}
	targets := [1]cube.Pos{pos}
	return n.createPath(m, targets[:], reachRange, maxPathLength)
}

// CreatePathToEntity finds a path to the block an entity stands in.
func (n *PathNavigation) CreatePathToEntity(m *Mob, e world.Entity, reachRange int) *mobPath {
	if v := n.vehicle; v != nil {
		return v.AI.nav.CreatePathToEntity(v, e, reachRange)
	}
	return n.CreatePath(m, cube.PosFromVec3(e.Position()), reachRange)
}

// CreatePathToAny finds a path to the nearest of positions.
func (n *PathNavigation) CreatePathToAny(m *Mob, targets []cube.Pos, reachRange int) *mobPath {
	if v := n.vehicle; v != nil {
		return v.AI.nav.CreatePathToAny(v, targets, reachRange)
	}
	return n.createPath(m, targets, reachRange, n.maxPathLength(m))
}

// mobPathfindingListener is implemented by behaviours of mobs that change
// their path costs while they find a path, as overrides of
// Mob.onPathfindingStart and onPathfindingDone.
type mobPathfindingListener interface {
	onPathfindingStart(m *Mob)
	onPathfindingDone(m *Mob)
}

func (n *PathNavigation) createPath(m *Mob, targets []cube.Pos, reachRange int, maxPathLength float64) *mobPath {
	if len(targets) == 0 || m.data.Pos[1] < float64(m.tx.Range().Min()) || !n.canUpdatePath(m) {
		return nil
	}
	if n.path != nil && !n.path.Done() && n.targetPos != nil {
		for _, t := range targets {
			if t == *n.targetPos {
				return n.path
			}
		}
	}
	listens := m.AI.hasCap(m, mobCapPathfindingListener)
	now := m.GameTime()
	mobPos := m.BlockPos()
	canBackoff := len(targets) == 1 && !listens && n.eval.blocked == nil
	if canBackoff {
		if cached, backedOff := n.unreachableBackedOff(m.tx, mobPos, targets[0], reachRange, maxPathLength, now); backedOff {
			return cached
		}
	}
	visited := int(float64(n.maxVisitedNodes) * n.maxVisitedNodesMultiplier)
	if visited < 0 {
		visited = 0
	} else if visited > 2048 {
		visited = 2048
	}
	var eval nodeEvaluator = &n.eval
	switch {
	case n.swim != nil:
		eval = n.swim
	case n.eval.fly:
		eval = flyNodeEvaluator{&n.eval}
	}
	var l mobPathfindingListener
	if listens {
		l = m.Behaviour().(mobPathfindingListener)
		l.onPathfindingStart(m)
	}
	path, prefetched := m.AI.pre.path.takePath(m, eval, targets, maxPathLength, reachRange, visited)
	if listens || !prefetched {
		path = findPath(m, eval, targets, float32(maxPathLength), reachRange, visited)
	} else if verifyPrefetch {
		if live := findPathUncached(m, eval, targets, float32(maxPathLength), reachRange, visited); !pathsIdentical(live, path) {
			panic(fmt.Sprintf("prefetched path %v differs from %v", path, live))
		}
		verifiedPaths++
	}
	if listens {
		l.onPathfindingDone(m)
	}
	if path != nil && path.CanReach() {
		n.clearUnreachable()
	} else if canBackoff {
		n.recordUnreachable(m.tx, mobPos, targets[0], reachRange, maxPathLength, now, path)
	}
	if path != nil {
		if n.targetPos == nil {
			n.targetPos = new(cube.Pos)
		}
		*n.targetPos = path.Target()
		n.reachRange = reachRange
		n.resetStuckTimeout()
	}
	return path
}

func chunkBlockVersion(pw pathWorld, pos cube.Pos) (uint64, bool) {
	return columnBlockVersion(pw, world.ChunkPos{int32(pos[0]) >> 4, int32(pos[2]) >> 4})
}

func columnBlockVersion(pw pathWorld, cp world.ChunkPos) (uint64, bool) {
	switch w := pw.(type) {
	case *world.Tx:
		return w.ColumnBlockVersion(cp)
	case *world.ReadView:
		return w.ColumnBlockVersion(cp)
	default:
		return 0, false
	}
}

func (n *PathNavigation) unreachableBackedOff(pw pathWorld, mobPos, target cube.Pos, reach int, maxLen float64, now int64) (*mobPath, bool) {
	if n.failStreak == 0 || now <= n.failTick || now >= n.failUntil {
		return nil, false
	}
	if mobPos != n.failFrom || target != n.failTarget || reach != n.failReach || maxLen != n.failMaxLen || n.eval.config() != n.failConfig {
		return nil, false
	}
	fromVer, ok1 := chunkBlockVersion(pw, mobPos)
	targetVer, ok2 := chunkBlockVersion(pw, target)
	if !ok1 || !ok2 || fromVer != n.failFromVer || targetVer != n.failTargetVer {
		return nil, false
	}
	if n.failPath == nil {
		return nil, true
	}
	cp := *n.failPath
	cp.nodes = slices.Clone(n.failPath.nodes)
	cp.next = 0
	return &cp, true
}

func (n *PathNavigation) recordUnreachable(tx *world.Tx, mobPos, target cube.Pos, reach int, maxLen float64, now int64, path *mobPath) {
	fromVer, ok1 := chunkBlockVersion(tx, mobPos)
	targetVer, ok2 := chunkBlockVersion(tx, target)
	if !ok1 || !ok2 {
		n.clearUnreachable()
		return
	}
	cfg := n.eval.config()
	same := n.failStreak > 0 && mobPos == n.failFrom && target == n.failTarget &&
		reach == n.failReach && maxLen == n.failMaxLen && cfg == n.failConfig &&
		fromVer == n.failFromVer && targetVer == n.failTargetVer
	if same && now > n.failTick {
		n.failStreak++
	} else if !same {
		n.failStreak = 1
	}
	cooldown := int64(20)
	if n.failStreak == 2 {
		cooldown = 40
	} else if n.failStreak >= 3 {
		cooldown = 80
	}
	n.failFrom, n.failTarget = mobPos, target
	n.failReach, n.failMaxLen = reach, maxLen
	n.failTick, n.failUntil = now, now+cooldown
	n.failFromVer, n.failTargetVer = fromVer, targetVer
	n.failConfig = cfg
	if path != nil {
		cp := *path
		cp.nodes = slices.Clone(path.nodes)
		cp.next = 0
		n.failPath = &cp
	} else {
		n.failPath = nil
	}
}

func (n *PathNavigation) clearUnreachable() {
	n.failStreak = 0
	n.failPath = nil
}

// surfacePosition ports GroundPathNavigation.findSurfacePosition: a target
// in the air drops to the ground below it, and one inside blocks rises to
// the top of them.
func surfacePosition(tx pathWorld, pos cube.Pos) cube.Pos {
	r := tx.Range()
	if isAir(pathBlockAt(tx, pos)) {
		column := pos.Side(cube.FaceDown)
		for column.Y() >= r.Min() && isAir(pathBlockAt(tx, column)) {
			column = column.Side(cube.FaceDown)
		}
		if column.Y() >= r.Min() {
			return column.Side(cube.FaceUp)
		}
		column = cube.Pos{pos.X(), pos.Y() + 1, pos.Z()}
		for column.Y() <= r.Max() && isAir(pathBlockAt(tx, column)) {
			column = column.Side(cube.FaceUp)
		}
		pos = column
	}
	if !legacySolid(tx, pathBlockAt(tx, pos), pos) {
		return pos
	}
	column := pos.Side(cube.FaceUp)
	for column.Y() <= r.Max() && legacySolid(tx, pathBlockAt(tx, column), column) {
		column = column.Side(cube.FaceUp)
	}
	return column
}
