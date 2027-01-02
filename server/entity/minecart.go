package entity

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

const (
	minecartDefaultMaxSpeed = 0.4
	minecartDisplayOffset   = 6
	minecartSeatOffset      = 0.75
	// minecartNetworkOffset is the height of the origin of a Bedrock
	// minecart above its feet, which the world format and the physics ported
	// from BDS use.
	minecartNetworkOffset = float64(float32(0.35))
)

// MinecartBehaviourConfig configures a minecart behaviour.
type minecartBehaviourConfig struct {
	DisplayBlock        world.Block
	DisplayOffset       int
	SlowWhenEmpty       bool
	Rideable            bool
	MaxSpeed            float64
	DerailedVelocityMod mgl64.Vec3
	FlyingVelocityMod   mgl64.Vec3
}

// Apply applies the configuration to the entity data.
func (conf minecartBehaviourConfig) Apply(data *world.EntityData) {
	data.Data = conf.New()
}

// New creates a new minecart behaviour.
func (conf minecartBehaviourConfig) New() *minecartBehaviour {
	if conf.DisplayOffset == 0 {
		conf.DisplayOffset = minecartDisplayOffset
	}
	if conf.MaxSpeed == 0 {
		conf.MaxSpeed = minecartDefaultMaxSpeed
	}
	if conf.DerailedVelocityMod == (mgl64.Vec3{}) {
		conf.DerailedVelocityMod = mgl64.Vec3{0.5, 0.5, 0.5}
	}
	if conf.FlyingVelocityMod == (mgl64.Vec3{}) {
		conf.FlyingVelocityMod = mgl64.Vec3{0.95, 0.95, 0.95}
	}
	if !conf.SlowWhenEmpty {
		conf.SlowWhenEmpty = true
	}
	b := &minecartBehaviour{
		displayBlock:        conf.DisplayBlock,
		displayOffset:       conf.DisplayOffset,
		slowWhenEmpty:       conf.SlowWhenEmpty,
		rideable:            conf.Rideable,
		maxSpeed:            conf.MaxSpeed,
		derailedVelocityMod: conf.DerailedVelocityMod,
		flyingVelocityMod:   conf.FlyingVelocityMod,
		// Carts clip new contacts but do not recover an existing block
		// overlap by pushing themselves out (including slope exits).
		mc:               &MovementComputer{nativeCollisions: true, depenetrationBits: 1},
		rollingDirection: 1,
	}
	if conf.DisplayBlock != nil {
		if tile, ok := displayTileFromBlock(conf.DisplayBlock); ok {
			b.displayTile = tile
		} else {
			b.displayTile = int32(world.BlockRuntimeID(conf.DisplayBlock))
		}
	}
	return b
}

// MinecartBehaviour implements the behaviour of minecarts.
type minecartBehaviour struct {
	mc *MovementComputer

	displayBlock  world.Block
	displayOffset int
	displayTile   int32
	customDisplay bool

	slowWhenEmpty       bool
	rideable            bool
	maxSpeed            float64
	derailedVelocityMod mgl64.Vec3
	flyingVelocityMod   mgl64.Vec3

	currentSpeed     float64
	passenger        *world.EntityHandle
	activatorPending bool
	activatorPowered bool

	rollingAmplitude int
	rollingDirection int
	damage           float64
	inReverse        bool
}

// Base returns the base minecart behaviour.
func (b *minecartBehaviour) Base() *minecartBehaviour {
	return b
}

// Explode adds velocity to the minecart when hit by an explosion.
func (b *minecartBehaviour) Explode(e *Ent, src world.ExplosionSource, impact float64) {
	e.data.Vel = e.data.Vel.Add(ExplosionImpulse(e, src, impact))
}

// Activate triggers activator rail behaviour for the base minecart.
func (b *minecartBehaviour) Activate(e *Ent, tx *world.Tx, powered bool) {
	if !powered || !b.rideable || b.passenger == nil {
		return
	}
	b.DismountAll(e, tx)
}

// Rideable reports if the minecart carries a passenger, as only plain
// minecarts do.
func (b *minecartBehaviour) Rideable() bool {
	return b.rideable
}

// CanRideTarget reports if the minecart may be ridden.
func (b *minecartBehaviour) CanRideTarget() bool {
	return b.rideable
}

// RiderSeat returns the seat of Bedrock's minecart: one rider, centred.
func (b *minecartBehaviour) RiderSeat(rider world.Entity) world.RiderSeat {
	return seat{pos: mgl64.Vec3{0, -0.2, 0}}.riderSeat(rider)
}

