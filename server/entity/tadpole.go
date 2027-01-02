package entity

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/particle"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

var tadpoleType tadpoleEntityType

type tadpoleEntityType struct{}

func NewTadpole(opts world.EntitySpawnOpts) *world.EntityHandle {
	return opts.New(tadpoleType, tadpoleConfig{})
}

func (tadpoleEntityType) EncodeEntity() string { return "minecraft:tadpole" }

func (t tadpoleEntityType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	if d.Data == nil {
		t.DecodeNBT(nil, d)
	}
	b := d.Data.(*tadpoleBehaviour)
	return b.entity(b.open(tx, h, d, nil))
}

type tadpole struct{ *aquaticMob }

func (a *tadpole) behaviour() *tadpoleBehaviour { return a.Behaviour().(*tadpoleBehaviour) }

func (b *tadpoleBehaviour) entity(e *Ent) *tadpole { return &tadpole{&aquaticMob{e, &b.aquaticBase}} }

var _ world.EntityType = tadpoleEntityType{}
var _ Bucketable = (*tadpole)(nil)

type tadpoleBehaviour struct {
	fishBehaviour
	br           *brain
	ageLockTimer int
	ageLocked    bool
}

type tadpoleConfig struct{ age int }

func (c tadpoleConfig) Apply(d *world.EntityData) {
	tadpoleType.DecodeNBT(nil, d)
	d.Data.(*tadpoleBehaviour).age = c.age
}

func (tadpoleEntityType) BBox(world.Entity) cube.BBox { return mobBBox(.4, .3) }

func (tadpoleEntityType) DecodeNBT(nbt map[string]any, d *world.EntityData) {
	b := &tadpoleBehaviour{br: newTadpoleBrain(), ageLocked: nbtconv.Bool(nbt, "AgeLocked")}
	b.init(nbt, 6, 1, nil)
	b.fromBucket = true
	d.Data = b
}

func (tadpoleEntityType) EncodeNBT(d *world.EntityData) map[string]any {
	b := d.Data.(*tadpoleBehaviour)
	m := b.encodeNBT(0, 0, 0, 0)
	m["AgeLocked"] = boolByte(b.ageLocked)
	return m
}

func (*tadpole) SetFromBucket(bool) {}

func (*tadpole) BucketItem() item.Stack {
	return item.NewStack(item.MobBucket{Entity: tadpoleType.EncodeEntity()}, 1)
}

func (*tadpole) BucketPickupSound() world.Sound {
	return sound.Custom{Name: "item.bucket.fill_tadpole", Volume: 1, Pitch: 1}
}

func (b *tadpoleBehaviour) saveBucket(data map[string]any) { data["AgeLocked"] = boolByte(b.ageLocked) }

func (b *tadpoleBehaviour) loadBucket(data map[string]any) {
	b.aquaticBase.loadBucket(data)
	b.ageLocked = nbtconv.Bool(data, "AgeLocked")
}

func (b *tadpoleBehaviour) AcceptItem(e *Ent, from world.Entity, _ *world.Tx, ctx *item.UseContext) bool {
	user, ok := from.(item.User)
	if ctx == nil || !ok {
		return false
	}
	held, _ := user.HeldItems()
	return b.feedTadpole(e, e.tx, held, ctx)
}

func (b *tadpoleBehaviour) Tick(e *Ent, tx *world.Tx) *Movement {
	self := b.entity(e)
	mv := b.tickFish(e, tx, self, "entity.tadpole.flop", nil, registerTadpoleGoals)
	if b.dead {
		return mv
	}
	// Tadpole.aiStep.
	if !b.ageLocked {
		b.setTadpoleAge(e, tx, b.age+1)
	}
	if t := &b.ageLockTimer; *t > 0 {
		if *t%2 == 0 {
			tx.AddParticle(e.data.Pos.Add(mgl64.Vec3{0, e.H().Type().BBox(self).Height() + .2}), particle.MobGrowth{Paused: b.ageLocked})
		}
		*t--
	}
	return mv
}

// tadpoleTicksToBeFrog is Tadpole.ticksToBeFrog.
const tadpoleTicksToBeFrog = 24000

