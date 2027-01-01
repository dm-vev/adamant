package player

import (
	"errors"
	"math"
	"strings"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/player/anticheat"
	"github.com/dm-vev/adamant/server/text"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

// movementState is how the player moves: its flags, the movement computer, the
// portal travel, the collisions and the move events.
type movementState struct {
	// frostWalkPos is the block Frost Walker last ran in.
	frostWalkPos                                               cube.Pos
	frostWalkPosSet                                            bool
	scale                                                      float64
	sneaking, sprinting, swimming, gliding, crawling, onGround bool
	// moved marks a player whose viewers are yet to be shown where it moved,
	// which they are with the next tick, and movedByServer one that the
	// server moved, whose own client is shown the move too.
	moved, movedByServer                     bool
	glideTicks                               int64
	glideStartTick                           int64
	hasGlideStartTick                        bool
	moveEventDistance, nextMoveEventStep     float32
	movementSupport                          cube.Pos
	hasMovementSupport, onGroundNoBlocks     bool
	mc                                       *entity.MovementComputer
	portalTravel                             *entity.PortalTravelComputer
	collidedVertically, collidedHorizontally bool
	hasCollisionsTick, hasOnGroundTick       bool
	collisionsTick, onGroundTick             int64
	lastMoveVel                              mgl64.Vec3
	lastMoveTick                             int64
	prevWorld                                *world.World
}

// StartSprinting makes a player start sprinting, increasing the speed of the player by 30% and making
// particles show up under the feet. The player will only start sprinting if its food level is high enough.
// If the player is sneaking when calling StartSprinting, it is stopped from sneaking.
func (p *Player) StartSprinting() {
	if !p.hunger.canSprint() && p.GameMode().AllowsTakingDamage() || p.crawling || p.sprinting {
		return
	}
	if !p.dispatchToggleSprintEvent(true) {
		return
	}
	p.StopSneaking()
	p.sprinting = true
	p.SetSpeed(p.speed * 1.3)
	p.updateState()
}

// Sprinting checks if the player is currently sprinting.
func (p *Player) Sprinting() bool {
	return p.sprinting
}

// StopSprinting makes a player stop sprinting, setting back the speed of the player to its original value.
func (p *Player) StopSprinting() {
	if !p.sprinting {
		return
	}
	if !p.dispatchToggleSprintEvent(false) {
		return
	}
	p.sprinting = false
	p.SetSpeed(p.speed / 1.3)
	p.updateState()
}

// StartSneaking makes a player start sneaking. If the player is already sneaking, StartSneaking will not do
// anything.
// If the player is sprinting while StartSneaking is called, the sprinting is stopped.
func (p *Player) StartSneaking() {
	if p.sneaking {
		return
	}
	if !p.dispatchToggleSneakEvent(true) {
		return
	}
	if p.sneaking {
		return
	}
	if !p.Flying() {
		p.StopSprinting()
	}
	p.sneaking = true
	p.updateState()
}

// Sneaking checks if the player is currently sneaking.
func (p *Player) Sneaking() bool {
	return p.sneaking
}

// StopSneaking makes a player stop sneaking if it currently is. If the player is not sneaking, StopSneaking
// will not do anything.
func (p *Player) StopSneaking() {
	if !p.sneaking {
		return
	}
	if !p.dispatchToggleSneakEvent(false) {
		return
	}
	p.sneaking = false
	p.updateState()
}

// StartSwimming makes the player start swimming if it is not currently doing so. If the player is sneaking
// while StartSwimming is called, the sneaking is stopped.
func (p *Player) StartSwimming() {
	if p.swimming || !p.touchingWater() {
		return
	}
	p.StopSneaking()
	p.swimming = true
	p.updateState()
}

// Swimming checks if the player is currently swimming.
func (p *Player) Swimming() bool {
	return p.swimming
}

// StopSwimming makes the player stop swimming if it is currently doing so.
func (p *Player) StopSwimming() {
	if !p.swimming {
		return
	}
	p.swimming = false
	p.updateState()
}

// StartCrawling makes the player start crawling if it is not currently doing so. If the player is sneaking
// while StartCrawling is called, the sneaking is stopped.
func (p *Player) StartCrawling() {
	if p.crawling || !p.hasCrawlingCeiling() {
		return
	}
	p.crawling = true
	p.StopSneaking()
	p.updateState()
}

// StopCrawling makes the player stop crawling if it is currently doing so.
func (p *Player) StopCrawling() {
	if !p.crawling {
		return
	}
	p.crawling = false
	p.updateState()
}

// Crawling checks if the player is currently crawling.
func (p *Player) Crawling() bool {
	return p.crawling
}

// StartGliding makes the player start gliding if it is not currently doing so.
func (p *Player) StartGliding() {
	if p.gliding {
		return
	}
	chest := p.Armour().Chestplate()
	if _, ok := chest.Item().(item.Elytra); !ok || chest.Durability() < 2 {
		return
	}
	p.gliding = true
	if p.tx != nil {
		p.glideStartTick, p.hasGlideStartTick = p.tx.CurrentTick(), true
	} else {
		p.hasGlideStartTick = false
	}
	p.updateState()
}

// Gliding checks if the player is currently gliding.
func (p *Player) Gliding() bool {
	return p.gliding
}

// StopGliding makes the player stop gliding if it is currently doing so.
func (p *Player) StopGliding() {
	if !p.gliding {
		return
	}
	p.gliding = false
	p.glideTicks = 0
	p.hasGlideStartTick = false
	p.updateState()
}

// Jump makes the player jump if they are on ground. It exhausts the player by 0.05 food points, an additional 0.15
// is exhausted if the player is sprint jumping.
func (p *Player) Jump() {
	if p.Dead() {
		return
	}

	p.Handler().HandleJump(p)
	if p.OnGround() {
		jumpVel := 0.42
		if e, ok := p.Effect(effect.JumpBoost); ok {
			jumpVel += float64(e.Level()) / 10
		}
		p.data.Vel = mgl64.Vec3{0, jumpVel}
	}
	if p.Sprinting() {
		p.Exhaust(0.2)
	} else {
		p.Exhaust(0.05)
	}
}

const (
	maxPlayerWorldCoord        = 30_000_000.0
	maxPlayerVelocityComponent = 1000.0
)

func withinPlayerWorldBounds(v mgl64.Vec3) bool {
	return finiteVec3(v) &&
		math.Abs(v[0]) <= maxPlayerWorldCoord &&
		math.Abs(v[1]) <= maxPlayerWorldCoord &&
		math.Abs(v[2]) <= maxPlayerWorldCoord
}

// Teleport teleports the player to a target position in the world. Unlike Move, it immediately changes the
// position of the player, rather than showing an animation.
func (p *Player) Teleport(pos mgl64.Vec3) {
	if !withinPlayerWorldBounds(pos) {
		return
	}
	if !p.dispatchTeleportEvent(pos) {
		return
	}
	p.StopFishing(p.tx, false)
	p.forceTeleport(pos)
}

// TeleportToWorld transfers the player to destination and places them at pos,
// as a teleport command run in another dimension does. The caller must own
// the player's current world transaction. If the destination is closed, the
// player stays where they were. While a checkpoint holds transfers out of
// the player's world, the player is moved a tick later.
func (p *Player) TeleportToWorld(tx *world.Tx, destination *world.World, pos mgl64.Vec3) {
	if !withinPlayerWorldBounds(pos) {
		return
	}
	if destination == nil || destination == tx.World() {
		p.Teleport(pos)
		return
	}
	transfer, ok := world.BeginTransfer(tx)
	if !ok {
		p.H().DoAfter(transferRetryDelay, func(tx *world.Tx, e world.Entity) {
			if p, ok := e.(*Player); ok {
				p.TeleportToWorld(tx, destination, pos)
			}
		})
		return
	}
	p.wakeInTx(tx)
	entity.DismountRider(p, tx)
	if p.Riding() != nil {
		p.SetRiding(nil)
	}
	p.StopFishing(tx, false)
	// A menu stays in the world it was opened in.
	p.closeMenu(tx, false)
	c := p.c
	src := tx.World()
	handle := transfer.Remove(tx, p)
	task := destination.Do(func(destinationTx *world.Tx) {
		np := destinationTx.AddEntity(handle).(*Player)
		np.Teleport(pos)
		np.client().SendRespawn(pos, np)
		np.SetVisible()
	})
	if errors.Is(task.Err(), world.ErrWorldClosed) {
		tx.AddEntity(handle)
		return
	}
	task.OnDone(func(err error) {
		if !errors.Is(err, world.ErrWorldClosed) {
			return
		}
		src.Do(func(srcTx *world.Tx) {
			srcTx.AddEntity(handle)
		}).OnDone(func(err error) {
			if err == nil || errors.Is(err, world.ErrTaskPanicked) {
				return
			}
			_ = handle.Close()
			if c != nil {
				c.Disconnect(text.Literal("teleport failed"))
				c.CloseConnection()
			}
			p.leave(nil)
		})
	})
}

// forceTeleport teleports the player without calling the Handler.
func (p *Player) forceTeleport(pos mgl64.Vec3) {
	p.Wake()
	p.teleport(pos)
}

// teleport teleports the player to a target position in the world. It does not call the Handler of the
// player.
func (p *Player) teleport(pos mgl64.Vec3) {
	if !withinPlayerWorldBounds(pos) {
		return
	}
	viewers, release := p.viewers()
	for _, v := range viewers {
		v.ViewEntityTeleport(p, pos)
	}
	releaseBorrowedViewers(p.tx, viewers, release)
	p.setPosition(pos)
	p.data.Vel = mgl64.Vec3{}
	p.lastMoveVel, p.lastMoveTick = mgl64.Vec3{}, 0
	p.hasCollisionsTick, p.hasOnGroundTick = false, false
	p.ResetFallDistance()
	p.startGrace(p.graceOf(func(g anticheat.Grace) int { return g.Teleport }))
}

// setPosition sets the position of the player and tells its world, so that
// mobs finding the players near them find it there.
func (p *Player) setPosition(pos mgl64.Vec3) {
	p.data.Pos = pos
	p.tx.PlayerMoved()
}

// showMove shows the viewers of the player where it moved since the last tick, if that changed what they see:
// one absolute move, encoded once for all of them. Its own session is shown it only if the server moved it.
func (p *Player) showMove() {
	if !p.moved {
		return
	}
	byServer := p.movedByServer && p.Riding() == nil
	p.moved, p.movedByServer = false, false
	pos, rot, onGround := p.Position(), p.Rotation(), p.OnGround()
	move, teleport := p.data.Moves.Move(pos, rot, rot.Yaw(), mgl64.Vec3{}, onGround, true, 0)
	visible := move != nil || teleport
	if !visible && !byServer {
		return
	}
	shown := p.data.Moves.Absolute(pos, rot, 0, onGround)
	viewers, ok := borrowViewers(p.tx, pos)
	if !ok {
		if byServer && p.c != nil {
			p.c.ViewEntityMove(p, shown)
		}
		shown.Shared = nil
		return
	}
	seenSelf := false
	for _, v := range viewers {
		// Its own client is shown only where the server put it, the other
		// viewers only a move they can see.
		if self := p.c != nil && v == world.Viewer(p.c); self {
			seenSelf = true
			if !byServer {
				continue
			}
		} else if !visible {
			continue
		}
		v.ViewEntityMove(p, shown)
	}
	if byServer && p.c != nil && !seenSelf {
		p.c.ViewEntityMove(p, shown)
	}
	shown.Shared = nil
	releaseBorrowedViewers(p.tx, viewers, true)
}

// Move moves the player from one position to another in the world, by adding the delta passed to the current
// position of the player.
// Move also rotates the player, adding deltaYaw and deltaPitch to the respective values.
func (p *Player) Move(deltaPos mgl64.Vec3, deltaYaw, deltaPitch float64) {
	if !finiteVec3(deltaPos) || !finiteFloat(deltaYaw) || !finiteFloat(deltaPitch) {
		return
	}
	if p.Dead() || (deltaPos.ApproxEqual(mgl64.Vec3{}) && mgl64.FloatEqual(deltaYaw, 0) && mgl64.FloatEqual(deltaPitch, 0)) {
		if !p.Dead() {
			p.updateFallState(deltaPos.Y())
		}
		return
	}
	if p.immobile {
		if mgl64.FloatEqual(deltaYaw, 0) && mgl64.FloatEqual(deltaPitch, 0) {
			// If only the position was changed, don't continue with the movement when immobile.
			return
		}
		// Still update rotation if it was changed.
		deltaPos = mgl64.Vec3{}
	}
	var (
		pos         = p.Position()
		oldRot      = p.Rotation()
		res, resRot = pos.Add(deltaPos), oldRot.Add(cube.Rotation{deltaYaw, deltaPitch})
	)
	if !withinPlayerWorldBounds(res) || !finiteFloat(resRot[0]) || !finiteFloat(resRot[1]) {
		return
	}
	pBus, wBus, hasMoveBus := hasPlayerEventListeners[MoveEvent](p)
	if !p.hasNopHandler() || hasMoveBus {
		if !p.dispatchMoveEvent(pos, res, oldRot, resRot, pBus, wBus, hasMoveBus) {
			if p.hasClient() && pos.ApproxEqual(p.Position()) {
				// The position of the player was changed and the event cancelled. This means we still need to notify the
				// player of this movement change.
				p.teleport(pos)
			}
			return
		}
	}
	// The viewers are shown the move with the next tick, as Java's
	// ServerEntity shows that of a player, so that the moves of a crowd go
	// out in one batch a tick rather than in one for every move.
	p.moved = true
	if !p.client().ClientMoving() && p.Riding() == nil {
		p.movedByServer = true
	}
	if ac := p.anticheat(); ac != nil && !ac.clientMove {
		// The server moved a player with a client: its client moves on from
		// where it had it until it sees the move.
		p.startGrace(ac.conf.Grace.Teleport)
	}

	p.setPosition(res)
	p.data.Rot = resRot
	if deltaPos.Len() <= 3 {
		// Only update velocity if the player is not moving too fast to prevent potential OOMs.
		if !deltaPos.ApproxEqual(mgl64.Vec3{}) {
			p.data.Vel = deltaPos
			p.lastMoveVel = deltaPos
			if p.tx != nil {
				p.lastMoveTick = p.tx.CurrentTick()
			}
		}
		p.checkBlockCollisions(deltaPos)
		if p.tx != nil {
			p.collisionsTick, p.hasCollisionsTick = p.tx.CurrentTick(), true
		}
	}

	p.updateMoveGliding(deltaPos)

	eyeH := p.EyeHeight()
	beforePos := cube.PosFromVec3(pos.Add(mgl64.Vec3{0, eyeH}))
	afterPos := cube.PosFromVec3(res.Add(mgl64.Vec3{0, eyeH}))
	if beforePos != afterPos {
		_, submergedBefore := p.tx.LiquidRID(beforePos)
		_, submergedAfter := p.tx.LiquidRID(afterPos)
		if submergedBefore != submergedAfter && p.movementChunkReady(beforePos) && p.movementChunkReady(afterPos) {
			// Player wasn't either breathing before and no longer isn't, or wasn't breathing before and now is,
			// so send the updated metadata.
			p.client().ViewEntityState(p)
		}
	}

	wasOnGround := p.onGround
	p.onGround = p.checkOnGround(deltaPos)
	if p.Gliding() && p.onGround && (!wasOnGround || deltaPos.Y() <= 0) {
		p.StopGliding()
	}
	if p.tx != nil {
		p.onGroundTick, p.hasOnGroundTick = p.tx.CurrentTick(), true
	}
	p.emitMovementGameEvents(deltaPos)
	if p.Riding() != nil {
		p.ResetFallDistance()
	} else {
		p.updateFallState(deltaPos.Y())
	}

	p.checkMovementStatistics(deltaPos)
}

// updateMoveGliding maintains fall distance and applies kinetic wall-impact
// damage when moving while gliding.
func (p *Player) updateMoveGliding(deltaPos mgl64.Vec3) {
	if !p.Gliding() {
		return
	}
	if deltaPos.Y() >= -0.5 {
		p.fallDistance = 1.0
	}
	if p.collidedHorizontally {
		horizontalVel := mgl64.Vec3{deltaPos[0], 0, deltaPos[2]}
		if force := horizontalVel.Len()*10.0 - 3.0; force > 0.0 {
			p.tx.PlaySound(p.Position(), sound.Fall{Distance: force})
			p.Hurt(force, entity.GlideDamageSource{})
		}
	}
}

// checkMovementStatistics ports the exhaustion of
// ServerPlayer.checkMovementStatistics: 0.01 per metre swimming, under water
// or wading, 0.1 per metre sprinting on the ground and none otherwise.
func (p *Player) checkMovementStatistics(delta mgl64.Vec3) {
	if p.Riding() != nil || delta == (mgl64.Vec3{}) || !p.GameMode().AllowsTakingDamage() {
		return
	}
	switch {
	case p.Swimming() || p.insideOfWater():
		full := float32(math.Round(float64(float32(delta.Len()) * 100)))
		p.Exhaust(float64(0.01 * full * 0.01))
	case p.touchingWater():
		horizontal := float32(math.Round(float64(float32(math.Hypot(delta[0], delta[2])) * 100)))
		p.Exhaust(float64(0.01 * horizontal * 0.01))
	case p.onGround && p.Sprinting() && !p.onClimbable():
		horizontal := float32(math.Round(float64(float32(math.Hypot(delta[0], delta[2])) * 100)))
		p.Exhaust(float64(0.1 * horizontal * 0.01))
	}
}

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

// Position returns the current position of the player. It may be changed as the player moves or is moved
// around the world.
func (p *Player) Position() mgl64.Vec3 {
	return p.data.Pos
}

// Velocity returns the players current velocity. If there is an attached session, this will be empty.
func (p *Player) Velocity() mgl64.Vec3 {
	return p.data.Vel
}

// SetVelocity updates the player's velocity. If there is an attached session, this will just send
// the velocity to the player session for the player to update.
func (p *Player) SetVelocity(velocity mgl64.Vec3) {
	if !finiteVec3(velocity) {
		return
	}
	for i := range 3 {
		velocity[i] = max(-maxPlayerVelocityComponent, min(maxPlayerVelocityComponent, velocity[i]))
	}
	if p.simulated() {
		p.data.Vel = velocity
		return
	}
	// The client applies the velocity within a round trip: the anti-cheat
	// lets its moves carry it until then.
	p.recordImpulse(velocity)
	p.broadcastVelocity(velocity)
}

// Rotation returns the yaw and pitch of the player in degrees. Yaw is horizontal rotation (rotation around the
// vertical axis, 0 when facing forward), pitch is vertical rotation (rotation around the horizontal axis, also 0
// when facing forward).
func (p *Player) Rotation() cube.Rotation {
	return p.data.Rot
}

// Riding returns the entity handle this player is riding, if any.
func (p *Player) Riding() *world.EntityHandle {
	return p.data.Riding
}

// SetRiding updates the entity handle this player is riding.
func (p *Player) SetRiding(r *world.EntityHandle) {
	if r == nil && p.data.Riding != nil {
		p.startGrace(p.graceOf(func(g anticheat.Grace) int { return g.Dismount }))
	}
	p.data.Riding = r
}

// RiderSeat returns the seat of the vehicle the player rides, or last rode.
func (p *Player) RiderSeat() world.RiderSeat {
	return p.data.Seat
}

// SetRiderSeat changes the seat the player rides in and shows it to viewers.
func (p *Player) SetRiderSeat(s world.RiderSeat) {
	if p.data.Seat == s {
		return
	}
	p.data.Seat = s
	p.updateState()
}

// TravelThroughPortal handles the player touching a portal block.
func (p *Player) TravelThroughPortal(tx *world.Tx, target world.Dimension) {
	if !p.GameMode().HasCollision() {
		return
	}
	p.closeMenu(tx, false)
	p.portalTravel.EnterPortal(p, tx, target)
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

// Scale returns the scale modifier of the Player. The default value for a normal scale is 1. A scale of 0
// will make the Player completely invisible.
func (p *Player) Scale() float64 {
	return p.scale
}

// SetScale changes the scale modifier of the Player. The default value for a normal scale is 1.
// Values are clamped to [0.0625, 16]; non-finite values are ignored.
func (p *Player) SetScale(s float64) {
	if !finiteFloat(s) {
		return
	}
	p.scale = max(0.0625, min(s, 16))
	p.updateState()
	// The box of the player changed, which its client applies a round trip
	// later.
	p.startGrace(p.graceOf(func(g anticheat.Grace) int { return g.Teleport }))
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

// EyeHeight returns the eye height of the player: 1.62, 1.26 if player is sneaking or 0.52 if the player is
// swimming, gliding or crawling.
func (p *Player) EyeHeight() float64 {
	switch {
	case p.swimming || p.crawling || p.gliding:
		return 0.4
	case p.sneaking:
		return 1.27
	default:
		return 1.62
	}
}

// TorsoHeight returns the player's torso offset above its feet. This is 0.1 blocks below the eye height.
func (p *Player) TorsoHeight() float64 {
	return p.EyeHeight() - 0.1
}

// Emote makes the player perform the emote with the UUID passed. The viewers
// of the position of the player are shown the emote, the client of the
// player too if it views that position: the player itself is not left out.
func (p *Player) Emote(emote uuid.UUID) {
	viewers := p.tx.Viewers(p.Position())
	// Emotes are cosmetic but frequent; reusing the viewer slice prevents busy
	// lobbies from generating a stream of temporary allocations as players
	// spam emotes.
	for _, viewer := range viewers {
		viewer.ViewEmote(p, emote)
	}
	p.tx.ReleaseViewers(viewers)
}
