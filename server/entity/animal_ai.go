package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/particle"
	"github.com/go-gl/mathgl/mgl64"
)

// This file ports the goals Java's Animal subclasses share and the MobAI
// they run on.

// animalAI is the MobAI of an animal and the goals other code asks about.
type animalAI struct {
	ai    MobAI
	panic *panicGoal
}

func (a *animalAI) mobAI() *MobAI { return &a.ai }

// panicking reports if the animal runs from danger, as PanicGoal.isRunning.
func (a *animalAI) panicking() bool { return a.panic != nil && a.panic.running }

// walkTargetValue ports Animal.getWalkTargetValue: animals stroll to grass
// and otherwise to light.
func (a *animalAI) walkTargetValue(m *Mob, pos cube.Pos) float64 {
	return animalWalkTargetValue(m, pos)
}

// animalTick runs what AgeableMob.aiStep and Animal.aiStep do, the ageing
// and love of the animal, and its MobAI.
func animalTick(e *Ent, tx *world.Tx, self breeder, a *animalAI, register func(m *Mob)) *Movement {
	tickAgeing(self, tx)
	return a.ai.Tick(e, self, register)
}

// animalSpec are the speeds of the goals an animal registers as
// AbstractCow does: PanicGoal, BreedGoal, TemptGoal, FollowParentGoal and
// WaterAvoidingRandomStrollGoal, with LookAtPlayerGoal and
// RandomLookAroundGoal after them.
type animalSpec struct {
	panic, breed, tempt, parent, stroll float64
	tempting                            func(item.Stack) bool
}

// registerAnimalGoals registers the goals of an animal at the priorities
// most animals use, with extra a goal of the species ranked before the
// stroll, if any.
func registerAnimalGoals(m *Mob, a *animalAI, spec animalSpec, extra Goal) {
	ai := m.AI
	a.panic = newPanicGoal(spec.panic)
	priority := 0
	add := func(g Goal) {
		ai.Goals.Add(priority, g)
		priority++
	}
	add(newFloatGoal(m))
	add(a.panic)
	add(newBreedGoal(spec.breed))
	add(newTemptGoal(spec.tempt, spec.tempting, false))
	add(newFollowParentGoal(spec.parent))
	if extra != nil {
		add(extra)
	}
	add(newWaterAvoidingRandomStrollGoal(spec.stroll))
	add(newLookAtPlayerGoal(6))
	add(newRandomLookAroundGoal())
}

// animalEyeHeight returns the eye height of an animal, half as high for a
// baby as AgeableMob scales it.
func animalEyeHeight(adult float64, baby bool) float64 {
	if baby {
		return adult / 2
	}
	return adult
}

// newAnimalMakeLove ports AnimalMakeLove: an animal in love walks to a
// partner of its kind it sees, the two look at each other and, after three
// to five seconds close together, breed.
func newAnimalMakeLove(partnerType world.EntityType, speed float64, closeEnough int) *behavior {
	var spawnChildAt int64
	find := func(m *Mob) breeder {
		self := m.Self.(breeder)
		e := visibleLiving(m).findClosest(m, func(e world.Entity) bool {
			p, ok := e.(breeder)
			return ok && e.H().Type() == partnerType && canMate(self, p) && !panicking(p)
		})
		if e == nil {
			return nil
		}
		return e.(breeder)
	}
	partnerOf := func(m *Mob) breeder {
		e := m.brain().entity(m, memBreedTarget)
		if e == nil || e.H().Type() != partnerType {
			return nil
		}
		p, _ := e.(breeder)
		return p
	}
	return &behavior{
		entry: []memoryCondition{{memNearestVisibleLivingEntities, memPresent}, {memBreedTarget, memAbsent}, {memWalkTarget, memRegistered},
			{memLookTarget, memRegistered}, {memIsPanicking, memAbsent}},
		minDuration: 110, maxDuration: 110,
		checkExtra: func(m *Mob) bool { return m.Self.(breeder).InLove() && find(m) != nil },
		start: func(m *Mob, time int64) {
			p := find(m)
			m.brain().setEntity(memBreedTarget, p)
			if pm, ok := brainMobOf(p); ok {
				pm.brain().setEntity(memBreedTarget, m.Self)
			}
			lockGazeAndWalkToEachOther(m, p, speed, closeEnough)
			spawnChildAt = time + 60 + int64(m.Random().NextInt(50))
		},
		canStillUse: func(m *Mob, time int64) bool {
			p := partnerOf(m)
			self := m.Self.(breeder)
			return p != nil && !p.Dead() && canMate(self, p) && brainCanSee(m, p) && time <= spawnChildAt && !panicking(self) && !panicking(p)
		},
		tick: func(m *Mob, time int64) {
			p := partnerOf(m)
			lockGazeAndWalkToEachOther(m, p, speed, closeEnough)
			if m.DistanceToSqr(p) < 9 && time >= spawnChildAt {
				breed(m.Self.(breeder), p, m.tx)
				m.brain().erase(memBreedTarget)
				if pm, ok := brainMobOf(p); ok {
					pm.brain().erase(memBreedTarget)
				}
			}
		},
		stop: func(m *Mob, _ int64) {
			b := m.brain()
			b.erase(memBreedTarget)
			b.erase(memWalkTarget)
			b.erase(memLookTarget)
			spawnChildAt = 0
		},
	}
}

