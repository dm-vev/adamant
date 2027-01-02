package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// IsDone reports if the mob follows no path.
func (n *PathNavigation) IsDone() bool {
	if v := n.vehicle; v != nil {
		return v.AI.nav.IsDone()
	}
	return n.path == nil || n.path.Done()
}

// InProgress reports if the mob follows a path.
func (n *PathNavigation) InProgress() bool {
	if v := n.vehicle; v != nil {
		return v.AI.nav.InProgress()
	}
	return !n.IsDone()
}

// IsStuck reports if the mob got stuck following its last path.
func (n *PathNavigation) IsStuck() bool {
	if v := n.vehicle; v != nil {
		return v.AI.nav.IsStuck()
	}
	return n.stuck
}

// Stop stops following the path.
func (n *PathNavigation) Stop() {
	if v := n.vehicle; v != nil {
		v.AI.nav.Stop()
		return
	}
	n.path = nil
}

// MoveTo follows a path with the speed of the mob scaled by speedModifier
// and reports if there is something left to follow.
func (n *PathNavigation) MoveTo(m *Mob, path *mobPath, speedModifier float64) bool {
	if v := n.vehicle; v != nil {
		return v.AI.nav.MoveTo(v, path, speedModifier)
	}
	if path == nil {
		n.path = nil
		return false
	}
	if !path.sameAs(n.path) {
		n.path = path
	}
	if n.IsDone() {
		return false
	}
	n.trimPath(m)
	if n.path.NodeCount() <= 0 {
		return false
	}
	n.speedModifier = speedModifier
	n.lastStuckCheck = n.tick
	n.lastStuckCheckPos = n.tempMobPos(m)
	return true
}

// MoveToPos finds and follows a path to a position.
func (n *PathNavigation) MoveToPos(m *Mob, x, y, z float64, speedModifier float64) bool {
	if v := n.vehicle; v != nil {
		return v.AI.nav.MoveToPos(v, x, y, z, speedModifier)
	}
	return n.MoveTo(m, n.CreatePath(m, cube.PosFromVec3(mgl64.Vec3{x, y, z}), 1), speedModifier)
}

// MoveToPosReach finds and follows a path to within reachRange of a
// position.
func (n *PathNavigation) MoveToPosReach(m *Mob, x, y, z float64, reachRange int, speedModifier float64) bool {
	if v := n.vehicle; v != nil {
		return v.AI.nav.MoveToPosReach(v, x, y, z, reachRange, speedModifier)
	}
	return n.MoveTo(m, n.CreatePath(m, cube.PosFromVec3(mgl64.Vec3{x, y, z}), reachRange), speedModifier)
}

// MoveToEntity finds and follows a path to an entity.
func (n *PathNavigation) MoveToEntity(m *Mob, e world.Entity, speedModifier float64) bool {
	if v := n.vehicle; v != nil {
		return v.AI.nav.MoveToEntity(v, e, speedModifier)
	}
	if n.wallClimber {
		if path := n.CreatePathToEntity(m, e, 0); path != nil {
			return n.MoveTo(m, path, speedModifier)
		}
		if n.pathToPosition == nil {
			n.pathToPosition = new(cube.Pos)
		}
		*n.pathToPosition = cube.PosFromVec3(e.Position())
		n.speedModifier = speedModifier
		return true
	}
	return n.MoveToEntityReach(m, e, 1, speedModifier)
}

// MoveToEntityReach finds and follows a path to within reachRange of an
// entity.
func (n *PathNavigation) MoveToEntityReach(m *Mob, e world.Entity, reachRange int, speedModifier float64) bool {
	if v := n.vehicle; v != nil {
		return v.AI.nav.MoveToEntityReach(v, e, reachRange, speedModifier)
	}
	path := n.CreatePathToEntity(m, e, reachRange)
	return path != nil && n.MoveTo(m, path, speedModifier)
}

