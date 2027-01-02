package entity

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

var entityDrownedType drownedType

type drownedType struct{}

// oceanConfig keeps the zombie conversion call site compatible. Only
// drowned can be created through this bridge.
type oceanKind uint8

const oceanDrowned oceanKind = 0

type oceanConfig struct {
	kind oceanKind
	baby bool
}

func (c oceanConfig) Apply(d *world.EntityData) { drownedConfig{baby: c.baby}.Apply(d) }

type drownedConfig struct{ baby bool }

func (c drownedConfig) Apply(d *world.EntityData) {
	d.Data = newDrownedBehaviour(nil, c.baby)
}

func NewDrowned(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(entityDrownedType, drownedConfig{})
}

func (drownedType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	if d.Data == nil {
		drownedConfig{}.Apply(d)
	}
	b := d.Data.(*drownedBehaviour)
	return &Drowned{&oceanMob{&Ent{tx: tx, handle: h, data: d}, &b.oceanBase}}
}

func (drownedType) EncodeEntity() string { return "minecraft:drowned" }

func (drownedType) BBox(e world.Entity) cube.BBox {
	if m, ok := e.(*Drowned); ok && m.b().baby {
		return mobBBox(.49, .98)
	}
	return mobBBox(.6, 1.95)
}

func (drownedType) DecodeNBT(m map[string]any, d *world.EntityData) {
	d.Data = newDrownedBehaviour(m, oceanBool(m, "IsBaby"))
}

func (drownedType) EncodeNBT(d *world.EntityData) map[string]any {
	b := d.Data.(*drownedBehaviour)
	return b.encodeNBT(d, map[string]any{
		"CanBreakDoors": boolByte(b.canBreakDoors), "CanPickUpLoot": boolByte(b.canPickupLoot), "IsBaby": boolByte(b.baby),
	})
}

type Drowned struct{ *oceanMob }

func (m *Drowned) b() *drownedBehaviour { return m.Behaviour().(*drownedBehaviour) }

type drownedBehaviour struct {
	oceanBase
	canBreakDoors, searchingForLand, swimming, drawing bool
}

func newDrownedBehaviour(m map[string]any, baby bool) *drownedBehaviour {
	b := &drownedBehaviour{canBreakDoors: oceanBool(m, "CanBreakDoors")}
	b.init(m, 20, .23, 35)
	b.baby = baby
	if baby {
		// The baby speed modifier is transient and absent from saved attributes.
		b.speed *= 1.5
	}
	return b
}

func (m *Drowned) VehicleAttachmentPoint() mgl64.Vec3 {
	if m.Baby() {
		return mgl64.Vec3{0, .1875, 0}
	}
	return mgl64.Vec3{0, float64(float32(.7)), 0}
}

func (m Drowned) FinalizeSpawn(reason string, random *vanilla.Random) {
	b := m.b()
	if random == nil {
		return
	}
	baby, doors, pickup, jockey := finalizeZombieSpawn(reason, m.tx.LocalDifficulty(cube.PosFromVec3(m.Position())), random, m.H().SpawnGroup(), b, func() {
		// Drowned.populateDefaultEquipmentSlots: a tenth spawn with a
		// trident or a fishing rod.
		if random.NextFloat() > .9 {
			if random.NextInt(16) < 10 {
				*b.equipment(slotMainhand) = item.NewStack(item.Trident{}, 1)
			} else {
				*b.equipment(slotMainhand) = item.NewStack(item.FishingRod{}, 1)
			}
		}
	})
	rideChickenJockey(m.tx, &m, jockey)
	b.canBreakDoors, b.canPickupLoot = doors, pickup
	if baby {
		b.baby = true
		b.speed *= 1.5
	}
	if b.stack(slotOffhand).Empty() && random.NextFloat() < .03 {
		*b.equipment(slotOffhand) = item.NewStack(item.NautilusShell{}, 1)
	}
	// Drowned.finalizeSpawn: half the grown drowned spawning with a trident
	// away from rivers ride a zombie nautilus.
	if _, trident := b.stack(slotMainhand).Item().(item.Trident); (reason == "natural" || reason == "structure") && trident && random.NextFloat() < .5 && !b.baby {
		frequent := false
		for _, tag := range m.tx.Biome(cube.PosFromVec3(m.Position())).Tags() {
			frequent = frequent || tag == "more_frequent_drowned_spawns"
		}
		if !frequent {
			opts := world.EntitySpawnOpts{Position: m.Position(), Rotation: cube.Rotation{m.Rotation().Yaw(), 0}, SpawnReason: reason}
			if nautilus, ok := m.tx.AddEntity(NewZombieNautilus(opts)).(*ZombieNautilus); ok {
				mobStartRiding(m.tx, &m, nautilus, false)
			}
		}
	}
}

func (b *drownedBehaviour) pushedByFluid(*Mob) bool { return !b.swimming }

// afterAiStep picks up loot as Mob.aiStep does for drowned that may, which
// prefer tridents and leave spears.
func (b *drownedBehaviour) afterAiStep(m *Mob) {
	if !b.canPickupLoot || b.dead {
		return
	}
	pickUpLoot(m, b, notSpear, func(s item.Stack) bool { return inItemTag(s, "drowned_preferred_weapons") })
}

var _ world.EntityType = drownedType{}
var _ Living = (*Drowned)(nil)
