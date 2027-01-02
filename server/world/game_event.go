package world

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/go-gl/mathgl/mgl64"
)

// GameEvent identifies a Java game event delivered to vibration listeners.
type GameEvent string

const (
	GameEventStep                        GameEvent = "minecraft:step"
	GameEventSwim                        GameEvent = "minecraft:swim"
	GameEventFlap                        GameEvent = "minecraft:flap"
	GameEventProjectileLand              GameEvent = "minecraft:projectile_land"
	GameEventHitGround                   GameEvent = "minecraft:hit_ground"
	GameEventSplash                      GameEvent = "minecraft:splash"
	GameEventBounce                      GameEvent = "minecraft:bounce"
	GameEventItemInteractFinish          GameEvent = "minecraft:item_interact_finish"
	GameEventProjectileShoot             GameEvent = "minecraft:projectile_shoot"
	GameEventInstrumentPlay              GameEvent = "minecraft:instrument_play"
	GameEventEntityAction                GameEvent = "minecraft:entity_action"
	GameEventElytraGlide                 GameEvent = "minecraft:elytra_glide"
	GameEventUnequip                     GameEvent = "minecraft:unequip"
	GameEventEntityDismount              GameEvent = "minecraft:entity_dismount"
	GameEventEquip                       GameEvent = "minecraft:equip"
	GameEventEntityInteract              GameEvent = "minecraft:entity_interact"
	GameEventShear                       GameEvent = "minecraft:shear"
	GameEventEntityMount                 GameEvent = "minecraft:entity_mount"
	GameEventEntityDamage                GameEvent = "minecraft:entity_damage"
	GameEventItemInteractStart           GameEvent = "minecraft:item_interact_start"
	GameEventDrink                       GameEvent = "minecraft:drink"
	GameEventEat                         GameEvent = "minecraft:eat"
	GameEventContainerClose              GameEvent = "minecraft:container_close"
	GameEventBlockClose                  GameEvent = "minecraft:block_close"
	GameEventBlockDeactivate             GameEvent = "minecraft:block_deactivate"
	GameEventBlockDetach                 GameEvent = "minecraft:block_detach"
	GameEventContainerOpen               GameEvent = "minecraft:container_open"
	GameEventBlockOpen                   GameEvent = "minecraft:block_open"
	GameEventBlockActivate               GameEvent = "minecraft:block_activate"
	GameEventBlockAttach                 GameEvent = "minecraft:block_attach"
	GameEventPistonContract              GameEvent = "minecraft:piston_contract"
	GameEventPistonExtend                GameEvent = "minecraft:piston_extend"
	GameEventPrimeFuse                   GameEvent = "minecraft:prime_fuse"
	GameEventNoteBlockPlay               GameEvent = "minecraft:note_block_play"
	GameEventBlockChange                 GameEvent = "minecraft:block_change"
	GameEventBlockDestroy                GameEvent = "minecraft:block_destroy"
	GameEventFluidPickup                 GameEvent = "minecraft:fluid_pickup"
	GameEventBlockPlace                  GameEvent = "minecraft:block_place"
	GameEventFluidPlace                  GameEvent = "minecraft:fluid_place"
	GameEventEntityPlace                 GameEvent = "minecraft:entity_place"
	GameEventLightningStrike             GameEvent = "minecraft:lightning_strike"
	GameEventTeleport                    GameEvent = "minecraft:teleport"
	GameEventEntityDie                   GameEvent = "minecraft:entity_die"
	GameEventExplode                     GameEvent = "minecraft:explode"
	GameEventShriek                      GameEvent = "minecraft:shriek"
	GameEventSculkSensorTendrilsClicking GameEvent = "minecraft:sculk_sensor_tendrils_clicking"
)

// GameEventContext describes the source and affected block state of an event.
type GameEventContext struct {
	Source          Entity
	ProjectileOwner Entity
	AffectedState   Block
	// Explicit flags also support event producers without an entity source.
	Sneaking          bool
	Spectator         bool
	DampensVibrations bool
	// Experience is the experience of an entity_die source. A sculk catalyst
	// handling the event consumes it so the entity drops none.
	Experience *DeathExperience
}

