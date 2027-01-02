package entity

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

type Camel struct{ *Mount }
type CamelHusk struct{ *Mount }

var (
	camelType     = camelSpecies("camel", false, func(m *Mount) world.Entity { return &Camel{m} })
	camelHuskType = camelSpecies("camel_husk", true, func(m *Mount) world.Entity { return &CamelHusk{m} })
)

func camelSpecies(name string, mobSteered bool, wrap func(*Mount) world.Entity) *mountType {
	return &mountType{native: name, width: 1.7, height: 2.375, health: 32, speed: .09, jump: .42,
		stepHeight: 1.5, containerSize: 5, maxTemper: 100, canSaddle: true, grazes: true, mobSteered: mobSteered,
		newBehaviour: newCamelBehaviour, wrap: wrap}
}

func NewCamel(o world.EntitySpawnOpts) *world.EntityHandle {
	return defaultMountConfig(mountCamel).spawn(o)
}

func NewCamelHusk(o world.EntitySpawnOpts) *world.EntityHandle {
	return defaultMountConfig(mountCamelHusk).spawn(o)
}

// announceRider sends the seat link once the husk and its riders are in the world.
func (c *CamelHusk) announceRider(tx *world.Tx, rider *world.EntityHandle) {
	c.broadcastLink(tx, rider, true)
}

type camelBehaviour struct {
	mountBase
	seats        [2]*world.EntityHandle
	sitting      bool
	dashCooldown uint8
	lastPoseTick int64
	br           *brain
}

func newCamelBehaviour(t *mountType, c mountConfig) mountData {
	b := &camelBehaviour{}
	c.Tamed = true
	b.init(t, c, b.seats[:], nil)
	b.br = newCamelBrain(b)
	return b
}

func (b *camelBehaviour) readMountState(state map[string]any) {
	b.sitting = nbtconv.Bool(state, "Sitting")
	b.lastPoseTick = nbtconv.Int64(state, "LastPoseTick")

	// DashCooldown is written for compatibility and resets on load.
}

func (b *camelBehaviour) writeMountState(state map[string]any) {
	state["Sitting"], state["LastPoseTick"], state["DashCooldown"] = b.sitting, b.lastPoseTick, int32(b.dashCooldown)
}

func (b *camelBehaviour) fillMountState(s *MountState) {
	s.Sitting, s.PowerJump, s.Dash = b.sitting, false, s.Controlled
}

func (b *camelBehaviour) tickMount(m *Mount, tx *world.Tx) bool {
	if b.dashCooldown > 0 {
		b.dashCooldown--
	}
	if b.sitting {
		if _, inWater := tx.Liquid(cube.PosFromVec3(m.Position())); inWater {
			// Camel.tick: a camel in water stands up at once.
			b.standUpInstantly(m)
		}
	}
	b.effects.Tick(m, tx)

	return true
}

func (b *camelBehaviour) finalizeMount(m *Mount, _ string, _ *vanilla.Random, _ *mountSpawnGroup, _ bool) (float32, bool) {
	// Camel.resetLastPoseChangeTickToFullStand.
	b.lastPoseTick = max(0, m.tx.CurrentTick()-52-1)

	return .2, b.species != camelHuskType
}

func (b *camelBehaviour) dimensions() (float64, float64) {
	switch {
	case b.ageTicks < 0 && b.sitting:
		return .95, .425
	case b.ageTicks < 0:
		return .95, 1.4
	case b.sitting:
		return b.species.width, b.species.height - 1.43
	default:
		return b.species.width, b.species.height
	}
}

func (*camelBehaviour) passengerOffset(i int) mgl64.Vec3 {
	if i == 1 {
		return mgl64.Vec3{.45, 2.05, 0}
	}
	return mgl64.Vec3{-.45, 2.05, 0}
}

func (b *camelBehaviour) riderPosition(rider world.Entity) mgl64.Vec3 {
	pos := mgl64.Vec3{0, 1.905, .5}
	if b.seats[1] == rider.H() {
		pos[2] = -.5
	}
	return pos
}

func (*camelBehaviour) wearable(item.Stack) bool { return false }

func (b *camelBehaviour) interactMount(m *Mount, tx *world.Tx, user item.User, ctx *item.UseContext, held item.Stack, sneaking bool) bool {
	baby := b.ageTicks < 0
	if sneaking && !baby {
		if opener, ok := user.(ContainerOpener); ok {
			opener.OpenEntityContainer(m, m.gearInventory(), ContainerMount, tx)
			return true
		}
	}
	if !held.Empty() && m.equip(tx, held, ctx) {
		return true
	}
	if m.breedingFood(held) {
		return m.fedFood(user, held, ctx)
	}
	if b.freeSeat() >= 0 && !baby {
		return m.doPlayerRide(tx, user)
	}
	return baby && itemNamed(held, "minecraft:golden_dandelion") && feedBreeder(m, user, ctx)
}

func (b *camelBehaviour) breedingFood(stack item.Stack) bool {
	if b.species == camelHuskType {
		return itemNamed(stack, "minecraft:rabbit_foot")
	}
	return itemNamed(stack, "minecraft:cactus")
}

func (b *camelBehaviour) handleEating(m *Mount, user item.User, _ item.Stack) bool {
	healed := m.Health() < m.MaxHealth()
	if healed {
		m.Heal(2, FoodHealingSource{})
	}
	love := b.tamed && b.ageTicks == 0 && b.canFallInLove()
	if love {
		b.setInLove(m, user)
	}
	grow := b.canAgeUp()
	if grow {
		ageUp(m, 10, false)
	}
	if !healed && !love && !grow {
		return false
	}
	m.tx.EmitGameEvent(world.GameEventEat, m.Position(), world.GameEventContext{Source: m})
	return true
}

func (b *camelBehaviour) canMate(other *Mount) bool {
	return b.species == camelType && other.b().species == camelType
}

func (*camelBehaviour) offspring(*Mount, *Mount, *vanilla.Random) mountConfig {
	return defaultMountConfig(mountCamel)
}

func (m *Mount) Sitting() bool {
	b, ok := m.Behaviour().(*camelBehaviour)
	return ok && b.sitting
}

// SetSitting makes a camel sit down or stand up.
func (m *Mount) SetSitting(v bool) {
	b, ok := m.Behaviour().(*camelBehaviour)
	if !ok {
		return
	}
	if v {
		b.sitDown(m)
	} else {
		b.standUp(m)
	}
}

func (m *Mount) jumpBlocked() bool {
	b, ok := m.Behaviour().(*camelBehaviour)
	return ok && (b.dashCooldown > 0 || b.sitting)
}

// Dash ports Camel.executeRidersJump at full charge: a saddled camel on the
// ground leaps forwards the way it looks and cannot dash again for 55 ticks.
func (m *Mount) Dash(_ *world.Tx, passenger world.Entity) bool {
	b, ok := m.Behaviour().(*camelBehaviour)
	if passenger == nil || !m.ControlsVehicle(passenger) || !ok || b.dashCooldown > 0 || b.refuseToMove(m.tx) || !b.ai.onGround {
		return false
	}
	mob := b.ai.Mob(m.Ent, m)
	look := m.Rotation().Vec3()
	look[1] = 0
	if look.Len() > 0 {
		look = look.Normalize()
	}
	m.SetVelocity(m.Velocity().Add(look.Mul(22.2222 * b.movementSpeed * blockSpeedFactor(mob))).Add(mgl64.Vec3{0, 1.4285 * mountJumpPower(mob, b.jumpStrength, 1)}))
	b.dashCooldown = 55
	return true
}