// BreedGoal walks an animal in love to a partner in love nearby and breeds
// with it once both spent three seconds together, ported from Java's
// BreedGoal.
type breedGoal struct {
	goalFlags
	SpeedModifier float64

	partner  *world.EntityHandle
	loveTime int
}

// NewBreedGoal returns a BreedGoal.
func newBreedGoal(speedModifier float64) *breedGoal {
	return &breedGoal{goalFlags: goalFlags{GoalMove | GoalLook}, SpeedModifier: speedModifier}
}

func (g *breedGoal) self(m *Mob) breeder { return m.Self.(breeder) }

func (g *breedGoal) partnerOf(m *Mob) breeder {
	if g.partner == nil {
		return nil
	}
	e, ok := g.partner.Entity(m.tx)
	if !ok {
		return nil
	}
	p, ok := e.(breeder)
	if !ok || p.Dead() {
		return nil
	}
	return p
}

func (g *breedGoal) CanUse(m *Mob) bool {
	a := g.self(m)
	if !a.InLove() {
		return false
	}
	p := freePartner(a, m.tx)
	if p == nil {
		return false
	}
	if s, ok := a.(breedGoalStarter); ok && !s.canStartBreeding(m.tx) {
		return false
	}
	g.partner = p.H()
	return true
}

func (g *breedGoal) CanContinueToUse(m *Mob) bool {
	p := g.partnerOf(m)
	return p != nil && p.InLove() && g.loveTime < 60 && !panicking(p)
}

func (g *breedGoal) Stop(*Mob) { g.partner, g.loveTime = nil, 0 }

func (g *breedGoal) Tick(m *Mob) {
	p := g.partnerOf(m)
	if p == nil {
		return
	}
	m.AI.look.SetLookAtEntityWith(p, 10, m.AI.MaxHeadPitch)
	m.AI.nav.MoveToEntity(m, p, g.SpeedModifier)
	g.loveTime++
	if g.loveTime >= adjustedTickDelay(g, 60) && m.DistanceToSqr(p) < 9 {
		breed(g.self(m), p, m.tx)
	}
}

// animalTemptation is the temptation of TemptingSensor.forAnimal: the food
// of the animal.
func animalTemptation(m *Mob, s item.Stack) bool {
	a, ok := m.Self.(breeder)
	return ok && a.breedingFood(s)
}

// TemptGoal makes a mob follow a player holding food it likes, ported from
// Java's TemptGoal.
type temptGoal struct {
	goalFlags
	SpeedModifier float64
	Items         func(item.Stack) bool
	// CanScare makes the mob stop following a player that moves while
	// close, as cats and ocelots do. Scares, if set, decides it in its
	// place, as goals overriding TemptGoal.canScare do.
	CanScare bool
	Scares   func(m *Mob) bool
	// StopDistance is how close the mob gets, 2.5 blocks by default.
	StopDistance float64
	// Range is the tempt range attribute, 10 blocks if zero.
	Range float64
	// StopNavigation and NavigateTowards, if set, replace stopping the
	// navigation of the mob and walking it to the player, as goals for
	// mobs that do not find paths override them.
	StopNavigation  func(m *Mob)
	NavigateTowards func(m *Mob, p world.Entity)

	player                   *world.EntityHandle
	calmDown                 int
	px, py, pz, pRotX, pRotY float64
	running                  bool
}

