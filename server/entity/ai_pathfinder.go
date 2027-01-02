package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/go-gl/mathgl/mgl64"
)

// PathType is what a block is to a mob finding a path through it, ported
// from Java's PathType.
type PathType uint8

const (
	PathBlocked PathType = iota
	PathOpen
	PathWalkable
	PathWalkableDoor
	PathTrapdoor
	PathPowderSnow
	PathOnTopOfPowderSnow
	PathFence
	PathLava
	PathWater
	PathWaterBorder
	PathRail
	PathUnpassableRail
	PathFireInNeighbour
	PathFire
	PathDamagingInNeighbour
	PathDamaging
	PathDoorOpen
	PathDoorWoodClosed
	PathDoorIronClosed
	PathBreach
	PathLeaves
	PathStickyHoney
	PathCocoa
	PathDamageCautious
	PathOnTopOfTrapdoor
	PathBigMobsCloseToDanger
	pathTypeCount
)

// pathMaluses are the default maluses of the path types.
var pathMaluses = [pathTypeCount]float64{
	PathBlocked: -1, PathPowderSnow: -1, PathFence: -1, PathLava: -1, PathWater: 8, PathWaterBorder: 8,
	PathUnpassableRail: -1, PathFireInNeighbour: 8, PathFire: 16, PathDamagingInNeighbour: 8, PathDamaging: -1,
	PathDoorWoodClosed: -1, PathDoorIronClosed: -1, PathBreach: 4, PathLeaves: -1, PathStickyHoney: 8,
	PathBigMobsCloseToDanger: 4,
}

// Malus returns the cost a mob adds to a path through the type by default,
// negative where it never goes.
func (t PathType) Malus() float64 { return pathMaluses[t] }

// pathNodeData is a node of a path, ported from Java's Node.
// Keeping the pointer first and the small fields last fits a node in
// 64 bytes on 64-bit systems, both in the search arena and in results.
type pathNodeData struct {
	cameFrom       *pathNodeData
	x, y, z        int
	heapIdx        int
	g, h, f        float32
	walkedDistance float32
	costMalus      float32
	typ            PathType
	closed         bool
	evaluated      bool
}

// Pos returns the block position of the node.
func (n *pathNodeData) Pos() cube.Pos { return cube.Pos{n.x, n.y, n.z} }

func (n *pathNodeData) cloneAndMove(x, y, z int) *pathNodeData {
	c := *n
	c.x, c.y, c.z = x, y, z
	return &c
}

var pathSmallDist = [4]float32{0, 1, float32(math.Sqrt2), 1.7320508075688772}

func (n *pathNodeData) distanceTo(o *pathNodeData) float32 {
	dx, dy, dz := o.x-n.x, o.y-n.y, o.z-n.z
	if d2 := dx*dx + dy*dy + dz*dz; uint(d2) < 4 {
		return pathSmallDist[d2]
	}
	xd, yd, zd := float32(dx), float32(dy), float32(dz)
	return float32(math.Sqrt(float64(xd*xd + yd*yd + zd*zd)))
}

func (n *pathNodeData) distanceManhattan(x, y, z int) float32 {
	return float32(absInt(x-n.x) + absInt(y-n.y) + absInt(z-n.z))
}

func (n *pathNodeData) inOpenSet() bool { return n.heapIdx >= 0 }

// pathHeapQueue is the open set of a path finder, ported from Java's
// BinaryHeap.
type pathHeapQueue struct {
	heap []*pathNodeData
}

func (h *pathHeapQueue) reset() {
	if len(h.heap) > 0 {
		clear(h.heap)
		h.heap = h.heap[:0]
	}
}

func (h *pathHeapQueue) insert(n *pathNodeData) {
	h.heap = append(h.heap, n)
	n.heapIdx = len(h.heap) - 1
	h.upHeap(n.heapIdx)
}

func (h *pathHeapQueue) pop() *pathNodeData {
	popped := h.heap[0]
	last := len(h.heap) - 1
	h.heap[0] = h.heap[last]
	h.heap[last] = nil
	h.heap = h.heap[:last]
	if len(h.heap) > 0 {
		h.downHeap(0)
	}
	popped.heapIdx = -1
	return popped
}

