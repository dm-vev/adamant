package player

import (
	"errors"
	"math/rand/v2"
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/player/anticheat"
	"github.com/dm-vev/adamant/server/player/chat"
	"github.com/dm-vev/adamant/server/text"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// respawnState is where the player died and where it respawns.
type respawnState struct {
	deathPos       *mgl64.Vec3
	deathDimension world.Dimension
	// deathEffects are the effects the player died with. Like a Java
	// ServerPlayer removed as killed, their on-death behaviour runs when
	// the player respawns.
	deathEffects     []effect.Effect
	respawnDimension world.Dimension
	respawnPosition  cube.Pos
	respawnRotation  cube.Rotation
	hasRespawnPoint  bool
}

// SetRespawnPosition updates the player's persistent respawn point and the client-visible destination.
func (p *Player) SetRespawnPosition(pos cube.Pos, dim world.Dimension) {
	p.respawnDimension, p.respawnPosition = dim, pos
	p.respawnRotation, p.hasRespawnPoint = p.Rotation(), true
	if p.tx != nil {
		p.tx.World().SetPlayerSpawn(p.dataUUID, pos)
	}
	p.client().SetPlayerSpawn(pos, dim)
}

// Dead checks if the player is considered dead. True is returned if the health of the player is equal to or
// lower than 0.
func (p *Player) Dead() bool {
	return p.Health() <= mgl64.Epsilon
}

// DeathPosition returns the last position the player was at when they died. If the player has never died, the third
// return value will be false.
func (p *Player) DeathPosition() (mgl64.Vec3, world.Dimension, bool) {
	if p.deathPos == nil {
		return mgl64.Vec3{}, nil, false
	}
	return *p.deathPos, p.deathDimension, true
}

// kill kills the player, clearing its inventories and resetting it to its base state.
func (p *Player) kill(src world.DamageSource) {
	// The container of a player that dies closes, as ServerPlayer.die does.
	p.closeMenu(p.tx, false)
	p.wakeInTx(p.tx)
	entity.DismountRider(p, p.tx)
	if p.Riding() != nil {
		p.SetRiding(nil)
	}
	p.broadcastAction(entity.DeathAction{})

	p.addHealth(-p.MaxHealth())

	p.StopFishing(p.tx, false)

	p.awardDeathScores(src)
	p.broadcastDeathMessage(src)
	entity.ForgiveDeadPlayer(p.tx, p)
	p.vanishEnderPearls()
	keepInv := p.tx.World().GameRuleBool("keep_inventory")
	if !p.hasNopHandler() {
		handledKeepInv := false
		p.Handler().HandleDeath(p, src, &handledKeepInv)
		keepInv = keepInv || handledKeepInv
	}
	keepInv = p.dispatchDeathEvent(src, keepInv)
	p.StopSneaking()
	p.StopSprinting()
	p.StopGliding()

	pos := p.Position()
	// Player.getBaseExperienceReward: nothing with keepInventory or in
	// spectator mode. A sculk catalyst handling entity_die absorbs it.
	xp := &world.DeathExperience{Eligible: true}
	if !keepInv && p.GameMode() != world.GameModeSpectator {
		xp.Amount = min(min(p.experience.Level(), 15)*7, 100)
	}
	p.tx.EmitGameEvent(world.GameEventEntityDie, pos, world.GameEventContext{Source: p, Experience: xp})
	if !keepInv {
		if !xp.Consumed {
			for _, orb := range entity.NewExperienceOrbs(p.tx, pos, xp.Amount) {
				p.tx.AddEntity(orb)
			}
		}
		p.experience.Reset()
		p.client().SendExperience(p.ExperienceLevel(), p.ExperienceProgress())
		p.dropItems()
	}
	entity.DropWitherRose(p.tx, pos, src)
	p.deathEffects = p.Effects()
	for _, e := range p.deathEffects {
		p.RemoveEffect(e.Type())
	}

	p.deathPos, p.deathDimension = &pos, p.tx.World().Dimension()

	// Wait a little before removing the entity. The client displays a death
	// animation while the player is dying.
	DoAfter(p.handle, time.Millisecond*1100, func(_ *world.Tx, p *Player) {
		finishDying(p)
	})
}

// finishDying completes the death of a player, removing it from the world.
func finishDying(p *Player) {
	p.clearCombatMemory()
	if !p.hasClient() {
		_ = p.Close()
		return
	}
	if p.Dead() {
		p.SetInvisible()
		// We have an actual client connected to this player: We change its
		// position server side so that in the future, the client won't respawn
		// on the death location when disconnecting. The client should not see
		// the movement itself yet, though.
		pos, _, _, _, _, _ := p.spawnLocation()

		p.setPosition(pos.Vec3())
	}
}

// dropItems drops all items of the Player on the ground in random directions.
func (p *Player) dropItems() {
	pos := p.Position()

	all := append(p.inv.Clear(), append(p.armour.Clear(), p.offHand.Clear()...)...)
	if p.ui != nil {
		all = append(all, p.ui.Clear()...)
	}
	for _, it := range all {
		if _, ok := it.Enchantment(enchantment.CurseOfVanishing); ok {
			continue
		}
		opts := world.EntitySpawnOpts{Position: pos, Velocity: mgl64.Vec3{rand.Float64()*0.2 - 0.1, 0.2, rand.Float64()*0.2 - 0.1}}
		p.tx.AddEntity(entity.NewItem(opts, it))
	}
}

// Respawn spawns the player after it dies, so that its health is replenished,
// and it is spawned in the world again. Nothing will happen if the player does
// not have a session connected to it.
// Calling Respawn may lead to the player being removed from its world and being
// added to a new world. This means that p cannot be assumed to be valid after
// a call to Respawn.
func (p *Player) Respawn() *world.EntityHandle {
	p.respawn(nil)
	return p.handle
}

// respawn heals the player and moves it to its spawn position. f, if
// non-nil, runs with the player once it is back in a world — normally the
// respawn destination, otherwise the world it died in — so a quit callback
// from close always completes the player's teardown.
//
// The player is in no world between leaving the one it died in and entering
// the next, even if they are the same: while a checkpoint holds transfers
// out of its world, respawn tries again a tick later. A player quitting
// respawns at once anyway: it is saved as it quits, not by the checkpoint.
func (p *Player) respawn(f func(p *Player)) {
	position, w, spawnObstructed, previousDimension, worldSpawn, validateInDest := p.spawnLocation()
	transfer, ok := world.BeginTransfer(p.tx)
	if !ok && f == nil {
		p.retryRespawn()
		return
	}
	if !p.Dead() || !p.hasClient() {
		transfer.Cancel()
		return
	}
	if !validateInDest && (spawnObstructed || (p.hasRespawnPoint && p.respawnDimension == previousDimension)) {
		if spawnObstructed {
			p.hasRespawnPoint = false
			p.respawnDimension = nil
		} else if _, ok := validRespawnBlock(p.tx, p.respawnPosition); !ok {
			p.hasRespawnPoint = false
			p.respawnDimension = nil
		}
	}
	if spawnObstructed {
		switch previousDimension {
		case world.Nether:
			p.Messaget(chat.MessageRespawnAnchorNotValid)
		case world.Overworld:
			p.Messaget(chat.MessageBedNotValid)
		}
	}

	pos := position.Vec3Middle()

	p.restoreAfterDeath()

	origPos, origW := pos, w
	p.dispatchRespawnEvent(&pos, &w)
	if pos != origPos || w != origW {
		validateInDest = false
		worldSpawn = false
	}

	// respawn only runs with a client.
	c := p.c
	src := p.tx.World()
	if p.deathPos != nil {
		entity.TriggerDeathEffects(p.tx, p, *p.deathPos, p.deathEffects)
	}
	p.deathEffects = nil
	handle := transfer.Remove(p.tx, p)
	// restore re-adds the player through tx and finishes with f or the normal
	// quit path; the fallback branches below share it.
	restore := func(tx *world.Tx) {
		np := tx.AddEntity(handle).(*Player)
		if f != nil {
			f(np)
			return
		}
		np.quit(text.Literal("respawn failed"))
	}
	task := w.Do(func(tx *world.Tx) { p.arriveAtRespawn(tx, handle, position, pos, worldSpawn, validateInDest, f) })
	if errors.Is(task.Err(), world.ErrWorldClosed) {
		// The destination refused synchronously: re-add through the still-open
		// source context. This also keeps synchronous worlds fully inline.
		restore(p.tx)
		return
	}
	task.OnDone(func(err error) {
		// Only ErrWorldClosed means the entity was never re-added. A callback
		// panic is left alone: the entity is live.
		if !errors.Is(err, world.ErrWorldClosed) {
			return
		}
		p.respawnInSource(src, handle, c, restore)
	})
}

// retryRespawn tries to respawn a dead player again later, when the transfer it needs is not available now
// (ServerPlayer.respawn, once the level can take the player).
func (p *Player) retryRespawn() {
	if p.Dead() && p.hasClient() {
		p.H().DoAfter(transferRetryDelay, func(_ *world.Tx, e world.Entity) {
			if p, ok := e.(*Player); ok {
				p.respawn(nil)
			}
		})
	}
}

// restoreAfterDeath gives a dead player that respawns its health and food back, and puts out its fire and its
// fall (ServerPlayer.restoreFrom).
func (p *Player) restoreAfterDeath() {
	p.clearCombatMemory()
	p.addHealth(p.MaxHealth())
	p.hunger.Reset()
	p.sendFood()
	p.Extinguish()
	p.ResetFallDistance()
}

// arriveAtRespawn adds the player, as the handle passed, to the world tx that it respawns in, uses the respawn
// block at position, and puts the player at pos, or at the spawn the world finds for it when it has no spawn of
// its own, and tells the client (PlayerList.respawn). f is called with the player that arrived.
func (p *Player) arriveAtRespawn(tx *world.Tx, handle *world.EntityHandle, position cube.Pos, pos mgl64.Vec3, worldSpawn, validateInDest bool, f func(p *Player)) {
	np := tx.AddEntity(handle).(*Player)
	if validateInDest {
		if safePos, ok := validRespawnBlock(tx, position); ok {
			position = safePos
			pos = safePos.Vec3Middle()
		} else {
			np.hasRespawnPoint = false
			np.respawnDimension = nil
			switch tx.World().Dimension() {
			case world.Nether:
				np.Messaget(chat.MessageRespawnAnchorNotValid)
			case world.Overworld:
				np.Messaget(chat.MessageBedNotValid)
			}
			def := tx.World().DefaultWorld()
			if def != tx.World() {
				if transfer, ok := world.BeginTransfer(tx); ok {
					src := tx.World()
					c := np.c
					h := transfer.Remove(tx, np)
					defPos := def.Spawn()
					restore := func(srcTx *world.Tx) {
						rnp := srcTx.AddEntity(h).(*Player)
						if f != nil {
							f(rnp)
							return
						}
						rnp.quit(text.Literal("respawn failed"))
					}
					task := def.Do(func(defTx *world.Tx) {
						np.arriveAtRespawn(defTx, h, defPos, defPos.Vec3Middle(), true, false, f)
					})
					if errors.Is(task.Err(), world.ErrWorldClosed) {
						restore(tx)
						return
					}
					task.OnDone(func(err error) {
						if !errors.Is(err, world.ErrWorldClosed) {
							return
						}
						np.respawnInSource(src, h, c, restore)
					})
					return
				} else if f == nil {
					np.scheduleDefaultRespawnRetry(def)
					return
				} else {
					worldSpawn = true
					position = tx.World().Spawn()
					pos = position.Vec3Middle()
				}
			} else {
				worldSpawn = true
				position = tx.World().Spawn()
				pos = position.Vec3Middle()
			}
		}
	}
	if bl, ok := tx.Block(position).(block.RespawnBlock); ok {
		bl.RespawnOn(position, np, tx)
	}
	// Without a respawn block, PlayerSpawnFinder picks a safe position
	// within respawn_radius unless a handler chose another position.
	if worldSpawn && pos == position.Vec3Middle() {
		pos = tx.PlayerSpawnPosition(position)
	}
	np.Teleport(pos)
	np.client().SendRespawn(pos, np)
	np.SetVisible()
	np.startGrace(np.graceOf(func(g anticheat.Grace) int { return g.Respawn }))
	if f != nil {
		f(np)
	}
}

// scheduleDefaultRespawnRetry retries transferring an already-healed player
// from an invalid respawn destination to def once the current world releases
// transfer holds. Unlike retryRespawn, it does not check Dead().
func (p *Player) scheduleDefaultRespawnRetry(def *world.World) {
	if !p.hasClient() || p.Dead() || p.closing.Load() {
		return
	}
	p.H().DoAfter(transferRetryDelay, func(retryTx *world.Tx, e world.Entity) {
		if rp, ok := e.(*Player); ok {
			rp.retryDefaultRespawn(retryTx, def)
		}
	})
}

func (p *Player) retryDefaultRespawn(tx *world.Tx, def *world.World) {
	if !p.hasClient() || p.Dead() || p.closing.Load() {
		return
	}
	finishHere := func(wtx *world.Tx, rp *Player) {
		pos := wtx.PlayerSpawnPosition(wtx.World().Spawn())
		rp.Teleport(pos)
		rp.client().SendRespawn(pos, rp)
		rp.SetVisible()
		rp.startGrace(rp.graceOf(func(g anticheat.Grace) int { return g.Respawn }))
	}
	if def == nil || def == tx.World() {
		finishHere(tx, p)
		return
	}
	transfer, ok := world.BeginTransfer(tx)
	if !ok {
		p.scheduleDefaultRespawnRetry(def)
		return
	}
	src := tx.World()
	c := p.c
	h := transfer.Remove(tx, p)
	defPos := def.Spawn()
	restore := func(srcTx *world.Tx) {
		rnp := srcTx.AddEntity(h).(*Player)
		finishHere(srcTx, rnp)
	}
	task := def.Do(func(defTx *world.Tx) {
		p.arriveAtRespawn(defTx, h, defPos, defPos.Vec3Middle(), true, false, nil)
	})
	if errors.Is(task.Err(), world.ErrWorldClosed) {
		restore(tx)
		return
	}
	task.OnDone(func(err error) {
		if !errors.Is(err, world.ErrWorldClosed) {
			return
		}
		p.respawnInSource(src, h, c, restore)
	})
}

// respawnInSource falls back to the source world src when the destination of a respawn closed, so that the
// normal quit path still runs through restore. If src is gone too, the handle is orphaned: it closes it, frees
// the connection c and leaves without a world, so that the Left hook still runs.
func (p *Player) respawnInSource(src *world.World, handle *world.EntityHandle, c client.Client, restore func(tx *world.Tx)) {
	src.Do(restore).OnDone(func(err error) {
		if err == nil || errors.Is(err, world.ErrTaskPanicked) {
			return
		}
		// The source world is gone too; the handle is orphaned. Close
		// it, free the connection and leave without a world, so that the
		// Left hook still runs.
		_ = handle.Close()
		c.Disconnect(text.Literal("respawn failed"))
		c.CloseConnection()
		p.leave(nil)
	})
}

// validRespawnBlock returns the safe respawn position for a bed or respawn
// block at pos in tx, if it is still valid for respawning.
func validRespawnBlock(tx *world.Tx, pos cube.Pos) (cube.Pos, bool) {
	if b, ok := tx.Block(pos).(block.Bed); ok && b.CanRespawnOn() {
		return b.SafeSpawn(pos, tx)
	}
	if b, ok := tx.Block(pos).(block.RespawnBlock); ok && b.CanRespawnOn() {
		return pos, true
	}
	return cube.Pos{}, false
}

// spawnLocation returns the block the player respawns at. worldSpawn is true
// when no bed or respawn block applies and the world spawn is used instead.
// validateInDest is true when the respawn point lives in another dimension and
// must be validated inside the destination world's transaction.
func (p *Player) spawnLocation() (playerSpawn cube.Pos, w *world.World, spawnBlockBroken bool, previousDimension world.Dimension, worldSpawn, validateInDest bool) {
	tx := p.tx
	w = tx.World()
	previousDimension = w.Dimension()
	if p.hasRespawnPoint && p.respawnDimension != nil {
		if p.respawnDimension == previousDimension {
			if pos, ok := validRespawnBlock(tx, p.respawnPosition); ok {
				return pos, w, false, previousDimension, false, false
			}
		} else if dest := w.PortalDestination(p.respawnDimension); dest != nil {
			return p.respawnPosition, dest, false, p.respawnDimension, false, true
		}
	}
	playerSpawn = w.PlayerSpawn(p.dataUUID)
	if pos, ok := validRespawnBlock(tx, playerSpawn); ok {
		return pos, w, false, previousDimension, false, false
	}

	def := w.DefaultWorld()
	spawn := def.Spawn()
	brokenDim := previousDimension
	if p.hasRespawnPoint && p.respawnDimension != nil {
		brokenDim = p.respawnDimension
	}
	return spawn, def, p.hasRespawnPoint || playerSpawn != w.Spawn(), brokenDim, true, false
}
