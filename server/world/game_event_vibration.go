package world

import (
	"math"
	"slices"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

// VibrationInfo is one selected event travelling to a listener.
type VibrationInfo struct {
	Event             GameEvent
	Distance          float32
	Position          mgl64.Vec3
	SourceID          uuid.UUID
	ProjectileOwnerID uuid.UUID
	source            *EntityHandle
}

// VibrationUser defines listener-specific filtering and reception behaviour.
type VibrationUser interface {
	VibrationRadius() int
	CanReceiveVibration(tx *Tx, listenerPos, eventPos cube.Pos, event GameEvent, context GameEventContext) bool
	ReceiveVibration(tx *Tx, listenerPos, eventPos cube.Pos, info VibrationInfo, distance float32)
	VibrationParticle(destination mgl64.Vec3, travelTicks int) Particle
}

// VibrationListener is implemented by persistent block actors that receive game events.
type VibrationListener interface {
	VibrationUser() VibrationUser
	VibrationData() *VibrationData
	// InitialiseVibrationListener returns the same block state with owned data.
	InitialiseVibrationListener() Block
}

// EntityVibrationListener is implemented by entities that receive game
// events as vibrations through an EntityPositionSource, as the allay and the
// warden do. They tick their vibrations with TickEntityVibrationSystem.
type EntityVibrationListener interface {
	Entity
	// VibrationUser returns the user of the listener, nil while it does not
	// listen.
	VibrationUser() VibrationUser
	VibrationData() *VibrationData
	// VibrationListenerPosition returns where the entity hears from: its
	// position raised by the offset of its position source.
	VibrationListenerPosition() mgl64.Vec3
}

// entityVibrationReach is the furthest an entity listener hears from, the
// radius of the warden and the allay, with room for the height of its ears.
const entityVibrationReach = 16 + 4

// VibrationSelector retains the best event received during a single game tick.
type VibrationSelector struct {
	Candidate    VibrationInfo
	HasCandidate bool
	Tick         int64
}

// AddCandidate applies Java's same-tick distance, then frequency selection precedence.
func (s *VibrationSelector) AddCandidate(info VibrationInfo, tick int64) bool {
	if s.HasCandidate {
		if s.Tick != tick {
			return false
		}
		previous := s.Candidate
		if info.Distance > previous.Distance || (info.Distance == previous.Distance && GameEventFrequency(info.Event) <= GameEventFrequency(previous.Event)) {
			return false
		}
	}
	s.Candidate, s.HasCandidate, s.Tick = info, true, tick
	return true
}

// Chosen returns a candidate only after the tick during which it was heard.
func (s *VibrationSelector) Chosen(tick int64) (VibrationInfo, bool) {
	if !s.HasCandidate || s.Tick >= tick {
		return VibrationInfo{}, false
	}
	return s.Candidate, true
}

func (s *VibrationSelector) StartOver() { *s = VibrationSelector{Tick: -1} }

// VibrationData stores Java VibrationSystem.Data state and is persisted under listener.
type VibrationData struct {
	Current        VibrationInfo
	HasCurrent     bool
	Selector       VibrationSelector
	TravelTime     int
	ReloadParticle bool
}

// ForceScheduleVibration is the source sensor step-on path. Its caller checks
// receiver eligibility; this bypasses normal event filtering and wool occlusion.
// A forced event may queue while another vibration is still travelling.
func (tx *Tx) ForceScheduleVibration(listenerPos cube.Pos, event GameEvent, context GameEventContext, origin mgl64.Vec3) {
	w := tx.World()
	actor, loaded := tx.blockLoaded(listenerPos)
	if !loaded {
		return
	}
	listener, ok := actor.(VibrationListener)
	if !ok {
		return
	}
	data := listener.VibrationData()
	if data == nil {
		actor = listener.InitialiseVibrationListener()
		listener = actor.(VibrationListener)
		data = listener.VibrationData()
		tx.SetBlockEntity(listenerPos, actor)
	}
	distance := vibrationDistance(origin, listenerPos.Vec3Centre())
	if data.Selector.AddCandidate(makeVibrationInfo(tx, event, origin, distance, context), w.CurrentTick()) {
		tx.SetBlockEntity(listenerPos, actor)
	}
}

func makeVibrationInfo(tx *Tx, event GameEvent, position mgl64.Vec3, distance float32, context GameEventContext) VibrationInfo {
	info := VibrationInfo{Event: event, Distance: distance, Position: position}
	if context.Source != nil {
		info.source = context.Source.H()
		info.SourceID = info.source.UUID()
		if context.ProjectileOwner == nil {
			if owned, ok := context.Source.(interface{ ProjectileOwner() *EntityHandle }); ok {
				if owner := owned.ProjectileOwner(); owner != nil {
					context.ProjectileOwner, _ = owner.Entity(tx)
				}
			}
		}
	}
	if context.ProjectileOwner != nil {
		info.ProjectileOwnerID = context.ProjectileOwner.H().UUID()
	}
	return info
}

// SourceEntity resolves the source inside the current transaction only.
func (info VibrationInfo) SourceEntity(tx *Tx) (Entity, bool) {
	if info.source != nil {
		if source, ok := info.source.Entity(tx); ok {
			return source, true
		}
	}
	if info.SourceID == uuid.Nil {
		return nil, false
	}
	return tx.EntityByUUID(info.SourceID)
}

// ProjectileOwner prefers the projectile's current owner, then its captured UUID.
func (info VibrationInfo) ProjectileOwner(tx *Tx) (Entity, bool) {
	if source, ok := info.SourceEntity(tx); ok {
		if owned, ok := source.(interface{ ProjectileOwner() *EntityHandle }); ok {
			if owner := owned.ProjectileOwner(); owner != nil {
				if entity, ok := owner.Entity(tx); ok {
					return entity, true
				}
			}
		}
	}
	if info.ProjectileOwnerID == uuid.Nil {
		return nil, false
	}
	return tx.EntityByUUID(info.ProjectileOwnerID)
}

// TickVibrationSystem advances selection, particle reload, travel, and reception
// in source order. A blocked arrival stays pending without repeatedly dirtying NBT.
func (w *World) TickVibrationSystem(tx *Tx, pos cube.Pos, user VibrationUser, data *VibrationData) {
	w.tickVibration(tx, pos, pos.Vec3Centre(), user, data, true)
}

// TickEntityVibrationSystem ticks the vibrations of an entity listener as
// VibrationSystem.Ticker does: vibrations travel to where it hears from.
func (w *World) TickEntityVibrationSystem(tx *Tx, l EntityVibrationListener) {
	user, data := l.VibrationUser(), l.VibrationData()
	if user == nil || data == nil {
		return
	}
	point := l.VibrationListenerPosition()
	w.tickVibration(tx, vibrationCellPosition(point), point, user, data, false)
}

// tickVibration ticks the vibrations of a listener at pos that they travel
// to destination, saving the block actor at pos as they change if persist.
func (w *World) tickVibration(tx *Tx, pos cube.Pos, destination mgl64.Vec3, user VibrationUser, data *VibrationData, persist bool) {
	if !data.HasCurrent {
		if candidate, ok := data.Selector.Chosen(w.CurrentTick()); ok {
			data.Current, data.HasCurrent = candidate, true
			data.TravelTime = int(math.Floor(float64(candidate.Distance)))
			w.sendVibrationParticle(tx, user, candidate.Position, destination, data.TravelTime)
			if persist {
				persistVibrationData(tx, pos)
			}
			data.Selector.StartOver()
		}
	}
	if !data.HasCurrent {
		return
	}
	changed := data.TravelTime > 0
	if data.ReloadParticle {
		initialTravel := int(math.Floor(float64(data.Current.Distance)))
		origin := destination
		if initialTravel > 0 {
			alpha := 1 - float64(data.TravelTime)/float64(initialTravel)
			origin = data.Current.Position
			origin = origin.Add(destination.Sub(origin).Mul(alpha))
		}
		if w.sendVibrationParticle(tx, user, origin, destination, data.TravelTime) {
			data.ReloadParticle = false
		}
	}
	data.TravelTime = max(0, data.TravelTime-1)
	if data.TravelTime == 0 {
		changed = true
		if adjacent, ok := user.(interface{ RequiresAdjacentChunksToBeTicking() bool }); ok && adjacent.RequiresAdjacentChunksToBeTicking() {
			center := chunkPosFromBlockPos(pos)
			for x := center[0] - 1; x <= center[0]+1 && changed; x++ {
				for z := center[1] - 1; z <= center[1]+1; z++ {
					chunkPos := ChunkPos{x, z}
					col := w.chunks[chunkPos]
					_, active := w.activeColumnIndex[chunkPos]
					if col == nil || !col.Ready() || (!w.conf.Synchronous && !active) {
						changed = false
						break
					}
				}
			}
		}
		if changed {
			info := data.Current
			eventPos := vibrationCellPosition(info.Position)
			user.ReceiveVibration(tx, pos, eventPos, info, info.Distance)
			data.Current, data.HasCurrent = VibrationInfo{}, false
		}
	}
	if changed && persist {
		persistVibrationData(tx, pos)
	}
}

func (w *World) sendVibrationParticle(tx *Tx, user VibrationUser, origin, destination mgl64.Vec3, travel int) bool {
	viewers := borrowViewers(0)
	if tx.region != nil {
		// The viewers of other regions are not the region's to ask: those
		// near enough view the columns around origin.
		lo, hi := chunkPosFromVec3(origin.Sub(mgl64.Vec3{33, 0, 33})), chunkPosFromVec3(origin.Add(mgl64.Vec3{33, 0, 33}))
		for x := lo[0]; x <= hi[0]; x++ {
			for z := lo[1]; z <= hi[1]; z++ {
				if c, ok := tx.loadedColumn(ChunkPos{x, z}); ok {
					for viewer := range c.viewers {
						if !slices.Contains(viewers, viewer) {
							viewers = append(viewers, viewer)
						}
					}
				}
			}
		}
	} else {
		w.viewerMu.Lock()
		for _, viewer := range w.viewers {
			viewers = append(viewers, viewer)
		}
		w.viewerMu.Unlock()
	}
	defer w.releaseViewers(viewers)
	var particle Particle
	for _, viewer := range viewers {
		controlled, ok := viewer.(interface{ ViewerEntity() *EntityHandle })
		if !ok {
			continue
		}
		handle := controlled.ViewerEntity()
		if handle == nil {
			continue
		}
		entity, ok := handle.Entity(tx)
		if !ok || !(cube.PosFromVec3(entity.Position()).Vec3Centre().Sub(origin).LenSqr() < 32*32) {
			continue
		}
		if particle == nil {
			particle = user.VibrationParticle(destination, travel)
			particle.Spawn(w, origin)
		}
		viewer.ViewParticle(origin, particle)
	}
	return particle != nil
}

func persistVibrationData(tx *Tx, pos cube.Pos) {
	if col, ok := tx.loadedColumn(chunkPosFromBlockPos(pos)); ok {
		if actor, ok := col.BlockEntities[pos]; ok {
			tx.SetBlockEntity(pos, actor)
		}
	}
}

func blockDistance(a, b cube.Pos) float64 {
	dx, dy, dz := int64(a.X()-b.X()), int64(a.Y()-b.Y()), int64(a.Z()-b.Z())
	return math.Sqrt(float64(dx*dx + dy*dy + dz*dz))
}

// vibrationDistance matches Bedrock's VibrationSelector::addCandidate: first
// floor the event/listener positions to cells, then truncate their Euclidean
// distance to an integer. This same stored distance controls selection, travel
// time and sensor strength; reception must not recompute an unrounded distance.
func vibrationDistance(origin, listener mgl64.Vec3) float32 {
	return float32(int64(blockDistance(vibrationCellPosition(origin), vibrationCellPosition(listener))))
}

func vibrationCellPosition(position mgl64.Vec3) cube.Pos {
	return cube.PosFromVec3(mgl64.Vec3{float64(float32(position[0])), float64(float32(position[1])), float64(float32(position[2]))})
}

// vibrationInRange uses GameEventDispatcher::post's separate range gate. Native
// positions and arithmetic are binary32, and the squared distance is truncated
// before comparison against the listener's radius and the dispatch limit 256.
func vibrationInRange(origin, listener mgl64.Vec3, radius int) bool {
	dx := float32(origin[0]) - float32(listener[0])
	dy := float32(origin[1]) - float32(listener[1])
	dz := float32(origin[2]) - float32(listener[2])
	squared := float32(dx*dx + dy*dy)
	squared += dz * dz
	if radius < 0 || !(squared < 257) {
		return false
	}
	return int(squared) <= radius*radius
}
