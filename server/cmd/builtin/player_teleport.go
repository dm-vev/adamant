package builtin

import (
	"errors"
	"math"
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/player"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// registerPlayerTeleportCommands registers Java 26.3 teleport, spawnpoint and ride commands.
func registerPlayerTeleportCommands(srv serverAdapter) {
	cmd.Register(newCommand("tp", []string{"teleport"}, teleportCommand{srv: srv}, teleportSelfCommand{srv: srv}, teleportPositionCommand{srv: srv}, teleportSelfPositionCommand{srv: srv}, teleportRotationCommand{srv: srv}, teleportFacingPositionCommand{srv: srv}, teleportFacingEntityCommand{srv: srv}))
	cmd.Register(newCommand("spawnpoint", nil, spawnpointCommand{srv: srv}))
	cmd.Register(newCommand("ride", nil, rideCommand{srv: srv}, dismountCommand{srv: srv}))
	cmd.Register(newCommand("spreadplayers", nil, spreadPlayersCommand{srv: srv}, spreadPlayersUnderCommand{srv: srv}))
}

// teleportCommand moves targets to a single destination entity.
type teleportCommand struct {
	srv         serverAdapter
	Targets     cmd.Entities  `cmd:"targets"`
	Destination cmd.OneEntity `cmd:"destination"`
}

// teleportSelfCommand moves the executing entity to a destination entity.
type teleportSelfCommand struct {
	srv         serverAdapter
	Destination cmd.OneEntity `cmd:"destination"`
}

func (teleportCommand) RequiredLevel() cmd.Level     { return cmd.LevelGameMaster }
func (teleportSelfCommand) RequiredLevel() cmd.Level { return cmd.LevelGameMaster }

func (c teleportCommand) Run(src cmd.Source, o *cmd.Output, tx *world.Tx) {
	teleportToEntity(src, o, tx, c.Targets, c.Destination)
}

func (c teleportSelfCommand) Run(src cmd.Source, o *cmd.Output, tx *world.Tx) {
	teleportToEntity(src, o, tx, optionalEntities(cmd.Optional[cmd.Entities]{}, src), c.Destination)
}

type teleportDest struct {
	world *world.World
	pos   mgl64.Vec3
	yaw   float64
	pitch float64
}

// teleportToEntity applies Java's single-destination rule and copies the
// destination rotation, as TeleportCommand.teleportToEntity does.
func teleportToEntity(src cmd.Source, o *cmd.Output, tx *world.Tx, targets cmd.Selector, destination cmd.OneEntity) {
	cmd.ForEach(src, o, tx, destination,
		func(rtx *world.Tx, t cmd.Target) teleportDest {
			d := teleportDest{pos: t.Position()}
			if rtx != nil {
				d.world = rtx.World()
			}
			if rotated, ok := t.(interface{ Rotation() cube.Rotation }); ok {
				d.yaw, d.pitch = rotated.Rotation().Elem()
			}
			return d
		},
		func(src cmd.Source, o *cmd.Output, tx *world.Tx, rs []cmd.Result[teleportDest]) {
			// A console source can resolve @s as a target, but it has no entity.
			if len(rs) != 1 || rs[0].Handle == nil {
				o.Errort(cmd.MessageNoTargets)
				return
			}
			rs[0].Value.teleport(src, o, tx, targets, true)
		},
	)
}

// teleportPositionCommand is `tp <targets> <location>`.
type teleportPositionCommand struct {
	srv      serverAdapter
	Targets  cmd.Entities `cmd:"targets"`
	Position mgl64.Vec3   `cmd:"position"`
}

// teleportSelfPositionCommand is `tp <location>` for the executing entity.
type teleportSelfPositionCommand struct {
	srv      serverAdapter
	Position mgl64.Vec3 `cmd:"position"`
}

func (teleportPositionCommand) RequiredLevel() cmd.Level     { return cmd.LevelGameMaster }
func (teleportSelfPositionCommand) RequiredLevel() cmd.Level { return cmd.LevelGameMaster }

func (c teleportPositionCommand) Run(src cmd.Source, o *cmd.Output, tx *world.Tx) {
	teleportToPosition(src, o, tx, c.Targets, c.Position, false, 0, 0)
}

func (c teleportSelfPositionCommand) Run(src cmd.Source, o *cmd.Output, tx *world.Tx) {
	teleportToPosition(src, o, tx, optionalEntities(cmd.Optional[cmd.Entities]{}, src), c.Position, false, 0, 0)
}

func commandContextWorld(src cmd.Source, tx *world.Tx) *world.World {
	if context, ok := cmd.ExecutionContextOf(src); ok && context.World != nil {
		return context.World
	}
	if tx != nil {
		return tx.World()
	}
	return nil
}

// teleportToPosition moves each target to destination world and pos, optionally
// updating rotation.
func teleportToPosition(src cmd.Source, o *cmd.Output, tx *world.Tx, targets cmd.Selector, pos mgl64.Vec3, setRot bool, yaw, pitch float64) {
	dest := teleportDest{world: commandContextWorld(src, tx), pos: pos, yaw: yaw, pitch: pitch}
	dest.teleport(src, o, tx, targets, setRot)
}

// Java's spawnable bounds use inclusive lower and exclusive upper block
// coordinates. Teleports may go above or below a dimension's build height.
// Compare floats before flooring so NaN, infinities and huge values fail.
func validTeleportPosition(pos mgl64.Vec3) bool {
	const horizontal, vertical = 30_000_000, 20_000_000
	return pos[0] >= -horizontal && pos[0] < horizontal &&
		pos[1] >= -vertical && pos[1] < vertical &&
		pos[2] >= -horizontal && pos[2] < horizontal
}

// teleport applies a resolved destination on each target's world owner.
func (d teleportDest) teleport(src cmd.Source, o *cmd.Output, tx *world.Tx, targets cmd.Selector, setRot bool) {
	if !validTeleportPosition(d.pos) {
		o.Error("Invalid teleport position")
		return
	}
	if setRot {
		if math.IsNaN(d.yaw) || math.IsInf(d.yaw, 0) || math.IsNaN(d.pitch) || math.IsInf(d.pitch, 0) {
			o.Error("Invalid teleport rotation")
			return
		}
		d.pitch = min(max(d.pitch, -90), 90)
	}
	cmd.ForEach(src, o, tx, targets,
		func(rtx *world.Tx, t cmd.Target) int {
			if _, ok := t.(world.Entity); !ok {
				return 0
			}
			transferTargetToWorld(rtx, t, d.world, d.pos, setRot, d.yaw, d.pitch)
			return 1
		},
		func(_ cmd.Source, o *cmd.Output, _ *world.Tx, rs []cmd.Result[int]) {
			tally := cmd.TallyOf(rs)
			if tally.NonZero == 0 {
				o.Errort(cmd.MessageNoTargets)
				return
			}
			o.SetResult(tally.NonZero)
			o.Printf("Teleported %d entities.", tally.NonZero)
		},
	)
}

// commandExecutor returns the entity a command runs as, following execute
// contexts back to their executor.
func commandExecutor(src cmd.Source) (cmd.Target, bool) {
	if context, ok := cmd.ExecutionContextOf(src); ok && context.Executor != nil {
		return context.Executor, true
	}
	if e, ok := src.(world.Entity); ok {
		return e, true
	}
	return nil, false
}

type teleportRotationCommand struct {
	srv      serverAdapter
	Targets  cmd.Entities `cmd:"targets"`
	Position mgl64.Vec3   `cmd:"position"`
	Yaw      float64      `cmd:"yaw"`
	Pitch    float64      `cmd:"pitch"`
}

func (teleportRotationCommand) RequiredLevel() cmd.Level { return cmd.LevelGameMaster }
func (c teleportRotationCommand) Run(src cmd.Source, o *cmd.Output, tx *world.Tx) {
	teleportToPosition(src, o, tx, c.Targets, c.Position, true, c.Yaw, c.Pitch)
}

type teleportFacingPositionCommand struct {
	srv      serverAdapter
	Targets  cmd.Entities   `cmd:"targets"`
	Position mgl64.Vec3     `cmd:"position"`
	Facing   cmd.SubCommand `cmd:"facing"`
	LookAt   mgl64.Vec3     `cmd:"location"`
}

func (teleportFacingPositionCommand) RequiredLevel() cmd.Level { return cmd.LevelGameMaster }
func (c teleportFacingPositionCommand) Run(src cmd.Source, o *cmd.Output, tx *world.Tx) {
	teleportFacing(src, o, tx, c.Targets, c.Position, c.LookAt)
}

type teleportFacingEntityCommand struct {
	srv      serverAdapter
	Targets  cmd.Entities   `cmd:"targets"`
	Position mgl64.Vec3     `cmd:"position"`
	Facing   cmd.SubCommand `cmd:"facing"`
	Entity   cmd.SubCommand `cmd:"entity"`
	LookAt   cmd.OneEntity  `cmd:"target"`
}

func (teleportFacingEntityCommand) RequiredLevel() cmd.Level { return cmd.LevelGameMaster }
func (c teleportFacingEntityCommand) Run(src cmd.Source, o *cmd.Output, tx *world.Tx) {
	pos := c.Position
	targets := c.Targets
	cmd.ForEach(src, o, tx, c.LookAt,
		func(_ *world.Tx, t cmd.Target) mgl64.Vec3 {
			look := t.Position()
			if eyed, ok := t.(interface{ EyeHeight() float64 }); ok {
				look[1] += eyed.EyeHeight()
			}
			return look
		},
		func(src cmd.Source, o *cmd.Output, tx *world.Tx, rs []cmd.Result[mgl64.Vec3]) {
			if len(rs) != 1 || rs[0].Handle == nil {
				o.Errort(cmd.MessageNoTargets)
				return
			}
			teleportFacing(src, o, tx, targets, pos, rs[0].Value)
		},
	)
}

// Validate the look target before atan2 can turn an infinite offset into
// an apparently valid angle.
func teleportFacing(src cmd.Source, o *cmd.Output, tx *world.Tx, targets cmd.Entities, pos, look mgl64.Vec3) {
	if !validTeleportPosition(look) {
		o.Error("Invalid facing position")
		return
	}
	yaw, pitch := teleportLookAt(pos, look)
	teleportToPosition(src, o, tx, targets, pos, true, yaw, pitch)
}

func transferTargetToWorld(tx *world.Tx, target cmd.Target, destination *world.World, pos mgl64.Vec3, setRot bool, yaw, pitch float64) {
	if destination == nil || tx == nil || destination == tx.World() {
		if setRot {
			moveTeleportTarget(target, pos, yaw, pitch)
		} else if teleporter, ok := target.(interface{ Teleport(mgl64.Vec3) }); ok {
			teleporter.Teleport(pos)
		}
		return
	}
	if p, ok := target.(*player.Player); ok {
		if setRot {
			rot := p.Rotation()
			p.Move(mgl64.Vec3{}, yaw-rot.Yaw(), pitch-rot.Pitch())
		}
		p.TeleportToWorld(tx, destination, pos)
		return
	}
	if e, ok := target.(world.Entity); ok {
		transferEntityToWorld(tx, e, destination, pos, setRot, yaw, pitch)
	}
}

const maxTransferRetries = 20

func transferEntityToWorld(tx *world.Tx, e world.Entity, destination *world.World, pos mgl64.Vec3, setRot bool, yaw, pitch float64) {
	transferEntityToWorldRetry(tx, e, destination, pos, setRot, yaw, pitch, 0)
}

func transferEntityToWorldRetry(tx *world.Tx, e world.Entity, destination *world.World, pos mgl64.Vec3, setRot bool, yaw, pitch float64, attempt int) {
	if destination == nil || tx == nil || destination == tx.World() {
		if setRot {
			moveTeleportTarget(e, pos, yaw, pitch)
		} else if teleporter, ok := e.(interface{ Teleport(mgl64.Vec3) }); ok {
			teleporter.Teleport(pos)
		}
		return
	}
	transfer, ok := world.BeginTransfer(tx)
	if !ok {
		if attempt >= maxTransferRetries {
			return
		}
		e.H().DoAfter(50*time.Millisecond, func(rtx *world.Tx, ent world.Entity) {
			transferEntityToWorldRetry(rtx, ent, destination, pos, setRot, yaw, pitch, attempt+1)
		})
		return
	}
	src := tx.World()
	handle := transfer.Remove(tx, e)
	if handle == nil {
		return
	}
	task := destination.Do(func(destTx *world.Tx) {
		ne := destTx.AddEntity(handle)
		if setRot {
			moveTeleportTarget(ne, pos, yaw, pitch)
		} else if teleporter, ok := ne.(interface{ Teleport(mgl64.Vec3) }); ok {
			teleporter.Teleport(pos)
		}
	})
	if errors.Is(task.Err(), world.ErrWorldClosed) {
		if tx.Closed() {
			_ = handle.Close()
		} else {
			tx.AddEntity(handle)
		}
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
		})
	})
}

