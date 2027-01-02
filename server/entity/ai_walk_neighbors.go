package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// horizontalDirections are Java's Direction.Plane.HORIZONTAL in order:
// north, east, south and west.
var horizontalDirections = [4]cube.Pos{{0, 0, -1}, {1, 0, 0}, {0, 0, 1}, {-1, 0, 0}}

// direction2D returns Direction.get2DDataValue of a horizontal direction.
func direction2D(i int) int { return [4]int{2, 3, 0, 1}[i] }

// start ports WalkNodeEvaluator.getStart, and that of
// AmphibiousNodeEvaluator for a mob in water.
func (w *walkNodeEvaluator) start() *pathNodeData {
	m := w.m
	if w.amphibious && m.InWater() {
		bb := m.BBox()
		y := bb.Min()[1] + .5
		if w.frog {
			y = bb.Min()[1]
		}
		return w.startNode(int(math.Floor(bb.Min()[0])), int(math.Floor(y)), int(math.Floor(bb.Min()[2])))
	}
	pos := m.data.Pos
	x, z := int(math.Floor(pos[0])), int(math.Floor(pos[2]))
	w.scratch.reader.chunkVersion(int32(x>>4), int32(z>>4))
	startY := int(math.Floor(pos[1]))
	switch {
	case w.canFloat && m.InWater():
		for pathWater(w.pw, cube.Pos{x, startY, z}) {
			startY++
		}
		startY--
	case m.OnGround():
		startY = int(math.Floor(pos[1] + .5))
	default:
		y := int(math.Floor(pos[1] + 1))
		minY := w.scratch.reader.minY
		for y > minY {
			startY = y
			y--
			below := cube.Pos{x, y, z}
			if b := w.blockAt(below); !isAir(b) && !pathfindableLand(w.pw, below, b) {
				break
			}
		}
	}
	if !w.canStartAt(x, startY, z) {
		bb := m.BBox()
		for _, corner := range [4][2]float64{{bb.Min()[0], bb.Min()[2]}, {bb.Min()[0], bb.Max()[2]}, {bb.Max()[0], bb.Min()[2]}, {bb.Max()[0], bb.Max()[2]}} {
			cx, cz := int(math.Floor(corner[0])), int(math.Floor(corner[1]))
			if w.canStartAt(cx, startY, cz) {
				return w.startNode(cx, startY, cz)
			}
		}
	}
	return w.startNode(x, startY, z)
}

func (w *walkNodeEvaluator) startNode(x, y, z int) *pathNodeData {
	n := w.node(x, y, z)
	n.typ = w.cachedPathType(x, y, z)
	n.costMalus = float32(w.scratch.malus[n.typ])
	return n
}

func (w *walkNodeEvaluator) canStartAt(x, y, z int) bool {
	t := w.cachedPathType(x, y, z)
	return t != PathOpen && w.scratch.malus[t] >= 0
}