// setTadpoleAge ports Tadpole.setAge: a tadpole old enough grows up into a
// frog of the biome it is in.
func (b *tadpoleBehaviour) setTadpoleAge(e *Ent, tx *world.Tx, age int) {
	b.age = age
	if b.age < tadpoleTicksToBeFrog || b.dead {
		return
	}
	b.dead = true
	opts := world.EntitySpawnOpts{Position: e.Position(), Rotation: e.data.Rot}
	frog := convertMob(tx, e.living(), opts.New(entityFrogType, frogConfig{variant: frogVariantAt(tx, e.Position())}), conversion{})
	if p, ok := frog.(interface{ SetPersistenceRequired(bool) }); ok {
		p.SetPersistenceRequired(true)
	}
	tx.PlaySound(e.data.Pos, sound.Custom{Name: "entity.tadpole.grow_up", Volume: .15, Pitch: 1})
}

// feedTadpole ports Tadpole.mobInteract: frog food makes a tadpole grow up
// sooner, and a golden dandelion stops or restarts its growth.
func (b *tadpoleBehaviour) feedTadpole(e *Ent, tx *world.Tx, held item.Stack, ctx *item.UseContext) bool {
	switch {
	case inItemTag(held, "frog_food") && !b.ageLocked:
		ctx.SubtractFromCount(1)
		// AgeableMob.getSpeedUpSecondsWhenFeeding.
		seconds := int(float32(max(0, tadpoleTicksToBeFrog-b.age)/20) * .1)
		b.setTadpoleAge(e, tx, b.age+seconds*20)
		return true
	case itemNamed(held, "minecraft:golden_dandelion") && b.ageLockTimer == 0 && !entityTypeInTag(b.entity(e), "cannot_be_age_locked"):
		b.ageLocked, b.age, b.ageLockTimer = !b.ageLocked, 0, 40
		ctx.SubtractFromCount(1)
		tx.PlaySound(e.data.Pos, sound.MobGrowth{Paused: b.ageLocked})
		return true
	}
	return false
}

// newTadpoleBrain ports TadpoleAi and the brain provider of Tadpole.
func newTadpoleBrain() *brain {
	b := newBrain(nearestLivingEntitySensor{}, playerSensor{}, hurtBySensor{},
		temptingSensor{items: func(_ *Mob, s item.Stack) bool { return inItemTag(s, "frog_food") }})
	b.addActivity(activityCore, 0,
		newAnimalPanic(2, nil, nil, nil),
		newLookAtTargetSink(45, 90),
		newMoveToTargetSink(150, 250, nil),
		newCountDownCooldownTicks(memTemptationCooldownTicks),
	)
	b.addActivityWith(activityIdle, []prioritizedBehavior{
		{0, newSetEntityLookTargetSometimes(isPlayerType, 6, uniformInt{30, 60})},
		{1, newFollowTemptation(constSpeed(1.25), nil, false)},
		{2, &gateBehavior{entry: []memoryCondition{{memWalkTarget, memAbsent}}, children: []weightedBehavior{
			{newRandomSwim(.5), 2},
			{newSetWalkTargetFromLookTarget(nil, constSpeed(.5), 3), 3},
			{newOneShotIf(func(m *Mob) bool { return m.InWater() }), 5},
		}}},
	}, nil, nil)
	return b
}

func (b *tadpoleBehaviour) brain() *brain { return b.br }

// customServerAiStep ports Tadpole.customServerAiStep: a tadpole runs its
// brain besides the goals of a fish.
func (b *tadpoleBehaviour) customServerAiStep(m *Mob) {
	b.br.tick(m)
	b.br.setActiveToFirstValid(activityIdle)
}

func registerTadpoleGoals(m *Mob) {
	initFishGoals(m)
	ai := m.AI
	ai.moveOverride = smoothSwimmingMoveControl{maxTurnX: 85, maxTurnY: 10, inWater: float64(float32(.02)), outsideWater: float64(float32(.1)), gravity: true}
	ai.lookOverride = smoothSwimmingLookControl{maxYawFromCentre: 10}

	addFishSwimGoals(m, nil)
}

// frogVariantAt returns the Bedrock variant of a frog in the biome at pos:
// warm (2) and cold (1) frogs come from their biome tags, temperate (0) ones
// from elsewhere.
func frogVariantAt(tx *world.Tx, pos mgl64.Vec3) int {
	for _, tag := range tx.Biome(cube.PosFromVec3(pos)).Tags() {
		if tag == "spawns_warm_variant_frogs" {
			return 2
		}
		if tag == "spawns_cold_variant_frogs" {
			return 1
		}
	}
	return 0
}