// SetVehicleInput updates the input used by the minecart.
func (b *minecartBehaviour) SetVehicleInput(_, forward float64) {
	b.currentSpeed = forward
}

// Passenger returns the current passenger handle.
func (b *minecartBehaviour) Passenger() *world.EntityHandle {
	return b.passenger
}

// RollingAmplitude returns the rolling amplitude for hurt animation.
func (b *minecartBehaviour) RollingAmplitude() int {
	return b.rollingAmplitude
}

// RollingDirection returns the rolling direction for hurt animation.
func (b *minecartBehaviour) RollingDirection() int {
	return b.rollingDirection
}

// Damage returns the stored minecart damage value.
func (b *minecartBehaviour) Damage() float64 {
	return b.damage
}

// Hurt applies damage to the minecart and returns true if it should be destroyed.
func (b *minecartBehaviour) Hurt(amount float64) bool {
	b.rollingDirection *= -1
	b.rollingAmplitude = 9
	b.damage += amount * 10
	return b.damage > 40
}

// ResetDamage resets the damage to 0.
func (b *minecartBehaviour) ResetDamage() {
	b.damage = 0
}

// Mount mounts a passenger on the minecart.
func (b *minecartBehaviour) Mount(e *Ent, tx *world.Tx, passenger world.Entity) bool {
	if passenger == nil || b.passenger != nil {
		return false
	}
	if r, ok := passenger.(Rider); ok && r.Riding() != nil {
		return false
	}
	b.passenger = passenger.H()
	if r, ok := passenger.(Rider); ok {
		seatRider(r, e)
	}
	b.broadcastLink(e, tx, passenger.H(), true)
	b.broadcastState(e, tx)
	b.broadcastPassengerState(tx, passenger.H())
	return true
}

// Dismount dismounts the current passenger.
func (b *minecartBehaviour) Dismount(e *Ent, tx *world.Tx) {
	if b.passenger == nil {
		return
	}
	passenger := b.passenger
	b.passenger = nil
	if ent, ok := passenger.Entity(tx); ok {
		if r, ok := ent.(Rider); ok {
			r.SetRiding(nil)
		}
	}
	b.broadcastLink(e, tx, passenger, false)
	b.broadcastState(e, tx)
	b.broadcastPassengerState(tx, passenger)
}

// DismountAll dismounts all passengers from the minecart.
func (b *minecartBehaviour) DismountAll(e *Ent, tx *world.Tx) {
	b.Dismount(e, tx)
}

func (b *minecartBehaviour) updatePassenger(e *Ent, tx *world.Tx) {
	if b.passenger == nil {
		return
	}
	passenger, ok := b.passenger.Entity(tx)
	if !ok {
		b.passenger = nil
		return
	}
	target := e.data.Pos.Add(mgl64.Vec3{0, minecartSeatOffset, 0})
	if mover, ok := passenger.(interface {
		Move(deltaPos mgl64.Vec3, deltaYaw, deltaPitch float64)
		Position() mgl64.Vec3
	}); ok {
		mover.Move(target.Sub(mover.Position()), 0, 0)
	}
}

func (b *minecartBehaviour) checkPassengerAlive(e *Ent, tx *world.Tx) {
	if b.passenger == nil {
		return
	}
	passenger, ok := b.passenger.Entity(tx)
	if !ok {
		b.passenger = nil
		return
	}
	if l, ok := passenger.(Living); ok && l.Dead() {
		b.Dismount(e, tx)
	}
}

func (b *minecartBehaviour) broadcastLink(e *Ent, tx *world.Tx, passenger *world.EntityHandle, mounted bool) {
	viewers := tx.Viewers(e.data.Pos)
	for _, v := range viewers {
		if linkViewer, ok := v.(interface {
			ViewEntityLink(ridden, rider *world.EntityHandle, mounted bool)
		}); ok {
			linkViewer.ViewEntityLink(e.H(), passenger, mounted)
		}
	}
	tx.ReleaseViewers(viewers)
}

func (b *minecartBehaviour) broadcastState(e *Ent, tx *world.Tx) {
	world.BroadcastEntityState(tx, e)
}

func (b *minecartBehaviour) broadcastPassengerState(tx *world.Tx, passenger *world.EntityHandle) {
	if passenger == nil {
		return
	}
	ent, ok := passenger.Entity(tx)
	if !ok {
		return
	}
	world.BroadcastEntityState(tx, ent)
}

// Minecart is the base minecart entity.
type minecart struct {
	*Ent
}