// neighbours ports WalkNodeEvaluator.getNeighbors.
func (w *walkNodeEvaluator) neighbours(out []*pathNodeData, pos *pathNodeData) int {
	p, jumpSize := 0, 0
	above := w.cachedPathType(pos.x, pos.y+1, pos.z)
	current := w.cachedPathType(pos.x, pos.y, pos.z)
	if w.scratch.malus[above] >= 0 && current != PathStickyHoney {
		jumpSize = w.jumpStep
	}
	height := w.floorLevel(cube.Pos{pos.x, pos.y, pos.z})
	for i, d := range horizontalDirections {
		n := w.findAcceptedNode(pos.x+d[0], pos.y, pos.z+d[2], jumpSize, height, i, current)
		w.reusable[direction2D(i)] = n
		if n != nil && !n.closed && (n.costMalus >= 0 || pos.costMalus < 0) {
			out[p] = n
			p++
		}
	}
	for i, d := range horizontalDirections {
		second := (i + 1) & 3
		if !w.diagonalValid(pos, w.reusable[direction2D(i)], w.reusable[direction2D(second)]) {
			continue
		}
		s := horizontalDirections[second]
		n := w.findAcceptedNode(pos.x+d[0]+s[0], pos.y, pos.z+d[2]+s[2], jumpSize, height, i, current)
		if n != nil && !n.closed && n.typ != PathWalkableDoor && n.costMalus >= 0 {
			out[p] = n
			p++
		}
	}
	if w.amphibious {
		// AmphibiousNodeEvaluator.getNeighbors: a swimmer also moves up and
		// down through water.
		up := w.findAcceptedNode(pos.x, pos.y+1, pos.z, max(0, jumpSize-1), height, directionUp, current)
		down := w.findAcceptedNode(pos.x, pos.y-1, pos.z, jumpSize, height, directionDown, current)
		if up != nil && !up.closed && (up.costMalus >= 0 || pos.costMalus < 0) && up.typ == PathWater {
			out[p] = up
			p++
		}
		if down != nil && !down.closed && (down.costMalus >= 0 || pos.costMalus < 0) && down.typ == PathWater && current != PathTrapdoor {
			out[p] = down
			p++
		}
		if w.prefersShallow {
			shallowLimit := w.seaLevel - 10
			for _, n := range out[:p] {
				if n.typ == PathWater && n.y < shallowLimit {
					n.costMalus++
				}
			}
		}
	}
	return p
}

// directionUp and directionDown follow the horizontal directions for the
// vertical neighbours of amphibious paths.
const (
	directionUp = iota + 4
	directionDown
)

// directionStep returns the horizontal step of a direction, none for up and
// down.
func directionStep(dir int) cube.Pos {
	if dir < len(horizontalDirections) {
		return horizontalDirections[dir]
	}
	return cube.Pos{}
}

// diagonalValid ports WalkNodeEvaluator.isDiagonalValid(Node, Node, Node).
func (w *walkNodeEvaluator) diagonalValid(pos, ew, ns *pathNodeData) bool {
	if ns == nil || ew == nil || ns.y > pos.y || ew.y > pos.y {
		return false
	}
	if ew.typ == PathWalkableDoor || ns.typ == PathWalkableDoor {
		return false
	}
	if w.mobWidth > 1 && (ew.costMalus > 0 || ns.costMalus > 0) {
		return false
	}
	betweenPosts := ns.typ == PathFence && ew.typ == PathFence && w.mobWidth < .5
	return (ns.y < pos.y || ns.costMalus >= 0 || betweenPosts) && (ew.y < pos.y || ew.costMalus >= 0 || betweenPosts)
}

func partialCollision(t PathType) bool {
	return t == PathFence || t == PathDoorWoodClosed || t == PathDoorIronClosed
}

// canReachWithoutCollision ports the method of WalkNodeEvaluator.
func (w *walkNodeEvaluator) canReachWithoutCollision(to *pathNodeData) bool {
	bb := w.m.BBox()
	size := (bb.Width() + bb.Height() + bb.Length()) / 3
	if !isFiniteFloat(size) || size <= 0 {
		return false
	}
	delta := mgl64.Vec3{
		float64(to.x) - w.m.data.Pos[0] + bb.Width()/2,
		float64(to.y) - w.m.data.Pos[1] + bb.Height()/2,
		float64(to.z) - w.m.data.Pos[2] + bb.Length()/2,
	}
	steps := int(math.Ceil(delta.Len() / size))
	if steps <= 0 {
		return true
	}
	delta = delta.Mul(1 / float64(steps))
	for range steps {
		bb = bb.Translate(delta)
		if w.hasCollisions(bb) {
			return false
		}
	}
	return true
}

// floorLevel ports WalkNodeEvaluator.getFloorLevel, caching per-position
// results for the duration of one search.
func (w *walkNodeEvaluator) floorLevel(pos cube.Pos) float64 {
	w.scratch.reader.chunkVersion(int32(pos[0]>>4), int32(pos[2]>>4))
	key := pathNodeKey(pos[0], pos[1], pos[2])
	if fl, ok := w.scratch.floors.get(key); ok {
		return fl
	}
	var fl float64
	if (w.canFloat || w.amphibious) && pathWater(w.pw, pos) {
		fl = float64(pos[1]) + .5
	} else {
		fl = pathFloorLevel(w.pw, pos)
	}
	w.scratch.floors.put(key, fl)
	return fl
}

