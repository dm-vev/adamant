package entity

import (
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

const defaultCreeperFuse = 30

type creeperType struct{}

var entityCreeperType creeperType
var creeperBox = cube.Box(-.3, 0, -.3, .3, 1.7, .3)
var creeperAttributes = monsterAttributes{20, .25, 2}

type creeper struct{ *creeperBody }

// The fuse explosion has always used the living body as its source. Keep
// tryDropMobSkull on the registered entity only, so the explosion does not
// gain an extra skull drop when its source is charged.
type creeperBody struct{ speciesMob }

type creeperState struct {
	monsterState
	fuse, swell, swellDir          int
	charged, ignited, droppedSkull bool
}

func NewCreeper(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(entityCreeperType, entityCreeperType)
}

func (creeperType) EncodeEntity() string           { return "minecraft:creeper" }
func (creeperType) BBox(world.Entity) cube.BBox    { return creeperBox }
func (*creeperBody) SpeciesType() world.EntityType { return entityCreeperType }
func (m *creeperBody) s() *creeperState            { return m.Behaviour().(*creeperState) }

func (t creeperType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	m := &creeper{&creeperBody{}}
	m.open(tx, h, d, t, m)
	return m
}

func (creeperType) Apply(d *world.EntityData) {
	s := &creeperState{fuse: defaultCreeperFuse}
	s.init(creeperAttributes)
	d.Data = s
}

func (t creeperType) DecodeNBT(n map[string]any, d *world.EntityData) {
	t.Apply(d)
	s := d.Data.(*creeperState)
	s.decodeHostile(d, n)
	src := mobStateWithFallback(n, [2]string{"Charged", "powered"}, [2]string{"Ignited", "ignited"})
	if fuse, ok := nbtconv.Integer(src, "Fuse"); ok && fuse > 0 && fuse <= 1<<31-1 {
		s.fuse = int(fuse)
	}
	s.swell = int(nbtconv.Int32(src, "Swell"))
	s.charged = nbtBool(src, "Charged") || src["Charged"] == nil && nbtBool(src, "powered")
	s.ignited = nbtBool(src, "Ignited") || src["Ignited"] == nil && nbtBool(src, "ignited")
}

func (creeperType) EncodeNBT(d *world.EntityData) map[string]any {
	s := d.Data.(*creeperState)
	n := s.encodeHostile(d, creeperAttributes)
	extra := n["adamant:state"].(map[string]any)
	extra["Fuse"], extra["Swell"] = int32(s.fuse), int32(s.swell)
	extra["Charged"], extra["Ignited"] = s.charged, s.ignited
	n["Fuse"], n["Swell"] = int32(s.fuse), int32(s.swell)
	n["powered"], n["ignited"] = boolByte(s.charged), boolByte(s.ignited)
	return n
}

func (m *creeperBody) Hurt(d float64, src world.DamageSource) (float64, bool) {
	if m.Dead() || d < 0 {
		return 0, false
	}
	if _, ok := src.(LightningDamageSource); ok && !m.s().charged {
		m.s().charged = true
		m.updateState()
	}
	return m.applyDamage(d, src)
}

func (m *creeperBody) FinalizeSpawn(_ string, r *vanilla.Random) {
	if r != nil {
		m.s().charged = false
	}
}

func (s *creeperState) Tick(e *Ent, tx *world.Tx) *Movement {
	s.ai.MovementSpeed, s.ai.FollowRange, s.ai.EyeHeight = s.speed, 16, 1.445
	self := monsterSelf(e, entityCreeperType).(*creeper)
	if s.tickSwell(self.creeperBody, tx) {
		return nil
	}
	return s.ai.Tick(e, self, registerCreeperGoals)
}

func registerCreeperGoals(m *Mob) {
	ai := m.AI

	ai.Goals.Add(1, newFloatGoal(m))
	ai.Goals.Add(2, &swellGoal{goalFlags: goalFlags{GoalMove}})
	ai.Goals.Add(3, newAvoidEntityTypesGoal(entityTypes{"minecraft:ocelot"}, 6, 1, 1.2))
	ai.Goals.Add(3, newAvoidEntityTypesGoal(entityTypes{"minecraft:cat"}, 6, 1, 1.2))
	ai.Goals.Add(4, newMeleeAttackGoal(1, false))
	ai.Goals.Add(5, newWaterAvoidingRandomStrollGoal(.8))
	ai.Goals.Add(6, newLookAtPlayerGoal(8))
	ai.Goals.Add(6, newRandomLookAroundGoal())
	ai.Targets.Add(1, newNearestAttackableTargetGoal(nil, true))
	ai.Targets.Add(2, newHurtByTargetGoal())
}

func (c *creeper) tryDropMobSkull() bool {
	s := c.s()
	if !s.charged || s.droppedSkull {
		return false
	}
	s.droppedSkull = true
	return true
}

func (m *creeperBody) Interact(_ *world.Tx, user item.User, ctx *item.UseContext) bool {
	if m.s().ignited {
		return false
	}
	main, _ := user.HeldItems()
	switch main.Item().(type) {
	case item.FlintAndSteel:
		m.s().ignited = true
		ctx.DamageItem(1)
		m.tx.PlaySound(m.Position(), sound.Custom{Name: "item.flintandsteel.use", Volume: 1, Pitch: 1})
		return true
	case item.FireCharge:
		m.s().ignited = true
		ctx.SubtractFromCount(1)
		m.tx.PlaySound(m.Position(), sound.Custom{Name: "item.firecharge.use", Volume: 1, Pitch: 1})
		return true
	}
	return false
}

// observeFall ports Creeper.causeFallDamage: a creeper that falls swells by
// one and a half for every block, up to five short of its fuse.
func (s *creeperState) observeFall(distance float64) {
	s.swell = min(s.swell+int(distance*1.5), s.fuse-5)
}

// tickSwell ports the swelling of Creeper.tick and reports if the creeper
// exploded.
func (s *creeperState) tickSwell(m *creeperBody, tx *world.Tx) bool {
	if s.ignited {
		s.setSwellDir(m.Ent, 1)
	}
	if s.swellDir > 0 && s.swell == 0 {
		tx.PlaySound(m.Position(), sound.Custom{Name: "entity.creeper.primed", Volume: 1, Pitch: .5})
	}
	s.swell = max(0, s.swell+s.swellDir)
	if s.swell < s.fuse {
		return false
	}
	s.swell = s.fuse
	power := 3.0
	if s.charged {
		power = 6
	}
	(block.ExplosionConfig{SpawnFire: false, NoBlockDamage: mobGriefingDisabled(tx)}).Explode(tx, world.NewEntityExplosionSource(m, power))
	// Creeper.spawnLingeringCloud.
	if effects := s.effects.Effects(); len(effects) > 0 {
		tx.AddEntity(newCreeperCloud(m.Position(), effects))
	}
	m.kill()
	return true
}

// setSwellDir sets whether the creeper swells or shrinks, which clients see
// as its fuse lit.
func (s *creeperState) setSwellDir(e *Ent, dir int) {
	if s.swellDir == dir {
		return
	}
	lit := s.swellDir > 0
	s.swellDir = dir
	if (dir > 0) != lit {
		e.updateState()
	}
}

// Ignited reports if the creeper swells to explode.
func (m *creeperBody) Ignited() bool {
	s := m.s()
	return s.swellDir > 0 || s.ignited
}

// FuseTicks returns the ticks the creeper takes to explode.
func (m *creeperBody) FuseTicks() int { return m.s().fuse }

// Powered reports if the creeper is charged.
func (m *creeperBody) Powered() bool { return m.s().charged }

// swellGoal makes a creeper swell near its target, ported from Java's
// SwellGoal.
type swellGoal struct {
	goalFlags
	target *world.EntityHandle
}

func creeperStateOf(m *Mob) *creeperState { return m.Behaviour().(*creeperState) }

func (g *swellGoal) CanUse(m *Mob) bool {
	target := m.Target()
	return creeperStateOf(m).swellDir > 0 || target != nil && entityAlive(target) && m.DistanceToSqr(target) < 9
}

func (g *swellGoal) Start(m *Mob) {
	m.AI.nav.Stop()
	if t := m.Target(); t != nil {
		g.target = t.H()
	}
}

func (g *swellGoal) Stop(*Mob) { g.target = nil }

func (g *swellGoal) RequiresUpdateEveryTick() bool { return true }

func (g *swellGoal) Tick(m *Mob) {
	s := creeperStateOf(m)
	var target world.Entity
	if g.target != nil {
		target, _ = g.target.Entity(m.tx)
	}
	switch {
	case target == nil || !entityAlive(target), m.DistanceToSqr(target) > 49, !m.HasLineOfSight(target):
		s.setSwellDir(m.Ent, -1)
	default:
		s.setSwellDir(m.Ent, 1)
	}
}

// newCreeperCloud returns the cloud Creeper.spawnLingeringCloud leaves of
// the effects of an exploding creeper: radius 2.5 shrinking by 0.5 a use
// and 2.5/300 a tick for 300 ticks after a wait of 10, a quarter of the
// effects' durations.
func newCreeperCloud(pos mgl64.Vec3, effects []effect.Effect) *world.EntityHandle {
	return newCloud(world.EntitySpawnOpts{Position: pos}, AreaEffectCloudBehaviourConfig{
		Radius:             2.5,
		RadiusUseGrowth:    -0.5,
		RadiusTickGrowth:   -2.5 / 300,
		Duration:           15 * time.Second,
		ReapplicationDelay: time.Second,
		WaitTime:           time.Second / 2,
		DurationScale:      0.25,
		Effects:            effects,
	})
}