func (h *pathHeapQueue) changeCost(n *pathNodeData, cost float32) {
	old := n.f
	n.f = cost
	if cost < old {
		h.upHeap(n.heapIdx)
	} else {
		h.downHeap(n.heapIdx)
	}
}

func (h *pathHeapQueue) upHeap(idx int) {
	n := h.heap[idx]
	nf := n.f
	for idx > 0 {
		parentIdx := (idx - 1) >> 1
		parent := h.heap[parentIdx]
		if !(nf < parent.f) {
			break
		}
		h.heap[idx] = parent
		parent.heapIdx = idx
		idx = parentIdx
	}
	h.heap[idx] = n
	n.heapIdx = idx
}

var posInf32 = float32(math.Inf(1))

func (h *pathHeapQueue) downHeap(idx int) {
	n := h.heap[idx]
	nf := n.f
	size := len(h.heap)
	for {
		left := 1 + idx<<1
		right := left + 1
		if left >= size {
			break
		}
		leftNode := h.heap[left]
		var rightNode *pathNodeData
		rightCost := posInf32
		if right < size {
			rightNode = h.heap[right]
			rightCost = rightNode.f
		}
		if leftNode.f < rightCost {
			if !(leftNode.f < nf) {
				break
			}
			h.heap[idx] = leftNode
			leftNode.heapIdx = idx
			idx = left
		} else {
			if !(rightCost < nf) {
				break
			}
			h.heap[idx] = rightNode
			rightNode.heapIdx = idx
			idx = right
		}
	}
	h.heap[idx] = n
	n.heapIdx = idx
}

// mobPath is a path a mob follows, ported from Java's Path.
type mobPath struct {
	nodes        []*pathNodeData
	next         int
	target       cube.Pos
	distToTarget float32
	reached      bool
}

func newMobPath(nodes []*pathNodeData, target cube.Pos, reached bool) *mobPath {
	p := &mobPath{nodes: nodes}
	p.setTarget(target, reached)
	return p
}

func (p *mobPath) setTarget(target cube.Pos, reached bool) {
	p.target, p.reached, p.distToTarget = target, reached, math.MaxFloat32
	if len(p.nodes) > 0 {
		p.distToTarget = p.EndNode().distanceManhattan(target.X(), target.Y(), target.Z())
	}
}

// allocMobPath allocates short paths and their node pointers together.
// Keeping the arrays out of mobPath itself keeps shallow copies cheap
// for the unreachable path cache.
func allocMobPath(count int) *mobPath {
	switch {
	case count == 0:
		return &mobPath{}
	case count <= 8:
		p := new(struct {
			mobPath
			refs [8]*pathNodeData
		})
		p.nodes = p.refs[:count:count]
		return &p.mobPath
	case count <= 12:
		p := new(struct {
			mobPath
			refs [12]*pathNodeData
		})
		p.nodes = p.refs[:count:count]
		return &p.mobPath
	case count <= 16:
		p := new(struct {
			mobPath
			refs [16]*pathNodeData
		})
		p.nodes = p.refs[:count:count]
		return &p.mobPath
	case count <= 24:
		p := new(struct {
			mobPath
			refs [24]*pathNodeData
		})
		p.nodes = p.refs[:count:count]
		return &p.mobPath
	default:
		return &mobPath{nodes: make([]*pathNodeData, count)}
	}
}

// Advance moves on to the next node of the path.
func (p *mobPath) Advance() { p.next++ }

// Done reports if the mob walked the whole path.
func (p *mobPath) Done() bool { return p.next >= len(p.nodes) }

// NodeCount returns the number of nodes of the path.
func (p *mobPath) NodeCount() int { return len(p.nodes) }

// EndNode returns the last node of the path, or nil.
func (p *mobPath) EndNode() *pathNodeData {
	if len(p.nodes) == 0 {
		return nil
	}
	return p.nodes[len(p.nodes)-1]
}

