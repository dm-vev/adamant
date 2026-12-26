package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// mobBowUser is implemented by behaviours of mobs that draw a bow, as Java's
// RangedAttackMob holding a bow.
type mobBowUser interface {
	holdingBow() bool
	usingItem() bool
	startUsingItem(m *Mob)
	stopUsingItem(m *Mob)
	ticksUsingItem() int
	performRangedAttack(m *Mob, target world.Entity, power float64)
}

// RangedBowAttackGoal draws the bow of a mob at its target and strafes
// around it, ported from Java's RangedBowAttackGoal.
type rangedBowAttackGoal struct {
	goalFlags
	SpeedModifier     float64
	AttackIntervalMin int
	attackRadiusSqr   float64

	attackTime        int
	seeTime           int
	strafingClockwise bool
	strafingBackwards bool
	strafingTime      int
}

// NewRangedBowAttackGoal returns a RangedBowAttackGoal that shoots from at
// most attackRadius blocks away.
func newRangedBowAttackGoal(speedModifier float64, attackIntervalMin int, attackRadius float64) *rangedBowAttackGoal {
	return &rangedBowAttackGoal{goalFlags: goalFlags{GoalMove | GoalLook}, SpeedModifier: speedModifier, AttackIntervalMin: attackIntervalMin,
		attackRadiusSqr: attackRadius * attackRadius, attackTime: -1, strafingTime: -1}
}

func bowUser(m *Mob) mobBowUser {
	u, _ := m.Behaviour().(mobBowUser)
	return u
}

func (g *rangedBowAttackGoal) asRangedBowAttackGoal() *rangedBowAttackGoal { return g }

func (g *rangedBowAttackGoal) CanUse(m *Mob) bool {
	u := bowUser(m)
	return m.Target() != nil && u != nil && u.holdingBow()
}

func (g *rangedBowAttackGoal) CanContinueToUse(m *Mob) bool {
	u := bowUser(m)
	return (g.CanUse(m) || !m.AI.nav.IsDone()) && u != nil && u.holdingBow()
}

func (g *rangedBowAttackGoal) Start(m *Mob) { m.SetAggressive(true) }

func (g *rangedBowAttackGoal) Stop(m *Mob) {
	m.SetAggressive(false)
	g.seeTime, g.attackTime = 0, -1
	if u := bowUser(m); u != nil {
		u.stopUsingItem(m)
	}
}

func (g *rangedBowAttackGoal) RequiresUpdateEveryTick() bool { return true }

func (g *rangedBowAttackGoal) Tick(m *Mob) {
	target := m.Target()
	u := bowUser(m)
	if target == nil || u == nil {
		return
	}
	dist := m.DistanceToSqr(target)
	sight := m.HasLineOfSight(target)
	if sight != (g.seeTime > 0) {
		g.seeTime = 0
	}
	if sight {
		g.seeTime++
	} else {
		g.seeTime--
	}
	if dist <= g.attackRadiusSqr && g.seeTime >= 20 {
		m.AI.nav.Stop()
		g.strafingTime++
	} else {
		m.AI.nav.MoveToEntity(m, target, g.SpeedModifier)
		g.strafingTime = -1
	}
	r := m.Random()
	if g.strafingTime >= 20 {
		if r.NextFloat() < .3 {
			g.strafingClockwise = !g.strafingClockwise
		}
		if r.NextFloat() < .3 {
			g.strafingBackwards = !g.strafingBackwards
		}
		g.strafingTime = 0
	}
	if g.strafingTime > -1 {
		if dist > g.attackRadiusSqr*.75 {
			g.strafingBackwards = false
		} else if dist < g.attackRadiusSqr*.25 {
			g.strafingBackwards = true
		}
		forwards, right := .5, -.5
		if g.strafingBackwards {
			forwards = -.5
		}
		if g.strafingClockwise {
			right = .5
		}
		m.AI.move.Strafe(forwards, right)
		m.LookAt(target, 30, 30)
	} else {
		m.AI.look.SetLookAtEntityWith(target, 30, 30)
	}
	if u.usingItem() {
		if !sight && g.seeTime < -60 {
			u.stopUsingItem(m)
		} else if sight {
			if pull := u.ticksUsingItem(); pull >= 20 {
				u.stopUsingItem(m)
				u.performRangedAttack(m, target, bowPowerForTime(pull))
				g.attackTime = g.AttackIntervalMin
			}
		}
	} else if g.attackTime--; g.attackTime <= 0 && g.seeTime >= -60 {
		u.startUsingItem(m)
	}
}

// bowPowerForTime ports BowItem.getPowerForTime.
func bowPowerForTime(ticks int) float64 {
	f := float64(ticks) / 20
	f = (f*f + f*2) / 3
	return math.Min(f, 1)
}

// shootDirection returns the velocity a mob shoots a projectile at, ported
// from Projectile.getMovementToShoot: the direction spread by the
// uncertainty, scaled by pow.
func shootDirection(m *Mob, d mgl64.Vec3, pow, uncertainty float64) mgl64.Vec3 {
	if d.Len() == 0 {
		return mgl64.Vec3{}
	}
	r := m.Random()
	spread := .0172275 * uncertainty
	triangle := func() float64 { return spread * (r.NextDouble() - r.NextDouble()) }
	return d.Normalize().Add(mgl64.Vec3{triangle(), triangle(), triangle()}).Mul(pow)
}