// moveTeleportTarget ports Entity.teleportTo: the target turns before it
// teleports, so the teleport a player's client receives carries the new
// rotation as Java's single position packet does.
func moveTeleportTarget(target cmd.Target, position mgl64.Vec3, yaw, pitch float64) {
	if mover, ok := target.(interface {
		Move(mgl64.Vec3, float64, float64)
	}); ok {
		if rotatable, ok := target.(interface{ Rotation() cube.Rotation }); ok {
			rotation := rotatable.Rotation()
			mover.Move(mgl64.Vec3{}, yaw-rotation.Yaw(), pitch-rotation.Pitch())
		}
	}
	if teleporter, ok := target.(interface{ Teleport(mgl64.Vec3) }); ok {
		teleporter.Teleport(position)
	}
}

func teleportLookAt(from, to mgl64.Vec3) (yaw, pitch float64) {
	delta := to.Sub(from)
	yaw = math.Atan2(-delta[0], delta[2]) * 180 / math.Pi
	pitch = -math.Atan2(delta[1], math.Hypot(delta[0], delta[2])) * 180 / math.Pi
	return
}

type spawnpointCommand struct {
	srv      serverAdapter
	Targets  cmd.Optional[cmd.Players] `cmd:"targets"`
	Position cmd.Optional[mgl64.Vec3]  `cmd:"position"`
}

