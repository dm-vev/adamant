package player

import (
	"fmt"
	"math"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/player/anticheat"
	"github.com/go-gl/mathgl/mgl64"
)

func (p *Player) hasCrawlingCeiling() bool {
	s := p.Scale()
	stand := cube.Box(-0.3*s, 0.6*s, -0.3*s, 0.3*s, 1.8*s, 0.3*s).Translate(p.Position()).Grow(-1e-3)
	found := false
	p.solidBoxes(stand, func(_ cube.Pos, bb cube.BBox) bool {
		if bb.IntersectsWith(stand) {
			found = true
			return false
		}
		return true
	})
	return found
}

// clipBox returns the box of the player that NoClip and Phase judge a move
// of the client m with: that of its pose, or the lower one the client
// claims to start in the move when the server state allows that pose.
func (p *Player) clipBox(m client.Move) cube.BBox {
	box := Type.BBox(p)
	s := p.Scale()
	switch {
	case m.Crawling && (p.Crawling() || p.hasCrawlingCeiling()),
		m.Swimming && p.inLiquid(),
		m.Gliding && p.elytraGliding():
		box = cube.Box(-0.3*s, 0, -0.3*s, 0.3*s, min(box.Max()[1], 0.6*s), 0.3*s)
	case m.Sneaking:
		box = cube.Box(-0.3*s, 0, -0.3*s, 0.3*s, min(box.Max()[1], 1.49*s), 0.3*s)
	}
	return box
}

// solidBoxes calls f with the collision boxes of the blocks within box that
// NoClip and Phase judge, translated to the world, and the position of
// their block. Blocks whose shape depends on who touches them (scaffolding,
// powder snow, cobweb), blocks without collision and blocks a piston moves
// are left out, and so are unloaded blocks. f returns false to stop.
func (p *Player) solidBoxes(box cube.BBox, f func(pos cube.Pos, bb cube.BBox) bool) {
	low, high := cube.PosFromVec3(box.Min()), cube.PosFromVec3(box.Max())
	reg := p.tx.World().BlockRegistry()
	for x := low[0]; x <= high[0]; x++ {
		for y := low[1]; y <= high[1]; y++ {
			for z := low[2]; z <= high[2]; z++ {
				pos := cube.Pos{x, y, z}
				rid, loaded := p.tx.BlockRID(pos)
				if !loaded {
					continue
				}
				flags := reg.BlockFlags(rid)
				if flags.EmptyCollision() {
					continue
				}
				if flags.FullCubeCollision() {
					if !f(pos, cube.Box(float64(x), float64(y), float64(z), float64(x+1), float64(y+1), float64(z+1))) {
						return
					}
					continue
				}
				b, ok := p.blockAtRID(pos, rid, flags, reg)
				if !ok {
					continue
				}
				switch b.(type) {
				case block.Scaffolding, block.MovingBlock, block.Portal:
					continue
				}
				for _, bb := range b.Model().BBox(pos, p.tx) {
					if !f(pos, bb.Translate(pos.Vec3())) {
						return
					}
				}
			}
		}
	}
}

// checkNoClip refuses a move into blocks: as Java's
// isEntityCollidingWithAnythingNew, a move whose box, shrunk by MinDepth,
// enters the box of a block the box before the move, shrunk alike, was not
// in. With
// ResendFirst, the blocks entered are resent, so that a client that walked
// into a block it did not have is shown it: while the level is at most
// ActAt, the move is only logged, and a cheat is set back from the next
// violation. A player without collision is not judged.
func (p *Player) checkNoClip(ac *acState, m client.Move) (refused bool) {
	if !p.checks(ac, anticheat.NoClip) || !p.GameMode().HasCollision() {
		return false
	}
	// Both boxes shrink by MinDepth: a box that was in a block by less than
	// that did not enter it, and its next move in may.
	shape := p.clipBox(m)
	before := shape.Translate(p.Position()).Grow(-ac.conf.NoClip.MinDepth)
	after := shape.Translate(m.Position).Grow(-ac.conf.NoClip.MinDepth)
	if after.Width() <= 0 || after.Height() <= 0 || after.Length() <= 0 {
		return false
	}
	var entered []cube.Pos
	p.solidBoxes(after, func(pos cube.Pos, bb cube.BBox) bool {
		if bb.IntersectsWith(after) && !bb.IntersectsWith(before) && (len(entered) == 0 || entered[len(entered)-1] != pos) {
			entered = append(entered, pos)
		}
		return true
	})
	if len(entered) == 0 {
		return false
	}
	name, _ := p.tx.Block(entered[0]).EncodeBlock()
	act := p.violate(ac, anticheat.NoClip, "enter", float64(len(entered)), fmt.Sprintf("into %s at %v", name, entered[0]))
	if ac.conf.NoClip.ResendFirst {
		for _, pos := range entered {
			p.resendNearbyBlock(pos)
		}
	}
	return p.actOnMove(ac, m, act, p.Position())
}