// pathFloorLevel returns the height of the floor of a position: the top of
// the collision shape of the block below.
func pathFloorLevel(tx pathWorld, pos cube.Pos) float64 {
	below := pos.Side(cube.FaceDown)
	if rid, ok := tx.BlockRID(below); ok {
		flags := tx.World().BlockRegistry().BlockFlags(rid)
		if flags.EmptyCollision() {
			return float64(below.Y())
		}
		if flags.FullCubeCollision() {
			return float64(below.Y()) + 1
		}
	}
	b := pathBlockAt(tx, below)
	if isAir(b) {
		return float64(below.Y())
	}
	top, ok := collisionTop(tx, below, b)
	if !ok {
		return float64(below.Y())
	}
	return float64(below.Y()) + top
}

// collisionTop returns the top of the collision shape of a block.
func collisionTop(tx pathWorld, pos cube.Pos, b world.Block) (float64, bool) {
	boxes := b.Model().BBox(pos, tx)
	if len(boxes) == 0 {
		return 0, false
	}
	top := 0.0
	for _, bb := range boxes {
		top = math.Max(top, bb.Max()[1])
	}
	return top, true
}

// findAcceptedNode ports WalkNodeEvaluator.findAcceptedNode.
func (w *walkNodeEvaluator) findAcceptedNode(x, y, z, jumpSize int, nodeHeight float64, dir int, current PathType) *pathNodeData {
	var best *pathNodeData
	if w.floorLevel(cube.Pos{x, y, z})-nodeHeight > w.maxStepUp {
		return nil
	}
	t := w.cachedPathType(x, y, z)
	cost := w.scratch.malus[t]
	if cost >= 0 {
		best = w.nodeWithCost(x, y, z, t, cost)
	}
	if partialCollision(current) && best != nil && best.costMalus >= 0 && !w.canReachWithoutCollision(best) {
		best = nil
	}
	if t == PathWalkable || w.amphibious && t == PathWater {
		return best
	}
	switch {
	case (best == nil || best.costMalus < 0) && jumpSize > 0 && (t != PathFence || w.canWalkOverFences) && t != PathUnpassableRail && t != PathTrapdoor && t != PathPowderSnow:
		best = w.tryJumpOn(x, y, z, jumpSize, nodeHeight, dir, current)
	case !w.amphibious && t == PathWater && !w.canFloat:
		best = w.firstNonWaterBelow(x, y, z, best)
	case t == PathOpen:
		best = w.firstGroundNodeBelow(x, y, z)
	case partialCollision(t) && best == nil:
		best = w.closedNode(x, y, z, t)
	}
	return best
}

func (w *walkNodeEvaluator) nodeWithCost(x, y, z int, t PathType, cost float64) *pathNodeData {
	n := w.node(x, y, z)
	n.typ = t
	n.costMalus = max(n.costMalus, float32(cost))
	return n
}

func (w *walkNodeEvaluator) blockedNode(x, y, z int) *pathNodeData {
	n := w.node(x, y, z)
	n.typ, n.costMalus = PathBlocked, -1
	return n
}

func (w *walkNodeEvaluator) closedNode(x, y, z int, t PathType) *pathNodeData {
	n := w.node(x, y, z)
	n.closed, n.typ, n.costMalus = true, t, float32(t.Malus())
	return n
}

// tryJumpOn ports WalkNodeEvaluator.tryJumpOn.
func (w *walkNodeEvaluator) tryJumpOn(x, y, z, jumpSize int, nodeHeight float64, dir int, current PathType) *pathNodeData {
	above := w.findAcceptedNode(x, y+1, z, jumpSize-1, nodeHeight, dir, current)
	if above == nil {
		return nil
	}
	if w.mobWidth >= 1 || above.typ != PathOpen && above.typ != PathWalkable {
		return above
	}
	d := directionStep(dir)
	cx, cz := float64(x-d[0])+.5, float64(z-d[2])+.5
	half := w.mobWidth / 2
	floorFrom := w.floorLevel(cube.PosFromVec3(mgl64.Vec3{cx, float64(y + 1), cz}))
	floorTo := w.floorLevel(cube.Pos{above.x, above.y, above.z})
	box := cube.Box(cx-half, floorFrom+.001, cz-half, cx+half, w.mobHeight+floorTo-.002, cz+half)
	if w.hasCollisions(box) {
		return nil
	}
	return above
}