func (spawnpointCommand) RequiredLevel() cmd.Level { return cmd.LevelGameMaster }
func (c spawnpointCommand) Run(src cmd.Source, o *cmd.Output, tx *world.Tx) {
	pos, hasPos := c.Position.Load()
	if hasPos && !validTeleportPosition(pos) {
		o.Error("Invalid spawn position")
		return
	}
	var dim world.Dimension
	if ec, ok := cmd.ExecutionContextOf(src); ok && ec.World != nil {
		dim = ec.World.Dimension()
	} else if tx != nil {
		dim = tx.World().Dimension()
	}
	cmd.ForEach(src, o, tx, optionalPlayers(c.Targets, src),
		func(rtx *world.Tx, t cmd.Target) int {
			p, ok := t.(*player.Player)
			if !ok {
				return 0
			}
			pPos, pDim := pos, dim
			if !hasPos {
				pPos = p.Position()
				if !validTeleportPosition(pPos) {
					return 0
				}
				pDim = rtx.World().Dimension()
			} else if pDim == nil {
				pDim = rtx.World().Dimension()
			}
			p.SetRespawnPosition(cube.PosFromVec3(pPos), pDim)
			return 1
		},
		func(_ cmd.Source, o *cmd.Output, _ *world.Tx, rs []cmd.Result[int]) {
			tally := cmd.TallyOf(rs)
			if tally.NonZero == 0 {
				o.Error(cmd.ErrNoPlayerFound)
				return
			}
			o.SetResult(tally.Total)
			o.Printf("Set the respawn point for %d players.", tally.NonZero)
		},
	)
}