// checkPhase finds a move through what blocks its path, as Java's "moved
// wrongly": the collisions of the path, swept from where the server has the
// player, stop it farther than Tolerance from where it moved, horizontally,
// though the box before the move was free. A player on the ground may step
// up StepHeight on the way. It runs only on moves longer than 0.05 that
// NoClip let through, and not while an impulse the client may still apply
// pushes the player, Java's post-impulse grace.
func (p *Player) checkPhase(ac *acState, m client.Move, delta mgl64.Vec3) (refused bool) {
	// sweep only clamps horizontal deltas toward zero, so miss <= Hypot(delta[0], delta[2]) always holds.
	if !p.checks(ac, anticheat.Phase) || !p.GameMode().HasCollision() || delta.LenSqr() <= 0.05*0.05 ||
		math.Hypot(delta[0], delta[2]) <= ac.conf.Phase.Tolerance || p.pendingImpulse(ac) != (mgl64.Vec3{}) {
		return false
	}
	pos := p.Position()
	shape := p.clipBox(m)
	before := shape.Translate(pos).Grow(-1e-5)
	free := true
	p.solidBoxes(before, func(_ cube.Pos, bb cube.BBox) bool {
		free = !bb.IntersectsWith(before)
		return free
	})
	if !free {
		return false
	}
	got := p.sweep(ac, shape, pos, delta)
	miss := math.Hypot(delta[0]-got[0], delta[2]-got[2])
	if miss <= ac.conf.Phase.Tolerance {
		return false
	}
	return p.actOnMove(ac, m, p.violate(ac, anticheat.Phase, "path", miss, fmt.Sprintf("stopped %.2f short", miss)), pos)
}

// sweep returns how far a move of delta from pos gets through the
// collisions of the blocks: straight, or stepping up StepHeight if the
// player stood on the ground and that goes farther.
func (p *Player) sweep(ac *acState, shape cube.BBox, pos, delta mgl64.Vec3) mgl64.Vec3 {
	got := p.sweepStep(shape, pos, delta)
	if !p.onGround || (math.Abs(got[0]-delta[0]) < 1e-7 && math.Abs(got[2]-delta[2]) < 1e-7) {
		return got
	}
	step := ac.conf.Ascend.StepHeight
	up := p.sweepStep(shape, pos, mgl64.Vec3{0, step, 0})
	across := p.sweepStep(shape, pos.Add(up), mgl64.Vec3{delta[0], 0, delta[2]})
	down := p.sweepStep(shape, pos.Add(up).Add(across), mgl64.Vec3{0, -up[1] + min(delta[1], 0), 0})
	if stepped := up.Add(across).Add(down); stepped[0]*stepped[0]+stepped[2]*stepped[2] > got[0]*got[0]+got[2]*got[2] {
		return stepped
	}
	return got
}

// sweepStep clips a single axis-separated move of delta from pos against
// nearby block collision boxes using a stack-backed buffer.
func (p *Player) sweepStep(shape cube.BBox, pos, delta mgl64.Vec3) mgl64.Vec3 {
	if !finiteVec3(pos) || !finiteVec3(delta) {
		return mgl64.Vec3{}
	}
	const epsilon = 0.001
	deltaX, deltaY, deltaZ := delta[0], delta[1], delta[2]
	moveY := !mgl64.FloatEqualThreshold(deltaY, 0, epsilon)
	moveX := !mgl64.FloatEqualThreshold(deltaX, 0, epsilon)
	moveZ := !mgl64.FloatEqualThreshold(deltaZ, 0, epsilon)
	if !moveX && !moveY && !moveZ {
		return delta
	}

	entityBBox := shape.Translate(pos)
	swept := entityBBox.Extend(delta)
	sweptMin, sweptMax := swept.Min(), swept.Max()
	grown := swept.Grow(0.25)
	low, high := grown.Min(), grown.Max()
	minX, minY, minZ := int(math.Floor(low[0])), int(math.Floor(low[1])), int(math.Floor(low[2]))
	maxX, maxY, maxZ := int(math.Ceil(high[0])), int(math.Ceil(high[1])), int(math.Ceil(high[2]))

	reg := p.tx.World().BlockRegistry()
	worldRange := p.tx.Range()
	minY = max(minY, worldRange[0])
	maxY = min(maxY, worldRange[1]+1)
	if (maxX-minX) > 64 || (maxY-minY) > 64 || (maxZ-minZ) > 64 {
		return mgl64.Vec3{}
	}
	var stackBlocks [64]cube.BBox
	blocks := stackBlocks[:0]
	for x := minX; x < maxX; x++ {
		for z := minZ; z < maxZ; z++ {
			for y := minY; y < maxY; y++ {
				bp := cube.Pos{x, y, z}
				rid, loaded := p.tx.BlockRID(bp)
				if !loaded {
					continue
				}
				flags := reg.BlockFlags(rid)
				if flags.EmptyCollision() {
					continue
				}
				if flags.FullCubeCollision() {
					fx, fy, fz := float64(x), float64(y), float64(z)
					if fx+1 > sweptMin[0] && fx < sweptMax[0] && fy+1 > sweptMin[1] && fy < sweptMax[1] && fz+1 > sweptMin[2] && fz < sweptMax[2] {
						blocks = append(blocks, cube.Box(fx, fy, fz, fx+1, fy+1, fz+1))
					}
					continue
				}
				if b, ok := p.blockAtRID(bp, rid, flags, reg); ok {
					switch b.(type) {
					case block.Scaffolding, block.MovingBlock, block.Portal:
						continue
					}
					for _, bb := range b.Model().BBox(bp, p.tx) {
						blocks = append(blocks, bb.Translate(bp.Vec3()))
					}
				}
			}
		}
	}
	if len(blocks) == 0 {
		return delta
	}
	if moveY {
		for _, bb := range blocks {
			deltaY = entityBBox.YOffset(bb, deltaY)
		}
		entityBBox = entityBBox.Translate(mgl64.Vec3{0, deltaY})
	}
	if moveX {
		for _, bb := range blocks {
			deltaX = entityBBox.XOffset(bb, deltaX)
		}
		entityBBox = entityBBox.Translate(mgl64.Vec3{deltaX})
	}
	if moveZ {
		for _, bb := range blocks {
			deltaZ = entityBBox.ZOffset(bb, deltaZ)
		}
	}
	return mgl64.Vec3{deltaX, deltaY, deltaZ}
}