// tickNavigation ports PathNavigation.tick.
func (n *PathNavigation) tickNavigation(m *Mob) {
	if n.Paused != nil && n.Paused() {
		return
	}
	if n.wallClimber && n.IsDone() {
		n.tickWallClimber(m)
		return
	}
	n.tick++
	if n.hasDelayedRecomputation {
		n.RecomputePath(m)
	}
	if n.IsDone() {
		return
	}
	width := m.Width()
	switch {
	case n.canUpdatePath(m):
		n.followThePath(m, width)
	case n.eval.fly && n.path != nil && !n.path.Done():
		// FlyingPathNavigation.tick: a mob that may not follow its path
		// passes the nodes it flies through.
		next := n.path.entityPosAtNode(width, n.path.next)
		if m.BlockPos() == cube.PosFromVec3(next) {
			n.path.Advance()
		}
	case n.path != nil && !n.path.Done():
		pos := n.tempMobPos(m)
		next := n.path.entityPosAtNode(width, n.path.next)
		if pos[1] > next[1] && !m.OnGround() && math.Floor(pos[0]) == math.Floor(next[0]) && math.Floor(pos[2]) == math.Floor(next[2]) {
			n.path.Advance()
		}
	}
	if !n.IsDone() {
		target := n.path.entityPosAtNode(width, n.path.next)
		m.AI.move.SetWantedPosition(target[0], n.groundY(m, target), target[2], n.speedModifier)
	}
}

// tickWallClimber ports the tick of WallClimberNavigation without a path.
func (n *PathNavigation) tickWallClimber(m *Mob) {
	if n.pathToPosition == nil {
		return
	}
	p := *n.pathToPosition
	widthSqr := m.Width()
	widthSqr *= widthSqr
	column := cube.PosFromVec3(mgl64.Vec3{float64(p.X()), m.data.Pos[1], float64(p.Z())})
	nearP := p.Vec3Centre().Sub(m.data.Pos).LenSqr() < widthSqr
	if !nearP && (m.data.Pos[1] <= float64(p.Y()) || column.Vec3Centre().Sub(m.data.Pos).LenSqr() >= widthSqr) {
		m.AI.move.SetWantedPosition(float64(p.X()), float64(p.Y()), float64(p.Z()), n.speedModifier)
		return
	}
	n.pathToPosition = nil
}

func (n *PathNavigation) groundY(m *Mob, target mgl64.Vec3) float64 {
	if n.amphibious || n.swim != nil || n.eval.fly {
		return target[1]
	}
	pos := cube.PosFromVec3(target)
	below := pos.Side(cube.FaceDown)
	if rid, ok := m.tx.BlockRID(below); ok {
		reg := m.tx.World().BlockRegistry()
		flags := reg.BlockFlags(rid)
		if flags.EmptyCollision() {
			if rid == reg.AirRuntimeID() {
				return target[1]
			}
			return float64(below.Y())
		}
		if flags.FullCubeCollision() {
			return float64(below.Y()) + 1
		}
	}
	b := pathBlockAt(m.tx, below)
	// Only the highest face matters here. Avoid boxing the slab or stair
	// model and building stair collision boxes on every navigation tick.
	switch shape := b.(type) {
	case block.Air:
		return target[1]
	case block.Slab:
		if !shape.Double && !shape.Top {
			return float64(below.Y()) + .5
		}
		return float64(below.Y()) + 1
	case block.Stairs:
		// Every stair corner reaches the top, in either orientation.
		return float64(below.Y()) + 1
	}
	top, ok := collisionTop(m.tx, below, b)
	if !ok {
		return float64(below.Y())
	}
	return float64(below.Y()) + top
}

// followThePath ports PathNavigation.followThePath.
func (n *PathNavigation) followThePath(m *Mob, width float64) {
	pos := n.tempMobPos(m)
	if width > .75 {
		n.maxDistanceToWaypoint = width / 2
	} else {
		n.maxDistanceToWaypoint = .75 - width/2
	}
	node := n.path.nextNodePos()
	xd := math.Abs(m.data.Pos[0] - (float64(node.X()) + .5))
	yd := math.Abs(m.data.Pos[1] - float64(node.Y()))
	zd := math.Abs(m.data.Pos[2] - (float64(node.Z()) + .5))
	// PathNavigation.getMaxVerticalDistanceToWaypoint, half a block for
	// swimmers.
	maxYd := 1.0
	if n.swim != nil {
		maxYd = .5
	}
	close := xd < n.maxDistanceToWaypoint && zd < n.maxDistanceToWaypoint && yd < maxYd
	if close || n.canCutCorner(n.path.nodes[n.path.next].typ) && n.shouldTargetNextNode(m, pos, width) {
		n.path.Advance()
	}
	n.doStuckDetection(m, pos)
}

