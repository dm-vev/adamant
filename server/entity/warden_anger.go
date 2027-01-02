package entity

import (
	"bytes"
	"slices"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/particle"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

// activeAnger ports Warden.getActiveAnger: the anger at the target of the
// warden, or the highest anger without one.
func (s *wardenState) activeAnger(m *Mob) int {
	return s.anger.activeAnger(s.br.entity(m, memAttackTarget))
}

// syncClientAnger ports Warden.syncClientAngerLevel: viewers hear the heart
// of the warden beat faster the angrier it is.
func (s *wardenState) syncClientAnger(m *Mob) {
	if a := s.activeAnger(m); a != s.clientAnger {
		s.clientAnger = a
		m.updateState()
	}
}

// wardenAngry ports AngerLevel.isAngry: anger of 80 or more.
func wardenAngry(anger int) bool { return anger >= 80 }

// entityAngryAt ports Warden.getEntityAngryAt: the suspect the warden is
// angriest at, while it is angry.
func (s *wardenState) entityAngryAt(m *Mob) world.Entity {
	if !wardenAngry(s.activeAnger(m)) {
		return nil
	}
	return s.anger.activeEntity(m.tx, func(e world.Entity) bool { return wardenCanTarget(m, e) })
}

// increaseAngerAt ports Warden.increaseAngerAt: a warden grows angry at an
// entity it may target, switching from a target that is no player to an
// angering player.
func (s *wardenState) increaseAngerAt(m *Mob, e world.Entity, amount int, playSound bool) {
	if m.AI.NoAI || !wardenCanTarget(m, e) {
		return
	}
	wardenSetDigCooldown(s.br)
	target := s.br.entity(m, memAttackTarget)
	maybeSwitch := target == nil || !isPlayerEntity(target)
	anger := s.anger.increaseAnger(e, amount)
	if isPlayerEntity(e) && maybeSwitch && wardenAngry(anger) {
		s.br.erase(memAttackTarget)
	}
	if playSound && s.pose != wardenRoaring {
		// Warden.playListeningSound.
		name := "listening"
		if s.activeAnger(m) >= 40 {
			name = "listening_angry"
		}
		m.tx.PlaySound(m.data.Pos, sound.Event{Name: name, Entity: "minecraft:warden"})
	}
}

// wardenCanTarget ports Warden.canTargetEntity: a living entity alive in the
// world that is no warden or armour stand and no player in creative or
// spectator mode.
func wardenCanTarget(m *Mob, e world.Entity) bool {
	if e == nil {
		return false
	}
	if _, living := e.(Living); !living || !entityAlive(e) || spectator(e) {
		return false
	}
	if g, ok := e.(interface{ GameMode() world.GameMode }); ok && g.GameMode().CreativeInventory() {
		return false
	}
	switch e.H().Type().EncodeEntity() {
	case "minecraft:warden", "minecraft:armor_stand":
		return false
	}
	_, ok := m.tx.EntityByUUID(e.H().UUID())
	return ok
}

// canAttackEntity ports Warden.canAttack.
func (s *wardenState) canAttackEntity(m *Mob, t world.Entity) bool { return wardenCanTarget(m, t) }

// wardenSetDisturbanceLocation ports WardenAi.setDisturbanceLocation: a calm
// warden without a target goes to look at where something disturbed it.
func wardenSetDisturbanceLocation(m *Mob, s *wardenState, pos cube.Pos) {
	if s.entityAngryAt(m) != nil || s.br.has(memAttackTarget) {
		return
	}
	wardenSetDigCooldown(s.br)
	s.br.setWithExpiry(memSniffCooldown, true, 100)
	s.br.setWithExpiry(memLookTarget, newBlockPosTracker(pos), 100)
	s.br.setWithExpiry(memDisturbanceLocation, pos, 100)
	s.br.erase(memWalkTarget)
}

// wardenEntitySensor ports WardenEntitySensor: the nearest player the warden
// may target, or else the nearest other entity it may.
type wardenEntitySensor struct{ nearestLivingEntitySensor }

func (s wardenEntitySensor) requires() []memoryType {
	return append(s.nearestLivingEntitySensor.requires(), memNearestAttackable)
}

func (s wardenEntitySensor) doTick(m *Mob, b *brain) {
	s.nearestLivingEntitySensor.doTick(m, b)
	// The sensor already sorted the handles by distance. Resolve candidates
	// in player-first order without building a second slice of entities.
	v, _ := b.get(memNearestLivingEntities)
	near, _ := v.([]*world.EntityHandle)
	for _, players := range [...]bool{true, false} {
		for _, h := range near {
			if (h.Type().EncodeEntity() == "minecraft:player") != players {
				continue
			}
			if e, ok := h.Entity(m.tx); ok && wardenCanTarget(m, e) {
				b.setEntity(memNearestAttackable, e)
				return
			}
		}
	}
	b.erase(memNearestAttackable)
}

// newSetRoarTarget ports SetRoarTarget: a warden roars at what it is angry at.
func newSetRoarTarget(finder func(m *Mob) world.Entity) *oneShot {
	return newOneShot([]memoryCondition{{memRoarTarget, memAbsent}, {memAttackTarget, memAbsent}, {memCantReachWalkTargetSince, memRegistered}}, func(m *Mob, b *brain, _ int64) bool {
		target := finder(m)
		if !wardenCanTarget(m, target) {
			return false
		}
		b.setEntity(memRoarTarget, target)
		b.erase(memCantReachWalkTargetSince)
		return true
	})
}

// newTryToSniff ports TryToSniff: a warden with something it may target near
// sniffs for it now and then.
func newTryToSniff(s *wardenState) *oneShot {
	return newOneShot([]memoryCondition{{memIsSniffing, memRegistered}, {memWalkTarget, memRegistered}, {memSniffCooldown, memAbsent},
		{memNearestAttackable, memPresent}, {memDisturbanceLocation, memAbsent}}, func(m *Mob, b *brain, _ int64) bool {
		b.set(memIsSniffing, true)
		b.setWithExpiry(memSniffCooldown, true, int64(uniformInt{100, 200}.sample(m)))
		b.erase(memWalkTarget)
		s.setPose(m, wardenSniffing)
		return true
	})
}

// newWardenSniffing ports Sniffing: a warden sniffs for four seconds, then
// grows angry at what it may target close by and goes to where it is.
func newWardenSniffing(s *wardenState) *behavior {
	return &behavior{
		entry: []memoryCondition{{memIsSniffing, memPresent}, {memAttackTarget, memAbsent}, {memWalkTarget, memAbsent}, {memLookTarget, memRegistered},
			{memNearestAttackable, memRegistered}, {memDisturbanceLocation, memRegistered}, {memSniffCooldown, memRegistered}},
		minDuration: wardenSniffingTicks, maxDuration: wardenSniffingTicks,
		canStillUse: func(*Mob, int64) bool { return true },
		start: func(m *Mob, _ int64) {
			m.tx.PlaySound(m.data.Pos, sound.Custom{Name: "entity.warden.sniff", Volume: 5, Pitch: 1})
		},
		stop: func(m *Mob, _ int64) {
			if s.pose == wardenSniffing {
				s.setPose(m, wardenStanding)
			}
			b := m.brain()
			b.erase(memIsSniffing)
			e := b.entity(m, memNearestAttackable)
			if !wardenCanTarget(m, e) {
				return
			}
			if wardenCloserThan(m, e, 6, 20) {
				s.increaseAngerAt(m, e, 35, true)
			}
			if !b.has(memDisturbanceLocation) {
				wardenSetDisturbanceLocation(m, s, cube.PosFromVec3(e.Position()))
			}
		},
	}
}

// VibrationUser returns the hearing of the warden.
func (w *warden) VibrationUser() world.VibrationUser { return wardenVibrationUser{w} }

// VibrationData returns the vibration listener data of the warden.
func (w *warden) VibrationData() *world.VibrationData { return w.state().vibrations }

// VibrationListenerPosition returns the eyes of the warden, where its
// EntityPositionSource is.
func (w *warden) VibrationListenerPosition() mgl64.Vec3 {
	return w.Position().Add(mgl64.Vec3{0, w.state().ai.EyeHeight})
}

// wardenVibrationUser ports Warden.VibrationUser: a warden hears vibrations
// within sixteen blocks and grows angry at what made them.
type wardenVibrationUser struct{ w *warden }

func (wardenVibrationUser) VibrationRadius() int { return 16 }
func (wardenVibrationUser) ListensToGameEvent(e world.GameEvent) bool {
	return world.GameEventWardenCanListen(e)
}
func (u wardenVibrationUser) CanReceiveVibration(tx *world.Tx, _ cube.Pos, _ cube.Pos, _ world.GameEvent, ctx world.GameEventContext) bool {
	s := u.w.state()
	if s.ai.NoAI || s.dead || u.w.Dead() || s.br.has(memVibrationCooldown) || s.diggingOrEmerging() || !s.ai.started {
		return false
	}
	if _, living := ctx.Source.(Living); living {
		return wardenCanTarget(s.ai.Mob(u.w.Ent, u.w), ctx.Source)
	}
	return true
}
func (u wardenVibrationUser) ReceiveVibration(tx *world.Tx, _, eventPos cube.Pos, info world.VibrationInfo, _ float32) {
	w := u.w
	s := w.state()
	if w.Dead() {
		return
	}
	m := s.ai.Mob(w.Ent, w)
	s.br.setWithExpiry(memVibrationCooldown, true, 40)
	w.viewAction(VibrationDetectedAction{})
	var source, owner world.Entity
	if info.SourceID != uuid.Nil {
		source, _ = tx.EntityByUUID(info.SourceID)
	}
	if info.ProjectileOwnerID != uuid.Nil {
		owner, _ = tx.EntityByUUID(info.ProjectileOwnerID)
	}
	suspicious := eventPos
	if owner != nil {
		if owner.Position().Sub(m.data.Pos).LenSqr() < 30*30 {
			if s.br.has(memRecentProjectile) {
				if wardenCanTarget(m, owner) {
					suspicious = cube.PosFromVec3(owner.Position())
				}
				s.increaseAngerAt(m, owner, 35, true)
			} else {
				s.increaseAngerAt(m, owner, 10, true)
			}
		}
		s.br.setWithExpiry(memRecentProjectile, true, 100)
	} else {
		s.increaseAngerAt(m, source, 35, true)
	}
	if !wardenAngry(s.activeAnger(m)) {
		active := s.anger.activeEntity(tx, func(e world.Entity) bool { return wardenCanTarget(m, e) })
		if owner != nil || active == nil || source != nil && active.H() == source.H() {
			wardenSetDisturbanceLocation(m, s, suspicious)
		}
	}
}
func (u wardenVibrationUser) VibrationParticle(destination mgl64.Vec3, travelTicks int) world.Particle {
	return particle.VibrationSignal{Destination: destination, TravelTicks: travelTicks}
}

var _ world.EntityVibrationListener = (*warden)(nil)

// angerManagement ports AngerManagement: how angry a warden is at each
// suspect, angriest first with players before others, cooling down a point
// a second.
type angerManagement struct {
	conversionDelay int
	highestAnger    int
	suspects        []*angerSuspect
	// byUUID holds the anger at suspects not in the world, as read from NBT
	// or kept when they left.
	byUUID map[uuid.UUID]int
}

type angerSuspect struct {
	h     *world.EntityHandle
	anger int
}

func newAngerManagement(saved []wardenSavedAnger) *angerManagement {
	a := &angerManagement{conversionDelay: -1, byUUID: make(map[uuid.UUID]int, len(saved))}
	for _, s := range saved {
		a.byUUID[s.id] = s.anger
	}
	return a
}

// saved returns the anger to save, AngerManagement.createUuidAngerPairs.
func (a *angerManagement) saved() []wardenSavedAnger {
	var out []wardenSavedAnger
	for _, s := range a.suspects {
		out = append(out, wardenSavedAnger{s.h.UUID(), s.anger})
	}
	var buf [maxWardenSuspects]uuid.UUID
	for _, id := range a.sortedUUIDs(buf[:]) {
		out = append(out, wardenSavedAnger{id, a.byUUID[id]})
	}
	return out
}

// sortedUUIDs keeps saves and equal-anger conversions independent of map
// iteration order. Unloading live suspects may exceed the NBT limit.
func (a *angerManagement) sortedUUIDs(buf []uuid.UUID) []uuid.UUID {
	ids := slices.Grow(buf[:0], len(a.byUUID))
	for id := range a.byUUID {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(x, y uuid.UUID) int { return bytes.Compare(x[:], y[:]) })
	return ids
}

func (a *angerManagement) find(e world.Entity) *angerSuspect {
	if e == nil {
		return nil
	}
	for _, s := range a.suspects {
		if s.h == e.H() {
			return s
		}
	}
	return nil
}

func (a *angerManagement) angerOf(e world.Entity) int {
	if s := a.find(e); s != nil {
		return s.anger
	}
	return 0
}

// tick ports AngerManagement.tick.
func (a *angerManagement) tick(tx *world.Tx, r *vanilla.Random, valid func(world.Entity) bool) {
	if a.conversionDelay < 0 {
		// Mth.randomBetweenInclusive(RandomSource.create(), 0, 2) at the
		// construction, drawn from the random of the warden in its first tick.
		a.conversionDelay = randInt(r, 3)
	}
	if a.conversionDelay--; a.conversionDelay <= 0 {
		var buf [maxWardenSuspects]uuid.UUID
		for _, id := range a.sortedUUIDs(buf[:]) {
			if e, ok := tx.EntityByUUID(id); ok {
				a.suspects = append(a.suspects, &angerSuspect{e.H(), a.byUUID[id]})
				delete(a.byUUID, id)
			}
		}
		a.conversionDelay = 2
	}
	for id, anger := range a.byUUID {
		if anger <= 1 {
			delete(a.byUUID, id)
		} else {
			a.byUUID[id] = anger - 1
		}
	}
	kept := a.suspects[:0]
	for _, s := range a.suspects {
		e, loaded := s.h.Entity(tx)
		if s.anger > 1 && loaded && valid(e) {
			s.anger--
			kept = append(kept, s)
			continue
		}
		if s.anger > 1 && !loaded && !s.h.Closed() {
			// The suspect left the world or was unloaded.
			a.byUUID[s.h.UUID()] = s.anger - 1
		}
	}
	clear(a.suspects[len(kept):])
	a.suspects = kept
	a.sort(tx)
}

func compareAngerSuspect(x, y *angerSuspect) int {
	if ax, ay := wardenAngry(x.anger), wardenAngry(y.anger); ax != ay {
		if ax {
			return -1
		}
		return 1
	}
	if px, py := x.h.Type().EncodeEntity() == "minecraft:player", y.h.Type().EncodeEntity() == "minecraft:player"; px != py {
		if px {
			return -1
		}
		return 1
	}
	return y.anger - x.anger
}

// sort ports AngerManagement.sortAndUpdateHighestAnger.
func (a *angerManagement) sort(tx *world.Tx) {
	a.highestAnger = 0
	slices.SortStableFunc(a.suspects, compareAngerSuspect)
	for _, s := range a.suspects {
		a.highestAnger = max(a.highestAnger, s.anger)
	}
}

const maxWardenSuspects = 64

// increaseAnger ports AngerManagement.increaseAnger.
func (a *angerManagement) increaseAnger(e world.Entity, increment int) int {
	if increment < 0 {
		increment = 0
	} else if increment > 150 {
		increment = 150
	}
	s := a.find(e)
	if s == nil {
		anger := min(150, increment+max(0, min(150, a.byUUID[e.H().UUID()])))
		cand := &angerSuspect{h: e.H(), anger: anger}
		if len(a.suspects) >= maxWardenSuspects {
			a.sort(nil)
			if len(a.suspects) >= maxWardenSuspects {
				last := a.suspects[len(a.suspects)-1]
				if compareAngerSuspect(cand, last) >= 0 {
					return 0
				}
				a.suspects = a.suspects[:len(a.suspects)-1]
			}
		}
		s = cand
		delete(a.byUUID, e.H().UUID())
		a.suspects = append(a.suspects, s)
	} else {
		s.anger = max(0, min(150, s.anger+increment))
	}
	a.sort(nil)
	return s.anger
}

// clearAnger ports AngerManagement.clearAnger.
func (a *angerManagement) clearAnger(e world.Entity) {
	a.suspects = slices.DeleteFunc(a.suspects, func(s *angerSuspect) bool { return s.h == e.H() })
	a.sort(nil)
}

// activeAnger ports AngerManagement.getActiveAnger.
func (a *angerManagement) activeAnger(target world.Entity) int {
	if target == nil {
		return a.highestAnger
	}
	return a.angerOf(target)
}

// activeEntity ports AngerManagement.getActiveEntity: the top suspect the
// filter lets through.
func (a *angerManagement) activeEntity(tx *world.Tx, filter func(world.Entity) bool) world.Entity {
	for _, s := range a.suspects {
		if e, ok := s.h.Entity(tx); ok && filter(e) {
			return e
		}
	}
	return nil
}
