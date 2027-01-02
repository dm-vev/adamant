package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

// holdGroundAttackGoal ports Raider.HoldGroundAttackGoal: a patrolling
// raider spotted by a target holds its ground until the target comes close,
// then the whole patrol attacks.
type holdGroundAttackGoal struct {
	goalFlags
	hostileRadiusSqr float64
}

func (g *holdGroundAttackGoal) CanUse(m *Mob) bool {
	b := raiderOf(m)
	if b.raid(m) != nil || !b.patrolling || m.Target() == nil || m.Aggressive() {
		return false
	}
	attacker, _ := m.LastHurtBy()
	return attacker == nil || !isPlayerEntity(attacker)
}

// nearbyRaiders returns the raiders within eight blocks of the mob.
func nearbyRaiders(m *Mob) []*Mob {
	var out []*Mob
	for e := range m.tx.EntitiesWithin(m.BBox().Grow(8)) {
		if e.H() == m.H() || !isRaiderEntity(e) || !entityAlive(e) || spectator(e) {
			continue
		}
		if other, ok := mobOf(e); ok {
			out = append(out, other)
		}
	}
	return out
}

func (g *holdGroundAttackGoal) Start(m *Mob) {
	m.AI.nav.Stop()
	for _, other := range nearbyRaiders(m) {
		other.SetTarget(m.Target())
	}
}

func (g *holdGroundAttackGoal) Stop(m *Mob) {
	target := m.Target()
	if target == nil {
		return
	}
	for _, other := range nearbyRaiders(m) {
		other.SetTarget(target)
		other.SetAggressive(true)
	}
	m.SetAggressive(true)
}

func (g *holdGroundAttackGoal) RequiresUpdateEveryTick() bool { return true }

func (g *holdGroundAttackGoal) Tick(m *Mob) {
	target := m.Target()
	if target == nil {
		return
	}
	if m.DistanceToSqr(target) > g.hostileRadiusSqr {
		m.AI.look.SetLookAtEntityWith(target, 30, 30)
	} else {
		m.SetAggressive(true)
	}
}

// openDoorGoal ports Java's OpenDoorGoal without closing the door after:
// a mob opens the wooden door it walks into.
type openDoorGoal struct {
	goalFlags
	door doorInteract
	// raidOnly limits the goal to raids, as AbstractIllager.RaiderOpenDoorGoal.
	raidOnly bool
}

func (g *openDoorGoal) CanUse(m *Mob) bool {
	if g.raidOnly && raiderOf(m).activeRaid(m) == nil {
		return false
	}
	return g.door.find(m)
}

func (g *openDoorGoal) CanContinueToUse(*Mob) bool { return false }

func (g *openDoorGoal) Start(m *Mob) {
	g.door.start(m)
	setDoorOpen(m.tx, g.door.pos, true)
}

func (g *openDoorGoal) Tick(m *Mob) { g.door.tick(m) }

// pillager returns the hostile state of a pillager holding a crossbow.
func (b *illagerState) holdingCrossbow() bool {
	_, ok := b.main.Item().(item.Crossbow)
	return ok
}

// registerPillagerGoals ports Pillager.registerGoals.
func registerPillagerGoals(m *Mob, b *illagerState) {
	ai := m.AI
	registerRaiderGoals(m)
	ai.Goals.Add(0, newFloatGoal(m))
	ai.Goals.Add(1, newAvoidEntityTypesGoal(entityTypes{"minecraft:creaking"}, 8, 1, 1.2))
	ai.Goals.Add(2, &holdGroundAttackGoal{goalFlags: goalFlags{GoalMove | GoalLook}, hostileRadiusSqr: 100})
	ai.Goals.Add(3, &rangedCrossbowAttackGoal{goalFlags: goalFlags{GoalMove | GoalLook}, speedModifier: 1, attackRadiusSqr: 64})
	ai.Goals.Add(8, newRandomStrollGoal(.6))
	lookPlayer := newLookAtPlayerGoal(15)
	lookPlayer.Probability = 1
	ai.Goals.Add(9, lookPlayer)
	lookMob := newLookAtPlayerGoal(15)
	lookMob.IsType = isMobEntity
	ai.Goals.Add(10, lookMob)
	ai.Targets.Add(1, raiderHurtByTarget())
	ai.Targets.Add(2, newNearestAttackableTargetGoal(nil, true))
	ai.Targets.Add(3, newNearestAttackableTypesGoal(villagerTypes, false))
	ai.Targets.Add(3, newNearestAttackableTypesGoal(entityTypes{"minecraft:iron_golem"}, true))
}

// isMobEntity reports if an entity is a mob, as Java's Mob class: a living
// entity other than a player or armour stand.
func isMobEntity(e world.Entity) bool {
	_, living := e.(Living)
	switch e.H().Type().EncodeEntity() {
	case "minecraft:player", "minecraft:armor_stand":
		return false
	}
	return living
}

