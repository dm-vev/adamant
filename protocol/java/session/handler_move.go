package session

import (
	"errors"
	"fmt"
	"math"

	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func validMovePos(x, y, z float64) bool {
	return !math.IsNaN(x) && !math.IsNaN(y) && !math.IsNaN(z) &&
		!math.IsInf(x, 0) && !math.IsInf(y, 0) && !math.IsInf(z, 0) &&
		math.Abs(x) <= 3e7 && math.Abs(z) <= 3e7 && math.Abs(y) <= 2e7
}

func normalizeYaw(yaw float64) float64 {
	y := math.Remainder(yaw, 360)
	if y == -180 {
		y = 180
	}
	return y
}

func validMoveRot(yaw, pitch float32) bool {
	y, p := float64(yaw), float64(pitch)
	return !math.IsNaN(y) && !math.IsNaN(p) &&
		!math.IsInf(y, 0) && !math.IsInf(p, 0) &&
		math.Abs(y) <= 1e6 &&
		math.Abs(p) <= 90.001
}

var errMoveDeferred = errors.New("java: move deferred")

func (s *Session) handleAcceptTeleportation(pk *v777.PlayC2SAcceptTeleportationPacket, _ *world.Tx, c Controllable) error {
	s.teleportMu.Lock()
	if s.codec().Number >= 777 &&
		(!validMovePos(pk.PosRot.Pos.X, pk.PosRot.Pos.Y, pk.PosRot.Pos.Z) || !validMoveRot(pk.PosRot.Yaw, pk.PosRot.Pitch)) {
		s.teleportMu.Unlock()
		return fmt.Errorf("invalid teleport confirmation position or rotation")
	}
	pos := s.teleportPos
	rot := s.lastRot
	prevPos := s.lastPos
	prevRot := s.lastRot
	prevHasRot := s.hasTeleportRot
	prevTeleportID := s.teleportID
	if s.hasTeleportRot {
		rot = s.teleportRot
	}
	matched := s.awaitingTeleport && pk.IDField == s.teleportID
	if matched {
		s.awaitingTeleport = false
		s.lastPos = pos
		s.lastRot = rot
	}
	s.teleportMu.Unlock()

	if matched && c != nil {
		s.moving.Store(true)
		defer s.moving.Store(false)
		res := c.ClientMove(client.Move{
			Position:     pos,
			Rotation:     rot,
			HeadYaw:      rot.Yaw(),
			Arrived:      s.handlingArrived,
			Acknowledged: true,
		})
		if res == client.MoveDeferred {
			s.teleportMu.Lock()
			if !s.awaitingTeleport {
				s.awaitingTeleport = true
				s.teleportID = prevTeleportID
				s.teleportPos = pos
				s.teleportRot = rot
				s.hasTeleportRot = prevHasRot
				s.lastPos = prevPos
				s.lastRot = prevRot
			}
			s.teleportMu.Unlock()
			return errMoveDeferred
		}
	}
	return nil
}

func (s *Session) handleMovePlayerPos(pk *v777.PlayC2SMovePlayerPosPacket, _ *world.Tx, c Controllable) error {
	if !validMovePos(pk.X, pk.Y, pk.Z) {
		return fmt.Errorf("invalid move position")
	}
	return s.applyPlayerMove(c, true, mgl64.Vec3{pk.X, pk.Y, pk.Z}, false, cube.Rotation{}, pk.Flags)
}

func (s *Session) handleMovePlayerPosRot(pk *v777.PlayC2SMovePlayerPosRotPacket, _ *world.Tx, c Controllable) error {
	if !validMovePos(pk.X, pk.Y, pk.Z) || !validMoveRot(pk.YRot, pk.XRot) {
		return fmt.Errorf("invalid move position or rotation")
	}
	return s.applyPlayerMove(c, true, mgl64.Vec3{pk.X, pk.Y, pk.Z}, true, cube.Rotation{normalizeYaw(float64(pk.YRot)), float64(pk.XRot)}, pk.Flags)
}

func (s *Session) handleMovePlayerRot(pk *v777.PlayC2SMovePlayerRotPacket, _ *world.Tx, c Controllable) error {
	if !validMoveRot(pk.YRot, pk.XRot) {
		return fmt.Errorf("invalid move rotation")
	}
	return s.applyPlayerMove(c, false, mgl64.Vec3{}, true, cube.Rotation{normalizeYaw(float64(pk.YRot)), float64(pk.XRot)}, pk.Flags)
}

func (s *Session) handleMovePlayerStatusOnly(pk *v777.PlayC2SMovePlayerStatusOnlyPacket, _ *world.Tx, c Controllable) error {
	return s.applyPlayerMove(c, false, mgl64.Vec3{}, false, cube.Rotation{}, pk.Flags)
}

func (s *Session) handleMoveVehicle(pk *v777.PlayC2SMoveVehiclePacket, _ *world.Tx, c Controllable) error {
	if c == nil {
		return nil
	}
	if !validMovePos(pk.PosRot.Pos.X, pk.PosRot.Pos.Y, pk.PosRot.Pos.Z) || !validMoveRot(pk.PosRot.Yaw, pk.PosRot.Pitch) {
		return fmt.Errorf("invalid vehicle move position or rotation")
	}
	if !isRidingEntity(c) {
		return nil
	}
	s.teleportMu.Lock()
	awaiting := s.awaitingTeleport
	s.teleportMu.Unlock()
	if awaiting {
		return nil
	}
	pos := mgl64.Vec3{pk.PosRot.Pos.X, pk.PosRot.Pos.Y, pk.PosRot.Pos.Z}
	rot := cube.Rotation{normalizeYaw(float64(pk.PosRot.Yaw)), float64(pk.PosRot.Pitch)}

	s.moving.Store(true)
	authPos, authRot, ok := c.MoveVehicle(pos, rot, pk.OnGround)
	s.moving.Store(false)

	if !ok {
		if isRidingEntity(c) {
			s.writePacket(&v777.PlayS2CMoveVehiclePacket{
				PosRot: v777.PositionAndRotation{
					Pos:   v777.Vec3{X: authPos[0], Y: authPos[1], Z: authPos[2]},
					Yaw:   float32(authRot.Yaw()),
					Pitch: float32(authRot.Pitch()),
				},
			})
		}
		return nil
	}
	s.teleportMu.Lock()
	if !s.awaitingTeleport {
		s.lastPos = c.Position()
	}
	s.teleportMu.Unlock()
	return nil
}

func (s *Session) handlePaddleBoat(pk *v777.PlayC2SPaddleBoatPacket, _ *world.Tx, c Controllable) error {
	if c == nil {
		return nil
	}
	c.PaddleBoat(pk.Left, pk.Right)
	return nil
}

func (s *Session) applyPlayerMove(c Controllable, hasPos bool, newPos mgl64.Vec3, hasRot bool, newRot cube.Rotation, flags uint8) error {
	if c == nil {
		return nil
	}
	riding := isRidingEntity(c)
	s.teleportMu.Lock()
	awaiting := s.awaitingTeleport
	pos := s.lastPos
	rot := s.lastRot
	s.teleportMu.Unlock()

	if awaiting {
		return nil
	}
	if hasPos {
		pos = newPos
	} else if riding {
		pos = c.Position()
	}
	if hasRot {
		rot = newRot
	}
	onGround := flags&v777.MoveFlagOnGround != 0

	s.moving.Store(true)
	defer s.moving.Store(false)
	res := c.ClientMove(client.Move{
		Position:     pos,
		Rotation:     rot,
		HeadYaw:      rot.Yaw(),
		Arrived:      s.handlingArrived,
		ClaimsGround: onGround,
		Sprinting:    c.Sprinting(),
		Sneaking:     c.Sneaking(),
		Swimming:     c.Swimming(),
		Crawling:     c.Crawling(),
		Gliding:      c.Gliding(),
		Riding:       riding,
	})

	s.teleportMu.Lock()
	if !s.awaitingTeleport {
		switch res {
		case client.MoveApplied:
			if riding {
				s.lastPos = c.Position()
			} else {
				s.lastPos = pos
			}
			s.lastRot = rot
			s.onGround = onGround
		case client.MoveIgnored:
			s.onGround = onGround
		case client.MoveDeferred:
			s.teleportMu.Unlock()
			return errMoveDeferred
		}
	}
	s.teleportMu.Unlock()
	return nil
}

func (s *Session) handlePlayerInput(pk *v777.PlayC2SPlayerInputPacket, _ *world.Tx, c Controllable) error {
	if c == nil {
		return nil
	}
	shift := pk.Flags&v777.InputShift != 0
	if shift {
		if !c.Sneaking() {
			c.StartSneaking()
		}
	} else if c.Sneaking() {
		c.StopSneaking()
	}

	ex := s.extras()
	ex.mu.Lock()
	prev := ex.prevInputFlags
	ex.prevInputFlags = pk.Flags
	ex.mu.Unlock()

	if shift && prev&v777.InputShift == 0 && c.Gliding() {
		c.StopGliding()
	}

	jump := pk.Flags&v777.InputJump != 0
	if jump && prev&v777.InputJump == 0 {
		c.Jump()
	}

	var strafe, forward float64
	if pk.Flags&v777.InputLeft != 0 {
		strafe += 1
	}
	if pk.Flags&v777.InputRight != 0 {
		strafe -= 1
	}
	if pk.Flags&v777.InputForward != 0 {
		forward += 1
	}
	if pk.Flags&v777.InputBackward != 0 {
		forward -= 1
	}
	if riding := c.SteerVehicle(strafe, forward, jump); riding && shift {
		if c.DismountVehicle() {
			s.teleportMu.Lock()
			if !s.awaitingTeleport {
				s.lastPos = c.Position()
			}
			s.teleportMu.Unlock()
		}
	}
	return nil
}

func (s *Session) handlePlayerCommand(pk *v777.PlayC2SPlayerCommandPacket, _ *world.Tx, c Controllable) error {
	if c == nil {
		return nil
	}
	switch pk.Action {
	case v777.CmdStopSleeping:
		c.Wake()
	case v777.CmdStartSprinting:
		c.StartSprinting()
	case v777.CmdStopSprinting:
		c.StopSprinting()
	case v777.CmdStartRidingJump:
		c.RideJump()
	case v777.CmdStartFallFlying:
		c.StartGliding()
	}
	return nil
}

func (s *Session) handlePlayerAbilities(pk *v777.PlayC2SPlayerAbilitiesPacket, _ *world.Tx, c Controllable) error {
	if c == nil {
		return nil
	}
	if pk.Flags&0x02 != 0 && c.GameMode().AllowsFlying() {
		c.StartFlying()
	} else {
		c.StopFlying()
	}
	return nil
}

func (s *Session) handleClientCommand(pk *v777.PlayC2SClientCommandPacket, _ *world.Tx, c Controllable) error {
	if c == nil {
		return nil
	}
	if pk.Action == v777.ClientCmdPerformRespawn {
		if c.Dead() {
			c.Respawn()
		} else if s.extras().showingCredits.CompareAndSwap(true, false) {
			s.ViewEntityTeleport(c, c.Position())
			s.SendPermissions(c)
			s.sendArmorAttributes(true)
			s.ResyncInventory()
		}
	}
	return nil
}

func (s *Session) handleChangeGameMode(pk *v777.PlayC2SChangeGameModePacket, _ *world.Tx, c Controllable) error {
	if c == nil || cmd.SourceLevel(c) < 2 {
		return nil
	}
	if gm, ok := world.GameModeByID(int(pk.Mode)); ok {
		c.SetGameMode(gm)
	}
	return nil
}

func (s *Session) handlePlayerLoaded(_ *v777.PlayC2SPlayerLoadedPacket, _ *world.Tx, _ Controllable) error {
	return nil
}