// NewTemptGoal returns a TemptGoal for items.
func newTemptGoal(speedModifier float64, items func(item.Stack) bool, canScare bool) *temptGoal {
	return &temptGoal{goalFlags: goalFlags{GoalMove | GoalLook}, SpeedModifier: speedModifier, Items: items, CanScare: canScare, StopDistance: 2.5}
}

// Running reports if the goal runs.
func (g *temptGoal) Running() bool { return g.running }

func (g *temptGoal) holdsItem(_ *Mob, p world.Entity) bool {
	h, ok := p.(interface {
		HeldItems() (item.Stack, item.Stack)
	})
	if !ok {
		return false
	}
	main, off := h.HeldItems()
	return g.Items(main) || g.Items(off)
}

func (g *temptGoal) CanUse(m *Mob) bool {
	if g.calmDown > 0 {
		g.calmDown--
		return false
	}
	c := forNonCombat()
	c.rangeLimit, c.ignoreSight, c.selector = 10, true, g.holdsItem
	if g.Range > 0 {
		c.rangeLimit = g.Range
	}
	p := nearestPlayer(m, c)
	if p == nil {
		g.player = nil
		return false
	}
	g.player = p.H()
	return true
}

func (g *temptGoal) canScare(m *Mob) bool {
	if g.Scares != nil {
		return g.Scares(m)
	}
	return g.CanScare
}

func (g *temptGoal) CanContinueToUse(m *Mob) bool {
	if g.canScare(m) && g.player != nil {
		if p, ok := g.player.Entity(m.tx); ok {
			pos, rot := p.Position(), p.Rotation()
			if m.DistanceToSqr(p) < 36 {
				if pos.Sub(mgl64.Vec3{g.px, g.py, g.pz}).LenSqr() > .010000000000000002 {
					return false
				}
				if math.Abs(rot.Pitch()-g.pRotX) > 5 || math.Abs(rot.Yaw()-g.pRotY) > 5 {
					return false
				}
			} else {
				g.px, g.py, g.pz = pos[0], pos[1], pos[2]
			}
			g.pRotX, g.pRotY = rot.Pitch(), rot.Yaw()
		}
	}
	return g.CanUse(m)
}

func (g *temptGoal) Start(m *Mob) {
	if p, ok := g.player.Entity(m.tx); ok {
		pos := p.Position()
		g.px, g.py, g.pz = pos[0], pos[1], pos[2]
	}
	g.running = true
}

func (g *temptGoal) Stop(m *Mob) {
	g.player = nil
	g.stopNavigation(m)
	g.calmDown = reducedTickDelay(100)
	g.running = false
}

func (g *temptGoal) Tick(m *Mob) {
	p, ok := g.player.Entity(m.tx)
	if !ok {
		return
	}
	m.AI.look.SetLookAtEntityWith(p, m.AI.MaxHeadYaw+20, m.AI.MaxHeadPitch)
	switch {
	case m.DistanceToSqr(p) < g.StopDistance*g.StopDistance:
		g.stopNavigation(m)
	case g.NavigateTowards != nil:
		g.NavigateTowards(m, p)
	default:
		m.AI.nav.MoveToEntity(m, p, g.SpeedModifier)
	}
}

func (g *temptGoal) stopNavigation(m *Mob) {
	if g.StopNavigation != nil {
		g.StopNavigation(m)
		return
	}
	m.AI.nav.Stop()
}

// FollowParentGoal makes a baby animal follow the nearest adult of its kind
// that is more than three blocks away, ported from Java's FollowParentGoal.
type followParentGoal struct {
	goalFlags
	SpeedModifier float64
	// MinDist and MaxDist are the distances to the adult between which the
	// baby follows it, 3 and 16 blocks as in FollowParentGoal by default.
	MinDist, MaxDist float64

	parent           *world.EntityHandle
	timeToRecalcPath int
}

// NewFollowParentGoal returns a FollowParentGoal.
func newFollowParentGoal(speedModifier float64) *followParentGoal {
	return &followParentGoal{SpeedModifier: speedModifier, MinDist: 3, MaxDist: 16}
}

// ageable is implemented by mobs that grow up, as Java's AgeableMob.
type ageable interface{ ageTicks() *int }

func (g *followParentGoal) baby(m *Mob) bool { return *m.Self.(ageable).ageTicks() < 0 }