// CanReach reports if the path reaches its target.
func (p *mobPath) CanReach() bool { return p.reached }

// Target returns the position the path was found towards.
func (p *mobPath) Target() cube.Pos { return p.target }

func (p *mobPath) nextNodePos() cube.Pos { return p.nodes[p.next].Pos() }

func (p *mobPath) nodePos(i int) cube.Pos { return p.nodes[i].Pos() }

// entityPosAtNode returns where the mob stands at node i, ported from
// Path.getEntityPosAtNode.
func (p *mobPath) entityPosAtNode(width float64, i int) mgl64.Vec3 {
	n := p.nodes[i]
	offset := float64(int(width+1)) * .5
	return mgl64.Vec3{float64(n.x) + offset, float64(n.y), float64(n.z) + offset}
}

func (p *mobPath) truncate(index int) {
	if len(p.nodes) > index {
		clear(p.nodes[index:])
		p.nodes = p.nodes[:index]
	}
}

func (p *mobPath) sameAs(o *mobPath) bool {
	if o == nil || len(o.nodes) != len(p.nodes) {
		return false
	}
	for i, n := range p.nodes {
		if m := o.nodes[i]; m.x != n.x || m.y != n.y || m.z != n.z {
			return false
		}
	}
	return true
}

// pathTarget is a target of a path finder, ported from Java's Target.
type pathTarget struct {
	pos           cube.Pos
	bestHeuristic float32
	bestNode      *pathNodeData
	reached       bool
}

func (t *pathTarget) updateBest(h float32, n *pathNodeData) {
	if h < t.bestHeuristic {
		t.bestHeuristic, t.bestNode = h, n
	}
}

// nodeEvaluator finds the nodes a mob may move to, as Java's NodeEvaluator.
type nodeEvaluator interface {
	pathWorld(m *Mob) pathWorld
	prepare(m *Mob, scratch *pathSearchScratch, cache *pathTypeCache)
	done()
	start() *pathNodeData
	neighbours(out []*pathNodeData, pos *pathNodeData) int
}

// updateTargetHeuristics computes the minimum Euclidean distance from n to any
// target, updating each target's closest visited node along the way.
func updateTargetHeuristics(ts []pathTarget, n *pathNodeData) float32 {
	if len(ts) == 1 {
		t := &ts[0]
		xd, yd, zd := float32(t.pos[0]-n.x), float32(t.pos[1]-n.y), float32(t.pos[2]-n.z)
		h := float32(math.Sqrt(float64(xd*xd + yd*yd + zd*zd)))
		if h < t.bestHeuristic {
			t.bestHeuristic, t.bestNode = h, n
		}
		return h
	}
	best := float32(math.MaxFloat32)
	for i := range ts {
		t := &ts[i]
		xd, yd, zd := float32(t.pos[0]-n.x), float32(t.pos[1]-n.y), float32(t.pos[2]-n.z)
		h := float32(math.Sqrt(float64(xd*xd + yd*yd + zd*zd)))
		t.updateBest(h, n)
		best = min(best, h)
	}
	return best
}

// selectBestMobPath reconstructs and picks the winning path across targets.
func selectBestMobPath(ts []pathTarget, reached bool) *mobPath {
	var best *mobPath
	for i := range ts {
		t := &ts[i]
		if reached && !t.reached || t.bestNode == nil {
			continue
		}
		p := reconstructMobPath(t.bestNode, t.pos, t.reached)
		switch {
		case best == nil:
			best = p
		case reached && p.NodeCount() < best.NodeCount():
			best = p
		case !reached && (p.distToTarget < best.distToTarget || p.distToTarget == best.distToTarget && p.NodeCount() < best.NodeCount()):
			best = p
		}
	}
	return best
}

// findPath finds a path from the mob to one of the targets with the A*
// search of Java's PathFinder.findPath.
func findPath(m *Mob, eval nodeEvaluator, targets []cube.Pos, maxPathLength float32, reachRange int, maxVisitedNodes int) *mobPath {
	return findPathOpt(m, eval, targets, maxPathLength, reachRange, maxVisitedNodes, true)
}

