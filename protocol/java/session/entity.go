package session

import (
	"math"
	"math/rand/v2"
	"slices"
	"strings"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	javatext "github.com/dm-vev/adamant/protocol/java/text"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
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

func (s *Session) sessionTrackedMap() map[int32]trackedEntityState {
	s.trackedPosMu.Lock()
	defer s.trackedPosMu.Unlock()
	if s.trackedPos == nil {
		s.trackedPos = make(map[int32]trackedEntityState)
	}
	return s.trackedPos
}

func (s *Session) clearTrackedPositions() {
	s.trackedPosMu.Lock()
	clear(s.trackedPos)
	s.trackedPosMu.Unlock()
	ex := s.extras()
	ex.mu.Lock()
	clear(ex.dyingEntities)
	ex.dyingCount.Store(0)
	ex.mu.Unlock()
}

func (s *Session) setTrackedPos(id int32, st trackedEntityState) {
	s.trackedPosMu.Lock()
	if s.trackedPos == nil {
		s.trackedPos = make(map[int32]trackedEntityState)
	}
	s.trackedPos[id] = st
	s.trackedPosMu.Unlock()
}

func (s *Session) getTrackedPos(id int32) (trackedEntityState, bool) {
	s.trackedPosMu.Lock()
	defer s.trackedPosMu.Unlock()
	st, ok := s.trackedPos[id]
	return st, ok
}

func (s *Session) deleteTrackedPos(id int32) {
	s.trackedPosMu.Lock()
	delete(s.trackedPos, id)
	s.trackedPosMu.Unlock()
}

const enderDragonSubParts = 8

func entityIDSpan(h *world.EntityHandle) int32 {
	if h != nil && h.Type() != nil && world.CanonicalEntityTypeID(h.Type().EncodeEntity()) == "minecraft:ender_dragon" {
		return 1 + enderDragonSubParts
	}
	return 1
}

func (s *Session) nextRuntimeEntityID() int32 {
	for {
		cur := s.nextEntityID.Load()
		next := cur + 1
		if next <= selfEntityID {
			next = selfEntityID + 1
		}
		if s.nextEntityID.CompareAndSwap(cur, next) {
			return next
		}
	}
}

func (s *Session) nextRuntimeEntityIDBlock(span int32) int32 {
	for {
		cur := s.nextEntityID.Load()
		start := cur + 1
		if start <= selfEntityID || start > math.MaxInt32-span+1 {
			start = selfEntityID + 1
		}
		if s.nextEntityID.CompareAndSwap(cur, start+span-1) {
			return start
		}
	}
}

func (s *Session) allocateEntityID(h *world.EntityHandle) int32 {
	if h == nil {
		return 0
	}
	if h == s.ent {
		return selfEntityID
	}
	span := entityIDSpan(h)
	if span > 1 {
		return s.allocateEntityIDSpan(h, span)
	}
	s.entityMu.Lock()
	defer s.entityMu.Unlock()
	if id, ok := s.entityRuntimeIDs[h]; ok {
		return id
	}
	id := s.nextRuntimeEntityID()
	for {
		if _, taken := s.entities[id]; !taken {
			break
		}
		id = s.nextRuntimeEntityID()
	}
	s.entityRuntimeIDs[h] = id
	s.entities[id] = h
	s.entityUUIDs[h] = h.UUID()
	return id
}

func (s *Session) allocateEntityIDSpan(h *world.EntityHandle, span int32) int32 {
	ex := s.extras()
	// Acquire ex.mu before s.entityMu to match item_frame.go lock ordering.
	ex.mu.Lock()
	defer ex.mu.Unlock()
	s.entityMu.Lock()
	defer s.entityMu.Unlock()
	if id, ok := s.entityRuntimeIDs[h]; ok {
		return id
	}
	var id int32
	for {
		id = s.nextRuntimeEntityIDBlock(span)
		free := true
		for i := range span {
			cand := id + i
			if _, taken := s.entities[cand]; taken {
				free = false
				break
			}
			if _, taken := ex.itemFrameByID[cand]; taken {
				free = false
				break
			}
		}
		if free {
			break
		}
	}
	s.entityRuntimeIDs[h] = id
	s.entityUUIDs[h] = h.UUID()
	for i := range span {
		s.entities[id+i] = h
	}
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
	if e == nil || e.H() == nil {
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
	if id == 0 {
		return
	}
	if ex := s.extras(); ex.dyingCount.Load() > 0 {
		ex.mu.Lock()
		if _, dying := ex.dyingEntities[id]; dying {
			delete(ex.dyingEntities, id)
			ex.dyingCount.Store(int32(len(ex.dyingEntities)))
		}
		ex.mu.Unlock()
	}
	pos := e.Position()
	rot := e.Rotation()
	headYaw := entityHeadYawVal(e, rot.Yaw())
	var vel mgl64.Vec3
	if v, ok := e.(interface{ Velocity() mgl64.Vec3 }); ok {
		vel = v.Velocity()
	}
	onGround := entityOnGround(e)
	spawnPos := pos
	if p, ok := e.(*entity.Painting); ok {
		spawnPos = paintingAnchorPos(p)
	}
	s.setTrackedPos(id, trackedEntityState{pos: pos, rot: rot, headYaw: headYaw, onGround: onGround})

	s.writePacket(&v777.PlayS2CAddEntityPacket{
		EntityID: id,
		UUID:     e.H().UUID(),
		TypeID:   javaEntityTypeID(s.table(), e),
		Pos:      v777.Vec3{X: spawnPos[0], Y: spawnPos[1], Z: spawnPos[2]},
		Movement: v777.Vec3{X: vel[0], Y: vel[1], Z: vel[2]},
		XRot:     float32(rot.Pitch()),
		YRot:     float32(rot.Yaw()),
		YHeadRot: float32(headYaw),
		Data:     s.entitySpawnData(e),
	})
	if isHurtingProjectile(e) {
		s.writePacket(&v777.PlayS2CProjectilePowerPacket{
			EntityID:          id,
			AccelerationPower: 0.1,
		})
	}
	s.ViewEntityState(e)
	s.ViewEntityItems(e)
	s.ViewEntityArmour(e)
	s.syncEntityPassengersOnSpawn(e, id)
}

func paintingAnchorPos(p *entity.Painting) mgl64.Vec3 {
	m := p.Motive()
	facing := p.Facing()
	step := cube.Pos{}.Side(facing.Face()).Vec3()
	left := cube.Pos{}.Side(facing.RotateLeft().Face()).Vec3()
	offset := func(size int) float64 {
		if size%2 == 0 {
			return 0.5
		}
		return 0
	}
	anchor := p.Position().
		Add(step.Mul(0.46875)).
		Sub(left.Mul(offset(m.Width))).
		Sub(mgl64.Vec3{0, offset(m.Height)})
	return mgl64.Vec3{math.Floor(anchor[0]), math.Floor(anchor[1]), math.Floor(anchor[2])}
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
		span := entityIDSpan(e.H())
		delete(s.entityRuntimeIDs, e.H())
		for i := range span {
			delete(s.entities, id+i)
		}
		delete(s.entityUUIDs, e.H())
	}
	s.entityMu.Unlock()
	if !ok {
		return
	}
	s.deleteTrackedPos(id)
	ex := s.extras()
	ex.mu.Lock()
	delete(ex.wardenSonicBoom, id)
	ex.mu.Unlock()
	if ex.dyingCount.Load() > 0 {
		ex.mu.Lock()
		_, dying := ex.dyingEntities[id]
		ex.mu.Unlock()
		if dying {
			return
		}
	}
	s.removeEntityPassengers(id, e.H())
	s.writePacket(&v777.PlayS2CRemoveEntitiesPacket{EntityIDs: []int32{id}})
}

func (s *Session) sendEntityDeath(e world.Entity, id int32) {
	s.writePacket(&v777.PlayS2CSetEntityDataPacket{
		EntityID: id,
		Items: []v777.EntityDataEntry{
			{Index: 6, Serializer: v777.SerPose, Value: v777.PoseDying},
			{Index: 9, Serializer: v777.SerFloat, Value: float32(0)},
		},
	})
	s.writePacket(&v777.PlayS2CEntityEventPacket{EntityID: id, EventID: 3})
	if shouldAnimateDeath(e) {
		if holder, source, ok := entityDeathSound(s.table(), e); ok {
			s.writeEntitySound(e, holder, source, 1.0)
		}
		ex := s.extras()
		ex.mu.Lock()
		ex.dyingEntities[id] = 20
		ex.dyingCount.Store(int32(len(ex.dyingEntities)))
		ex.mu.Unlock()
	}
}

func (s *Session) writeEntitySound(e world.Entity, holder v777.SoundEventHolder, source int32, vol float32) {
	pos := e.Position()
	s.writePacket(&v777.PlayS2CSoundPacket{
		Sound:  holder,
		Source: source,
		X:      int32(pos[0] * 8),
		Y:      int32(pos[1] * 8),
		Z:      int32(pos[2] * 8),
		Volume: vol,
		Pitch:  float32(0.8 + rand.Float64()*0.4),
		Seed:   rand.Int64(),
	})
}

func (s *Session) sendEntityHurt(e world.Entity, id int32) {
	s.writePacket(&v777.PlayS2CHurtAnimationPacket{EntityID: id})
	if living, ok := e.(entity.Living); ok && living.Dead() {
		return
	}
	if holder, source, ok := entityHurtSound(s.table(), e); ok {
		vol := float32(1.0)
		if e.H() != nil && e.H().Type() != nil && world.CanonicalEntityTypeID(e.H().Type().EncodeEntity()) == "minecraft:ender_dragon" {
			vol = 5.0
		}
		s.writeEntitySound(e, holder, source, vol)
	}
}

func shouldAnimateDeath(e world.Entity) bool {
	if e == nil || e.H() == nil {
		return false
	}
	if _, ok := e.(entity.Living); !ok {
		return false
	}
	if _, isPlayer := e.(Controllable); isPlayer {
		return false
	}
	return world.CanonicalEntityTypeID(e.H().Type().EncodeEntity()) != "minecraft:ender_dragon"
}

func (s *Session) tickDyingEntities() {
	ex := s.extras()
	if ex.dyingCount.Load() == 0 {
		return
	}
	var expired []int32
	ex.mu.Lock()
	for id, rem := range ex.dyingEntities {
		rem--
		if rem <= 0 {
			delete(ex.dyingEntities, id)
			expired = append(expired, id)
		} else {
			ex.dyingEntities[id] = rem
		}
	}
	ex.dyingCount.Store(int32(len(ex.dyingEntities)))
	ex.mu.Unlock()
	if len(expired) == 0 {
		return
	}
	for _, id := range expired {
		s.writePacket(&v777.PlayS2CEntityEventPacket{EntityID: id, EventID: 60})
	}
	s.writePacket(&v777.PlayS2CRemoveEntitiesPacket{EntityIDs: expired})
}

// ViewEntityLink sends a passenger list update for ridden when rider mounts or dismounts.
func (s *Session) ViewEntityLink(ridden, rider *world.EntityHandle, mounted bool) {
	s.ViewEntityLinkType(ridden, rider, entity.LinkRider, mounted)
}

// ViewEntityLinkType sends a passenger list update for ridden with an explicit link type.
// In Java Edition, the first passenger in PlayS2CSetPassengersPacket controls the vehicle.
func (s *Session) ViewEntityLinkType(ridden, rider *world.EntityHandle, linkType entity.LinkType, mounted bool) {
	s.viewEntityLinkType(ridden, rider, linkType, mounted)
}

func (s *Session) viewEntityLinkType(ridden, rider *world.EntityHandle, linkType entity.LinkType, mounted bool) bool {
	if ridden == nil || rider == nil {
		return false
	}
	if linkType == entity.LinkRemove {
		mounted = false
	}
	if !mounted {
		s.removePendingLink(ridden, rider)
	}
	riddenID, ok := s.lookupEntityID(ridden)
	if !ok {
		if mounted {
			s.recordPendingLink(ridden, rider, linkType)
		}
		return false
	}
	riderID, ok := s.lookupEntityID(rider)
	if !ok {
		if mounted {
			s.recordPendingLink(ridden, rider, linkType)
		}
		return false
	}
	ex := s.extras()
	ex.mu.Lock()
	if ex.passengers == nil {
		ex.passengers = make(map[int32][]int32)
	}
	cur := ex.passengers[riddenID]
	var next []int32
	if mounted {
		idx := slices.Index(cur, riderID)
		if idx >= 0 {
			if linkType == entity.LinkRider && idx != 0 {
				next = make([]int32, len(cur))
				next[0] = riderID
				copy(next[1:], cur[:idx])
				copy(next[1+idx:], cur[idx+1:])
			} else {
				ex.mu.Unlock()
				return false
			}
		} else if linkType == entity.LinkRider {
			next = make([]int32, 0, len(cur)+1)
			next = append(next, riderID)
			next = append(next, cur...)
		} else {
			next = append(slices.Clone(cur), riderID)
		}
		ex.passengers[riddenID] = next
	} else {
		idx := slices.Index(cur, riderID)
		if idx < 0 {
			ex.mu.Unlock()
			return false
		}
		next = slices.Delete(slices.Clone(cur), idx, idx+1)
		if len(next) == 0 {
			delete(ex.passengers, riddenID)
		} else {
			ex.passengers[riddenID] = next
		}
	}
	passengers := slices.Clone(next)
	ex.mu.Unlock()

	s.writePacket(&v777.PlayS2CSetPassengersPacket{
		VehicleID:  riddenID,
		Passengers: passengers,
	})
	return true
}

const maxPendingLinks = 256

func (s *Session) recordPendingLink(ridden, rider *world.EntityHandle, linkType entity.LinkType) {
	if ridden == nil || rider == nil || ridden == rider || linkType == entity.LinkRemove {
		return
	}
	ex := s.extras()
	ex.mu.Lock()
	defer ex.mu.Unlock()
	if ex.pendingLinks == nil {
		ex.pendingLinks = make(map[*world.EntityHandle][]pendingPassenger)
	}
	if _, exists := ex.pendingLinks[ridden]; !exists && len(ex.pendingLinks) >= maxPendingLinks {
		return
	}
	list := ex.pendingLinks[ridden]
	for i := range list {
		if list[i].rider == rider {
			if linkType == entity.LinkRider {
				list[i].linkType = linkType
			}
			return
		}
	}
	ex.pendingLinks[ridden] = append(list, pendingPassenger{rider: rider, linkType: linkType})
}

func (s *Session) removePendingLink(ridden, rider *world.EntityHandle) {
	if ridden == nil || rider == nil {
		return
	}
	ex := s.extras()
	ex.mu.Lock()
	list := ex.pendingLinks[ridden]
	for i := range list {
		if list[i].rider == rider {
			list = slices.Delete(list, i, i+1)
			if len(list) == 0 {
				delete(ex.pendingLinks, ridden)
			} else {
				ex.pendingLinks[ridden] = list
			}
			break
		}
	}
	ex.mu.Unlock()
}

func (s *Session) applySpawnSelfPassengers(id int32, selfLinks []entity.Link, pending []pendingPassenger) bool {
	var drivers, passengers []int32
	seen := make(map[int32]struct{}, len(selfLinks)+len(pending))
	addResolved := func(rider *world.EntityHandle, lt entity.LinkType) {
		if rider == nil || lt == entity.LinkRemove {
			return
		}
		rid, ok := s.lookupEntityID(rider)
		if !ok {
			return
		}
		if _, dup := seen[rid]; dup {
			if lt == entity.LinkRider && !slices.Contains(drivers, rid) {
				if idx := slices.Index(passengers, rid); idx >= 0 {
					passengers = slices.Delete(passengers, idx, idx+1)
				}
				drivers = append(drivers, rid)
			}
			return
		}
		seen[rid] = struct{}{}
		if lt == entity.LinkRider {
			drivers = append(drivers, rid)
		} else {
			passengers = append(passengers, rid)
		}
	}
	for _, link := range selfLinks {
		addResolved(link.Rider, link.Type)
	}
	for _, p := range pending {
		addResolved(p.rider, p.linkType)
	}
	if len(drivers) == 0 && len(passengers) == 0 {
		return false
	}
	ex := s.extras()
	ex.mu.Lock()
	if ex.passengers == nil {
		ex.passengers = make(map[int32][]int32)
	}
	merged := make([]int32, 0, len(drivers)+len(passengers)+len(ex.passengers[id]))
	merged = append(merged, drivers...)
	merged = append(merged, passengers...)
	for _, existing := range ex.passengers[id] {
		if _, dup := seen[existing]; !dup {
			merged = append(merged, existing)
		}
	}
	changed := !slices.Equal(ex.passengers[id], merged)
	ex.passengers[id] = merged
	out := slices.Clone(merged)
	ex.mu.Unlock()
	if changed {
		s.writePacket(&v777.PlayS2CSetPassengersPacket{
			VehicleID:  id,
			Passengers: out,
		})
	}
	return true
}

func (s *Session) syncEntityPassengersOnSpawn(e world.Entity, id int32) {
	var selfLinks []entity.Link
	if linker, ok := e.(entity.Linker); ok {
		for _, link := range linker.Links() {
			if link.Ridden == nil || link.Rider == nil || link.Type == entity.LinkRemove {
				continue
			}
			if link.Ridden == e.H() {
				selfLinks = append(selfLinks, link)
				if _, ok := s.lookupEntityID(link.Rider); !ok {
					s.recordPendingLink(link.Ridden, link.Rider, link.Type)
				}
				continue
			}
			s.viewEntityLinkType(link.Ridden, link.Rider, link.Type, true)
		}
	}
	ex := s.extras()
	ex.mu.Lock()
	pending := ex.pendingLinks[e.H()]
	delete(ex.pendingLinks, e.H())
	ex.mu.Unlock()

	sentForSelf := s.applySpawnSelfPassengers(id, selfLinks, pending)
	if rider, ok := e.(entity.Rider); ok {
		if riding := rider.Riding(); riding != nil {
			if rid, ok := s.lookupEntityID(riding); ok {
				ex.mu.Lock()
				cur := ex.passengers[rid]
				already := slices.Contains(cur, id)
				hasDriver := len(cur) > 0
				ex.mu.Unlock()
				if !already {
					lt := entity.LinkRider
					if hasDriver {
						lt = entity.LinkPassenger
					}
					s.viewEntityLinkType(riding, e.H(), lt, true)
				}
			} else {
				s.recordPendingLink(riding, e.H(), entity.LinkRider)
			}
		}
	}
	if !sentForSelf {
		ex.mu.Lock()
		cur := slices.Clone(ex.passengers[id])
		ex.mu.Unlock()
		if len(cur) > 0 {
			s.writePacket(&v777.PlayS2CSetPassengersPacket{
				VehicleID:  id,
				Passengers: cur,
			})
		}
	}
}

func (s *Session) removeEntityPassengers(id int32, h *world.EntityHandle) {
	var updates []v777.PlayS2CSetPassengersPacket
	ex := s.extras()
	ex.mu.Lock()
	delete(ex.passengers, id)
	if h != nil {
		delete(ex.pendingLinks, h)
	}
	for vid, list := range ex.passengers {
		idx := slices.Index(list, id)
		if idx < 0 {
			continue
		}
		next := slices.Delete(slices.Clone(list), idx, idx+1)
		if len(next) == 0 {
			delete(ex.passengers, vid)
		} else {
			ex.passengers[vid] = next
		}
		updates = append(updates, v777.PlayS2CSetPassengersPacket{
			VehicleID:  vid,
			Passengers: next,
		})
	}
	ex.mu.Unlock()
	for i := range updates {
		s.writePacket(&updates[i])
	}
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

func isClientAuthoritativeVehicle(e world.Entity) bool {
	if _, ok := e.(entity.VehicleMover); ok {
		return true
	}
	if e != nil && e.H() != nil && e.H().Type() != nil {
		switch e.H().Type().EncodeEntity() {
		case "minecraft:boat", "minecraft:chest_boat":
			return true
		}
	}
	return false
}

func (s *Session) isControllingClientVehicle(e world.Entity, id int32) bool {
	if !isClientAuthoritativeVehicle(e) {
		return false
	}
	ex := s.extras()
	ex.mu.Lock()
	passengers := ex.passengers[id]
	controlling := len(passengers) > 0 && passengers[0] == selfEntityID
	ex.mu.Unlock()
	return controlling
}

// ViewEntityMovement sends an incremental or absolute movement update for e.
func (s *Session) ViewEntityMovement(e world.Entity, pos mgl64.Vec3, rot cube.Rotation, onGround bool) {
	if e == nil || s.entityHidden(e) {
		return
	}
	id, ok := s.lookupEntityID(e.H())
	if !ok {
		return
	}
	if id == selfEntityID && s.moving.Load() {
		return
	}
	if s.isControllingClientVehicle(e, id) {
		s.setTrackedPos(id, trackedEntityState{pos: pos, rot: rot, headYaw: entityHeadYawVal(e, rot.Yaw()), onGround: onGround})
		return
	}
	s.sendEntityMovement(id, pos, rot, entityHeadYawVal(e, rot.Yaw()), onGround, false)
}

// ViewEntityDisplacement sends an authoritative position update for e, including self.
func (s *Session) ViewEntityDisplacement(e world.Entity, pos mgl64.Vec3, rot cube.Rotation, onGround bool) {
	if e == nil || s.entityHidden(e) {
		return
	}
	id, ok := s.lookupEntityID(e.H())
	if !ok {
		return
	}
	s.sendEntityMovement(id, pos, rot, entityHeadYawVal(e, rot.Yaw()), onGround, true)
}

func isFiniteFloat64(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func (s *Session) sendEntityMovement(id int32, pos mgl64.Vec3, rot cube.Rotation, headYaw float64, onGround, authoritative bool) {
	if !isFiniteFloat64(pos[0]) || !isFiniteFloat64(pos[1]) || !isFiniteFloat64(pos[2]) ||
		!isFiniteFloat64(rot.Yaw()) || !isFiniteFloat64(rot.Pitch()) || !isFiniteFloat64(headYaw) {
		return
	}
	yaw, pitch := float32(rot.Yaw()), float32(rot.Pitch())
	hy := float32(headYaw)
	if id == selfEntityID {
		s.sendSelfTeleport(pos, yaw, pitch, true)
		return
	}
	prev, hasPrev := s.getTrackedPos(id)
	baseX, baseY, baseZ := math.Round(prev.pos[0]*4096), math.Round(prev.pos[1]*4096), math.Round(prev.pos[2]*4096)
	targetX, targetY, targetZ := math.Round(pos[0]*4096), math.Round(pos[1]*4096), math.Round(pos[2]*4096)
	rx, ry, rz := targetX-baseX, targetY-baseY, targetZ-baseZ
	outOfRange := rx < math.MinInt16 || rx > math.MaxInt16 || ry < math.MinInt16 || ry > math.MaxInt16 || rz < math.MinInt16 || rz > math.MaxInt16
	if !hasPrev || authoritative || outOfRange {
		s.setTrackedPos(id, trackedEntityState{pos: pos, rot: rot, headYaw: headYaw, onGround: onGround})
		s.writePacket(&v777.PlayS2CEntityPositionSyncPacket{
			EntityID: id,
			Position: v777.PositionPath{Type: 0, EndPosition: v777.Vec3{X: pos[0], Y: pos[1], Z: pos[2]}},
			YRot:     yaw,
			XRot:     pitch,
			YHeadRot: hy,
			OnGround: onGround,
		})
		s.writePacket(&v777.PlayS2CRotateHeadPacket{EntityID: id, YHeadRot: hy})
		return
	}
	dx := int16(rx)
	dy := int16(ry)
	dz := int16(rz)
	posChanged := dx != 0 || dy != 0 || dz != 0
	rotChanged := java.PackAngle(yaw) != java.PackAngle(float32(prev.rot.Yaw())) ||
		java.PackAngle(pitch) != java.PackAngle(float32(prev.rot.Pitch()))
	headChanged := java.PackAngle(hy) != java.PackAngle(float32(prev.headYaw))
	groundChanged := onGround != prev.onGround
	if !posChanged && !rotChanged && !groundChanged {
		if headChanged {
			prev.headYaw = headYaw
			s.setTrackedPos(id, prev)
			s.writePacket(&v777.PlayS2CRotateHeadPacket{EntityID: id, YHeadRot: hy})
		}
		return
	}
	quantized := prev.pos
	if dx != 0 {
		quantized[0] = (baseX + float64(dx)) / 4096.0
	}
	if dy != 0 {
		quantized[1] = (baseY + float64(dy)) / 4096.0
	}
	if dz != 0 {
		quantized[2] = (baseZ + float64(dz)) / 4096.0
	}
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
	if headChanged || rotChanged {
		s.writePacket(&v777.PlayS2CRotateHeadPacket{EntityID: id, YHeadRot: hy})
	}
}

// ViewEntityVelocity sends entity velocity via LpVec3 SetEntityMotion.
func (s *Session) ViewEntityVelocity(e world.Entity, vel mgl64.Vec3) {
	if e == nil || s.entityHidden(e) {
		return
	}
	id, ok := s.lookupEntityID(e.H())
	if !ok {
		return
	}
	if s.isControllingClientVehicle(e, id) {
		return
	}
	s.writePacket(&v777.PlayS2CSetEntityMotionPacket{
		EntityID: id,
		Movement: v777.Vec3{X: vel[0], Y: vel[1], Z: vel[2]},
	})
}

// ViewEntityMove sends batched entity motion from world ticks.
func (s *Session) ViewEntityMove(e world.Entity, m *world.EntityMove) {
	if e == nil || m == nil || s.entityHidden(e) {
		return
	}
	id, ok := s.lookupEntityID(e.H())
	if !ok {
		return
	}
	if id == selfEntityID && s.moving.Load() {
		return
	}
	if s.isControllingClientVehicle(e, id) {
		s.setTrackedPos(id, trackedEntityState{pos: m.Pos, rot: m.Rot, headYaw: m.HeadYaw, onGround: m.OnGround})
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
	id, ok := s.lookupEntityID(e.H())
	if !ok {
		return
	}
	rot := e.Rotation()
	yaw, pitch := float32(rot.Yaw()), float32(rot.Pitch())
	if id == selfEntityID {
		s.sendSelfTeleport(pos, yaw, pitch, true)
		return
	}
	hy := float32(entityHeadYawVal(e, rot.Yaw()))
	onGround := entityOnGround(e)
	s.setTrackedPos(id, trackedEntityState{pos: pos, rot: rot, headYaw: float64(hy), onGround: onGround})
	s.writePacket(&v777.PlayS2CEntityPositionSyncPacket{
		EntityID: id,
		Position: v777.PositionPath{Type: 0, EndPosition: v777.Vec3{X: pos[0], Y: pos[1], Z: pos[2]}},
		YRot:     yaw,
		XRot:     pitch,
		YHeadRot: hy,
		OnGround: onGround,
	})
	s.writePacket(&v777.PlayS2CRotateHeadPacket{EntityID: id, YHeadRot: hy})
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
	id, ok := s.lookupEntityID(e.H())
	if !ok {
		return
	}
	mainHand, offHand, ok := readEntityHeldItems(e)
	if !ok {
		return
	}
	data := s.table()
	s.writePacket(&v777.PlayS2CSetEquipmentPacket{
		EntityID: id,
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
	id, ok := s.lookupEntityID(e.H())
	if !ok {
		return
	}
	helm, chest, legs, boots, body, hasBody, ok := readEntityArmourItems(e)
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
	if hasBody {
		slots = append(slots, v777.EquipmentEntry{Slot: v777.EquipmentBody, Item: encodeItemStack(data, body)})
	}
	s.writePacket(&v777.PlayS2CSetEquipmentPacket{
		EntityID: id,
		Slots:    slots,
	})
}

// ViewEntityAction sends animations, events, and item pickup effects for e.
func (s *Session) ViewEntityAction(e world.Entity, a world.EntityAction) {
	if e == nil || a == nil || s.entityHidden(e) {
		return
	}
	id, ok := s.lookupEntityID(e.H())
	if !ok {
		return
	}
	switch act := a.(type) {
	case entity.SwingArmAction:
		if id == selfEntityID && (s.extras().swingingArm.Load() || s.isBreaking()) {
			return
		}
		if e.H().Type().EncodeEntity() == "minecraft:warden" {
			s.writePacket(&v777.PlayS2CEntityEventPacket{EntityID: id, EventID: 4})
			return
		}
		s.writePacket(&v777.PlayS2CSwingAnimationPacket{
			EntityID:    id,
			Hand:        v777.HandMain,
			SwingTypeID: 1, // SwingAnimationType.WHACK
			Duration:    6,
		})
	case entity.HurtAction:
		s.sendEntityHurt(e, id)
	case entity.CriticalHitAction:
		s.writePacket(&v777.PlayS2CAnimatePacket{EntityID: id, Action: 1})
	case entity.EnchantedHitAction:
		s.writePacket(&v777.PlayS2CAnimatePacket{EntityID: id, Action: 2})
	case entity.DeathAction:
		s.sendEntityDeath(e, id)
	case entity.DragonDeathAction:
		s.writePacket(&v777.PlayS2CSetEntityDataPacket{
			EntityID: id,
			Items: []v777.EntityDataEntry{
				{Index: 6, Serializer: v777.SerPose, Value: v777.PoseDying},
				{Index: 9, Serializer: v777.SerFloat, Value: float32(0)},
				{Index: 16, Serializer: v777.SerInt, Value: int32(9)},
			},
		})
	case entity.PickedUpAction:
		if act.Collector != nil {
			collectorID, ok := s.lookupEntityID(act.Collector.H())
			if !ok {
				return
			}
			count := int32(1)
			if ent, ok := e.(*entity.Ent); ok {
				if ib, ok := ent.Behaviour().(*entity.ItemBehaviour); ok && ib.Item().Count() > 0 {
					count = int32(ib.Item().Count())
				}
			}
			s.writePacket(&v777.PlayS2CTakeItemEntityPacket{
				ItemID:   id,
				PlayerID: collectorID,
				Amount:   count,
			})
		}
	case entity.EatAction:
		// Do not send EventID 9 here: in Java Edition, entity event 9 calls
		// LivingEntity.completeUsingItem() and aborts eating every 0.2s.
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
	case entity.ItemStackSizeAction:
		s.ViewEntityState(e)
	case entity.FishHookBubbleAction:
		s.emitHookParticle(e.Position(), "minecraft:bubble", 4)
	case entity.FishHookTeaseAction:
		s.emitHookParticle(e.Position(), "minecraft:fishing", 3)
	case entity.FishHookBiteAction:
		s.emitHookParticle(e.Position(), "minecraft:splash", 8)
	case entity.VibrationDetectedAction:
		s.writePacket(&v777.PlayS2CEntityEventPacket{EntityID: id, EventID: 61})
	}
}

func (s *Session) emitHookParticle(pos mgl64.Vec3, name string, count int32) {
	opts, ok := resolveSimpleParticleOptions(s.table(), name)
	if !ok {
		return
	}
	s.writePacket(&v777.PlayS2CLevelParticlesPacket{
		Particle: opts,
		X:        pos[0], Y: pos[1] + 0.1, Z: pos[2],
		XDist: 0.25, YDist: 0.1, ZDist: 0.25,
		Count: count,
	})
}

// ViewEntityState sends the current Java metadata entries for e.
func (s *Session) ViewEntityState(e world.Entity) {
	if e == nil || e.H() == nil || (e.H() != s.ent && s.entityHidden(e)) {
		return
	}
	id, ok := s.lookupEntityID(e.H())
	if !ok {
		return
	}
	s.writePacket(&v777.PlayS2CSetEntityDataPacket{
		EntityID: id,
		Items:    s.buildEntityMetadata(e),
	})
	if wp, ok := e.(interface {
		WardenPose() (emerging, digging, roaring, sniffing, sonicBoom bool)
	}); ok {
		_, _, _, _, sonicBoom := wp.WardenPose()
		ex := s.extras()
		ex.mu.Lock()
		prev := ex.wardenSonicBoom[id]
		if sonicBoom {
			ex.wardenSonicBoom[id] = true
		} else {
			delete(ex.wardenSonicBoom, id)
		}
		ex.mu.Unlock()
		if sonicBoom && !prev {
			s.writePacket(&v777.PlayS2CEntityEventPacket{EntityID: id, EventID: 62})
		}
	}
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
	id, ok := s.lookupEntityID(e.H())
	if !ok {
		return
	}
	s.writePacket(&v777.PlayS2CAnimatePacket{
		EntityID: id,
		Action:   0,
	})
}

// StopShowingEntity hides e from this session even when in view range.
func (s *Session) StopShowingEntity(e world.Entity) {
	if e == nil || e.H() == nil {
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
	if e == nil || e.H() == nil {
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
	if h, ok2 := target.(interface {
		HeldItems() (item.Stack, item.Stack)
	}); ok2 {
		mainHand, offHand = h.HeldItems()
		return mainHand, offHand, true
	}
	return item.Stack{}, item.Stack{}, false
}

func readEntityArmourItems(e world.Entity) (helm, chest, legs, boots, body item.Stack, hasBody, ok bool) {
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
		return item.Stack{}, item.Stack{}, item.Stack{}, item.Stack{}, item.Stack{}, false, false
	}
	if hasBody {
		body = bodyReader.BodyItem()
	}
	return helm, chest, legs, boots, body, hasBody, true
}

func entityHurtSound(data *javadata.Table, e world.Entity) (v777.SoundEventHolder, int32, bool) {
	if data == nil {
		data = javadata.Latest()
	}
	cid := world.CanonicalEntityID(e)
	source := entityHurtSoundSource(cid, e)
	if cid == "minecraft:shulker" {
		if sh, ok := e.(interface{ Peek() uint8 }); ok && sh.Peek() == 0 {
			if id, _, _, ok := data.ResolveSoundEvent("minecraft:entity.shulker.hurt_closed"); ok {
				return v777.SoundEventHolder{ID: id}, source, true
			}
		}
	}
	shortID := strings.TrimPrefix(cid, "minecraft:")
	if shortID != "" {
		if id, _, _, ok := data.ResolveSoundEvent("minecraft:entity." + shortID + ".hurt"); ok {
			return v777.SoundEventHolder{ID: id}, source, true
		}
	}
	if id, _, _, ok := data.ResolveSoundEvent("minecraft:entity.generic.hurt"); ok {
		return v777.SoundEventHolder{ID: id}, source, true
	}
	return v777.SoundEventHolder{}, 0, false
}

func entityDeathSound(data *javadata.Table, e world.Entity) (v777.SoundEventHolder, int32, bool) {
	if data == nil {
		data = javadata.Latest()
	}
	cid := world.CanonicalEntityID(e)
	source := entityHurtSoundSource(cid, e)
	shortID := strings.TrimPrefix(cid, "minecraft:")
	if shortID != "" {
		if id, _, _, ok := data.ResolveSoundEvent("minecraft:entity." + shortID + ".death"); ok {
			return v777.SoundEventHolder{ID: id}, source, true
		}
	}
	if id, _, _, ok := data.ResolveSoundEvent("minecraft:entity.generic.death"); ok {
		return v777.SoundEventHolder{ID: id}, source, true
	}
	return v777.SoundEventHolder{}, 0, false
}

func entityHurtSoundSource(cid string, e world.Entity) int32 {
	if cid == "minecraft:player" {
		return v777.SoundSourcePlayers
	}
	switch cid {
	case "minecraft:zombie", "minecraft:husk", "minecraft:drowned", "minecraft:zombie_villager",
		"minecraft:skeleton", "minecraft:stray", "minecraft:bogged", "minecraft:wither_skeleton",
		"minecraft:creeper", "minecraft:spider", "minecraft:cave_spider", "minecraft:witch",
		"minecraft:slime", "minecraft:magma_cube", "minecraft:blaze", "minecraft:ghast",
		"minecraft:enderman", "minecraft:phantom", "minecraft:pillager", "minecraft:vindicator",
		"minecraft:evoker", "minecraft:ravager", "minecraft:warden", "minecraft:breeze",
		"minecraft:guardian", "minecraft:elder_guardian", "minecraft:shulker", "minecraft:silverfish",
		"minecraft:endermite", "minecraft:piglin_brute", "minecraft:hoglin", "minecraft:zoglin",
		"minecraft:wither", "minecraft:ender_dragon", "minecraft:frostbite":
		return v777.SoundSourceHostile
	}
	if _, ok := e.(entity.Living); ok {
		return v777.SoundSourceNeutral
	}
	return v777.SoundSourceNeutral
}

func javatextOptional(name string) java.Optional[any] {
	if name == "" {
		return java.None[any]()
	}
	return java.Some(javatext.NBT(text.ParseLegacy(name)))
}