// DeathExperience is the experience a dying entity would award, as Java's
// LivingEntity.getExperienceReward and shouldDropExperience.
type DeathExperience struct {
	Amount   int
	Eligible bool
	Consumed bool
}

// GameEventHandler is a block actor that handles game events itself, like a
// Java listener with DeliveryMode.BY_DISTANCE: every handler within its radius
// receives the event after the dispatch scan, nearest first.
type GameEventHandler interface {
	GameEventRadius() int
	HandleGameEvent(tx *Tx, pos cube.Pos, event GameEvent, position mgl64.Vec3, context GameEventContext)
}

// GameEventFrequency returns the Java 26.3 vibration frequency, or zero for unclassified events.
func GameEventFrequency(event GameEvent) int {
	if strings.HasPrefix(string(event), "minecraft:resonate_") {
		n, _ := strconv.Atoi(strings.TrimPrefix(string(event), "minecraft:resonate_"))
		if n >= 1 && n <= 15 {
			return n
		}
	}
	switch event {
	case GameEventStep, GameEventSwim, GameEventFlap:
		return 1
	case GameEventProjectileLand, GameEventHitGround, GameEventSplash, GameEventBounce:
		return 2
	case GameEventItemInteractFinish, GameEventProjectileShoot, GameEventInstrumentPlay:
		return 3
	case GameEventEntityAction, GameEventElytraGlide, GameEventUnequip:
		return 4
	case GameEventEntityDismount, GameEventEquip:
		return 5
	case GameEventEntityInteract, GameEventShear, GameEventEntityMount:
		return 6
	case GameEventEntityDamage:
		return 7
	case GameEventDrink, GameEventEat:
		return 8
	case GameEventContainerClose, GameEventBlockClose, GameEventBlockDeactivate, GameEventBlockDetach, GameEventPistonContract:
		return 9
	case GameEventContainerOpen, GameEventBlockOpen, GameEventBlockActivate, GameEventBlockAttach, GameEventPrimeFuse, GameEventNoteBlockPlay, GameEventPistonExtend:
		return 10
	case GameEventBlockChange:
		return 11
	case GameEventBlockDestroy, GameEventFluidPickup:
		return 12
	case GameEventBlockPlace, GameEventFluidPlace:
		return 13
	case GameEventEntityPlace, GameEventLightningStrike, GameEventTeleport:
		return 14
	case GameEventEntityDie, GameEventExplode:
		return 15
	default:
		return 0
	}
}