func (n *PathNavigation) canCutCorner(t PathType) bool {
	if n.frog && t == PathWaterBorder {
		return false
	}
	return canCutCorner(t)
}

func canCutCorner(t PathType) bool {
	return t != PathFireInNeighbour && t != PathDamagingInNeighbour && t != PathWalkableDoor
}

// shouldTargetNextNode ports PathNavigation.shouldTargetNextNodeInDirection.
func (n *PathNavigation) shouldTargetNextNode(m *Mob, pos mgl64.Vec3, width float64) bool {
	if n.path.next+1 >= n.path.NodeCount() {
		return false
	}
	curNode := n.path.nextNodePos()
	current := mgl64.Vec3{float64(curNode[0]) + .5, float64(curNode[1]), float64(curNode[2]) + .5}
	toCurrent := current.Sub(pos)
	currentSqr := toCurrent.LenSqr()
	if currentSqr >= 4 {
		return false
	}
	if (n.eval.fly || n.swim != nil || n.amphibious && m.InLiquid()) && n.canMoveDirectly(m, pos, n.path.entityPosAtNode(width, n.path.next)) {
		return true
	}
	nextPos := n.path.nodePos(n.path.next + 1)
	next := mgl64.Vec3{float64(nextPos[0]) + .5, float64(nextPos[1]), float64(nextPos[2]) + .5}
	toNext := next.Sub(pos)
	nextSqr := toNext.LenSqr()
	if nextSqr >= currentSqr && currentSqr >= .5 {
		return false
	}
	if currentSqr == 0 || nextSqr == 0 {
		return false
	}
	return toNext.Dot(toCurrent) < 0
}

// doStuckDetection ports PathNavigation.doStuckDetection.
func (n *PathNavigation) doStuckDetection(m *Mob, pos mgl64.Vec3) {
	if n.tick-n.lastStuckCheck > 100 {
		speed := m.Speed()
		if speed < 1 {
			speed *= speed
		}
		threshold := speed * 100 * .25
		n.stuck = pos.Sub(n.lastStuckCheckPos).LenSqr() < threshold*threshold
		if n.stuck {
			n.Stop()
		}
		n.lastStuckCheck = n.tick
		n.lastStuckCheckPos = pos
	}
	if n.path == nil || n.path.Done() {
		return
	}
	node := n.path.nextNodePos()
	time := m.GameTime()
	if node == n.timeoutCachedNode {
		n.timeoutTimer += time - n.lastTimeoutCheck
	} else {
		n.timeoutCachedNode = node
		dist := pos.Sub(mgl64.Vec3{float64(node[0]) + .5, float64(node[1]), float64(node[2]) + .5}).Len()
		n.timeoutLimit = 0
		if speed := m.Speed(); speed > 0 {
			n.timeoutLimit = dist / speed * 20
		}
	}
	if n.timeoutLimit > 0 && float64(n.timeoutTimer) > n.timeoutLimit*3 {
		n.resetStuckTimeout()
		n.Stop()
	}
	n.lastTimeoutCheck = time
}

func (n *PathNavigation) resetStuckTimeout() {
	n.timeoutCachedNode = cube.Pos{}
	n.timeoutTimer, n.timeoutLimit = 0, 0
	n.stuck = false
}

// trimPath ports PathNavigation.trimPath and that of GroundPathNavigation:
// paths step over cauldrons and end where the shade ends for mobs that
// avoid the sun.
func (n *PathNavigation) trimPath(m *Mob) {
	if n.path == nil {
		return
	}
	for i, node := range n.path.nodes {
		if _, cauldron := pathBlockAt(m.tx, node.Pos()).(block.Cauldron); !cauldron {
			continue
		}
		n.path.nodes[i] = node.cloneAndMove(node.x, node.y+1, node.z)
		if i+1 < len(n.path.nodes) && node.y >= n.path.nodes[i+1].y {
			next := n.path.nodes[i+1]
			n.path.nodes[i+1] = node.cloneAndMove(next.x, node.y+1, next.z)
		}
	}
	if !n.AvoidSun || canSeeSky(m.tx, cube.PosFromVec3(m.data.Pos.Add(mgl64.Vec3{0, .5}))) {
		return
	}
	for i, node := range n.path.nodes {
		if canSeeSky(m.tx, node.Pos()) {
			n.path.truncate(i)
			return
		}
	}
}

