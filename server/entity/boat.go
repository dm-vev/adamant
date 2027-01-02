package entity

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// boatNetworkOffset is the height of the origin of a Bedrock boat above
// its feet, which the world format and the physics ported from BDS use.
const boatNetworkOffset = 0.375

// NewBoat creates a new boat entity with the variant passed.
func NewBoat(opts world.EntitySpawnOpts, variant int) *world.EntityHandle {
	conf := boatConf
	conf.Variant = variant
	return opts.New(entityBoatType, conf)
}

// BoatBehaviourConfig configures boat behaviour.
type boatBehaviourConfig struct {
	Variant       int
	MaxPassengers int
}

// Apply applies the configuration to the entity data.
func (conf boatBehaviourConfig) Apply(data *world.EntityData) {
	data.Data = conf.New()
}

// New creates a new boat behaviour.
func (conf boatBehaviourConfig) New() *boatBehaviour {
	if conf.MaxPassengers <= 0 {
		conf.MaxPassengers = 2
	}
	if conf.MaxPassengers > 2 {
		conf.MaxPassengers = 2
	}
	return &boatBehaviour{
		mc:               &MovementComputer{},
		variant:          int32(conf.Variant),
		maxPassengers:    conf.MaxPassengers,
		sinking:          true,
		rollingDirection: 1,
	}
}

// BoatBehaviour implements the behaviour for boats.
type boatBehaviour struct {
	mc *MovementComputer

	variant       int32
	maxPassengers int

	sinking bool
	inWater bool

	inputStrafe   float64
	inputForward  float64
	deltaRotation float32
	rowTimeLeft   float32
	rowTimeRight  float32
	paddleLeft    bool
	paddleRight   bool

	clientControlled bool
	clientPrevPos    mgl64.Vec3
	clientPrevVel    mgl64.Vec3
	clientPrevRot    cube.Rotation
	hasClientPrev    bool

	passengers [2]*world.EntityHandle

	rollingAmplitude int
	rollingDirection int
	damage           float64
}

// Base returns the base boat behaviour.
func (b *boatBehaviour) Base() *boatBehaviour {
	return b
}

// CanRideTarget reports if the boat can be ridden.
func (b *boatBehaviour) CanRideTarget() bool {
	return true
}

// RiderSeat returns the seat rider takes, as Bedrock's boat and chest boat
// seat riders: one rider sits centred, two sit front and back, and a chest
// boat seats its one rider in front of the chest. A bamboo raft seats riders
// higher.
func (b *boatBehaviour) RiderSeat(rider world.Entity) world.RiderSeat {
	y := -0.2
	if b.variant == boatVariantBamboo {
		y = 0.1
	}
	s := seat{pos: mgl64.Vec3{0, y, 0}, lock: 90, hasLock: true, rotate: -90, hasRotate: true}
	shared := b.maxPassengers == 1 || b.passengerCount() > 1
	if shared {
		s.pos[0] = 0.2
		if b.maxPassengers > 1 && b.seatIndex(rider.H()) == 1 {
			s.pos[0] = -0.6
		}
		if !boatTurnsRider(rider, b.maxPassengers > 1) {
			s.rotate = 0
		}
	}
	return s.riderSeat(rider)
}

// boatVariantBamboo is the boat variant of the bamboo raft.
const boatVariantBamboo = 7

// boatTurnedFamilies are the entities Bedrock's boats turn sideways in a
// shared seat: their type families appear in the seats' rotate_rider_by.
var boatTurnedFamilies = map[string]bool{
	"minecraft:player": true, "minecraft:blaze": true, "minecraft:creeper": true, "minecraft:enderman": true,
	"minecraft:pillager": true, "minecraft:vindicator": true, "minecraft:evocation_illager": true,
	"minecraft:magma_cube": true, "minecraft:piglin": true, "minecraft:piglin_brute": true,
	"minecraft:skeleton": true, "minecraft:stray": true, "minecraft:wither_skeleton": true, "minecraft:bogged": true,
	"minecraft:parched": true, "minecraft:slime": true, "minecraft:villager": true, "minecraft:villager_v2": true,
	"minecraft:wandering_trader": true, "minecraft:witch": true, "minecraft:zombie": true, "minecraft:husk": true,
	"minecraft:drowned": true, "minecraft:zombie_villager": true, "minecraft:zombie_villager_v2": true,
	"minecraft:zombie_pigman": true,
}