// EmitGameEvent searches the same loaded chunk sections as Java's dispatcher.
func (tx *Tx) EmitGameEvent(event GameEvent, position mgl64.Vec3, context GameEventContext) {
	w := tx.World()
	if source := context.Source; source != nil {
		if mode, ok := source.(interface{ GameMode() GameMode }); ok {
			context.Spectator = context.Spectator || mode.GameMode() == GameModeSpectator
		}
		if sneaking, ok := source.(interface{ Sneaking() bool }); ok {
			context.Sneaking = context.Sneaking || sneaking.Sneaking()
		}
		if dampening, ok := source.(interface{ DampensVibrations() bool }); ok {
			context.DampensVibrations = context.DampensVibrations || dampening.DampensVibrations()
		}
		if context.ProjectileOwner == nil {
			if owned, ok := source.(interface{ ProjectileOwner() *EntityHandle }); ok {
				if owner := owned.ProjectileOwner(); owner != nil {
					context.ProjectileOwner, _ = owner.Entity(tx)
				}
			}
		}
	}
	vibrationsFiltered := context.Spectator || context.DampensVibrations ||
		(context.Sneaking && isSneakingIgnored(event)) ||
		w.gameEventBlockFlags(context.AffectedState)&vibrationDampening != 0
	sourcePos := vibrationCellPosition(position)
	type handlerInfo struct {
		pos      cube.Pos
		handler  GameEventHandler
		distance float64
	}
	var handlers []handlerInfo
	radius := 16
	switch event {
	case GameEventShriek:
		radius = 32
	case "minecraft:jukebox_play", "minecraft:jukebox_stop_play":
		radius = 10
	}
	minY, maxY := (sourcePos.Y()-radius)>>4, (sourcePos.Y()+radius)>>4
	for x := (sourcePos.X() - radius) >> 4; x <= (sourcePos.X()+radius)>>4; x++ {
		for z := (sourcePos.Z() - radius) >> 4; z <= (sourcePos.Z()+radius)>>4; z++ {
			col, ok := tx.readyColumn(ChunkPos{int32(x), int32(z)})
			if !ok || col.gameEventActors == 0 {
				continue
			}
			for listenerPos, actor := range col.BlockEntities {
				if section := listenerPos.Y() >> 4; section < minY || section > maxY {
					continue
				}
				if handler, ok := actor.(GameEventHandler); ok {
					radius := handler.GameEventRadius()
					d := listenerPos.Sub(sourcePos)
					if d.X()*d.X()+d.Y()*d.Y()+d.Z()*d.Z() <= radius*radius {
						handlers = append(handlers, handlerInfo{pos: listenerPos, handler: handler, distance: position.Sub(listenerPos.Vec3Centre()).LenSqr()})
					}
				}
				listener, ok := actor.(VibrationListener)
				if !ok || vibrationsFiltered {
					continue
				}
				data := listener.VibrationData()
				if data == nil {
					actor = listener.InitialiseVibrationListener()
					listener = actor.(VibrationListener)
					data = listener.VibrationData()
					tx.SetBlockEntity(listenerPos, actor)
				}
				user := listener.VibrationUser()
				if user == nil || data.HasCurrent {
					continue
				}
				listens := isVibrationEvent(event)
				if filter, ok := user.(interface{ ListensToGameEvent(GameEvent) bool }); ok {
					listens = filter.ListensToGameEvent(event)
				}
				if !listens {
					continue
				}
				listenerPoint := listenerPos.Vec3Centre()
				listenerRadius := user.VibrationRadius()
				if !vibrationInRange(position, listenerPoint, listenerRadius) {
					continue
				}
				if !user.CanReceiveVibration(tx, listenerPos, sourcePos, event, context) ||
					vibrationOccluded(tx, position, listenerPoint) {
					continue
				}
				info := makeVibrationInfo(tx, event, position, vibrationDistance(position, listenerPoint), context)
				if data.Selector.AddCandidate(info, w.CurrentTick()) {
					tx.SetBlockEntity(listenerPos, actor)
				}
			}
		}
	}
	if !vibrationsFiltered {
		w.scheduleEntityVibrations(tx, event, position, sourcePos, context)
	}
	slices.SortStableFunc(handlers, func(a, b handlerInfo) int { return cmp.Compare(a.distance, b.distance) })
	for _, h := range handlers {
		h.handler.HandleGameEvent(tx, h.pos, event, position, context)
	}
}

var vibrationEntityTypes = []string{"minecraft:warden", "minecraft:allay"}

// scheduleEntityVibrations offers a game event to the entity listeners in
// reach, as VibrationSystem.Listener.handleGameEvent does for each.
func (w *World) scheduleEntityVibrations(tx *Tx, event GameEvent, position mgl64.Vec3, sourcePos cube.Pos, context GameEventContext) {
	reach := mgl64.Vec3{entityVibrationReach, entityVibrationReach, entityVibrationReach}
	for e := range tx.EntitiesOfTypesWithin(cube.Box(position[0]-reach[0], position[1]-reach[1], position[2]-reach[2], position[0]+reach[0], position[1]+reach[1], position[2]+reach[2]), vibrationEntityTypes) {
		listener, ok := e.(EntityVibrationListener)
		if !ok {
			continue
		}
		user, data := listener.VibrationUser(), listener.VibrationData()
		if user == nil || data == nil || data.HasCurrent {
			continue
		}
		listens := isVibrationEvent(event)
		if filter, ok := user.(interface{ ListensToGameEvent(GameEvent) bool }); ok {
			listens = filter.ListensToGameEvent(event)
		}
		if !listens {
			continue
		}
		point := listener.VibrationListenerPosition()
		radius := user.VibrationRadius()
		if !vibrationInRange(position, point, radius) {
			continue
		}
		if !user.CanReceiveVibration(tx, vibrationCellPosition(point), sourcePos, event, context) || vibrationOccluded(tx, position, point) {
			continue
		}
		data.Selector.AddCandidate(makeVibrationInfo(tx, event, position, vibrationDistance(position, point), context), w.CurrentTick())
	}
}
