package player

import (
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/player/anticheat"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// javaRuntime is what the player keeps of Java's server player, and what its
// ticks send.
type sessionState struct {
	extraState         map[string]any
	wardenSpawnTracker *world.WardenSpawnTracker
	// tickCount is Entity.tickCount, the ticks the player has existed in
	// this session.
	tickCount int64
	// sentFood is the food state last sent to the client.
	sentFood hungerSnapshot
}

// Tick ticks the entity, performing actions such as checking if the player is still breaking a block.
//
// It runs the phases of ServerPlayer.tick and the baseTick of the living entity in the order the player has
// always had them: the sleep, the surroundings (liquid, glide, freezing, the ground), the effects, food and air,
// the damage of the world (void, walls, fire), the item and the block in use, the housekeeping of the
// anti-cheat and the client, and the movement.
func (p *Player) Tick(tx *world.Tx, current int64) {
	p.bindTx(tx)
	p.showMove()
	p.wardenSpawnTracker.Tick()
	p.itemUseTick = current
	p.nextTick()
	if p.Dead() {
		p.ReleaseShoulderParrots()
		p.cancelItemUse()
		return
	}
	p.tickSleeping(tx)
	p.sleepTick()
	p.tickShoulderParrots()
	p.tickSpectating()
	p.tickCarriedMaps(current)
	p.tickScoreboard(tx, current)
	p.tickMapFrames(current)
	p.tickSwimming()
	p.tickCrawling()
	p.tickFallFlying()

	if !p.hasCollisionsTick || p.collisionsTick != current {
		p.checkBlockCollisions(p.data.Vel)
	}
	p.tickFreezing()
	if !p.hasOnGroundTick || p.onGroundTick != current {
		p.onGround = p.checkOnGround(mgl64.Vec3{})
	}
	p.tickFrostWalker()
	p.checkEntitySteppers()

	p.effects.TickWithExpire(p, p.tx, p.client().SendEffectRemoval)

	p.tickFood()
	p.tickAirSupply()

	p.checkBelowWorld()
	p.tickInsideWall()
	p.tickFire()
	p.tickBlockingDelay()
	p.expireCombatMemory(current)

	if p.usingItem {
		p.tickItemUse(current)
	}
	if p.breaking {
		p.ContinueBreaking(p.breakingFace)
	}
	p.checkMenuReach()

	p.expireCooldowns()
	p.tickAttackStrength()

	p.client().SendDebugShapes(tx.World().Dimension())
	p.client().SendHudUpdates()

	p.tickChangedWorld(tx)
	p.travel()

	p.portalTravel.StopPortalContact()
}

// tickSleeping wakes a sleeping player whose bed is no longer one to sleep in: it is gone, it is day, or a
// straw bed has lost its room.
func (p *Player) tickSleeping(tx *world.Tx) {
	if !p.sleeping {
		return
	}
	if bed, loaded := tx.BlockLoaded(p.sleepPos); loaded {
		switch bed := bed.(type) {
		case block.StrawBed:
			if _, valid := bed.SleepHeight(p.sleepPos, tx); !valid || !tx.IsDarkOutside() {
				p.wakeInTx(tx)
			}
		case block.Bed:
			if !tx.IsDarkOutside() {
				p.wakeInTx(tx)
			}
		default:
			p.wakeInTx(tx)
		}
	}
}

// tickShoulderParrots releases the parrots on the shoulders of a player that moves too much for them to stay:
// in water, flying, sleeping, falling or in powder snow (Player.removeEntitiesOnShoulder).
func (p *Player) tickShoulderParrots() {
	if p.shoulderLeft == nil && p.shoulderRight == nil {
		return
	}
	if p.Flying() || p.sleeping || p.fallDistance > 0.5 || p.insideOfWater() {
		p.ReleaseShoulderParrots()
		return
	}
	if rid, loaded := p.tx.BlockRID(cube.PosFromVec3(p.Position())); loaded && p.tx.World().BlockRegistry().BlockFlags(rid).IsPowderSnow() {
		p.ReleaseShoulderParrots()
	}
}

// tickSwimming stops the player swimming when it is not in a liquid, and gives it Water Breathing for a turtle
// shell on its head (Player.turtleHelmetTick).
func (p *Player) tickSwimming() {
	if !p.swimming && !p.hasTurtleHelmet.Load() {
		return
	}
	liquidPos := cube.PosFromVec3(p.Position())
	ready := p.movementChunkReady(liquidPos)
	if p.swimming && ready && !p.touchingWater() {
		p.StopSwimming()
	}
	if _, ok := p.tx.LiquidRID(liquidPos); !ok && ready {
		if _, ok := p.Armour().Helmet().Item().(item.TurtleShell); ok {
			if wb, hasWB := p.Effect(effect.WaterBreathing); !hasWB || (!wb.Infinite() && wb.Duration() < time.Second*9) {
				p.AddEffect(effect.New(effect.WaterBreathing, 1, time.Second*10).WithoutParticles())
			}
		}
	}
}

// tickCrawling stops the player crawling once its chunk is ready and there is
// no longer a solid ceiling forcing the crawling pose.
func (p *Player) tickCrawling() {
	if !p.crawling {
		return
	}
	if p.movementChunkReady(cube.PosFromVec3(p.Position())) && !p.hasCrawlingCeiling() {
		p.StopCrawling()
	}
}

// tickFallFlying wears the elytra of a gliding player, a point of durability a second, and ends the glide when
// it is about to break (LivingEntity.updateFallFlying).
func (p *Player) tickFallFlying() {
	if !p.Gliding() {
		return
	}
	sameTickStart := p.hasGlideStartTick && p.tx != nil && p.tx.CurrentTick() == p.glideStartTick
	if (p.onGround && !sameTickStart) || p.insideOfWater() || p.Riding() != nil || p.Flying() {
		p.StopGliding()
		return
	}
	chest := p.Armour().Chestplate()
	if _, ok := chest.Item().(item.Elytra); !ok || chest.Durability() < 2 {
		p.StopGliding()
		return
	}
	if p.glideTicks += 1; p.glideTicks%20 == 0 {
		d := p.damageItem(chest, 1)
		p.armour.SetChestplate(d)
		if d.Empty() || d.Durability() < 2 {
			p.StopGliding()
		}
	}
}

// tickFreezing freezes and thaws a player in or out of powder snow (LivingEntity.aiStep), telling the viewers
// when the freezing changes.
func (p *Player) tickFreezing() {
	if frozen := p.data.FrozenTicks; frozen > 0 || p.data.InPowderSnow || p.data.WasInPowderSnow {
		entity.TickFreezing(p.tx, p, p.data)
		if p.data.FrozenTicks != frozen {
			p.updateState()
		}
	}
}

// checkBelowWorld hurts a player below the bottom of the world (Entity.checkBelowWorld).
func (p *Player) checkBelowWorld() {
	if p.Position()[1] < float64(p.tx.Range()[0]-64) {
		p.Hurt(4, entity.VoidDamageSource{})
	}
}

// tickInsideWall hurts a player inside a solid block (LivingEntity.baseTick, isInWall).
func (p *Player) tickInsideWall() {
	if p.insideOfSolid() {
		p.Hurt(1, entity.SuffocationDamageSource{})
	}
}

// tickFire burns a player that is on fire (Entity.baseTick): it puts the fire out for a player that cannot take
// damage, or in rain, and hurts it each second.
func (p *Player) tickFire() {
	if p.OnFireDuration() > 0 {
		p.fireTicks -= 1
		if !p.GameMode().AllowsTakingDamage() || p.OnFireDuration() <= 0 || p.tx.RainingAt(cube.PosFromVec3(p.Position())) {
			p.Extinguish()
			return
		}
		if p.OnFireDuration()%time.Second == 0 {
			p.Hurt(1, block.FireDamageSource{})
		}
	}
}

// tickBlockingDelay counts down the delay a player must wait to raise its shield again.
func (p *Player) tickBlockingDelay() {
	if p.blockingDelayTicks > 0 {
		p.blockingDelayTicks--
		if p.blockingDelayTicks <= 0 {
			p.SetBlockingDelay(0)
		}
	}
}

// tickChangedWorld starts the grace of the anti-cheat and tells the handler when the player changed world
// since the last tick.
func (p *Player) tickChangedWorld(tx *world.Tx) {
	if p.prevWorld != tx.World() && p.prevWorld != nil {
		p.closeMenu(tx, false)
		p.clearCombatMemory()
		p.startGrace(p.graceOf(func(g anticheat.Grace) int { return g.WorldChange }))
		p.resetTimer()
		p.dispatchWorldChangeEvent(p.prevWorld, tx.World())
	}
	p.prevWorld = tx.World()
}

// travel moves the player by the tick of its movement controller (LivingEntity.travel). A player spectating an
// entity stays with it, as ServerPlayer.tick moves it to its camera, and does not fall.
func (p *Player) travel() {
	if p.simulated() && !p.Immobile() && p.spectating == nil {
		if !p.movementChunkAreaReady(p.Position(), p.Velocity()) {
			return
		}
		m := p.mc.TickMovement(p, p.Position(), p.Velocity(), p.Rotation(), p.Rotation(), p.tx)
		m.Send()

		p.data.Vel = m.Velocity()
		p.Move(m.Position().Sub(p.Position()), 0, 0)
	} else {
		p.data.Vel = mgl64.Vec3{}
	}
}