func findPathUncached(m *Mob, eval nodeEvaluator, targets []cube.Pos, maxPathLength float32, reachRange int, maxVisitedNodes int) *mobPath {
	return findPathOpt(m, eval, targets, maxPathLength, reachRange, maxVisitedNodes, false)
}

func findPathOpt(m *Mob, eval nodeEvaluator, targets []cube.Pos, maxPathLength float32, reachRange int, maxVisitedNodes int, useCache bool) *mobPath {
	scratch, typeCache := acquirePathScratch(eval.pathWorld(m))
	defer releasePathScratch(scratch)
	walkEval, isWalk := eval.(*walkNodeEvaluator)
	cacheEligible := useCache && isWalk && len(targets) == 1 && len(m.AI.maluses) == 0 && walkEval.blocked == nil
	eval.prepare(m, scratch, typeCache)
	defer eval.done()

	from := eval.start()
	if from == nil {
		return nil
	}
	var cache *sharedPathCache
	var key sharedPathKey
	if cacheEligible {
		var cached *mobPath
		var hit bool
		cached, cache, key, hit = trySharedPathLookup(walkEval, from, targets[0], reachRange, maxPathLength, maxVisitedNodes)
		if hit {
			return cached
		}
	}
	var targetBuf [4]pathTarget
	var ts []pathTarget
	if len(targets) <= len(targetBuf) {
		ts = targetBuf[:len(targets)]
	} else {
		ts = make([]pathTarget, len(targets))
	}
	for i, pos := range targets {
		ts[i] = pathTarget{pos: pos, bestHeuristic: math.MaxFloat32}
	}

	from.g = 0
	from.h = updateTargetHeuristics(ts, from)
	from.f = from.h
	open := &scratch.open
	open.reset()
	open.insert(from)

	reached := false
	reachF := float32(reachRange)
	count := 0
	neighbours := scratch.neighbours[:]
	for len(open.heap) > 0 {
		if count++; count >= maxVisitedNodes {
			break
		}
		current := open.pop()
		current.closed = true
		if len(ts) == 1 {
			t := &ts[0]
			if current.distanceManhattan(t.pos[0], t.pos[1], t.pos[2]) <= reachF {
				t.reached, reached = true, true
				break
			}
		} else {
			for i := range ts {
				t := &ts[i]
				if current.distanceManhattan(t.pos[0], t.pos[1], t.pos[2]) <= reachF {
					t.reached, reached = true, true
				}
			}
			if reached {
				break
			}
		}
		if current.distanceTo(from) >= maxPathLength {
			continue
		}
		nCount := eval.neighbours(neighbours, current)
		for i := range nCount {
			n := neighbours[i]
			distance := current.distanceTo(n)
			n.walkedDistance = current.walkedDistance + distance
			tentative := current.g + distance + n.costMalus
			if n.walkedDistance < maxPathLength && (!n.inOpenSet() || tentative < n.g) {
				n.cameFrom = current
				n.g = tentative
				n.h = updateTargetHeuristics(ts, n) * 1.5
				if n.inOpenSet() {
					open.changeCost(n, n.g+n.h)
				} else {
					n.f = n.g + n.h
					open.insert(n)
				}
			}
		}
	}
	best := selectBestMobPath(ts, reached)
	if cache != nil && best != nil {
		storeSharedPath(cache, key, walkEval, scratch, best)
	}
	return best
}

func reconstructMobPath(closest *pathNodeData, target cube.Pos, reached bool) *mobPath {
	if closest == nil {
		return newMobPath([]*pathNodeData{}, target, reached)
	}
	count := 0
	for n := closest; n != nil; n = n.cameFrom {
		count++
	}
	p := allocMobPath(count)
	backing := make([]pathNodeData, count)
	i := count - 1
	for n := closest; n != nil; n = n.cameFrom {
		c := *n
		c.cameFrom = nil
		c.heapIdx = -1
		backing[i] = c
		p.nodes[i] = &backing[i]
		i--
	}
	p.setTarget(target, reached)
	return p
}
