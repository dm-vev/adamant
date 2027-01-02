package entity

import (
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// seat is one seat of a vehicle's Bedrock minecraft:rideable component.
type seat struct {
	// pos is the seat's position relative to the vehicle.
	pos mgl64.Vec3
	// lock is lock_rider_rotation in degrees, if hasLock is set.
	lock    float64
	hasLock bool
	// rotate is rotate_rider_by in degrees, if hasRotate is set.
	rotate    float64
	hasRotate bool
}

// playerSeatHeight is how much higher Bedrock seats a player than its seat
// position: player positions are eye positions.
const playerSeatHeight = 1.22001

// riderSeat returns the seat rider takes in s.
func (s seat) riderSeat(rider world.Entity) world.RiderSeat {
	out := world.RiderSeat{Position: s.pos, LockRotation: s.hasLock, LockRotationDegrees: 181, RotateRider: s.hasRotate, RotateRiderDegrees: s.rotate}
	if s.hasLock {
		out.LockRotationDegrees = s.lock
	}
	if rider.H().Type().EncodeEntity() == "minecraft:player" {
		out.Position[1] += playerSeatHeight
	}
	return out
}

// RiderSeater is implemented by vehicles that seat riders.
type RiderSeater interface {
	// RiderSeat returns the seat rider, a passenger of the vehicle, takes.
	RiderSeat(rider world.Entity) world.RiderSeat
}

// seatHolder is implemented by riders that keep the seat they ride in.
type seatHolder interface {
	SetRiderSeat(world.RiderSeat)
}

// seatRider makes rider ride vehicle in the seat the vehicle gives it.
func seatRider(rider Rider, vehicle world.Entity) {
	rider.SetRiding(vehicle.H())
	reseatRider(rider, vehicle)
}

// reseatRider gives rider, a passenger of vehicle, the seat vehicle now
// gives it. Vehicles whose seats depend on how many ride call it for every
// passenger when a passenger mounts or dismounts.
func reseatRider(rider any, vehicle world.Entity) {
	holder, ok := rider.(seatHolder)
	e, isEntity := rider.(world.Entity)
	if !ok || !isEntity {
		return
	}
	seater, isSeater := vehicle.(RiderSeater)
	if !isSeater {
		if b, hasBehaviour := vehicle.(interface{ Behaviour() Behaviour }); hasBehaviour {
			seater, isSeater = b.Behaviour().(RiderSeater)
		}
	}
	if isSeater {
		holder.SetRiderSeat(seater.RiderSeat(e))
	}
}

// passengerPositioner supplies the vehicle's source attachment minus the
// passenger's attachment. Locomotion uses it instead of independent physics.
type passengerPositioner interface {
	PassengerPosition(passenger world.Entity) mgl64.Vec3
}

func vehicleAttachmentPoint(passenger world.Entity) mgl64.Vec3 {
	if attached, ok := passenger.(interface{ VehicleAttachmentPoint() mgl64.Vec3 }); ok {
		return attached.VehicleAttachmentPoint()
	}
	return mgl64.Vec3{}
}

// firstSeatProvider identifies the steering seat even when it is empty
// and another passenger is still riding.
type firstSeatProvider interface {
	firstSeat() *world.EntityHandle
}

// firstPassenger returns the first passenger of a vehicle, if it carries one.
// Vehicles that keep no seats of their own are found riding by their
// passengers alone.
func firstPassenger(tx *world.Tx, vehicle world.Entity) (world.Entity, bool) {
	if v, ok := vehicle.(firstSeatProvider); ok {
		if h := v.firstSeat(); h != nil {
			return h.Entity(tx)
		}
		return nil, false
	}
	if l, ok := vehicle.(Linker); ok {
		for _, link := range l.Links() {
			if link.Ridden == vehicle.H() && link.Rider != nil {
				return link.Rider.Entity(tx)
			}
		}
		return nil, false
	}
	if passengers := passengersOf(tx, vehicle); len(passengers) > 0 {
		return passengers[0], true
	}
	return nil, false
}

// mobVehicleSelector lets a rider type choose where to sit on a stack of mobs.
type mobVehicleSelector interface {
	ridingTarget(tx *world.Tx, rider, vehicle world.Entity) world.Entity
}

// mobStartRiding ports Entity.startRiding for a mob mounting another
// entity: vehicles that keep seats of their own seat it there, and the rest
// learn of it from the passenger riding them. announce sends the link to
// the viewers of the vehicle, which those spawning together with their
// vehicle do not need, as they are shown riding it.
func mobStartRiding(tx *world.Tx, rider, vehicle world.Entity, announce bool) bool {
	if selector, ok := rider.H().Type().(mobVehicleSelector); ok {
		vehicle = selector.ridingTarget(tx, rider, vehicle)
	}
	r, ok := rider.(Rider)
	if !ok || r.Riding() != nil || rider.H() == vehicle.H() || rootVehicle(tx, vehicle) == rider.H() {
		return false
	}
	if v, ok := vehicle.(mobPassengerSeater); ok {
		return v.addMobPassenger(tx, rider, announce)
	}
	seatRider(r, vehicle)
	if announce {
		viewRidingLink(tx, vehicle, rider.H(), true)
	}
	return true
}

// mobPassengerSeater is implemented by vehicles that keep the seats of the
// mobs riding them themselves.
type mobPassengerSeater interface {
	addMobPassenger(tx *world.Tx, passenger world.Entity, announce bool) bool
}

// mobStopRiding ports Entity.stopRiding for a mob.
func mobStopRiding(tx *world.Tx, rider world.Entity) {
	r, ok := rider.(Rider)
	if !ok || r.Riding() == nil {
		return
	}
	if DismountRider(rider, tx) && r.Riding() == nil {
		return
	}
	vehicle, ok := r.Riding().Entity(tx)
	r.SetRiding(nil)
	if ok {
		viewRidingLink(tx, vehicle, rider.H(), false)
	}
}

// viewRidingLink shows the viewers of a vehicle a passenger mounting or
// dismounting it.
func viewRidingLink(tx *world.Tx, vehicle world.Entity, rider *world.EntityHandle, mounted bool) {
	viewers := tx.Viewers(vehicle.Position())
	for _, v := range viewers {
		if lv, ok := v.(interface {
			ViewEntityLinkType(*world.EntityHandle, *world.EntityHandle, LinkType, bool)
		}); ok {
			lv.ViewEntityLinkType(vehicle.H(), rider, LinkRider, mounted)
		} else if lv, ok := v.(interface {
			ViewEntityLink(*world.EntityHandle, *world.EntityHandle, bool)
		}); ok {
			lv.ViewEntityLink(vehicle.H(), rider, mounted)
		}
	}
	tx.ReleaseViewers(viewers)
}
