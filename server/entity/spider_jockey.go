package entity

import (
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func (s *spiderState) DismountAll(e *Ent, tx *world.Tx) {
	if s.passenger == nil {
		return
	}
	if passenger, ok := s.passenger.Entity(tx); ok {
		s.dismount(e, tx, passenger)
		return
	}
	s.passenger = nil
}

func (m spider) Mount(tx *world.Tx, passenger world.Entity) bool {
	if passenger == nil || m.s().passenger != nil {
		return false
	}
	rider, ok := passenger.(Rider)
	if !ok || rider.Riding() != nil {
		return false
	}
	m.s().passenger = passenger.H()
	seatRider(rider, m.self)
	viewRidingLink(tx, m.self, passenger.H(), true)
	m.updateJockey(tx)
	return true
}

// addMobPassenger seats a mob that starts riding the spider.
func (m spider) addMobPassenger(tx *world.Tx, passenger world.Entity, _ bool) bool {
	return m.Mount(tx, passenger)
}

func (m spider) Dismount(tx *world.Tx, passenger world.Entity) {
	m.s().dismount(m.Ent, tx, passenger)
}

func (s *spiderState) dismount(e *Ent, tx *world.Tx, passenger world.Entity) {
	if passenger == nil || s.passenger != passenger.H() {
		return
	}
	if rider, ok := passenger.(Rider); ok {
		rider.SetRiding(nil)
	}
	s.passenger = nil
	viewRidingLink(tx, e, passenger.H(), false)
}

func (m spider) DismountAll(_ *Ent, tx *world.Tx) {
	m.s().DismountAll(m.Ent, tx)
}

// RiderSeat returns the seat of Bedrock's spider, whose jockey groups seat
// bogged lower and wither skeletons centred.
func (*speciesMob) RiderSeat(rider world.Entity) world.RiderSeat {
	pos := mgl64.Vec3{0, 0.54, -0.1}
	switch rider.H().Type().EncodeEntity() {
	case "minecraft:bogged":
		pos[1] = 0.325
	case "minecraft:wither_skeleton":
		pos[2] = 0
	}
	return seat{pos: pos}.riderSeat(rider)
}
func (m spider) Links() []Link {
	if h := m.s().passenger; h != nil {
		return []Link{{Ridden: m.H(), Rider: h, Type: LinkRider}}
	}
	return nil
}

func (m spider) updateJockey(tx *world.Tx) {
	h := m.s().passenger
	if h == nil {
		return
	}
	passenger, ok := h.Entity(tx)
	if !ok {
		m.s().passenger = nil
		return
	}
	rider, ok := passenger.(Rider)
	if !ok || rider.Riding() != m.H() {
		m.s().passenger = nil
		return
	}
	if teleporter, ok := passenger.(interface{ Teleport(mgl64.Vec3) }); ok {
		teleporter.Teleport(m.Position().Add(mgl64.Vec3{0, .85, 0}))
	}
}
