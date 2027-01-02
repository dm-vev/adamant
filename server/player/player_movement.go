package player

import (
	"errors"
	"math"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/player/anticheat"
	"github.com/dm-vev/adamant/server/text"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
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
// position of the player, rather than showing an animation. Non-finite destinations are ignored.
func (p *Player) Teleport(pos mgl64.Vec3) {
	if !withinPlayerWorldBounds(pos) || !p.dispatchTeleportEvent(pos) {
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
	} else {
		// A long move skips the collision probe. A wall hit on an earlier
		// move, even in this tick, says nothing about this glide.
		p.collidedHorizontally, p.collidedVertically = false, false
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