// rangedAttackUncertainty ports RangedAttackMob.rangedAttackUncertainty:
// mobs aim better on higher difficulties.
func rangedAttackUncertainty(m *Mob) float64 {
	id, _ := world.DifficultyID(m.tx.World().Difficulty())
	return float64(14 - id*4)
}

// AvoidEntityGoal walks a mob away from entities it fears, ported from
// Java's AvoidEntityGoal.
type avoidEntityGoal struct {
	goalFlags
	IsType func(world.Entity) bool
	// Types, if set, holds every type IsType may select.
	Types       entityTypes
	Predicate   func(world.Entity) bool
	MaxDist     float64
	WalkSpeed   float64
	SprintSpeed float64

	toAvoid *world.EntityHandle
	path    *mobPath
}

// NewAvoidEntityGoal returns an AvoidEntityGoal for the entities isType
// selects within maxDist blocks.
func newAvoidEntityGoal(isType func(world.Entity) bool, maxDist, walkSpeed, sprintSpeed float64) *avoidEntityGoal {
	return &avoidEntityGoal{goalFlags: goalFlags{GoalMove}, IsType: isType, MaxDist: maxDist, WalkSpeed: walkSpeed, SprintSpeed: sprintSpeed}
}

// NewAvoidEntityTypesGoal returns an AvoidEntityGoal for the entities of
// types within maxDist blocks.
func newAvoidEntityTypesGoal(types entityTypes, maxDist, walkSpeed, sprintSpeed float64) *avoidEntityGoal {
	g := newAvoidEntityGoal(types.is, maxDist, walkSpeed, sprintSpeed)
	g.Types = types
	return g
}

func (g *avoidEntityGoal) CanUse(m *Mob) bool {
	c := forCombat()
	c.rangeLimit = g.MaxDist
	c.excludeCreative = true
	c.pred = g.Predicate
	box := m.BBox().GrowVec3(mgl64.Vec3{g.MaxDist, 3, g.MaxDist})
	var avoid world.Entity
	bestDist := -1.0
	if len(g.Types) > 0 {
		for e := range m.tx.EntitiesOfTypesWithin(box, g.Types) {
			if !g.IsType(e) || !c.test(m, e) {
				continue
			}
			if d := e.Position().Sub(m.data.Pos).LenSqr(); bestDist == -1 || d < bestDist {
				avoid, bestDist = e, d
			}
		}
	} else {
		for e := range m.tx.EntitiesWithin(box) {
			if !g.IsType(e) || !c.test(m, e) {
				continue
			}
			if d := e.Position().Sub(m.data.Pos).LenSqr(); bestDist == -1 || d < bestDist {
				avoid, bestDist = e, d
			}
		}
	}
	if avoid == nil {
		return false
	}
	pos, ok := defaultRandomPosAway(m, 16, 7, avoid.Position())
	if !ok || avoid.Position().Sub(pos).LenSqr() < avoid.Position().Sub(m.data.Pos).LenSqr() {
		return false
	}
	g.path = m.AI.nav.CreatePath(m, cube.PosFromVec3(pos), 0)
	if g.path == nil {
		return false
	}
	g.toAvoid = avoid.H()
	return true
}

func (g *avoidEntityGoal) CanContinueToUse(m *Mob) bool { return !m.AI.nav.IsDone() }

func (g *avoidEntityGoal) Start(m *Mob) { m.AI.nav.MoveTo(m, g.path, g.WalkSpeed) }

func (g *avoidEntityGoal) Stop(*Mob) { g.toAvoid = nil }

func (g *avoidEntityGoal) Tick(m *Mob) {
	if g.toAvoid == nil {
		m.AI.nav.SetSpeedModifier(g.WalkSpeed)
		return
	}
	avoid, ok := g.toAvoid.Entity(m.tx)
	if ok && m.DistanceToSqr(avoid) < 49 {
		m.AI.nav.SetSpeedModifier(g.SprintSpeed)
	} else {
		m.AI.nav.SetSpeedModifier(g.WalkSpeed)
	}
}

// mobHeadEquipment is implemented by behaviours of mobs that wear something
// on their head, which keeps the sun off undead.
type mobHeadEquipment interface {
	headEmpty() bool
}

func headEmpty(m *Mob) bool {
	if h, ok := m.Behaviour().(mobHeadEquipment); ok {
		return h.headEmpty()
	}
	return true
}

// RestrictSunGoal keeps the paths of a mob in the shade by day, ported from
// Java's RestrictSunGoal.
type restrictSunGoal struct{ goalFlags }

func (g *restrictSunGoal) CanUse(m *Mob) bool { return brightOutside(m.tx) && headEmpty(m) }

func (g *restrictSunGoal) Start(m *Mob) { m.AI.nav.AvoidSun = true }