func (w *walkNodeEvaluator) firstNonWaterBelow(x, y, z int, best *pathNodeData) *pathNodeData {
	minY := w.scratch.reader.minY
	for y--; y > minY; y-- {
		t := w.cachedPathType(x, y, z)
		if t != PathWater {
			return best
		}
		best = w.nodeWithCost(x, y, z, t, w.scratch.malus[t])
	}
	return best
}

func (w *walkNodeEvaluator) firstGroundNodeBelow(x, y, z int) *pathNodeData {
	maxFall := w.maxFall
	minY := w.scratch.reader.minY
	for current := y - 1; current >= minY; current-- {
		if y-current > maxFall {
			return w.blockedNode(x, current, z)
		}
		t := w.cachedPathType(x, current, z)
		cost := w.scratch.malus[t]
		if t != PathOpen {
			if cost >= 0 {
				return w.nodeWithCost(x, current, z, t, cost)
			}
			return w.blockedNode(x, current, z)
		}
	}
	return w.blockedNode(x, y, z)
}

// hasCollisions reports if a block collides with a box.
func (w *walkNodeEvaluator) hasCollisions(box cube.BBox) bool {
	if w.scratch.collisions != nil {
		if c, ok := w.scratch.collisions[box]; ok {
			return c
		}
	}
	w.scratch.reader.trackBox(box)
	c := !boxFree(w.pw, box)
	if w.scratch.collisions == nil {
		w.scratch.collisions = make(map[cube.BBox]bool, 16)
	}
	w.scratch.collisions[box] = c
	return c
}

// boxFree reports if no block collides with a box.
func boxFree(tx pathWorld, box cube.BBox) bool {
	minX, minY, minZ := int(math.Floor(box.Min()[0])), int(math.Floor(box.Min()[1]))-1, int(math.Floor(box.Min()[2]))
	maxX, maxY, maxZ := int(math.Floor(box.Max()[0])), int(math.Floor(box.Max()[1])), int(math.Floor(box.Max()[2]))
	reg := tx.World().BlockRegistry()
	rng := tx.Range()
	minY = max(minY, rng[0])
	maxY = min(maxY, rng[1])
	for x := minX; x <= maxX; x++ {
		fx := float64(x)
		for y := minY; y <= maxY; y++ {
			fy := float64(y)
			for z := minZ; z <= maxZ; z++ {
				pos := cube.Pos{x, y, z}
				if rid, ok := tx.BlockRID(pos); ok {
					flags := reg.BlockFlags(rid)
					if flags.EmptyCollision() {
						continue
					}
					if flags.FullCubeCollision() {
						fz := float64(z)
						if cube.Box(fx, fy, fz, fx+1, fy+1, fz+1).IntersectsWith(box) {
							return false
						}
						continue
					}
				}
				b := pathBlockAt(tx, pos)
				if isAir(b) {
					continue
				}
				for _, bb := range b.Model().BBox(pos, tx) {
					if bb.Translate(pos.Vec3()).IntersectsWith(box) {
						return false
					}
				}
			}
		}
	}
	return true
}

// maxFallDistance ports Mob.getMaxFallDistance: how far a mob drops down a
// path, further when it chases a target with health to spare.
func (m *Mob) maxFallDistance() int {
	if m.Target() == nil {
		return 3
	}
	l, ok := m.Self.(Living)
	if !ok {
		return 3
	}
	sacrifice := int(l.Health() - l.MaxHealth()*.33)
	difficulty, _ := world.DifficultyID(m.tx.World().Difficulty())
	sacrifice -= (3 - difficulty) * 4
	return 3 + max(sacrifice, 0)
}