// boatTurnsRider reports whether a boat turns rider sideways in a shared
// seat. Only the boat, not the chest boat, turns happy ghasts.
func boatTurnsRider(rider world.Entity, boat bool) bool {
	id := rider.H().Type().EncodeEntity()
	return boatTurnedFamilies[id] || boat && id == "minecraft:happy_ghast"
}

// reseatPassengers gives every passenger the seat it now takes, after a
// passenger mounted or dismounted.
func (b *boatBehaviour) reseatPassengers(e *Ent, tx *world.Tx) {
	for _, h := range b.passengers[:b.maxPassengers] {
		if h == nil {
			continue
		}
		if passenger, ok := h.Entity(tx); ok {
			reseatRider(passenger, e)
		}
	}
}

// Variant returns the wood of the boat by Bedrock's number, which the world
// format saves and Bedrock clients are sent.
func (b *boatBehaviour) Variant() int32 {
	return b.variant
}

// Passenger returns the controlling passenger handle.
func (b *boatBehaviour) Passenger() *world.EntityHandle {
	return b.passengers[0]
}

// Mount mounts a passenger on the boat.
func (b *boatBehaviour) Mount(e *Ent, tx *world.Tx, passenger world.Entity) bool {
	if passenger == nil || b.Full() {
		return false
	}
	if b.waterLevelDiff(e, tx) < -0.2 {
		return false
	}
	if r, ok := passenger.(Rider); ok && r.Riding() != nil {
		return false
	}
	seat := b.firstEmptySeat()
	if seat < 0 {
		return false
	}
	b.passengers[seat] = passenger.H()
	if seat == 0 {
		b.clientControlled = false
	}
	if r, ok := passenger.(Rider); ok {
		seatRider(r, e)
	}
	b.reseatPassengers(e, tx)
	b.updatePassengers(e, tx)
	b.broadcastLink(e, tx, passenger.H(), b.linkTypeForSeat(seat), true)
	b.broadcastState(e, tx)
	b.broadcastPassengerState(tx, passenger.H())
	return true
}

// Dismount removes a passenger from the boat.
func (b *boatBehaviour) Dismount(e *Ent, tx *world.Tx, passenger world.Entity) {
	if passenger == nil {
		return
	}
	b.dismountHandle(e, tx, passenger.H())
}

// DismountAll dismounts all passengers from the boat.
func (b *boatBehaviour) DismountAll(e *Ent, tx *world.Tx) {
	for i := 0; i < b.maxPassengers; i++ {
		if h := b.passengers[i]; h != nil {
			b.dismountHandle(e, tx, h)
		}
	}
}

// RollingAmplitude returns the rolling amplitude metadata.
func (b *boatBehaviour) RollingAmplitude() int {
	return b.rollingAmplitude
}

// RollingDirection returns the rolling direction metadata.
func (b *boatBehaviour) RollingDirection() int {
	return b.rollingDirection
}

// Damage returns the accumulated boat damage metadata.
func (b *boatBehaviour) Damage() float64 {
	return b.damage
}

// Hurt applies damage and returns true if the boat should break.
func (b *boatBehaviour) Hurt(amount float64) bool {
	if b.rollingDirection == 0 {
		b.rollingDirection = 1
	}
	b.rollingDirection *= -1
	b.rollingAmplitude = 9
	b.damage += amount * 10
	return b.damage > 40
}

func (b *boatBehaviour) checkPassengersAlive(e *Ent, tx *world.Tx) {
	for i := 0; i < b.maxPassengers; i++ {
		h := b.passengers[i]
		if h == nil {
			continue
		}
		passenger, ok := h.Entity(tx)
		if !ok {
			b.passengers[i] = nil
			continue
		}
		if l, ok := passenger.(Living); ok && l.Dead() {
			b.dismountHandle(e, tx, h)
		}
	}
}