// canSeeSky reports if a position sees the sky, as Level.canSeeSky.
func canSeeSky(tx *world.Tx, pos cube.Pos) bool {
	return tx.SkyLight(pos) >= 15
}

// canUpdatePath reports if the mob may find a new path: when it stands,
// swims or rides.
func (n *PathNavigation) canUpdatePath(m *Mob) bool {
	if n.swim != nil {
		return n.swim.allowBreaching || m.InLiquid()
	}
	if n.eval.fly {
		return n.eval.canFloat && m.InLiquid() || m.Riding() == nil
	}
	return n.amphibious || m.OnGround() || m.InLiquid() || m.Riding() != nil
}

// canMoveDirectly ports PathNavigation.canMoveDirectly: a swimming
// amphibious mob heads straight for the next node it sees, and a flying mob
// for one it sees past blocks and liquids.
func (n *PathNavigation) canMoveDirectly(m *Mob, from, to mgl64.Vec3) bool {
	if n.eval.fly && n.flyThroughLiquids {
		return clipMiss(m.tx, from, mgl64.Vec3{to[0], to[1] + m.Height()*.5, to[2]})
	}
	if n.eval.fly {
		return clipMissFluids(m.tx, from, mgl64.Vec3{to[0], to[1] + m.Height()*.5, to[2]})
	}
	if n.swim == nil && (!n.amphibious || !m.InLiquid()) {
		return false
	}
	return clipMiss(m.tx, from, mgl64.Vec3{to[0], to[1] + m.Height()*.5, to[2]})
}

// tempMobPos ports GroundPathNavigation.getTempMobPos, that of
// AmphibiousPathNavigation, the middle of the mob, and that of
// FlyingPathNavigation, its feet.
func (n *PathNavigation) tempMobPos(m *Mob) mgl64.Vec3 {
	if n.eval.fly {
		return m.data.Pos
	}
	if n.amphibious || n.swim != nil {
		return mgl64.Vec3{m.data.Pos[0], m.data.Pos[1] + m.Height()*.5, m.data.Pos[2]}
	}
	return mgl64.Vec3{m.data.Pos[0], float64(n.surfaceY(m)), m.data.Pos[2]}
}

func (n *PathNavigation) surfaceY(m *Mob) int {
	if m.InWater() && n.eval.canFloat {
		x, z := int(math.Floor(m.data.Pos[0])), int(math.Floor(m.data.Pos[2]))
		surface := int(math.Floor(m.data.Pos[1]))
		for steps := 0; pathWater(m.tx, cube.Pos{x, surface, z}); steps++ {
			if steps > 16 {
				return int(math.Floor(m.data.Pos[1]))
			}
			surface++
		}
		return surface
	}
	return int(math.Floor(m.data.Pos[1] + .5))
}

// IsStableDestination reports if a mob may stand at a position: on a full,
// solid block, as PathNavigation.isStableDestination.
func (n *PathNavigation) IsStableDestination(tx *world.Tx, pos cube.Pos) bool {
	if n.StableDestination != nil {
		return n.StableDestination(tx, pos)
	}
	if n.eval.fly {
		// FlyingPathNavigation: a block with a full top to land on.
		return pathBlockAt(tx, pos).Model().FaceSolid(pos, cube.FaceUp, tx)
	}
	if n.swim != nil {
		b := pathBlockAt(tx, pos)
		return !fullCollisionCube(tx, pos, b)
	}
	return n.groundStable(tx, pos)
}

// groundStable ports GroundPathNavigation.isStableDestination: a mob stands
// on a block with a full top, or an amphibious mob on any block.
func (n *PathNavigation) groundStable(tx *world.Tx, pos cube.Pos) bool {
	below := pos.Side(cube.FaceDown)
	b := pathBlockAt(tx, below)
	if n.amphibious {
		return !isAir(b)
	}
	return fullCollisionCube(tx, below, b) && b.Model().FaceSolid(below, cube.FaceUp, tx)
}
