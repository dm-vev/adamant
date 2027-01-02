package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// FloatGoal makes a mob swim up in water and lava, ported from Java's
// FloatGoal.
type floatGoal struct{ goalFlags }

// NewFloatGoal returns a FloatGoal and lets the navigation of the mob path
// across water.
func newFloatGoal(m *Mob) *floatGoal {
	m.AI.nav.SetCanFloat(true)
	return &floatGoal{goalFlags{GoalJump}}
}

func (g *floatGoal) CanUse(m *Mob) bool {
	return m.AI.waterHeight > m.FluidJumpThreshold() || m.InLava()
}

func (g *floatGoal) RequiresUpdateEveryTick() bool { return true }

func (g *floatGoal) Tick(m *Mob) {
	if m.Random().NextFloat() < .8 {
		m.AI.jump.Jump()
	}
}

// RandomStrollGoal walks a mob to random positions now and then, ported from
// Java's RandomStrollGoal. With AvoidWater set, it is a
// WaterAvoidingRandomStrollGoal.
type randomStrollGoal struct {
	goalFlags
	SpeedModifier     float64
	Interval          int
	CheckNoActionTime bool
	// AvoidWater prefers positions on land, leaving water with a chance of
	// Probability to walk anywhere, as WaterAvoidingRandomStrollGoal.
	AvoidWater  bool
	Probability float64
	// Position overrides where the goal walks to.
	Position func(m *Mob) (mgl64.Vec3, bool)

	wanted       mgl64.Vec3
	forceTrigger bool
}

// NewRandomStrollGoal returns a RandomStrollGoal with the interval of 120
// ticks of Java.
func newRandomStrollGoal(speedModifier float64) *randomStrollGoal {
	return &randomStrollGoal{goalFlags: goalFlags{GoalMove}, SpeedModifier: speedModifier, Interval: 120, CheckNoActionTime: true}
}

// NewWaterAvoidingRandomStrollGoal returns a WaterAvoidingRandomStrollGoal.
func newWaterAvoidingRandomStrollGoal(speedModifier float64) *randomStrollGoal {
	g := newRandomStrollGoal(speedModifier)
	g.AvoidWater, g.Probability = true, .001
	return g
}

func (g *randomStrollGoal) CanUse(m *Mob) bool {
	if !g.forceTrigger {
		if g.CheckNoActionTime && m.NoActionTime() >= 100 {
			return false
		}
		if m.Random().NextInt(int32(reducedTickDelay(g.Interval))) != 0 {
			return false
		}
	}
	pos, ok := g.position(m)
	if !ok {
		return false
	}
	g.wanted, g.forceTrigger = pos, false
	return true
}

func (g *randomStrollGoal) position(m *Mob) (mgl64.Vec3, bool) {
	if g.Position != nil {
		return g.Position(m)
	}
	if !g.AvoidWater {
		return defaultRandomPos(m, 10, 7)
	}
	if m.InWater() {
		if pos, ok := landRandomPos(m, 15, 7); ok {
			return pos, true
		}
		return defaultRandomPos(m, 10, 7)
	}
	if float64(m.Random().NextFloat()) >= g.Probability {
		return landRandomPos(m, 10, 7)
	}
	return defaultRandomPos(m, 10, 7)
}

func (g *randomStrollGoal) CanContinueToUse(m *Mob) bool { return !m.AI.nav.IsDone() }

func (g *randomStrollGoal) Start(m *Mob) {
	m.AI.nav.MoveToPos(m, g.wanted[0], g.wanted[1], g.wanted[2], g.SpeedModifier)
}

func (g *randomStrollGoal) Stop(m *Mob) { m.AI.nav.Stop() }

// Trigger makes the goal walk the next time it may.
func (g *randomStrollGoal) Trigger() { g.forceTrigger = true }

// LookAtPlayerGoal turns the head of a mob towards a nearby player, or an
// entity of another type, now and then, ported from Java's
// LookAtPlayerGoal.
type lookAtPlayerGoal struct {
	goalFlags
	// IsType selects the entities looked at, players if nil.
	IsType         func(world.Entity) bool
	LookDistance   float64
	Probability    float64
	OnlyHorizontal bool

	lookAt   *world.EntityHandle
	lookTime int
}

// NewLookAtPlayerGoal returns a LookAtPlayerGoal at players within a
// distance with Java's probability of 0.02.
func newLookAtPlayerGoal(distance float64) *lookAtPlayerGoal {
	return &lookAtPlayerGoal{goalFlags: goalFlags{GoalLook}, LookDistance: distance, Probability: .02}
}

func (g *lookAtPlayerGoal) conditions() targeting {
	c := forNonCombat()
	c.rangeLimit = g.LookDistance
	if g.IsType == nil {
		c.selector = func(m *Mob, target world.Entity) bool {
			return m.data.Riding != target.H() && !ridingOn(m.tx, target, m.H())
		}
	}
	return c
}

// ridingOn reports if e rides the entity with handle h.
func ridingOn(tx *world.Tx, e world.Entity, h *world.EntityHandle) bool {
	rider, ok := e.(Rider)
	return ok && rider.Riding() == h
}