func (b *boatBehaviour) dismountHandle(e *Ent, tx *world.Tx, passenger *world.EntityHandle) {
	seat := b.seatIndex(passenger)
	if seat < 0 {
		return
	}
	oldType := b.linkTypeForSeat(seat)
	b.passengers[seat] = nil
	if seat == 0 {
		b.clientControlled = false
		b.paddleLeft, b.paddleRight = false, false
		b.inputStrafe, b.inputForward = 0, 0
	}

	if ent, ok := passenger.Entity(tx); ok {
		if r, ok := ent.(Rider); ok {
			r.SetRiding(nil)
		}
	}
	b.broadcastLink(e, tx, passenger, oldType, false)

	if seat == 0 && b.maxPassengers > 1 && b.passengers[1] != nil {
		promoted := b.passengers[1]
		b.passengers[0] = promoted
		b.passengers[1] = nil
		b.broadcastLink(e, tx, promoted, LinkPassenger, false)
		b.broadcastLink(e, tx, promoted, LinkRider, true)
		b.broadcastPassengerState(tx, promoted)
	}

	b.reseatPassengers(e, tx)
	b.broadcastState(e, tx)
	b.broadcastPassengerState(tx, passenger)
}

func (b *boatBehaviour) passengerCount() int {
	count := 0
	for i := 0; i < b.maxPassengers; i++ {
		if b.passengers[i] != nil {
			count++
		}
	}
	return count
}

// Full reports if every seat of the boat is taken.
func (b *boatBehaviour) Full() bool {
	return b.passengerCount() >= b.maxPassengers
}

func (b *boatBehaviour) firstEmptySeat() int {
	for i := 0; i < b.maxPassengers; i++ {
		if b.passengers[i] == nil {
			return i
		}
	}
	return -1
}

func (b *boatBehaviour) seatIndex(handle *world.EntityHandle) int {
	if handle == nil {
		return -1
	}
	for i := 0; i < b.maxPassengers; i++ {
		if b.passengers[i] == handle {
			return i
		}
	}
	return -1
}

func (b *boatBehaviour) linkTypeForSeat(seat int) LinkType {
	if seat == 0 {
		return LinkRider
	}
	return LinkPassenger
}

func (b *boatBehaviour) broadcastLink(e *Ent, tx *world.Tx, passenger *world.EntityHandle, linkType LinkType, mounted bool) {
	viewers := tx.Viewers(e.data.Pos)
	for _, v := range viewers {
		if linkViewer, ok := v.(interface {
			ViewEntityLinkType(ridden, rider *world.EntityHandle, linkType LinkType, mounted bool)
		}); ok {
			linkViewer.ViewEntityLinkType(e.H(), passenger, linkType, mounted)
			continue
		}
		if linkViewer, ok := v.(interface {
			ViewEntityLink(ridden, rider *world.EntityHandle, mounted bool)
		}); ok {
			linkViewer.ViewEntityLink(e.H(), passenger, mounted)
		}
	}
	tx.ReleaseViewers(viewers)
}

func (b *boatBehaviour) broadcastState(e *Ent, tx *world.Tx) {
	world.BroadcastEntityState(tx, e)
}

func (b *boatBehaviour) broadcastPassengerState(tx *world.Tx, passenger *world.EntityHandle) {
	if passenger == nil {
		return
	}
	ent, ok := passenger.Entity(tx)
	if !ok {
		return
	}
	world.BroadcastEntityState(tx, ent)
}

// Boat is the base boat entity.
type Boat struct {
	*Ent
}

func (b *Boat) base() *boatBehaviour {
	return boatBaseBehaviour(b.Behaviour())
}

