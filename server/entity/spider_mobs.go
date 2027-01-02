package entity

import (
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

type spiderBody struct {
	monsterState
	climbing bool
}

type spiderType struct{}

var entitySpiderType spiderType
var spiderBox = cube.Box(-.7, 0, -.7, .7, .9, .7)
var spiderAttributes = monsterAttributes{16, .3, 2}

type spider struct{ *speciesMob }

type spiderState struct {
	spiderBody
	passenger *world.EntityHandle
}

func NewSpider(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(entitySpiderType, entitySpiderType)
}

func (spiderType) EncodeEntity() string        { return "minecraft:spider" }
func (spiderType) BBox(world.Entity) cube.BBox { return spiderBox }
func (spider) SpeciesType() world.EntityType   { return entitySpiderType }
func (m spider) s() *spiderState               { return m.Behaviour().(*spiderState) }

func (t spiderType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	m := &spider{&speciesMob{}}
	m.open(tx, h, d, t, m)
	return m
}

func (spiderType) Apply(d *world.EntityData) {
	s := &spiderState{}
	s.init(spiderAttributes)
	d.Data = s
}

func (t spiderType) DecodeNBT(n map[string]any, d *world.EntityData) {
	t.Apply(d)
	s := d.Data.(*spiderState)
	s.decodeHostile(d, n)
	s.climbing = nbtBool(mobStateWithFallback(n), "Climbing")
}

func (spiderType) EncodeNBT(d *world.EntityData) map[string]any {
	s := d.Data.(*spiderState)
	n := s.encodeHostile(d, spiderAttributes)
	n["adamant:state"].(map[string]any)["Climbing"] = s.climbing
	return n
}

type caveSpiderType struct{}

var entityCaveSpiderType caveSpiderType
var caveSpiderBox = cube.Box(-.35, 0, -.35, .35, .45, .35)
var caveSpiderAttributes = monsterAttributes{12, .3, 2}

type caveSpider struct{ *speciesMob }

type caveSpiderState struct {
	spiderBody
}

func NewCaveSpider(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(entityCaveSpiderType, entityCaveSpiderType)
}

func (caveSpiderType) EncodeEntity() string        { return "minecraft:cave_spider" }
func (caveSpiderType) BBox(world.Entity) cube.BBox { return caveSpiderBox }
func (caveSpider) SpeciesType() world.EntityType   { return entityCaveSpiderType }
func (m caveSpider) s() *caveSpiderState           { return m.Behaviour().(*caveSpiderState) }

func (t caveSpiderType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	m := &caveSpider{&speciesMob{}}
	m.open(tx, h, d, t, m)
	return m
}

func (caveSpiderType) Apply(d *world.EntityData) {
	s := &caveSpiderState{}
	s.init(caveSpiderAttributes)
	d.Data = s
}

func (t caveSpiderType) DecodeNBT(n map[string]any, d *world.EntityData) {
	t.Apply(d)
	s := d.Data.(*caveSpiderState)
	s.decodeHostile(d, n)
	s.climbing = nbtBool(mobStateWithFallback(n), "Climbing")
}

func (caveSpiderType) EncodeNBT(d *world.EntityData) map[string]any {
	s := d.Data.(*caveSpiderState)
	n := s.encodeHostile(d, caveSpiderAttributes)
	n["adamant:state"].(map[string]any)["Climbing"] = s.climbing
	return n
}

func (m spider) Tick(tx *world.Tx, n int64) {
	m.speciesMob.Tick(tx, n)
	m.updateJockey(tx)
}

func (m spider) FinalizeSpawn(_ string, r *vanilla.Random) {
	if r == nil || r.NextInt(100) != 0 || m.tx == nil {
		return
	}
	opts := world.EntitySpawnOpts{Position: m.Position(), Rotation: m.Rotation(), SpawnReason: "jockey"}
	if passenger := m.tx.AddEntity(NewSkeleton(opts)); passenger != nil {
		m.Mount(m.tx, passenger)
	}
}

func (m spider) AddEffect(e effect.Effect) {
	if e.Type() != effect.Poison && e.Type() != effect.FatalPoison {
		m.speciesMob.AddEffect(e)
	}
}

func (m spider) WallClimbing() bool      { return m.s().climbing }
func (m caveSpider) WallClimbing() bool  { return m.s().climbing }
func (s *spiderBody) climbingWall() bool { return s.climbing }

func (s *spiderState) Tick(e *Ent, _ *world.Tx) *Movement {
	return s.tickSpider(e, monsterSelf(e, entitySpiderType), .65)
}

func (s *caveSpiderState) Tick(e *Ent, _ *world.Tx) *Movement {
	return s.tickSpider(e, monsterSelf(e, entityCaveSpiderType), .45)
}

func (s *spiderBody) tickSpider(e *Ent, self world.Entity, eyeHeight float64) *Movement {
	s.ai.MovementSpeed, s.ai.FollowRange, s.ai.EyeHeight = s.speed, 16, eyeHeight
	mov := s.ai.Tick(e, self, registerSpiderGoals)
	if climbing := s.ai.collidedHorizontally; climbing != s.climbing {
		s.climbing = climbing
		e.updateState()
	}
	return mov
}

func (s *caveSpiderState) doHurtTarget(m *Mob, target world.Entity) bool {
	if !s.monsterState.doHurtTarget(m, target) {
		return false
	}
	l := target.(Living)
	switch m.tx.World().Difficulty() {
	case world.DifficultyNormal:
		l.AddEffect(effect.New(effect.Poison, 1, 7*time.Second))
	case world.DifficultyHard:
		l.AddEffect(effect.New(effect.Poison, 1, 15*time.Second))
	}
	return true
}

func registerSpiderGoals(m *Mob) {
	ai := m.AI

	ai.nav.wallClimber = true
	ai.Goals.Add(1, newFloatGoal(m))
	armadillos := newAvoidEntityTypesGoal(entityTypes{"minecraft:armadillo"}, 6, 1, 1.2)
	armadillos.Predicate = func(e world.Entity) bool {
		scared, ok := e.(interface{ Scared() bool })
		return !ok || !scared.Scared()
	}
	ai.Goals.Add(2, armadillos)
	ai.Goals.Add(3, &spiderLeapAtTargetGoal{goalFlags: goalFlags{GoalJump | GoalMove}, YD: .4})
	ai.Goals.Add(4, &spiderAttackGoal{newMeleeAttackGoal(1, true)})
	ai.Goals.Add(5, newWaterAvoidingRandomStrollGoal(.8))
	ai.Goals.Add(6, newLookAtPlayerGoal(8))
	ai.Goals.Add(6, newRandomLookAroundGoal())
	ai.Targets.Add(1, newHurtByTargetGoal())
	ai.Targets.Add(2, &spiderTargetGoal{newNearestAttackableTargetGoal(nil, true)})
	ai.Targets.Add(3, &spiderTargetGoal{newNearestAttackableTypesGoal(entityTypes{"minecraft:iron_golem"}, true)})
}

// LeapAtTargetGoal makes a mob leap at its target, ported from Java's
// LeapAtTargetGoal.
type spiderLeapAtTargetGoal struct {
	goalFlags
	YD     float64
	target *world.EntityHandle
}

func (g *spiderLeapAtTargetGoal) CanUse(m *Mob) bool {
	if isVehicle(m.Self) {
		return false
	}
	target := m.Target()
	if target == nil {
		return false
	}
	d := m.DistanceToSqr(target)
	if d < 4 || d > 16 || !m.OnGround() {
		return false
	}
	if m.Random().NextInt(int32(reducedTickDelay(5))) != 0 {
		return false
	}
	g.target = target.H()
	return true
}

func (g *spiderLeapAtTargetGoal) CanContinueToUse(m *Mob) bool { return !m.OnGround() }

func (g *spiderLeapAtTargetGoal) Start(m *Mob) {
	target, ok := g.target.Entity(m.tx)
	if !ok {
		return
	}
	v := m.data.Vel
	d := target.Position().Sub(m.data.Pos)
	d[1] = 0
	if d.LenSqr() > 1e-7 {
		d = d.Normalize().Mul(.4).Add(v.Mul(.2))
	}
	m.data.Vel = mgl64.Vec3{d[0], g.YD, d[2]}
}

// spiderAttackGoal is Java's Spider.SpiderAttackGoal: a melee attack a
// spider gives up in the light.
type spiderAttackGoal struct{ *meleeAttackGoal }

func (g *spiderAttackGoal) CanUse(m *Mob) bool {
	return g.meleeAttackGoal.CanUse(m) && !isVehicle(m.Self)
}

func (g *spiderAttackGoal) CanContinueToUse(m *Mob) bool {
	if lightLevelDependentMagicValue(m) >= .5 && m.Random().NextInt(100) == 0 {
		m.SetTarget(nil)
		return false
	}
	return g.meleeAttackGoal.CanContinueToUse(m)
}

// spiderTargetGoal is Java's Spider.SpiderTargetGoal: spiders only pick
// targets in the dark.
type spiderTargetGoal struct{ *nearestAttackableTargetGoal }

func (g *spiderTargetGoal) CanUse(m *Mob) bool {
	return lightLevelDependentMagicValue(m) < .5 && g.nearestAttackableTargetGoal.CanUse(m)
}