func (g *lookAtPlayerGoal) CanUse(m *Mob) bool {
	if float64(m.Random().NextFloat()) >= g.Probability {
		return false
	}
	var target world.Entity
	if g.IsType == nil {
		target = nearestPlayer(m, g.conditions())
	} else {
		box := m.BBox().GrowVec3(mgl64.Vec3{g.LookDistance, 3, g.LookDistance})
		target = nearestOfTypes(m, g.conditions(), box, g.IsType)
	}
	if target == nil {
		g.lookAt = nil
		return false
	}
	g.lookAt = target.H()
	return true
}

func (g *lookAtPlayerGoal) target(m *Mob) (world.Entity, bool) {
	if g.lookAt == nil {
		return nil, false
	}
	return g.lookAt.Entity(m.tx)
}

func (g *lookAtPlayerGoal) CanContinueToUse(m *Mob) bool {
	t, ok := g.target(m)
	if !ok || !entityAlive(t) {
		return false
	}
	return m.DistanceToSqr(t) <= g.LookDistance*g.LookDistance && g.lookTime > 0
}

func (g *lookAtPlayerGoal) Start(m *Mob) {
	g.lookTime = adjustedTickDelay(g, 40+int(m.Random().NextInt(40)))
}

func (g *lookAtPlayerGoal) Stop(*Mob) { g.lookAt = nil }

func (g *lookAtPlayerGoal) Tick(m *Mob) {
	t, ok := g.target(m)
	if !ok || !entityAlive(t) {
		return
	}
	y := entityEyeY(t)
	if g.OnlyHorizontal {
		y = m.EyeY()
	}
	m.AI.look.SetLookAt(m, t.Position()[0], y, t.Position()[2])
	g.lookTime--
}

// RandomLookAroundGoal turns the head of an idle mob in random directions,
// ported from Java's RandomLookAroundGoal.
type randomLookAroundGoal struct {
	goalFlags
	relX, relZ float64
	lookTime   int
}

// NewRandomLookAroundGoal returns a RandomLookAroundGoal.
func newRandomLookAroundGoal() *randomLookAroundGoal {
	return &randomLookAroundGoal{goalFlags: goalFlags{GoalMove | GoalLook}}
}

func (g *randomLookAroundGoal) CanUse(m *Mob) bool { return m.Random().NextFloat() < .02 }

func (g *randomLookAroundGoal) CanContinueToUse(*Mob) bool { return g.lookTime >= 0 }

func (g *randomLookAroundGoal) Start(m *Mob) {
	angle := math.Pi * 2 * m.Random().NextDouble()
	g.relX, g.relZ = math.Cos(angle), math.Sin(angle)
	g.lookTime = 20 + int(m.Random().NextInt(20))
}

func (g *randomLookAroundGoal) RequiresUpdateEveryTick() bool { return true }

func (g *randomLookAroundGoal) Tick(m *Mob) {
	g.lookTime--
	m.AI.look.SetLookAt(m, m.data.Pos[0]+g.relX, m.EyeY(), m.data.Pos[2]+g.relZ)
}

// blockVisit tracks goals that stand on top of a block. The search delay
// counts goal evaluations, while travel and stay times count ticks.
type blockVisit struct {
	pos                            cube.Pos
	nextStartTick, travel, maxStay int
	reached                        bool
}

// search visits horizontal rings in MoveToBlockGoal order. A goal may
// consume the first match, so even the order within a ring matters.
func (v *blockVisit) search(m *Mob, radius, firstY, lastY, delay int, valid func(*Mob, cube.Pos) bool) bool {
	if v.nextStartTick > 0 {
		v.nextStartTick--
		return false
	}
	if delay == 0 {
		delay = reducedTickDelay(200 + int(m.Random().NextInt(200)))
	}
	v.nextStartTick = delay
	origin := m.BlockPos().Side(cube.FaceDown)
	for y := firstY; y <= lastY; y = nextRingOffset(y) {
		for r := range radius {
			for x := 0; x <= r; x = nextRingOffset(x) {
				// Only the two outer columns span the full width of a ring.
				z := r
				if x == r || x == -r {
					z = 0
				}
				for ; z <= r; z = nextRingOffset(z) {
					pos := origin.Add(cube.Pos{x, y, z})
					if m.WithinHome(pos) && valid(m, pos) {
						v.pos = pos
						return true
					}
				}
			}
		}
	}
	return false
}

// nextRingOffset alternates around zero in the order 0, 1, -1, 2, -2, ...
func nextRingOffset(i int) int {
	if i > 0 {
		return -i
	}
	return 1 - i
}

func (v *blockVisit) canStay(m *Mob, valid func(*Mob, cube.Pos) bool) bool {
	return v.travel >= -v.maxStay && v.travel <= 1200 && valid(m, v.pos)
}

func (v *blockVisit) move(m *Mob, speed float64) {
	p := v.pos.Side(cube.FaceUp).Vec3Middle()
	m.Navigation().MoveToPos(m, p[0], p[1], p[2], speed)
}

func (v *blockVisit) start(m *Mob, speed float64) {
	v.move(m, speed)
	v.travel = 0
	r := m.Random()
	v.maxStay = int(r.NextInt(r.NextInt(1200)+1200)) + 1200
}

func (v *blockVisit) tick(m *Mob, speed, distance float64, repath int) {
	target := v.pos.Side(cube.FaceUp).Vec3Centre()
	if target.Sub(m.Position()).LenSqr() >= distance*distance {
		v.reached = false
		v.travel++
		if v.travel%repath == 0 {
			v.move(m, speed)
		}
		return
	}
	v.reached = true
	v.travel--
}
