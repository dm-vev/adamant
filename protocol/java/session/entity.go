package session

import (
	"math"
	"sync"
	"weak"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	javatext "github.com/dm-vev/adamant/protocol/java/text"
	"github.com/dm-vev/adamant/server/text"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

type trackedEntityState struct {
	pos      mgl64.Vec3
	rot      cube.Rotation
	headYaw  float64
	onGround bool
}

var (
	trackedPosMu sync.Mutex
	trackedPos   = map[weak.Pointer[Session]]map[int32]trackedEntityState{}
)

func (s *Session) sessionTrackedMap() map[int32]trackedEntityState {
	wp := weak.Make(s)
	trackedPosMu.Lock()
	defer trackedPosMu.Unlock()
	m := trackedPos[wp]
	if m == nil {
		m = make(map[int32]trackedEntityState)
		trackedPos[wp] = m
	}
	return m
}

func (s *Session) clearTrackedPositions() {
	wp := weak.Make(s)
	trackedPosMu.Lock()
	delete(trackedPos, wp)
	trackedPosMu.Unlock()
}

func (s *Session) setTrackedPos(id int32, st trackedEntityState) {
	wp := weak.Make(s)
	trackedPosMu.Lock()
	m := trackedPos[wp]
	if m == nil {
		m = make(map[int32]trackedEntityState)
		trackedPos[wp] = m
	}
	m[id] = st
	trackedPosMu.Unlock()
}

func (s *Session) getTrackedPos(id int32) (trackedEntityState, bool) {
	wp := weak.Make(s)
	trackedPosMu.Lock()
	defer trackedPosMu.Unlock()
	st, ok := trackedPos[wp][id]
	return st, ok
}

func (s *Session) deleteTrackedPos(id int32) {
	wp := weak.Make(s)
	trackedPosMu.Lock()
	if m := trackedPos[wp]; m != nil {
		delete(m, id)
	}
	trackedPosMu.Unlock()
}

func (s *Session) allocateEntityID(h *world.EntityHandle) int32 {
	if h == s.ent {
		return selfEntityID
	}
	s.entityMu.Lock()
	defer s.entityMu.Unlock()
	if id, ok := s.entityRuntimeIDs[h]; ok {
		return id
	}
	id := s.nextEntityID.Add(1)
	s.entityRuntimeIDs[h] = id
	s.entities[id] = h
	s.entityUUIDs[h] = h.UUID()
	return id
}

func (s *Session) lookupEntityID(h *world.EntityHandle) (int32, bool) {
	if h == nil {
		return 0, false
	}
	if h == s.ent {
		return selfEntityID, true
	}
	return s.entityID(h)
}

func (s *Session) viewEntityID(e world.Entity) int32 {
	if e == nil {
		return 0
	}
	h := e.H()
	if h == s.ent {
		return selfEntityID
	}
	if h == nil {
		return 0
	}
	return s.allocateEntityID(h)
}

func (s *Session) entityHidden(e world.Entity) bool {
	if !s.hidesEntities.Load() || e == nil || e.H() == nil {
		return false
	}
	s.entityMu.RLock()
	_, hidden := s.hiddenEntities[e.H().UUID()]
	s.entityMu.RUnlock()
	return hidden
}

// ViewEntity spawns e for the Java client and pushes its metadata and equipment.
func (s *Session) ViewEntity(e world.Entity) {
	if e == nil {
		return
	}
	if e.H() == s.ent {
		s.ViewEntityState(e)
		return
	}
	if s.entityHidden(e) {
		return
	}
	if c, isPlayer := e.(Controllable); isPlayer {
		s.ensurePlayerProfileListed(c)
	}
	id := s.allocateEntityID(e.H())
	pos := e.Position()
	rot := e.Rotation()
	headYaw := entityHeadYawVal(e, rot.Yaw())
	var vel mgl64.Vec3
	if v, ok := e.(interface{ Velocity() mgl64.Vec3 }); ok {
		vel = v.Velocity()
	}
	onGround := entityOnGround(e)
	s.setTrackedPos(id, trackedEntityState{pos: pos, rot: rot, headYaw: headYaw, onGround: onGround})

	s.writePacket(&v777.PlayS2CAddEntityPacket{
		EntityID: id,
		UUID:     e.H().UUID(),
		TypeID:   javaEntityTypeID(s.table(), e),
		Pos:      v777.Vec3{X: pos[0], Y: pos[1], Z: pos[2]},
		Movement: v777.Vec3{X: vel[0], Y: vel[1], Z: vel[2]},
		XRot:     float32(rot.Pitch()),
		YRot:     float32(rot.Yaw()),
		YHeadRot: float32(headYaw),
		Data:     s.entitySpawnData(e),
	})
	s.ViewEntityState(e)
	s.ViewEntityItems(e)
	s.ViewEntityArmour(e)
}

func (s *Session) ensurePlayerProfileListed(c Controllable) {
	if _, listed := s.roster().Player(c.UUID()); listed {
		return
	}
	name := truncateProfileName(c.Name())
	s.writePacket(&v777.PlayS2CPlayerInfoUpdatePacket{
		Actions: v777.PlayerInfoAddPlayer | v777.PlayerInfoUpdateGameMode | v777.PlayerInfoUpdateDisplayName,
		Entries: []v777.PlayerInfoEntry{{
			ProfileID:   c.UUID(),
			Name:        name,
			GameMode:    GameTypeFromMode(c.GameMode()),
			Listed:      false,
			DisplayName: javatextOptional(c.Name()),
		}},
	})
}

// HideEntity despawns e from the Java client.
func (s *Session) HideEntity(e world.Entity) {
	if e == nil || e.H() == s.ent {
		return
	}
	s.entityMu.Lock()
	id, ok := s.entityRuntimeIDs[e.H()]
	if ok {
		delete(s.entityRuntimeIDs, e.H())
		delete(s.entities, id)
		delete(s.entityUUIDs, e.H())
	}
	s.entityMu.Unlock()
	if !ok {
		return
	}
	s.deleteTrackedPos(id)
	s.writePacket(&v777.PlayS2CRemoveEntitiesPacket{EntityIDs: []int32{id}})
}

// ViewEntityGameMode broadcasts a player's updated game mode in the player info list.
func (s *Session) ViewEntityGameMode(e world.Entity) {
	if e == nil || s.entityHidden(e) {
		return
	}
	c, ok := e.(Controllable)
	if !ok {
		return
	}
	s.writePacket(&v777.PlayS2CPlayerInfoUpdatePacket{
		Actions: v777.PlayerInfoUpdateGameMode,
		Entries: []v777.PlayerInfoEntry{{
			ProfileID: c.UUID(),
			GameMode:  GameTypeFromMode(c.GameMode()),
		}},
	})
	s.ViewEntityState(e)
}

// ViewEntityMovement sends an incremental or absolute movement update for e.
func (s *Session) ViewEntityMovement(e world.Entity, pos mgl64.Vec3, rot cube.Rotation, onGround bool) {
	if e == nil || s.entityHidden(e) {
		return
	}
	id := s.viewEntityID(e)
	if id == selfEntityID && s.moving.Load() {
		return
	}
	s.sendEntityMovement(id, pos, rot, entityHeadYawVal(e, rot.Yaw()), onGround, false)
}

// ViewEntityDisplacement sends an authoritative position update for e, including self.
func (s *Session) ViewEntityDisplacement(e world.Entity, pos mgl64.Vec3, rot cube.Rotation, onGround bool) {
	if e == nil || s.entityHidden(e) {
		return
	}
	id := s.viewEntityID(e)
	s.sendEntityMovement(id, pos, rot, entityHeadYawVal(e, rot.Yaw()), onGround, true)
}

func (s *Session) sendEntityMovement(id int32, pos mgl64.Vec3, rot cube.Rotation, headYaw float64, onGround, authoritative bool) {
	yaw, pitch := float32(rot.Yaw()), float32(rot.Pitch())
	hy := float32(headYaw)
	if id == selfEntityID {
		s.sendSelfTeleport(pos, yaw, pitch, true)
		return
	}
	prev, hasPrev := s.getTrackedPos(id)
	delta := pos.Sub(prev.pos)
	rx, ry, rz := math.Round(delta[0]*4096), math.Round(delta[1]*4096), math.Round(delta[2]*4096)
	outOfRange := rx < math.MinInt16 || rx > math.MaxInt16 || ry < math.MinInt16 || ry > math.MaxInt16 || rz < math.MinInt16 || rz > math.MaxInt16
	if !hasPrev || authoritative || outOfRange {
		s.setTrackedPos(id, trackedEntityState{pos: pos, rot: rot, headYaw: headYaw, onGround: onGround})
		s.writePacket(&v777.PlayS2CEntityPositionSyncPacket{
			EntityID: id,
			Position: v777.PositionPath{Type: 0, EndPosition: v777.Vec3{X: pos[0], Y: pos[1], Z: pos[2]}},
			YRot:     yaw,
			XRot:     pitch,
			OnGround: onGround,
		})
		s.writePacket(&v777.PlayS2CRotateHeadPacket{EntityID: id, YHeadRot: hy})
		return
	}
	dx := int16(rx)
	dy := int16(ry)
	dz := int16(rz)
	posChanged := dx != 0 || dy != 0 || dz != 0
	rotChanged := rot != prev.rot
	if !posChanged && !rotChanged {
		if headYaw != prev.headYaw {
			prev.headYaw = headYaw
			s.setTrackedPos(id, prev)
			s.writePacket(&v777.PlayS2CRotateHeadPacket{EntityID: id, YHeadRot: hy})
		}
		return
	}
	quantized := prev.pos.Add(mgl64.Vec3{float64(dx) / 4096.0, float64(dy) / 4096.0, float64(dz) / 4096.0})
	s.setTrackedPos(id, trackedEntityState{pos: quantized, rot: rot, headYaw: headYaw, onGround: onGround})
	switch {
	case posChanged && rotChanged:
		s.writePacket(&v777.PlayS2CMoveEntityPosRotPacket{
			EntityID: id,
			Delta:    v777.VecDelta{XA: dx, YA: dy, ZA: dz},
			OnGround: onGround,
			YRot:     yaw,
			XRot:     pitch,
		})
	case posChanged:
		s.writePacket(&v777.PlayS2CMoveEntityPosPacket{
			EntityID: id,
			Delta:    v777.VecDelta{XA: dx, YA: dy, ZA: dz},
			OnGround: onGround,
		})
	default:
		s.writePacket(&v777.PlayS2CMoveEntityRotPacket{
			EntityID: id,
			OnGround: onGround,
			YRot:     yaw,
			XRot:     pitch,
		})
	}
	if headYaw != prev.headYaw || rotChanged {
		s.writePacket(&v777.PlayS2CRotateHeadPacket{EntityID: id, YHeadRot: hy})
	}
}

// ViewEntityVelocity sends entity velocity via LpVec3 SetEntityMotion.
func (s *Session) ViewEntityVelocity(e world.Entity, vel mgl64.Vec3) {
	if e == nil || s.entityHidden(e) {
		return
	}
	s.writePacket(&v777.PlayS2CSetEntityMotionPacket{
		EntityID: s.viewEntityID(e),
		Movement: v777.Vec3{X: vel[0], Y: vel[1], Z: vel[2]},
	})
}

// ViewEntityMove sends batched entity motion from world ticks.
func (s *Session) ViewEntityMove(e world.Entity, m *world.EntityMove) {
	if e == nil || m == nil || s.entityHidden(e) {
		return
	}
	id := s.viewEntityID(e)
	if id == selfEntityID && s.moving.Load() {
		return
	}
	if m.Changed&world.MoveVelocity != 0 {
		s.writePacket(&v777.PlayS2CSetEntityMotionPacket{
			EntityID: id,
			Movement: v777.Vec3{X: m.Vel[0], Y: m.Vel[1], Z: m.Vel[2]},
		})
	}
	if m.Absolute || m.Changed&(world.MovePosition|world.MoveRotation|world.MoveGround) != 0 {
		s.sendEntityMovement(id, m.Pos, m.Rot, m.HeadYaw, m.OnGround, m.Absolute)
	}
}

// ViewEntityTeleport sends an immediate position sync / player position packet for e.
func (s *Session) ViewEntityTeleport(e world.Entity, pos mgl64.Vec3) {
	if e == nil || s.entityHidden(e) {
		return
	}
	id := s.viewEntityID(e)
	rot := e.Rotation()
	yaw, pitch := float32(rot.Yaw()), float32(rot.Pitch())
	if id == selfEntityID {
		s.sendSelfTeleport(pos, yaw, pitch, true)
		return
	}
	onGround := entityOnGround(e)
	s.setTrackedPos(id, trackedEntityState{pos: pos, rot: rot, headYaw: entityHeadYawVal(e, rot.Yaw()), onGround: onGround})
	s.writePacket(&v777.PlayS2CTeleportEntityPacket{
		EntityID: id,
		Change: v777.PositionMoveRotation{
			Pos:  v777.Vec3{X: pos[0], Y: pos[1], Z: pos[2]},
			Yaw:  yaw,
			Pitch: pitch,
		},
		OnGround: onGround,
	})
	s.writePacket(&v777.PlayS2CRotateHeadPacket{EntityID: id, YHeadRot: float32(entityHeadYawVal(e, rot.Yaw()))})
}

func (s *Session) sendSelfTeleport(pos mgl64.Vec3, yaw, pitch float32, syncLast bool) {
	s.teleportMu.Lock()
	tid := s.teleportID + 1
	s.teleportID = tid
	s.teleportPos = pos
	s.teleportRot = cube.Rotation{float64(yaw), float64(pitch)}
	s.hasTeleportRot = true
	s.awaitingTeleport = true
	if syncLast {
		s.lastPos = pos
		s.lastRot = s.teleportRot
	}
	s.teleportMu.Unlock()

	s.writePacket(&v777.PlayS2CPlayerPositionPacket{
		TeleportID: tid,
		Change: v777.PositionMoveRotation{
			Pos:   v777.Vec3{X: pos[0], Y: pos[1], Z: pos[2]},
			Yaw:   yaw,
			Pitch: pitch,
		},
	})
}

// ViewEntityItems sends mainhand and offhand equipment for non-self entities.
func (s *Session) ViewEntityItems(e world.Entity) {
	if e == nil || e.H() == s.ent || s.entityHidden(e) {
		return
	}
	mainHand, offHand, ok := readEntityHeldItems(e)
	if !ok {
		return
	}
	data := s.table()
	s.writePacket(&v777.PlayS2CSetEquipmentPacket{
		EntityID: s.viewEntityID(e),
		Slots: []v777.EquipmentEntry{
			{Slot: v777.EquipmentMainHand, Item: encodeItemStack(data, mainHand)},
			{Slot: v777.EquipmentOffHand, Item: encodeItemStack(data, offHand)},
		},
	})
}

// ViewEntityArmour sends armour equipment slots for non-self entities.
func (s *Session) ViewEntityArmour(e world.Entity) {
	if e == nil || e.H() == s.ent || s.entityHidden(e) {
		return
	}
	helm, chest, legs, boots, body, ok := readEntityArmourItems(e)
	if !ok {
		return
	}
	if s.viewLayer != nil && s.viewLayerActive.Load() && s.viewLayer.Visibility(e) == world.EnforceInvisible() {
		helm, chest, legs, boots, body = item.Stack{}, item.Stack{}, item.Stack{}, item.Stack{}, item.Stack{}
	}
	data := s.table()
	slots := []v777.EquipmentEntry{
		{Slot: v777.EquipmentHead, Item: encodeItemStack(data, helm)},
		{Slot: v777.EquipmentChest, Item: encodeItemStack(data, chest)},
		{Slot: v777.EquipmentLegs, Item: encodeItemStack(data, legs)},
		{Slot: v777.EquipmentFeet, Item: encodeItemStack(data, boots)},
	}
	if !body.Empty() {
		slots = append(slots, v777.EquipmentEntry{Slot: v777.EquipmentBody, Item: encodeItemStack(data, body)})
	}
	s.writePacket(&v777.PlayS2CSetEquipmentPacket{
		EntityID: s.viewEntityID(e),
		Slots:    slots,
	})
}

// ViewEntityAction sends animations, events, and item pickup effects for e.
func (s *Session) ViewEntityAction(e world.Entity, a world.EntityAction) {
	if e == nil || a == nil || s.entityHidden(e) {
		return
	}
	id := s.viewEntityID(e)
	switch act := a.(type) {
	case entity.SwingArmAction:
		if id == selfEntityID && s.extras().swingingArm.Load() {
			return
		}
		s.writePacket(&v777.PlayS2CSwingAnimationPacket{
			EntityID:    id,
			Hand:        v777.HandMain,
			SwingTypeID: 1, // SwingAnimationType.WHACK
			Duration:    6,
		})
	case entity.HurtAction:
		s.writePacket(&v777.PlayS2CHurtAnimationPacket{EntityID: id})
	case entity.CriticalHitAction:
		s.writePacket(&v777.PlayS2CAnimatePacket{EntityID: id, Action: 1})
	case entity.EnchantedHitAction:
		s.writePacket(&v777.PlayS2CAnimatePacket{EntityID: id, Action: 2})
	case entity.DeathAction:
		s.writePacket(&v777.PlayS2CEntityEventPacket{EntityID: id, EventID: 3})
	case entity.PickedUpAction:
		if act.Collector != nil {
			count := int32(1)
			if ent, ok := e.(*entity.Ent); ok {
				if ib, ok := ent.Behaviour().(*entity.ItemBehaviour); ok && ib.Item().Count() > 0 {
					count = int32(ib.Item().Count())
				}
			}
			s.writePacket(&v777.PlayS2CTakeItemEntityPacket{
				ItemID:   id,
				PlayerID: s.viewEntityID(act.Collector),
				Amount:   count,
			})
		}
	case entity.EatAction:
		s.writePacket(&v777.PlayS2CEntityEventPacket{EntityID: id, EventID: 9})
	case entity.TotemUseAction:
		s.writePacket(&v777.PlayS2CEntityEventPacket{EntityID: id, EventID: 35})
	case entity.FireworkExplosionAction:
		s.writePacket(&v777.PlayS2CEntityEventPacket{EntityID: id, EventID: 17})
	case entity.LoveHeartsAction:
		s.writePacket(&v777.PlayS2CEntityEventPacket{EntityID: id, EventID: 18})
	case entity.TameAction:
		ev := int8(6)
		if act.Succeeded {
			ev = 7
		}
		s.writePacket(&v777.PlayS2CEntityEventPacket{EntityID: id, EventID: ev})
	case entity.WolfShakeAction:
		s.writePacket(&v777.PlayS2CEntityEventPacket{EntityID: id, EventID: 8})
	case entity.EatGrassAction:
		s.writePacket(&v777.PlayS2CEntityEventPacket{EntityID: id, EventID: 10})
	case entity.OfferFlowerAction:
		s.writePacket(&v777.PlayS2CEntityEventPacket{EntityID: id, EventID: 11})
	case entity.WitchMagicAction:
		s.writePacket(&v777.PlayS2CEntityEventPacket{EntityID: id, EventID: 15})
	case entity.SquidInkAction:
		s.writePacket(&v777.PlayS2CEntityEventPacket{EntityID: id, EventID: 19})
	case entity.SilverfishMergeAction:
		s.writePacket(&v777.PlayS2CEntityEventPacket{EntityID: id, EventID: 20})
	}
}

// ViewEntityState sends the current Java metadata entries for e.
func (s *Session) ViewEntityState(e world.Entity) {
	if e == nil || e.H() == nil || (e.H() != s.ent && s.entityHidden(e)) {
		return
	}
	s.writePacket(&v777.PlayS2CSetEntityDataPacket{
		EntityID: s.viewEntityID(e),
		Items:    s.buildEntityMetadata(e),
	})
}

// ViewEntityAnimation is a Bedrock resource-pack feature; Java uses entity events/animations.
func (s *Session) ViewEntityAnimation(world.Entity, world.EntityAnimation) {}

// ViewEmote is a Bedrock feature; Java Edition has no player emote packet.
func (s *Session) ViewEmote(world.Entity, uuid.UUID) {}

// ViewSkin updates player skin visibility if needed.
func (s *Session) ViewSkin(world.Entity) {}

// ViewEntityWake sends WAKE_UP animation (v777 Action=0) for e.
func (s *Session) ViewEntityWake(e world.Entity) {
	if e == nil || s.entityHidden(e) {
		return
	}
	s.writePacket(&v777.PlayS2CAnimatePacket{
		EntityID: s.viewEntityID(e),
		Action:   0,
	})
}

// StopShowingEntity hides e from this session even when in view range.
func (s *Session) StopShowingEntity(e world.Entity) {
	if e == nil {
		return
	}
	s.entityMu.Lock()
	_, already := s.hiddenEntities[e.H().UUID()]
	if !already {
		s.hiddenEntities[e.H().UUID()] = struct{}{}
		s.hidesEntities.Store(true)
	}
	s.entityMu.Unlock()
	if !already {
		s.HideEntity(e)
	}
}

// StartShowingEntity restores visibility for a previously hidden entity e.
func (s *Session) StartShowingEntity(e world.Entity) {
	if e == nil {
		return
	}
	s.entityMu.Lock()
	_, hidden := s.hiddenEntities[e.H().UUID()]
	if hidden {
		delete(s.hiddenEntities, e.H().UUID())
		s.hidesEntities.Store(len(s.hiddenEntities) > 0)
	}
	s.entityMu.Unlock()
	if hidden {
		s.ViewEntity(e)
	}
}

// ViewLayer returns this session's entity appearance override layer.
func (s *Session) ViewLayer() *world.ViewLayer { return s.viewLayer }

// ViewLayerEntityChanged refreshes e's metadata when its view-layer overrides change.
func (s *Session) ViewLayerEntityChanged(e world.Entity) {
	s.viewLayerActive.Store(true)
	if e == nil || s.entityHidden(e) {
		return
	}
	if _, shown := s.lookupEntityID(e.H()); !shown {
		return
	}
	s.ViewEntityState(e)
}

// ViewNameTag overrides e's displayed name tag for this session.
func (s *Session) ViewNameTag(e world.Entity, nameTag text.Text) {
	if s.viewLayer == nil {
		return
	}
	s.viewLayerActive.Store(true)
	s.viewLayer.ViewNameTag(e, nameTag.Legacy())
}

// ViewPublicNameTag restores e's public name tag for this session.
func (s *Session) ViewPublicNameTag(e world.Entity) {
	if s.viewLayer != nil {
		s.viewLayer.ViewPublicNameTag(e)
	}
}

// ViewAlwaysShowNameTag overrides whether e's name tag is always visible.
func (s *Session) ViewAlwaysShowNameTag(e world.Entity, alwaysShow bool) {
	if s.viewLayer == nil {
		return
	}
	s.viewLayerActive.Store(true)
	s.viewLayer.ViewAlwaysShowNameTag(e, alwaysShow)
}

// ViewPublicAlwaysShowNameTag restores e's public name-tag visibility distance.
func (s *Session) ViewPublicAlwaysShowNameTag(e world.Entity) {
	if s.viewLayer != nil {
		s.viewLayer.ViewPublicAlwaysShowNameTag(e)
	}
}

// ViewScoreTag stores a score-tag override on the session's view layer.
func (s *Session) ViewScoreTag(e world.Entity, scoreTag text.Text) {
	if s.viewLayer == nil {
		return
	}
	s.viewLayerActive.Store(true)
	s.viewLayer.ViewScoreTag(e, scoreTag.Legacy())
}

// ViewPublicScoreTag removes the score-tag override from the view layer.
func (s *Session) ViewPublicScoreTag(e world.Entity) {
	if s.viewLayer != nil {
		s.viewLayer.ViewPublicScoreTag(e)
	}
}

// ViewVisibility overrides whether e appears invisible to this session.
func (s *Session) ViewVisibility(e world.Entity, level world.VisibilityLevel) {
	if s.viewLayer == nil {
		return
	}
	s.viewLayerActive.Store(true)
	s.viewLayer.ViewVisibility(e, level)
	if !s.entityHidden(e) {
		if _, shown := s.lookupEntityID(e.H()); shown {
			s.ViewEntityArmour(e)
		}
	}
}

// RemoveViewLayer clears all view-layer overrides for e.
func (s *Session) RemoveViewLayer(e world.Entity) {
	if s.viewLayer == nil {
		return
	}
	s.viewLayer.Remove(e)
	if !s.entityHidden(e) {
		if _, shown := s.lookupEntityID(e.H()); shown {
			s.ViewEntityArmour(e)
		}
	}
}

func entityHeadYawVal(e world.Entity, fallback float64) float64 {
	if h, ok := e.(interface{ HeadYaw() float64 }); ok {
		return h.HeadYaw()
	}
	return fallback
}

func entityOnGround(e world.Entity) bool {
	if g, ok := e.(interface{ OnGround() bool }); ok {
		return g.OnGround()
	}
	return false
}

func readEntityHeldItems(e world.Entity) (mainHand, offHand item.Stack, ok bool) {
	var target any = e
	if ent, isEnt := e.(*entity.Ent); isEnt {
		target = ent.Behaviour()
	}
	if h, ok2 := target.(interface{ HeldItems() (item.Stack, item.Stack) }); ok2 {
		mainHand, offHand = h.HeldItems()
		return mainHand, offHand, true
	}
	return item.Stack{}, item.Stack{}, false
}

func readEntityArmourItems(e world.Entity) (helm, chest, legs, boots, body item.Stack, ok bool) {
	var target any = e
	bodyReader, hasBody := e.(interface{ BodyItem() item.Stack })
	if ent, isEnt := e.(*entity.Ent); isEnt {
		target = ent.Behaviour()
		if !hasBody {
			bodyReader, hasBody = target.(interface{ BodyItem() item.Stack })
		}
	}
	if a, ok2 := target.(interface {
		EquipmentArmour() (item.Stack, item.Stack, item.Stack, item.Stack)
	}); ok2 {
		helm, chest, legs, boots = a.EquipmentArmour()
	} else if a, ok2 := target.(interface{ Armour() *inventory.Armour }); ok2 {
		if inv := a.Armour(); inv != nil {
			helm, chest, legs, boots = inv.Helmet(), inv.Chestplate(), inv.Leggings(), inv.Boots()
		}
	} else if !hasBody {
		return item.Stack{}, item.Stack{}, item.Stack{}, item.Stack{}, item.Stack{}, false
	}
	if hasBody {
		body = bodyReader.BodyItem()
	}
	return helm, chest, legs, boots, body, true
}

func javatextOptional(name string) java.Optional[any] {
	if name == "" {
		return java.None[any]()
	}
	return java.Some(javatext.NBT(text.ParseLegacy(name)))
}
