package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// dolphinSwimToTreasureGoal ports DolphinSwimToTreasureGoal: a dolphin fed a
// fish leads the way to the nearest ocean ruin or shipwreck within 50
// chunks.
type dolphinSwimToTreasureGoal struct {
	goalFlags
	dolphin *oceanWildlifeBehaviour
	stuck   bool
}

func (g *dolphinSwimToTreasureGoal) IsInterruptable() bool { return false }

func (g *dolphinSwimToTreasureGoal) CanUse(*Mob) bool {
	return g.dolphin.gotFish && g.dolphin.air >= 100
}

func (g *dolphinSwimToTreasureGoal) reached(m *Mob) bool {
	b := g.dolphin
	pos := cube.PosFromVec3(mgl64.Vec3{float64(b.treasureX), m.data.Pos[1], float64(b.treasureZ)})
	return pos.Vec3Centre().Sub(m.data.Pos).LenSqr() < 16
}

func (g *dolphinSwimToTreasureGoal) CanContinueToUse(m *Mob) bool {
	b := g.dolphin
	return b.hasTreasure && !g.reached(m) && !g.stuck && b.air >= 100
}

func (g *dolphinSwimToTreasureGoal) Start(m *Mob) {
	b := g.dolphin
	g.stuck = false
	m.AI.nav.Stop()
	if target, found, _ := m.tx.World().FindNearestMapFeature("#minecraft:dolphin_located", m.BlockPos(), 50, false); found {
		b.treasureX, b.treasureY, b.treasureZ = target.Position.X(), target.Position.Y(), target.Position.Z()
		b.hasTreasure = true
	} else {
		g.stuck = true
	}
}

func (g *dolphinSwimToTreasureGoal) Stop(m *Mob) {
	b := g.dolphin
	if !b.hasTreasure || g.reached(m) || g.stuck {
		b.gotFish = false
	}
}

func (g *dolphinSwimToTreasureGoal) Tick(m *Mob) {
	b := g.dolphin
	if !b.hasTreasure {
		return
	}
	// Dolphin.closeToNextPos.
	target, ok := m.AI.nav.TargetPos()
	close := ok && target.Vec3Centre().Sub(m.data.Pos).LenSqr() < 144
	if !close && !m.AI.nav.IsDone() {
		return
	}
	treasure := cube.Pos{b.treasureX, b.treasureY, b.treasureZ}.Vec3Centre()
	next, found := defaultRandomPosTowards(m, 16, 1, treasure, math.Pi/8)
	if !found {
		next, found = defaultRandomPosTowards(m, 8, 4, treasure, math.Pi/2)
	}
	if found {
		if p := cube.PosFromVec3(next); !pathWater(m.tx, p) || !pathfindableWater(m, p) {
			next, found = defaultRandomPosTowards(m, 8, 5, treasure, math.Pi/2)
		}
	}
	if !found {
		g.stuck = true
		return
	}
	m.AI.look.SetLookAtWith(next[0], next[1], next[2], m.AI.MaxHeadYaw+20, m.AI.MaxHeadPitch)
	m.AI.nav.MoveToPos(m, next[0], next[1], next[2], 1.3)
}

// dolphinSwimWithPlayerGoal ports DolphinSwimWithPlayerGoal: a dolphin swims
// alongside a swimming player within ten blocks. Bedrock has no Dolphin's
// Grace for it to give, and its clients swim at their own speed.
type dolphinSwimWithPlayerGoal struct {
	goalFlags
	speed  float64
	player *world.EntityHandle
}

func swimming(e world.Entity) bool {
	s, ok := e.(interface{ Swimming() bool })
	return ok && s.Swimming()
}

func (g *dolphinSwimWithPlayerGoal) CanUse(m *Mob) bool {
	c := forNonCombat()
	c.rangeLimit, c.ignoreSight = 10, true
	p := nearestPlayer(m, c)
	if p == nil {
		return false
	}
	g.player = p.H()
	return swimming(p) && m.Target() != p
}

func (g *dolphinSwimWithPlayerGoal) CanContinueToUse(m *Mob) bool {
	p, ok := g.player.Entity(m.tx)
	return ok && swimming(p) && m.DistanceToSqr(p) < 256
}

func (g *dolphinSwimWithPlayerGoal) Stop(m *Mob) {
	g.player = nil
	m.AI.nav.Stop()
}