// crossbowState is the state of RangedCrossbowAttackGoal.CrossbowState.
type crossbowState uint8

const (
	crossbowUncharged crossbowState = iota
	crossbowCharging
	crossbowCharged
	crossbowReady
)

// rangedCrossbowAttackGoal ports Java's RangedCrossbowAttackGoal: a pillager
// walks within eight blocks of its target, loads its crossbow, waits a
// second or two and shoots.
type rangedCrossbowAttackGoal struct {
	goalFlags
	speedModifier   float64
	attackRadiusSqr float64

	state          crossbowState
	seeTime        int
	attackDelay    int
	updatePathWait int
	chargeTicks    int
}

func (g *rangedCrossbowAttackGoal) validTarget(m *Mob) bool {
	t := m.Target()
	return t != nil && entityAlive(t)
}

func (g *rangedCrossbowAttackGoal) CanUse(m *Mob) bool {
	return g.validTarget(m) && illagerOf(m).holdingCrossbow()
}

func (g *rangedCrossbowAttackGoal) CanContinueToUse(m *Mob) bool {
	return g.validTarget(m) && (g.CanUse(m) || !m.AI.nav.IsDone()) && illagerOf(m).holdingCrossbow()
}

func (g *rangedCrossbowAttackGoal) Stop(m *Mob) {
	m.SetAggressive(false)
	m.SetTarget(nil)
	g.seeTime = 0
	b := illagerOf(m)
	if b.chargingCrossbow || b.crossbowCharged {
		b.setCrossbow(m, false, false)
	}
	g.state = crossbowUncharged
}

func (g *rangedCrossbowAttackGoal) RequiresUpdateEveryTick() bool { return true }

// crossbowChargeDuration ports CrossbowItem.getChargeDuration: a second and
// a quarter, a quarter second less per level of Quick Charge.
func crossbowChargeDuration(stack item.Stack) int {
	ticks := 25
	if e, ok := stack.Enchantment(enchantment.QuickCharge); ok {
		ticks -= 5 * e.Level()
	}
	return max(ticks, 0)
}

func (g *rangedCrossbowAttackGoal) Tick(m *Mob) {
	target := m.Target()
	if target == nil {
		return
	}
	b := illagerOf(m)
	sight := m.HasLineOfSight(target)
	if sight != (g.seeTime > 0) {
		g.seeTime = 0
	}
	if sight {
		g.seeTime++
	} else {
		g.seeTime--
	}
	dist := m.DistanceToSqr(target)
	needsToMove := (dist > g.attackRadiusSqr || g.seeTime < 5) && g.attackDelay == 0
	if needsToMove {
		if g.updatePathWait--; g.updatePathWait <= 0 {
			speed := g.speedModifier
			if g.state != crossbowUncharged {
				speed *= .5
			}
			m.AI.nav.MoveToEntity(m, target, speed)
			// PATHFINDING_DELAY_RANGE: one to two seconds.
			g.updatePathWait = 20 + int(m.Random().NextInt(21))
		}
	} else {
		g.updatePathWait = 0
		m.AI.nav.Stop()
	}
	m.AI.look.SetLookAtEntityWith(target, 30, 30)
	switch g.state {
	case crossbowUncharged:
		if !needsToMove {
			g.state, g.chargeTicks = crossbowCharging, 0
			b.setCrossbow(m, true, false)
		}
	case crossbowCharging:
		g.chargeTicks++
		duration := crossbowChargeDuration(b.main)
		switch g.chargeTicks {
		case duration/5 + 1:
			m.tx.PlaySound(m.data.Pos, sound.Custom{Name: "item.crossbow.loading_start", Volume: .5, Pitch: 1})
		case duration/2 + 1:
			m.tx.PlaySound(m.data.Pos, sound.Custom{Name: "item.crossbow.loading_middle", Volume: .5, Pitch: 1})
		}
		if g.chargeTicks >= duration {
			r := m.Random()
			m.tx.PlaySound(m.data.Pos, sound.Custom{Name: "item.crossbow.loading_end", Volume: 1, Pitch: 1/(float64(r.NextFloat())*.5+1) + .2})
			g.state = crossbowCharged
			g.attackDelay = 20 + int(r.NextInt(20))
			b.setCrossbow(m, false, true)
		}
	case crossbowCharged:
		if g.attackDelay--; g.attackDelay == 0 {
			g.state = crossbowReady
		}
	case crossbowReady:
		if sight {
			b.performCrossbowAttack(m, target)
			b.setCrossbow(m, false, false)
			g.state = crossbowUncharged
		}
	}
}

// setCrossbow sets whether the pillager loads its crossbow and whether it
// holds it loaded.
func (b *illagerState) setCrossbow(m *Mob, charging, charged bool) {
	if b.chargingCrossbow != charging || b.crossbowCharged != charged {
		b.chargingCrossbow, b.crossbowCharged = charging, charged
		m.updateState()
	}
}

