package player

import (
	"math"
	"strings"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/player/anticheat"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// onClimbable ports LivingEntity.onClimbable: the player is in a climbable
// block, or an open trapdoor above a ladder facing the same way.
func (p *Player) onClimbable() bool {
	if p.GameMode() == world.GameModeSpectator {
		return false
	}
	pos := cube.PosFromVec3(p.Position())
	rid, loaded := p.tx.BlockRID(pos)
	if !loaded {
		return false
	}
	flags := p.tx.World().BlockRegistry().BlockFlags(rid)
	if flags.IsClimbable() {
		if !p.Gliding() {
			return true
		}
		return p.onClimbableSlow(pos)
	}
	if flags.EmptyCollision() || flags.FullCubeCollision() {
		return false
	}
	return p.onClimbableSlow(pos)
}

func (p *Player) onClimbableSlow(pos cube.Pos) bool {
	b, loaded := p.tx.BlockLoaded(pos)
	if !loaded {
		return false
	}
	state, err := world.CanonicalStateOf(b)
	if err != nil {
		return false
	}
	name := strings.TrimPrefix(state.Name, "minecraft:")
	if p.Gliding() && bedStateTag(name, "minecraft:can_glide_through") {
		return false
	}
	if bedStateTag(name, "minecraft:climbable") {
		return true
	}
	if !strings.HasSuffix(name, "_trapdoor") || !statePropertyFlag(state.Properties["open"]) {
		return false
	}
	below, loaded := p.tx.BlockLoaded(pos.Side(cube.FaceDown))
	if !loaded {
		return false
	}
	ladder, err := world.CanonicalStateOf(below)
	return err == nil && strings.TrimPrefix(ladder.Name, "minecraft:") == "ladder" && ladder.Properties["facing"] == state.Properties["facing"]
}

// javaStateFlag reports if a boolean property of a canonical Java block state
// is set. The codec gives booleans as bool, but a state read from NBT may
// still carry them as the strings Java writes.
func statePropertyFlag(v any) bool {
	switch v := v.(type) {
	case bool:
		return v
	case string:
		return v == "true"
	}
	return false
}

// Displace moves the player by a server-authoritative relative delta, clipped against block collision boxes.
func (p *Player) Displace(deltaPos mgl64.Vec3) {
	if !finiteVec3(deltaPos) || p.Dead() || deltaPos.ApproxEqual(mgl64.Vec3{}) {
		return
	}
	pos := p.Position()
	deltaPos, velocity := p.mc.CheckCollision(p.tx, p, pos, deltaPos)
	if !finiteVec3(deltaPos) || deltaPos.ApproxEqual(mgl64.Vec3{}) {
		return
	}
	res := pos.Add(deltaPos)
	if !withinPlayerWorldBounds(res) {
		return
	}
	viewers, release := p.viewers()
	for _, v := range viewers {
		v.ViewEntityTeleport(p, res)
	}
	releaseBorrowedViewers(p.tx, viewers, release)
	p.data.Pos, p.data.Vel = res, velocity
	p.startGrace(p.graceOf(func(g anticheat.Grace) int { return g.Teleport }))
	p.checkBlockCollisions(deltaPos)
	p.onGround = p.checkOnGround(deltaPos)
	if p.tx != nil {
		p.onGroundTick, p.hasOnGroundTick = p.tx.CurrentTick(), true
	}
	p.emitMovementGameEvents(deltaPos)
	p.updateFallState(deltaPos[1])
}

// MoveByPiston moves the player by a piston displacement clipped against source
// block collision boxes without overwriting velocity (e.g. from slime launches).
func (p *Player) MoveByPiston(delta mgl64.Vec3, source world.BlockSource) {
	if p.Dead() || !finiteVec3(delta) || delta.ApproxEqual(mgl64.Vec3{}) {
		return
	}
	if p.GameMode() == world.GameModeSpectator {
		return
	}
	pos := p.Position()
	if source == nil {
		source = p.tx
	}
	delta = p.clipMoveAgainstSource(source, pos, delta)
	if delta.ApproxEqual(mgl64.Vec3{}) {
		return
	}
	res := pos.Add(delta)
	self := p.client()
	viewers, release := p.viewers()
	for _, v := range viewers {
		if v == self {
			continue
		}
		v.ViewEntityTeleport(p, res)
	}
	releaseBorrowedViewers(p.tx, viewers, release)
	p.setPosition(res)
	p.startGrace(p.graceOf(func(g anticheat.Grace) int { return g.Teleport }))
	p.checkBlockCollisions(delta)
	if p.tx != nil {
		p.collisionsTick, p.hasCollisionsTick = p.tx.CurrentTick(), true
	}
	p.onGround = p.checkOnGround(delta)
	if p.tx != nil {
		p.onGroundTick, p.hasOnGroundTick = p.tx.CurrentTick(), true
	}
	p.emitMovementGameEvents(delta)
	p.updateFallState(delta[1])
}

// clipMoveAgainstSource clips delta against the block collision boxes returned
// by source in the same Y, X, Z order as entity.MovementComputer.CheckCollision.
func (p *Player) clipMoveAgainstSource(source world.BlockSource, pos, delta mgl64.Vec3) mgl64.Vec3 {
	if source == nil {
		return delta
	}
	if !finiteVec3(pos) || !finiteVec3(delta) || math.Abs(delta[0]) > 16 || math.Abs(delta[1]) > 16 || math.Abs(delta[2]) > 16 {
		return mgl64.Vec3{}
	}
	const epsilon = 0.001
	entityBBox := Type.BBox(p).Translate(pos)
	if !finiteVec3(entityBBox.Min()) || !finiteVec3(entityBBox.Max()) {
		return mgl64.Vec3{}
	}
	grown := entityBBox.Extend(delta).Grow(0.25)
	lo, hi := grown.Min(), grown.Max()
	minX, minY, minZ := int(math.Floor(lo[0])), int(math.Floor(lo[1])), int(math.Floor(lo[2]))
	maxX, maxY, maxZ := int(math.Ceil(hi[0])), int(math.Ceil(hi[1])), int(math.Ceil(hi[2]))
	if p.tx != nil {
		rng := p.tx.Range()
		minY = max(minY, rng[0])
		maxY = min(maxY, rng[1]+1)
	}
	var stackBlocks [16]cube.BBox
	blocks := stackBlocks[:0]
	for y := minY; y < maxY; y++ {
		for x := minX; x < maxX; x++ {
			for z := minZ; z < maxZ; z++ {
				bp := cube.Pos{x, y, z}
				if p.tx != nil && !p.movementChunkReady(bp) {
					continue
				}
				blk := source.Block(bp)
				if _, isPortal := blk.(block.Portal); isPortal {
					continue
				}
				boxes := blk.Model().BBox(bp, source)
				if len(boxes) == 0 {
					continue
				}
				offset := mgl64.Vec3{float64(x), float64(y), float64(z)}
				for _, bb := range boxes {
					blocks = append(blocks, bb.Translate(offset))
				}
			}
		}
	}
	deltaX, deltaY, deltaZ := delta[0], delta[1], delta[2]
	if !mgl64.FloatEqualThreshold(deltaY, 0, epsilon) {
		for _, bb := range blocks {
			deltaY = entityBBox.YOffset(bb, deltaY)
		}
		entityBBox = entityBBox.Translate(mgl64.Vec3{0, deltaY})
	}
	if !mgl64.FloatEqualThreshold(deltaX, 0, epsilon) {
		for _, bb := range blocks {
			deltaX = entityBBox.XOffset(bb, deltaX)
		}
		entityBBox = entityBBox.Translate(mgl64.Vec3{deltaX})
	}
	if !mgl64.FloatEqualThreshold(deltaZ, 0, epsilon) {
		for _, bb := range blocks {
			deltaZ = entityBBox.ZOffset(bb, deltaZ)
		}
	}
	return mgl64.Vec3{deltaX, deltaY, deltaZ}
}

// blockAtRID resolves the world.Block for a known loaded runtime ID, fetching the block entity only for NBT blocks.
func (p *Player) blockAtRID(pos cube.Pos, rid uint32, flags world.BlockFlags, reg world.BlockRegistry) (world.Block, bool) {
	if flags.IsNBT() {
		return p.tx.BlockLoaded(pos)
	}
	return reg.BlockByRuntimeIDOrAir(rid), true
}

// checkCollisions checks the player's block collisions.
func (p *Player) checkBlockCollisions(vel mgl64.Vec3) {
	if p.GameMode() == world.GameModeSpectator {
		return
	}
	if !finiteVec3(vel) || math.Abs(vel[0]) > 16 || math.Abs(vel[1]) > 16 || math.Abs(vel[2]) > 16 {
		return
	}
	entityBBox := Type.BBox(p).Translate(p.Position())
	deltaX, deltaY, deltaZ := vel[0], vel[1], vel[2]

	entity.CheckEntityInsiders(p.tx, entityBBox.Grow(-0.0001), p)

	// epsilon is the epsilon used for thresholds for change used for change in position and velocity.
	const epsilon = 0.001

	moveY := !mgl64.FloatEqualThreshold(deltaY, 0, epsilon)
	moveX := !mgl64.FloatEqualThreshold(deltaX, 0, epsilon)
	moveZ := !mgl64.FloatEqualThreshold(deltaZ, 0, epsilon)
	if !moveX && !moveY && !moveZ {
		p.collidedHorizontally = false
		p.collidedVertically = false
		return
	}

	swept := entityBBox.Extend(vel)
	sweptMin, sweptMax := swept.Min(), swept.Max()
	grown := swept.Grow(0.25)
	low, high := grown.Min(), grown.Max()
	minX, minY, minZ := int(math.Floor(low[0])), int(math.Floor(low[1])), int(math.Floor(low[2]))
	// Maximum bounds are exclusive: a block starting at max >= sweptMax+0.25 cannot collide with swept.
	maxX, maxY, maxZ := int(math.Ceil(high[0])), int(math.Ceil(high[1])), int(math.Ceil(high[2]))

	reg := p.tx.World().BlockRegistry()
	airRID := reg.AirRuntimeID()
	var stackBlocks [16]cube.BBox
	blocks := stackBlocks[:0]
	for x := minX; x < maxX; x++ {
		for z := minZ; z < maxZ; z++ {
			for y := minY; y < maxY; y++ {
				pos := cube.Pos{x, y, z}
				rid, loaded := p.tx.BlockRID(pos)
				// BlockRID never waits; unready positions have no collision shape to apply yet.
				if !loaded || rid == airRID {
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
				if b, ok := p.blockAtRID(pos, rid, flags, reg); ok {
					if _, isPortal := b.(block.Portal); isPortal {
						continue
					}
					for _, box := range b.Model().BBox(pos, p.tx) {
						blocks = append(blocks, box.Translate(pos.Vec3()))
					}
				}
			}
		}
	}
	if len(blocks) == 0 {
		p.collidedHorizontally = false
		p.collidedVertically = false
		return
	}

	if moveY {
		// First we move the entity BBox on the Y axis.
		for _, blockBBox := range blocks {
			deltaY = entityBBox.YOffset(blockBBox, deltaY)
		}
		entityBBox = entityBBox.Translate(mgl64.Vec3{0, deltaY})
	}
	if moveX {
		// Then on the X axis.
		for _, blockBBox := range blocks {
			deltaX = entityBBox.XOffset(blockBBox, deltaX)
		}
		entityBBox = entityBBox.Translate(mgl64.Vec3{deltaX})
	}
	if moveZ {
		// And finally on the Z axis.
		for _, blockBBox := range blocks {
			deltaZ = entityBBox.ZOffset(blockBBox, deltaZ)
		}
	}

	p.collidedHorizontally = !mgl64.FloatEqual(deltaX, vel[0]) || !mgl64.FloatEqual(deltaZ, vel[2])
	p.collidedVertically = !mgl64.FloatEqual(deltaY, vel[1])
}

// movementChunkReady reports whether a block-position read is safe without loading or waiting.
func (p *Player) movementChunkReady(pos cube.Pos) bool {
	_, ready := p.tx.ChunkState(world.ChunkPosition(pos))
	return ready
}

// movementChunkAreaReady reports whether none of the tracked chunks overlapping
// the player's collision probe area are still generating.
func (p *Player) movementChunkAreaReady(pos, vel mgl64.Vec3) bool {
	if p.tx == nil || !finiteVec3(pos) || !finiteVec3(vel) {
		return false
	}
	if math.Abs(pos[0]) > 3e7 || math.Abs(pos[2]) > 3e7 {
		return false
	}
	probeVel := mgl64.Vec3{
		max(-16, min(16, vel[0])),
		max(-16, min(16, vel[1])),
		max(-16, min(16, vel[2])),
	}
	box := Type.BBox(p).Translate(pos).Extend(probeVel).Grow(1)
	lo, hi := box.Min(), box.Max()
	minCX, maxCX := int32(math.Floor(lo[0]))>>4, int32(math.Floor(hi[0]))>>4
	minCZ, maxCZ := int32(math.Floor(lo[2]))>>4, int32(math.Floor(hi[2]))>>4
	for cx := minCX; cx <= maxCX; cx++ {
		for cz := minCZ; cz <= maxCZ; cz++ {
			if loaded, ready := p.tx.ChunkState(world.ChunkPos{cx, cz}); loaded && !ready {
				return false
			}
		}
	}
	return true
}

// checkEntitySteppers checks if the player is standing on any EntityStepper blocks.
func (p *Player) checkEntitySteppers() {
	if !p.OnGround() {
		return
	}
	reg := p.tx.World().BlockRegistry()
	low, high := p.blocksUnder()
	for x := low[0]; x <= high[0]; x++ {
		for z := low[2]; z <= high[2]; z++ {
			pos := cube.Pos{x, low[1], z}
			rid, loaded := p.tx.BlockRID(pos)
			if !loaded {
				continue
			}
			flags := reg.BlockFlags(rid)
			if !flags.HasEntityStepper() {
				continue
			}
			b, ok := p.blockAtRID(pos, rid, flags, reg)
			if !ok {
				continue
			}
			stepper, ok := b.(block.EntityStepper)
			if !ok {
				continue
			}
			stepper.EntityStepOn(pos, p.tx, p)
			return
		}
	}
}

// checkOnGround checks if the player is currently considered to be on the ground.
// maxGroundProbe bounds the descent checkOnGround probes below a player:
// more than the 3.92 blocks a player falls at most in a tick.
const maxGroundProbe = 8.0

func (p *Player) checkOnGround(deltaPos mgl64.Vec3) bool {
	if p.GameMode() == world.GameModeSpectator {
		return false
	}
	// Probe straight down (0.05 plus this tick's descent) instead of along the
	// whole movement, so a block the player falls past at its side is not ground.
	// The descent is bound: a move of any length must not make the probe, a
	// loop over blocks, run long.
	posVec := p.Position()
	probeY := -0.05
	if deltaPos[1] < 0 {
		probeY += max(deltaPos[1], -maxGroundProbe)
	}
	box := Type.BBox(p).Translate(posVec).Extend(mgl64.Vec3{0, probeY})
	boxMin, boxMax := box.Min(), box.Max()
	reg := p.tx.World().BlockRegistry()

	// Fast path: check the block directly below the player's centre before
	// computing the full grown search bounds.
	cx, cy, cz := int(math.Floor(posVec[0])), int(math.Floor(boxMin[1])), int(math.Floor(posVec[2]))
	if rid, loaded := p.tx.BlockRID(cube.Pos{cx, cy, cz}); loaded && reg.BlockFlags(rid).FullCubeCollision() {
		const eps = 1e-5
		fcx, fcy, fcz := float64(cx), float64(cy), float64(cz)
		if boxMax[0]-fcx > eps && fcx+1-boxMin[0] > eps &&
			boxMax[1]-fcy > eps && fcy+1-boxMin[1] > eps &&
			boxMax[2]-fcz > eps && fcz+1-boxMin[2] > eps {
			return true
		}
	}

	b := box.Grow(1)
	epsilon := mgl64.Vec3{mgl64.Epsilon, mgl64.Epsilon, mgl64.Epsilon}
	low, high := cube.PosFromVec3(b.Min().Add(epsilon)), cube.PosFromVec3(b.Max().Sub(epsilon))
	airRID := reg.AirRuntimeID()

	unavailable := false
	for x := low[0]; x <= high[0]; x++ {
		for z := low[2]; z <= high[2]; z++ {
			for y := low[1]; y < high[1]; y++ {
				pos := cube.Pos{x, y, z}
				rid, loaded := p.tx.BlockRID(pos)
				if !loaded {
					unavailable = true
					continue
				}
				if rid == airRID {
					continue
				}
				flags := reg.BlockFlags(rid)
				if flags.EmptyCollision() {
					continue
				}
				if flags.FullCubeCollision() {
					const eps = 1e-5
					fx, fy, fz := float64(x), float64(y), float64(z)
					if boxMax[0]-fx > eps && fx+1-boxMin[0] > eps &&
						boxMax[1]-fy > eps && fy+1-boxMin[1] > eps &&
						boxMax[2]-fz > eps && fz+1-boxMin[2] > eps {
						return true
					}
					continue
				}
				if blk, ok := p.blockAtRID(pos, rid, flags, reg); ok {
					if _, isPortal := blk.(block.Portal); isPortal {
						continue
					}
					for _, bb := range blk.Model().BBox(pos, p.tx) {
						if bb.Translate(pos.Vec3()).IntersectsWith(box) {
							return true
						}
					}
				}
			}
		}
	}
	if unavailable {
		return p.onGround
	}
	return false
}

// OnGround checks if the player is considered to be on the ground.
func (p *Player) OnGround() bool {
	if p.GameMode() == world.GameModeSpectator {
		return false
	}
	if p.simulated() {
		return p.mc.OnGround()
	}
	return p.onGround
}