func (g *dolphinSwimWithPlayerGoal) Tick(m *Mob) {
	p, ok := g.player.Entity(m.tx)
	if !ok {
		return
	}
	m.AI.look.SetLookAtEntityWith(p, m.AI.MaxHeadYaw+20, m.AI.MaxHeadPitch)
	if m.DistanceToSqr(p) < 6.25 {
		m.AI.nav.Stop()
	} else {
		m.AI.nav.MoveToEntity(m, p, g.speed)
	}
}

// followPlayerRiddenEntityGoal ports FollowPlayerRiddenEntityGoal: a mob
// swims behind a boat a player steers within five blocks, then ahead of it.
type followPlayerRiddenEntityGoal struct {
	goalFlags
	isType           func(world.Entity) bool
	following        *world.EntityHandle
	timeToRecalcPath int
	ahead            bool
}

// steeredVehicle returns the player steering a vehicle, if any, as
// Entity.getControllingPassenger.
func steeredVehicle(tx *world.Tx, vehicle world.Entity) world.Entity {
	e, ok := vehicle.(interface{ Behaviour() Behaviour })
	if !ok {
		return nil
	}
	driver, ok := e.Behaviour().(interface{ Passenger() *world.EntityHandle })
	if !ok || driver.Passenger() == nil {
		return nil
	}
	if p, ok := driver.Passenger().Entity(tx); ok && isPlayerEntity(p) {
		return p
	}
	return nil
}

// movedRecently ports Entity.hasMovedHorizontallyRecently for a player
// riding a vehicle.
func movedRecently(tx *world.Tx, player world.Entity) bool {
	r, ok := player.(interface{ Riding() *world.EntityHandle })
	if !ok || r.Riding() == nil {
		return false
	}
	vehicle, ok := r.Riding().Entity(tx)
	if !ok {
		return false
	}
	v, ok := vehicle.(interface{ Velocity() mgl64.Vec3 })
	return ok && math.Hypot(v.Velocity()[0], v.Velocity()[2]) > 1e-5
}

func (g *followPlayerRiddenEntityGoal) CanUse(m *Mob) bool {
	if g.following != nil {
		if p, ok := g.following.Entity(m.tx); ok && movedRecently(m.tx, p) {
			return true
		}
	}
	for e := range m.tx.EntitiesWithin(m.BBox().Grow(5)) {
		if !g.isType(e) {
			continue
		}
		if p := steeredVehicle(m.tx, e); p != nil && movedRecently(m.tx, p) {
			return true
		}
	}
	return false
}

func (g *followPlayerRiddenEntityGoal) CanContinueToUse(m *Mob) bool {
	if g.following == nil {
		return false
	}
	p, ok := g.following.Entity(m.tx)
	return ok && movedRecently(m.tx, p)
}

func (g *followPlayerRiddenEntityGoal) Start(m *Mob) {
	for e := range m.tx.EntitiesWithin(m.BBox().Grow(5)) {
		if !g.isType(e) {
			continue
		}
		if p := steeredVehicle(m.tx, e); p != nil {
			g.following = p.H()
			break
		}
	}
	g.timeToRecalcPath, g.ahead = 0, false
}

func (g *followPlayerRiddenEntityGoal) Stop(*Mob) { g.following = nil }

func (g *followPlayerRiddenEntityGoal) Tick(m *Mob) {
	p, ok := g.following.Entity(m.tx)
	if !ok {
		return
	}
	speed := float64(float32(.015))
	if g.ahead {
		speed = float64(float32(.01))
	}
	m.AI.moveRelative(m, speed, mgl64.Vec3{m.AI.xxa, m.AI.yya, m.AI.zza})
	m.AI.moveSelf(m, m.data.Vel)
	if g.timeToRecalcPath--; g.timeToRecalcPath > 0 {
		return
	}
	g.timeToRecalcPath = adjustedTickDelay(g, 10)
	pos := cube.PosFromVec3(p.Position())
	facing := (cube.Rotation{p.Rotation().Yaw(), 0}).Direction()
	if !g.ahead {
		behind := pos.Side(facing.Opposite().Face()).Sub(cube.Pos{0, 1, 0})
		m.AI.nav.MoveToPos(m, float64(behind.X()), float64(behind.Y()), float64(behind.Z()), 1)
		if p.Position().Sub(m.data.Pos).Len() < 4 {
			g.timeToRecalcPath, g.ahead = 0, true
		}
		return
	}
	step := facing.Face()
	goTo := pos
	for range 10 {
		goTo = goTo.Side(step)
	}
	m.AI.nav.MoveToPos(m, float64(goTo.X()), float64(goTo.Y()-1), float64(goTo.Z()), 1)
	if p.Position().Sub(m.data.Pos).Len() > 12 {
		g.timeToRecalcPath, g.ahead = 0, false
	}
}
