package entity

import (
	"math"
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/potion"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

var (
	skeletonType       = hostileType{id: "minecraft:skeleton", width: .6, height: 1.99, health: 20, speed: .25, attack: 2}
	witherSkeletonType = hostileType{id: "minecraft:wither_skeleton", width: .7, height: 2.4, health: 20, speed: .25, attack: 4}
	strayType          = hostileType{id: "minecraft:stray", width: .6, height: 1.99, health: 20, speed: .25, attack: 2}
	parchedType        = hostileType{id: "minecraft:parched", width: .6, height: 1.99, health: 16, speed: .25, attack: 2}
	boggedType         = hostileType{id: "minecraft:bogged", width: .6, height: 1.99, health: 16, speed: .25, attack: 2}
)

type skeletonMob struct{ hostileLiving }
type skeleton struct{ *skeletonMob }
type WitherSkeleton struct{ *skeletonMob }
type Stray struct{ *skeletonMob }
type Bogged struct{ *skeletonMob }
type Parched struct{ *skeletonMob }

func (m *skeletonMob) state() *skeletonState { return m.Behaviour().(*skeletonState) }

func NewSkeleton(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(skeletonType, skeletonType)
}

func NewWitherSkeleton(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(witherSkeletonType, witherSkeletonType)
}

func NewStray(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(strayType, strayType)
}

func NewBogged(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(boggedType, boggedType)
}

func NewParched(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(parchedType, parchedType)
}

type skeletonState struct {
	undeadState
	weaponGoal                                        Goal
	freezingTime, strayConversionTime, useTicks       int
	strayConverting, weaponSet, weaponBow, drawingBow bool
}

func (b *skeletonState) decodeFamily(n, extra map[string]any) {
	extra = b.familyState(n, extra)
	b.freezingTime = int(nbtconv.Int32(extra, "FreezingTime"))
	b.strayConversionTime, b.strayConverting = readConversionTime(extra, "StrayConversionTime")
}

func (b *skeletonState) encodeFamily(native, extra map[string]any) {
	b.encodeFamilyHealth(native, extra)
	extra["FreezingTime"] = int32(b.freezingTime)
	extra["StrayConversionTime"] = int32(-1)
	if b.strayConverting {
		extra["StrayConversionTime"] = int32(b.strayConversionTime)
	}
}

func (m *skeletonMob) Shaking() bool { return m.state().strayConverting }

// UsingItem reports if the mob draws its bow.
func (m *skeletonMob) UsingItem() bool {
	return m.state().drawingBow || !m.state().ai.useItem.Empty()
}

func (m *skeletonMob) FinalizeSpawn(reason string, r *vanilla.Random) {
	if r == nil {
		return
	}
	difficulty := m.finalizeBaseSpawn(r)
	if reason == "conversion" {
		return
	}
	b := m.state()
	special := difficulty.SpecialMultiplier()
	if b.kind == "minecraft:wither_skeleton" {
		// Wither skeletons get a stone sword and no armour or enchantments.
		b.main = item.NewStack(item.Sword{Tier: item.ToolTierStone}, 1)
	} else {
		populateDefaultArmour(b, r, special, difficulty.Base == world.DifficultyHard)
		b.main = item.NewStack(item.Bow{}, 1)
		populateDefaultEnchantments(b, r, special)
	}
	b.canPickupLoot = r.NextFloat() < .55*special
	halloweenHead(b, r)
}

func (m *skeletonMob) Tick(tx *world.Tx, n int64) {
	b := m.state()
	b.effects.Tick(m, tx)
	b.tickRidingLink(m.Ent, tx)
	m.Ent.Tick(tx, n)
}

func (b *skeletonState) Tick(e *Ent, tx *world.Tx) *Movement {
	if b.kind != "minecraft:wither_skeleton" && b.kind != "minecraft:parched" {
		b.burnUndead(e, tx)
	}
	if b.kind == "minecraft:skeleton" && b.tickStrayConversion(e, tx) {
		return nil
	}
	eyeHeight := 1.74
	if b.kind == "minecraft:wither_skeleton" {
		eyeHeight = 2.1
	}
	b.prepareAI(eyeHeight, 16)
	self := hostileSelf(e, b.kind)
	if b.drawingBow {
		b.useTicks++
	}
	if b.ai.started && (!b.weaponSet || b.weaponBow != b.holdingBow()) {
		b.reassessWeaponGoal(b.ai.Mob(e, self))
	}
	return b.ai.Tick(e, self, b.registerGoals)
}

func (b *skeletonState) afterAiStep(m *Mob) {
	if !b.canPickupLoot || b.dead {
		return
	}
	var preferred func(item.Stack) bool
	if b.kind != "minecraft:wither_skeleton" {
		preferred = func(s item.Stack) bool { return inItemTag(s, "skeleton_preferred_weapons") }
	}
	pickUpLoot(m, b, notSpear, preferred)
}

func (b *skeletonState) doHurtTarget(m *Mob, target world.Entity) bool {
	l, ok := target.(Living)
	if !ok {
		return false
	}
	_, hurt := b.meleeHit(m, l, .4)
	if hurt && b.kind == "minecraft:wither_skeleton" {
		l.AddEffect(effect.New(effect.Wither, 1, 10*time.Second))
	}
	return hurt
}

// tickStrayConversion ports the skeleton's freezing ConversionTracker: after
// 140 ticks in powder snow a skeleton shakes for 300 ticks and then becomes a
// stray that keeps its equipment. It reports whether the skeleton converted.
func (b *skeletonState) tickStrayConversion(e *Ent, tx *world.Tx) bool {
	if !e.data.WasInPowderSnow {
		b.freezingTime = -1
		if b.strayConverting {
			b.strayConverting = false
			e.updateState()
		}
		return false
	}
	if !b.strayConverting {
		if b.freezingTime++; b.freezingTime >= 140 {
			b.strayConversionTime, b.strayConverting = 300, true
			e.updateState()
		}
		return false
	}
	if b.strayConversionTime--; b.strayConversionTime >= 0 {
		return false
	}
	// Mob.convertTo does not finalize the spawn of the mob it makes.
	opts := world.EntitySpawnOpts{Position: e.Position(), Rotation: e.Rotation(), SpawnReason: "conversion", SpawnFinalized: true}
	convertMob(tx, hostileSelf(e, b.kind), NewStray(opts), conversion{keepEquipment: true, preserveCanPickUpLoot: true})
	tx.PlaySound(e.Position(), sound.Event{Name: "convert_to_stray"})
	return true
}

// hostileSkeleton reports if a kind is a skeleton, Java's AbstractSkeleton.
func hostileSkeleton(kind string) bool {
	switch kind {
	case "minecraft:skeleton", "minecraft:stray", "minecraft:bogged", "minecraft:parched", "minecraft:wither_skeleton":
		return true
	}
	return false
}

// registerGoals ports AbstractSkeleton.registerGoals and the
// override of WitherSkeleton, which also targets piglins.
func (b *skeletonState) registerGoals(m *Mob) {
	ai := m.AI
	if b.kind != "minecraft:wither_skeleton" && b.kind != "minecraft:parched" {
		ai.Goals.Add(2, &restrictSunGoal{})
		ai.Goals.Add(3, newFleeSunGoal(1))
	}
	ai.Goals.Add(3, newAvoidEntityTypesGoal(entityTypes{"minecraft:wolf"}, 6, 1, 1.2))
	ai.Goals.Add(5, newWaterAvoidingRandomStrollGoal(1))
	ai.Goals.Add(6, newLookAtPlayerGoal(8))
	ai.Goals.Add(6, newRandomLookAroundGoal())
	if b.kind == "minecraft:wither_skeleton" {
		ai.Targets.Add(3, newNearestAttackableTypesGoal(entityTypes{"minecraft:piglin", "minecraft:piglin_brute"}, true))
	}
	ai.Targets.Add(1, newHurtByTargetGoal())
	ai.Targets.Add(2, newNearestAttackableTargetGoal(nil, true))
	ai.Targets.Add(3, newNearestAttackableTypesGoal(entityTypes{"minecraft:iron_golem"}, true))
	turtles := newNearestAttackableTypesGoal(entityTypes{"minecraft:turtle"}, true)
	turtles.Selector = func(m *Mob, target world.Entity) bool {
		baby, ok := target.(interface{ Baby() bool })
		return ok && baby.Baby() && !pathWater(m.tx, cube.PosFromVec3(target.Position()))
	}
	ai.Targets.Add(3, turtles)
	b.reassessWeaponGoal(m)
}

// reassessWeaponGoal ports AbstractSkeleton.reassessWeaponGoal: a skeleton
// with a bow shoots, one without fights in melee.
func (b *skeletonState) reassessWeaponGoal(m *Mob) {
	ai := m.AI
	if b.weaponGoal != nil {
		old := b.weaponGoal
		ai.Goals.Remove(m, func(g Goal) bool { return g == old })
	}
	b.weaponSet, b.weaponBow = true, b.holdingBow()
	if b.weaponBow {
		hard, normal := 20, 40
		if b.kind == "minecraft:bogged" || b.kind == "minecraft:parched" {
			hard, normal = 50, 70
		}
		interval := normal
		if m.tx.World().Difficulty() == world.DifficultyHard {
			interval = hard
		}
		b.weaponGoal = newRangedBowAttackGoal(1, interval, 15)
	} else {
		b.weaponGoal = newMeleeAttackGoal(1.2, false)
	}
	ai.Goals.Add(4, b.weaponGoal)
}

func (b *skeletonState) holdingBow() bool {
	_, ok := b.main.Item().(item.Bow)
	return ok && !b.main.Empty()
}

func (b *skeletonState) usingItem() bool { return b.drawingBow }

func (b *skeletonState) ticksUsingItem() int { return b.useTicks }

func (b *skeletonState) startUsingItem(m *Mob) {
	if !b.drawingBow {
		b.drawingBow, b.useTicks = true, 0
		m.updateState()
	}
}

func (b *skeletonState) stopUsingItem(m *Mob) {
	if b.drawingBow {
		b.drawingBow, b.useTicks = false, 0
		m.updateState()
	}
}

func (b *skeletonState) headEmpty() bool { return b.head.Empty() }

// performRangedAttack ports AbstractSkeleton.performRangedAttack with the
// arrows of its kinds: strays slow, bogged poison and parched weaken.
func (b *skeletonState) performRangedAttack(m *Mob, target world.Entity, power float64) {
	pos := mgl64.Vec3{m.data.Pos[0], m.EyeY() - .1, m.data.Pos[2]}
	targetY := target.Position()[1] + target.H().Type().BBox(target).Height()/3
	d := mgl64.Vec3{target.Position()[0] - pos[0], targetY - pos[1], target.Position()[2] - pos[2]}
	d[1] += math.Hypot(d[0], d[2]) * .2
	vel := shootDirection(m, d, 1.6, rangedAttackUncertainty(m))
	id, _ := world.DifficultyID(m.tx.World().Difficulty())
	r := m.Random()
	damage := power*2 + float64(id)*.11 + .57425*(r.NextDouble()-r.NextDouble())
	opts := world.EntitySpawnOpts{Position: pos, Velocity: vel}
	var arrow *world.EntityHandle
	switch b.kind {
	case "minecraft:stray":
		arrow = NewTippedArrowWithDamage(opts, damage, m.Self, potion.Slowness())
	case "minecraft:bogged":
		arrow = NewTippedArrowWithDamage(opts, damage, m.Self, potion.Poison())
	case "minecraft:parched":
		arrow = NewTippedArrowWithDamage(opts, damage, m.Self, potion.LongWeakness())
	default:
		arrow = NewArrowWithDamage(opts, damage, m.Self)
	}
	e := m.tx.AddEntity(arrow)
	if b.kind == "minecraft:wither_skeleton" {
		if f, ok := e.(interface{ SetOnFire(time.Duration) }); ok {
			f.SetOnFire(100 * time.Second)
		}
	}
	m.tx.PlaySound(m.data.Pos, sound.Custom{Name: "entity.skeleton.shoot", Volume: 1, Pitch: 1 / (float64(r.NextFloat())*.4 + .8)})
}