// performCrossbowAttack ports CrossbowAttackMob.performCrossbowAttack for a
// pillager: an arrow aimed a little above the target, at a power of 1.6.
func (b *illagerState) performCrossbowAttack(m *Mob, target world.Entity) {
	pos := mgl64.Vec3{m.data.Pos[0], m.EyeY() - .1, m.data.Pos[2]}
	tp := target.Position()
	xd, zd := tp[0]-m.data.Pos[0], tp[2]-m.data.Pos[2]
	yd := tp[1] + target.H().Type().BBox(target).Height()/3 - pos[1] + math.Hypot(xd, zd)*.2
	vel := shootDirection(m, mgl64.Vec3{xd, yd, zd}, 1.6, rangedAttackUncertainty(m))
	m.tx.AddEntity(NewArrowWithDamage(world.EntitySpawnOpts{Position: pos, Velocity: vel}, 2, m.Self))
	m.tx.PlaySound(m.data.Pos, sound.Custom{Name: "item.crossbow.shoot", Volume: 1, Pitch: 1})
	m.AI.noActionTime = 0
}

// registerVindicatorGoals ports Vindicator.registerGoals.
func registerVindicatorGoals(m *Mob, b *illagerState) {
	ai := m.AI
	registerRaiderGoals(m)
	ai.Goals.Add(0, newFloatGoal(m))
	ai.Goals.Add(1, newAvoidEntityTypesGoal(entityTypes{"minecraft:creaking"}, 8, 1, 1.2))
	breakDoor := newBreakDoorGoal(func(d world.Difficulty) bool {
		return d == world.DifficultyNormal || d == world.DifficultyHard
	})
	ai.Goals.Add(2, &vindicatorBreakDoorGoal{breakDoorGoal: breakDoor})
	ai.Goals.Add(3, &openDoorGoal{raidOnly: true})
	ai.Goals.Add(4, &holdGroundAttackGoal{goalFlags: goalFlags{GoalMove | GoalLook}, hostileRadiusSqr: 100})
	ai.Goals.Add(5, newMeleeAttackGoal(1, false))
	ai.Targets.Add(1, raiderHurtByTarget())
	ai.Targets.Add(2, newNearestAttackableTargetGoal(nil, true))
	ai.Targets.Add(3, newNearestAttackableTypesGoal(villagerTypes, true))
	ai.Targets.Add(3, newNearestAttackableTypesGoal(entityTypes{"minecraft:iron_golem"}, true))
	johnny := newNearestAttackableTargetGoal(func(e world.Entity) bool { _, ok := e.(Living); return ok }, true)
	johnny.RandomInterval = 0
	johnny.mustReach = true
	ai.Targets.Add(4, &vindicatorJohnnyAttackGoal{nearestAttackableTargetGoal: johnny})
	ai.Goals.Add(8, newRandomStrollGoal(.6))
	lookPlayer := newLookAtPlayerGoal(3)
	lookPlayer.Probability = 1
	ai.Goals.Add(9, lookPlayer)
	lookMob := newLookAtPlayerGoal(8)
	lookMob.IsType = isMobEntity
	ai.Goals.Add(10, lookMob)
}

// vindicatorBreakDoorGoal ports Vindicator.VindicatorBreakDoorGoal: in raids
// vindicators break wooden doors on normal and hard.
type vindicatorBreakDoorGoal struct{ *breakDoorGoal }

func (g *vindicatorBreakDoorGoal) Flags() GoalFlag { return GoalMove }

func (g *vindicatorBreakDoorGoal) CanUse(m *Mob) bool {
	return raiderOf(m).activeRaid(m) != nil && m.Random().NextInt(int32(reducedTickDelay(10))) == 0 && g.breakDoorGoal.CanUse(m)
}

func (g *vindicatorBreakDoorGoal) CanContinueToUse(m *Mob) bool {
	return raiderOf(m).activeRaid(m) != nil && g.breakDoorGoal.CanContinueToUse(m)
}

func (g *vindicatorBreakDoorGoal) Start(m *Mob) {
	g.breakDoorGoal.Start(m)
	m.AI.noActionTime = 0
}

// vindicatorJohnnyAttackGoal ports Vindicator.VindicatorJohnnyAttackGoal: a
// vindicator named Johnny attacks every living thing.
type vindicatorJohnnyAttackGoal struct{ *nearestAttackableTargetGoal }

func (g *vindicatorJohnnyAttackGoal) CanUse(m *Mob) bool {
	return illagerOf(m).isJohnny(m) && g.nearestAttackableTargetGoal.CanUse(m)
}

func (g *vindicatorJohnnyAttackGoal) Start(m *Mob) {
	g.nearestAttackableTargetGoal.Start(m)
	m.AI.noActionTime = 0
}

// isJohnny reports if the vindicator is Johnny, by its name or the Johnny
// tag Java saves.
func (b *illagerState) isJohnny(m *Mob) bool { return b.johnny || m.data.Name == "Johnny" }