func (g *followParentGoal) CanUse(m *Mob) bool {
	if !g.baby(m) {
		return false
	}
	var closest world.Entity
	closestDist := math.MaxFloat64
	search := mgl64.Vec3{8, 4, 8}
	if g.MaxDist > 16 {
		// BabyFollowAdult follows the nearest adult its sensor sees.
		search = mgl64.Vec3{g.MaxDist - 1, g.MaxDist - 1, g.MaxDist - 1}
	}
	for e := range m.tx.EntitiesWithin(m.BBox().GrowVec3(search)) {
		p, ok := e.(ageable)
		if !ok || e.H().Type() != m.H().Type() || *p.ageTicks() < 0 {
			continue
		}
		if d := m.DistanceToSqr(e); d <= closestDist {
			closest, closestDist = e, d
		}
	}
	if closest == nil || closestDist < g.MinDist*g.MinDist {
		return false
	}
	g.parent = closest.H()
	return true
}

func (g *followParentGoal) CanContinueToUse(m *Mob) bool {
	if !g.baby(m) {
		return false
	}
	p, ok := g.parent.Entity(m.tx)
	if !ok || !entityAlive(p) {
		return false
	}
	d := m.DistanceToSqr(p)
	return d >= g.MinDist*g.MinDist && d <= g.MaxDist*g.MaxDist
}

func (g *followParentGoal) Start(*Mob) { g.timeToRecalcPath = 0 }

func (g *followParentGoal) Stop(*Mob) { g.parent = nil }

func (g *followParentGoal) Tick(m *Mob) {
	if g.timeToRecalcPath--; g.timeToRecalcPath > 0 {
		return
	}
	g.timeToRecalcPath = adjustedTickDelay(g, 10)
	if p, ok := g.parent.Entity(m.tx); ok {
		m.AI.nav.MoveToEntity(m, p, g.SpeedModifier)
	}
}

// EatBlockGoal makes a mob lower its head now and then and eat the grass
// it stands in or on, ported from Java's EatBlockGoal.
type eatBlockGoal struct {
	goalFlags
	// Ate is called when the mob ate, as Mob.ate.
	Ate func(m *Mob)

	eatAnimationTick int
}

// NewEatBlockGoal returns an EatBlockGoal.
func newEatBlockGoal(ate func(m *Mob)) *eatBlockGoal {
	return &eatBlockGoal{goalFlags: goalFlags{GoalMove | GoalLook | GoalJump}, Ate: ate}
}

// Eating reports if the mob lowers its head to eat.
func (g *eatBlockGoal) Eating() bool { return g.eatAnimationTick > 0 }

func (g *eatBlockGoal) CanUse(m *Mob) bool {
	chance := 1000
	if b, ok := m.Self.(breeder); ok && *b.ageTicks() < 0 {
		chance = 50
	}
	if m.Random().NextInt(int32(adjustedTickDelay(g, chance))) != 0 {
		return false
	}
	pos := m.BlockPos()
	return blockInTag(m.tx.Block(pos), "minecraft:edible_for_sheep") || sheepGrass(m.tx, pos.Side(cube.FaceDown))
}

func (g *eatBlockGoal) Start(m *Mob) {
	g.eatAnimationTick = adjustedTickDelay(g, 40)
	if v, ok := m.Self.(interface{ viewAction(world.EntityAction) }); ok {
		v.viewAction(EatGrassAction{})
	}
	m.AI.nav.Stop()
}

func (g *eatBlockGoal) Stop(*Mob) { g.eatAnimationTick = 0 }

func (g *eatBlockGoal) CanContinueToUse(*Mob) bool { return g.eatAnimationTick > 0 }

func (g *eatBlockGoal) Tick(m *Mob) {
	g.eatAnimationTick = max(0, g.eatAnimationTick-1)
	if g.eatAnimationTick != adjustedTickDelay(g, 4) {
		return
	}
	pos := m.BlockPos()
	griefing := !mobGriefingDisabled(m.tx)
	switch {
	case blockInTag(m.tx.Block(pos), "minecraft:edible_for_sheep"):
		if griefing {
			eaten := m.tx.Block(pos)
			m.tx.SetBlock(pos, nil, nil)
			m.tx.AddParticle(pos.Vec3Centre(), particle.BlockBreak{Block: eaten})
		}
	case sheepGrass(m.tx, pos.Side(cube.FaceDown)):
		if griefing {
			below := pos.Side(cube.FaceDown)
			m.tx.AddParticle(below.Vec3Centre(), particle.BlockBreak{Block: m.tx.Block(below)})
			m.tx.SetBlock(below, block.Dirt{}, nil)
		}
	default:
		return
	}
	g.Ate(m)
}