// JavaEntityID returns the Java entity type of the boat, which names its wood
// like the boat item does.
func (b *Boat) CanonicalEntityID() string {
	id, _ := item.Boat{Variant: item.BoatVariantFromInt(int(b.base().Variant()))}.EncodeItem()
	return id
}

// ControlsVehicle reports if the passenger controls this boat.
func (b *Boat) ControlsVehicle(passenger world.Entity) bool {
	if passenger == nil {
		return false
	}
	beh := b.base()
	if beh == nil || beh.passengers[0] == nil {
		return false
	}
	return beh.passengers[0] == passenger.H()
}

// Interact handles interaction with the boat.
func (b *Boat) Interact(tx *world.Tx, user item.User, _ *item.UseContext) bool {
	return b.Mount(tx, user)
}

// Mount adds passenger to the boat if a seat is free.
func (b *Boat) Mount(tx *world.Tx, passenger world.Entity) bool {
	if beh := b.base(); beh != nil {
		return beh.Mount(b.Ent, tx, passenger)
	}
	return false
}

// Dismount dismounts a passenger from the boat.
func (b *Boat) Dismount(tx *world.Tx, passenger world.Entity) {
	if beh := b.base(); beh != nil {
		beh.Dismount(b.Ent, tx, passenger)
	}
}

// Destroy destroys the boat.
func (b *Boat) Destroy(tx *world.Tx, src world.DamageSource, causer world.Entity) bool {
	beh := b.base()
	if beh == nil {
		_ = b.CloseIn(tx)
		return true
	}
	damage := minecartDamageFromSource(src, causer)
	if damage >= 40 || beh.Hurt(damage) {
		beh.DismountAll(b.Ent, tx)
		if canDropMinecart(causer, tx.World()) {
			stack := item.NewStack(item.Boat{Variant: item.BoatVariantFromInt(int(beh.variant))}, 1)
			tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: b.Position()}, stack))
		}
		_ = b.CloseIn(tx)
		return true
	}
	beh.broadcastState(b.Ent, tx)
	return true
}

// Links returns the active links for the boat.
func (b *Boat) Links() []Link {
	beh := b.base()
	if beh == nil {
		return nil
	}
	links := make([]Link, 0, beh.maxPassengers)
	if beh.passengers[0] != nil {
		links = append(links, Link{Ridden: b.H(), Rider: beh.passengers[0], Type: LinkRider, RiderInitiated: true})
	}
	if beh.maxPassengers > 1 && beh.passengers[1] != nil {
		links = append(links, Link{Ridden: b.H(), Rider: beh.passengers[1], Type: LinkPassenger, RiderInitiated: true})
	}
	return links
}

func boatBaseBehaviour(data any) *boatBehaviour {
	switch b := data.(type) {
	case *boatBehaviour:
		return b
	case interface{ base() *boatBehaviour }:
		return b.base()
	default:
		return nil
	}
}

// BoatType is a world.EntityType implementation for boats.
var entityBoatType boatType

type boatType struct{}

func (boatType) Open(tx *world.Tx, handle *world.EntityHandle, data *world.EntityData) world.Entity {
	return &Boat{Ent: &Ent{tx: tx, handle: handle, data: data}}
}

func (boatType) EncodeEntity() string   { return "minecraft:boat" }
func (boatType) NetworkOffset() float64 { return boatNetworkOffset }
func (boatType) BBox(world.Entity) cube.BBox {
	return cube.Box(-0.7, 0, -0.7, 0.7, 0.455, 0.7)
}

func (boatType) DecodeNBT(m map[string]any, data *world.EntityData) {
	m = vehicleNBTFields(m)
	conf := boatConf
	beh := conf.New()
	if v, ok := m["Variant"]; ok {
		beh.variant = readNBTInt(v)
	}
	data.Data = beh
}

func (boatType) EncodeNBT(data *world.EntityData) map[string]any {
	b := boatBaseBehaviour(data.Data)
	if b == nil {
		return map[string]any{}
	}
	return vehicleNBTWithState(data, map[string]any{"Variant": b.variant})
}

var boatConf = boatBehaviourConfig{MaxPassengers: 2}