func (m *minecart) base() *minecartBehaviour {
	if b, ok := m.Behaviour().(*minecartBehaviour); ok {
		return b
	}
	if b, ok := m.Behaviour().(interface{ Base() *minecartBehaviour }); ok {
		return b.Base()
	}
	return nil
}

// SetVehicleInput updates the input used by the minecart.
func (m *minecart) SetVehicleInput(strafe, forward float64) {
	if b := m.base(); b != nil {
		b.SetVehicleInput(strafe, forward)
	}
}

// Interact handles interaction with the minecart.
func (m *minecart) Interact(tx *world.Tx, user item.User, _ *item.UseContext) bool {
	return m.Mount(tx, user)
}

// Mount seats passenger in a rideable minecart without a display block.
func (m *minecart) Mount(tx *world.Tx, passenger world.Entity) bool {
	if b := m.base(); b != nil && b.rideable {
		if _, hasDisplay := b.DisplayBlock(); hasDisplay {
			return false
		}
		return b.Mount(m.Ent, tx, passenger)
	}
	return false
}

// Dismount removes the passenger from the minecart if it matches.
func (m *minecart) Dismount(tx *world.Tx, passenger world.Entity) {
	b := m.base()
	if b == nil || passenger == nil || b.passenger == nil {
		return
	}
	if passenger.H() != b.passenger {
		return
	}
	b.Dismount(m.Ent, tx)
}

// Destroy destroys the minecart, dropping the item if appropriate.
func (m *minecart) Destroy(tx *world.Tx, src world.DamageSource, causer world.Entity) bool {
	b := m.base()
	if b == nil {
		_ = m.CloseIn(tx)
		return true
	}
	damage := minecartDamageFromSource(src, causer)
	if damage >= 40 || b.Hurt(damage) {
		b.DismountAll(m.Ent, tx)
		if canDropMinecart(causer, tx.World()) {
			tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: m.Position()}, item.NewStack(item.Minecart{}, 1)))
		}
		_ = m.CloseIn(tx)
		return true
	}
	b.broadcastState(m.Ent, tx)
	return true
}

// Links returns the active links for the minecart.
func (m *minecart) Links() []Link {
	b := m.base()
	if b == nil || b.passenger == nil {
		return nil
	}
	return []Link{{
		Ridden:         m.H(),
		Rider:          b.passenger,
		Type:           LinkRider,
		RiderInitiated: true,
	}}
}

func minecartDamageFromSource(src world.DamageSource, causer world.Entity) float64 {
	switch src.(type) {
	case AttackDamageSource:
		if attacker, ok := causer.(interface {
			HeldItems() (item.Stack, item.Stack)
		}); ok {
			main, _ := attacker.HeldItems()
			return main.AttackDamage()
		}
		return 1
	case ExplosionDamageSource:
		return 40
	case ProjectileDamageSource:
		return 40
	default:
		return 1
	}
}

func canDropMinecart(causer world.Entity, _ *world.World) bool {
	if causer == nil {
		return true
	}
	if gm, ok := causer.(interface {
		GameMode() world.GameMode
	}); ok {
		if gm.GameMode().CreativeInventory() {
			return false
		}
	}
	return true
}

// minecartType is a world.EntityType implementation for minecarts.
var entityMinecartType minecartType

type minecartType struct{}

func (minecartType) Open(tx *world.Tx, handle *world.EntityHandle, data *world.EntityData) world.Entity {
	return &minecart{Ent: &Ent{tx: tx, handle: handle, data: data}}
}

func (minecartType) EncodeEntity() string { return "minecraft:minecart" }

func (minecartType) BBox(e world.Entity) cube.BBox { return minecartBBox(e) }

// NetworkOffset converts the public base position to the native actor centre.
func (minecartType) NetworkOffset() float64 { return minecartNetworkOffset }

func (minecartType) DecodeNBT(m map[string]any, data *world.EntityData) {
	m = vehicleNBTFields(m)
	conf := minecartConf
	beh := conf.New()
	readMinecartDisplayNBT(beh, m)
	data.Data = beh
}

func (minecartType) EncodeNBT(data *world.EntityData) map[string]any {
	b := minecartBaseBehaviour(data.Data)
	m := map[string]any{}
	writeMinecartDisplayNBT(b, m)
	return vehicleNBTWithState(data, m)
}

var minecartConf = minecartBehaviourConfig{
	Rideable:      true,
	SlowWhenEmpty: true,
}

func minecartBaseBehaviour(data any) *minecartBehaviour {
	switch b := data.(type) {
	case *minecartBehaviour:
		return b
	case interface{ Base() *minecartBehaviour }:
		return b.Base()
	default:
		return nil
	}
}