func (g *restrictSunGoal) Stop(m *Mob) { m.AI.nav.AvoidSun = false }

// FleeSunGoal walks a burning mob into the shade, ported from Java's
// FleeSunGoal.
type fleeSunGoal struct {
	goalFlags
	SpeedModifier float64
	wanted        mgl64.Vec3
}

// NewFleeSunGoal returns a FleeSunGoal.
func newFleeSunGoal(speedModifier float64) *fleeSunGoal {
	return &fleeSunGoal{goalFlags: goalFlags{GoalMove}, SpeedModifier: speedModifier}
}

func (g *fleeSunGoal) CanUse(m *Mob) bool {
	if m.Target() != nil || !brightOutside(m.tx) || m.OnFireDuration() <= 0 || !canSeeSky(m.tx, m.BlockPos()) || !headEmpty(m) {
		return false
	}
	pos, ok := g.hidePos(m)
	if ok {
		g.wanted = pos
	}
	return ok
}

func (g *fleeSunGoal) hidePos(m *Mob) (mgl64.Vec3, bool) {
	r := m.Random()
	origin := m.BlockPos()
	for range 10 {
		pos := origin.Add(cube.Pos{int(r.NextInt(20)) - 10, int(r.NextInt(6)) - 3, int(r.NextInt(20)) - 10})
		if !canSeeSky(m.tx, pos) && m.walkTargetValue(pos) < 0 {
			return mgl64.Vec3{float64(pos.X()) + .5, float64(pos.Y()), float64(pos.Z()) + .5}, true
		}
	}
	return mgl64.Vec3{}, false
}

func (g *fleeSunGoal) CanContinueToUse(m *Mob) bool { return !m.AI.nav.IsDone() }

func (g *fleeSunGoal) Start(m *Mob) {
	m.AI.nav.MoveToPos(m, g.wanted[0], g.wanted[1], g.wanted[2], g.SpeedModifier)
}

// RangedAttackGoal makes a mob attack its target from a distance at an
// interval, ported from Java's RangedAttackGoal.
type rangedAttackGoal struct {
	goalFlags
	SpeedModifier                        float64
	AttackIntervalMin, AttackIntervalMax int
	AttackRadius                         float64
	// Perform attacks the target with a power from 0.1 to 1 that grows with
	// its distance.
	Perform func(m *Mob, target world.Entity, power float64)

	target     *world.EntityHandle
	attackTime int
	seeTime    int
}

// NewRangedAttackGoal returns a RangedAttackGoal attacking every interval
// ticks within radius blocks.
func newRangedAttackGoal(speedModifier float64, interval int, radius float64, perform func(m *Mob, target world.Entity, power float64)) *rangedAttackGoal {
	return &rangedAttackGoal{goalFlags: goalFlags{GoalMove | GoalLook}, SpeedModifier: speedModifier, AttackIntervalMin: interval, AttackIntervalMax: interval,
		AttackRadius: radius, Perform: perform, attackTime: -1}
}

func (g *rangedAttackGoal) asRangedAttackGoal() *rangedAttackGoal { return g }

func (g *rangedAttackGoal) CanUse(m *Mob) bool {
	target := m.Target()
	if target == nil || !entityAlive(target) {
		return false
	}
	g.target = target.H()
	return true
}

func (g *rangedAttackGoal) CanContinueToUse(m *Mob) bool {
	if g.CanUse(m) {
		return true
	}
	if g.target == nil {
		return false
	}
	t, ok := g.target.Entity(m.tx)
	return ok && entityAlive(t) && !m.AI.nav.IsDone()
}

func (g *rangedAttackGoal) Stop(*Mob) { g.target, g.seeTime, g.attackTime = nil, 0, -1 }

func (g *rangedAttackGoal) RequiresUpdateEveryTick() bool { return true }

func (g *rangedAttackGoal) Tick(m *Mob) {
	if g.target == nil {
		return
	}
	target, ok := g.target.Entity(m.tx)
	if !ok {
		return
	}
	distSqr := m.DistanceToSqr(target)
	sight := m.HasLineOfSight(target)
	if sight {
		g.seeTime++
	} else {
		g.seeTime = 0
	}
	if distSqr <= g.AttackRadius*g.AttackRadius && g.seeTime >= 5 {
		m.AI.nav.Stop()
	} else {
		m.AI.nav.MoveToEntity(m, target, g.SpeedModifier)
	}
	m.AI.look.SetLookAtEntityWith(target, 30, 30)
	span := float64(g.AttackIntervalMax - g.AttackIntervalMin)
	radius := g.AttackRadius
	if radius <= 0 {
		radius = 1
	}
	if g.attackTime--; g.attackTime == 0 {
		if !sight {
			return
		}
		dist := math.Sqrt(distSqr) / radius
		g.Perform(m, target, math.Max(.1, math.Min(dist, 1)))
		g.attackTime = int(math.Floor(dist*span)) + g.AttackIntervalMin
	} else if g.attackTime < 0 {
		g.attackTime = int(math.Floor(float64(g.AttackIntervalMin) + math.Sqrt(distSqr)/radius*span))
	}
}
