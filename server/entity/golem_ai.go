package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// golemBase holds the living attributes and AI shared by iron and snow golems.
type golemBase struct {
	health  *HealthManager
	effects *EffectManager
	speed   float64
	dead    bool
	ai      MobAI
}

func (b *golemBase) mobAI() *MobAI                 { return &b.ai }
func (b *golemBase) effectManager() *EffectManager { return b.effects }

func (b *golemBase) living(e *Ent) golemLiving {
	return golemLiving{e, b}
}

type golemLiving struct {
	*Ent
	b *golemBase
}

func (m golemLiving) Health() float64        { return m.b.health.Health() }
func (m golemLiving) MaxHealth() float64     { return m.b.health.MaxHealth() }
func (m golemLiving) SetMaxHealth(h float64) { m.b.health.SetMaxHealth(h) }
func (m golemLiving) Dead() bool             { return m.b.dead || m.Health() <= 0 }
func (m golemLiving) Hurt(d float64, s world.DamageSource) (float64, bool) {
	if m.Dead() || d < 0 {
		return 0, false
	}
	d, ok := m.b.ai.DamageCooldown(m.tx, d)
	if !ok {
		return 0, false
	}
	if r, ok := m.b.effects.Effect(effect.Resistance); ok {
		d *= effect.Resistance.Multiplier(s, r.Level())
	}
	m.b.health.AddHealth(-d)
	m.b.ai.Hurt(s)
	m.viewAction(HurtAction{})
	onMobHurt(m.tx, m)
	if m.Dead() {
		m.b.dead = true
		m.viewAction(DeathAction{})
		dropAllDeathLoot(m.tx, m.Ent, s)
		_ = m.CloseIn(m.tx)
	}
	return d, true
}
func (m golemLiving) Heal(h float64, _ world.HealingSource) float64 {
	if h <= 0 || m.Dead() {
		return 0
	}
	old := m.Health()
	m.b.health.AddHealth(h)
	return m.Health() - old
}
func (m golemLiving) KnockBack(src mgl64.Vec3, f, h float64) {
	knockBack(m, src, f, h)
}
func (m golemLiving) AddEffect(e effect.Effect)  { m.b.effects.Add(e, &m) }
func (m golemLiving) RemoveEffect(t effect.Type) { m.b.effects.Remove(t, &m) }
func (m golemLiving) Effects() []effect.Effect   { return m.b.effects.Effects() }
func (m golemLiving) Speed() float64             { return m.b.speed }
func (m golemLiving) SetSpeed(s float64)         { m.b.speed = s }
func (m golemLiving) viewAction(a world.EntityAction) {
	world.BroadcastEntityAction(m.tx, m, a)
}

// isEnemy reports if an entity implements Java's Enemy: every Monster, and
// slimes, magma cubes, ghasts, phantoms, shulkers, hoglins and the ender
// dragon.
func isEnemy(e world.Entity) bool {
	id := e.H().Type().EncodeEntity()
	switch id {
	case "minecraft:slime", "minecraft:magma_cube", "minecraft:ghast", "minecraft:phantom", "minecraft:shulker",
		"minecraft:hoglin", "minecraft:ender_dragon":
		return true
	}
	return monsterClass[id]
}

// moveTowardsTargetGoal ports MoveTowardsTargetGoal: a golem walks towards a
// target within 32 blocks.
type moveTowardsTargetGoal struct {
	goalFlags
	speed, within float64
	target        *world.EntityHandle
	wanted        mgl64.Vec3
}

func (g *moveTowardsTargetGoal) CanUse(m *Mob) bool {
	target := m.Target()
	if target == nil || m.DistanceToSqr(target) > g.within*g.within {
		return false
	}
	pos, ok := defaultRandomPosTowards(m, 16, 7, target.Position(), math.Pi/2)
	if !ok {
		return false
	}
	g.target, g.wanted = target.H(), pos
	return true
}

func (g *moveTowardsTargetGoal) CanContinueToUse(m *Mob) bool {
	target, ok := g.target.Entity(m.tx)
	return !m.AI.nav.IsDone() && ok && entityAlive(target) && m.DistanceToSqr(target) < g.within*g.within
}

func (g *moveTowardsTargetGoal) Stop(*Mob) { g.target = nil }

func (g *moveTowardsTargetGoal) Start(m *Mob) {
	m.AI.nav.MoveToPos(m, g.wanted[0], g.wanted[1], g.wanted[2], g.speed)
}

// moveBackToVillageGoal ports MoveBackToVillageGoal: a golem outside a
// village strolls back towards the nearest village section.
type moveBackToVillageGoal struct{ *randomStrollGoal }

func (g moveBackToVillageGoal) CanUse(m *Mob) bool {
	return !m.tx.POIs().IsVillage(m.BlockPos()) && g.randomStrollGoal.CanUse(m)
}

// moveBackToVillagePosition ports MoveBackToVillageGoal.getPosition with
// BehaviorUtils.findSectionClosestToVillage.
func moveBackToVillagePosition(m *Mob) (mgl64.Vec3, bool) {
	pos := m.BlockPos()
	section := cube.Pos{pos[0] >> 4, pos[1] >> 4, pos[2] >> 4}
	best, bestDistance := section, m.tx.POIs().VillageDistance(pos)
	closest := bestDistance
	for x := -2; x <= 2; x++ {
		for y := -2; y <= 2; y++ {
			for z := -2; z <= 2; z++ {
				s := section.Add(cube.Pos{x, y, z})
				if d := m.tx.POIs().VillageDistance(cube.Pos{s[0] << 4, s[1] << 4, s[2] << 4}); d < closest && d < bestDistance {
					best, bestDistance = s, d
				}
			}
		}
	}
	if best == section {
		return mgl64.Vec3{}, false
	}
	centre := mgl64.Vec3{float64(best[0]<<4) + 8.5, float64(best[1]<<4) + 8, float64(best[2]<<4) + 8.5}
	return defaultRandomPosTowards(m, 10, 7, centre, math.Pi/2)
}

// golemStrollInVillagePosition ports
// GolemRandomStrollInVillageGoal.getPosition: an iron golem strolls towards
// a villager that wants a golem, a POI of the village or anywhere nearby.
func golemStrollInVillagePosition(m *Mob) (mgl64.Vec3, bool) {
	r := m.Random()
	if r.NextFloat() < .3 {
		return landRandomPos(m, 10, 7)
	}
	var pos mgl64.Vec3
	var ok bool
	if r.NextFloat() < .7 {
		if pos, ok = golemTowardsVillager(m); !ok {
			pos, ok = golemTowardsPOI(m)
		}
	} else if pos, ok = golemTowardsPOI(m); !ok {
		pos, ok = golemTowardsVillager(m)
	}
	if !ok {
		return landRandomPos(m, 10, 7)
	}
	return pos, true
}

// golemTowardsVillager ports getPositionTowardsVillagerWhoWantsGolem.
func golemTowardsVillager(m *Mob) (mgl64.Vec3, bool) {
	var villagers []world.Entity
	for e := range m.tx.EntitiesWithin(m.BBox().Grow(32)) {
		if v, ok := e.(*Villager); ok && v.WantsToSpawnGolem(m.tx.CurrentTick()) {
			villagers = append(villagers, e)
		}
	}
	if len(villagers) == 0 {
		return mgl64.Vec3{}, false
	}
	return landRandomPosTowards(m, 10, 7, villagers[m.Random().NextInt(int32(len(villagers)))].Position())
}

// golemTowardsPOI ports getPositionTowardsPoi: an occupied POI within eight
// blocks of the centre of a random village section within two sections.
func golemTowardsPOI(m *Mob) (mgl64.Vec3, bool) {
	sections := m.tx.POIs().VillageSections(m.BlockPos(), 2)
	if len(sections) == 0 {
		return mgl64.Vec3{}, false
	}
	r := m.Random()
	centre := sections[r.NextInt(int32(len(sections)))].Add(cube.Pos{8, 8, 8})
	var pois []cube.Pos
	for pos, poi := range m.tx.POIs().InRange(centre, 8) {
		if len(poi.Owners) > 0 || poi.HasOwner {
			pois = append(pois, pos)
		}
	}
	if len(pois) == 0 {
		return mgl64.Vec3{}, false
	}
	target := pois[r.NextInt(int32(len(pois)))]
	return landRandomPosTowards(m, 10, 7, mgl64.Vec3{float64(target[0]) + .5, float64(target[1]), float64(target[2]) + .5})
}

// offerFlowerGoal ports OfferFlowerGoal: by day an iron golem now and then
// holds out a poppy to a villager or copper golem within six blocks for ten
// seconds, and a copper golem without one takes it.
type offerFlowerGoal struct {
	goalFlags
	golem  *ironGolemState
	entity *world.EntityHandle
	tick   int
}

func (g *offerFlowerGoal) box(m *Mob) cube.BBox { return m.BBox().GrowVec3(mgl64.Vec3{6, 2, 6}) }

func (g *offerFlowerGoal) CanUse(m *Mob) bool {
	if m.tx.IsDarkOutside() || m.Random().NextInt(8000) != 0 {
		return false
	}
	c := forNonCombat()
	c.rangeLimit = 6
	e := nearestOfTypes(m, c, g.box(m), func(e world.Entity) bool {
		return entityTypeInTag(e, "minecraft:candidate_for_iron_golem_gift")
	})
	if e == nil {
		return false
	}
	g.entity = e.H()
	return true
}

func (g *offerFlowerGoal) CanContinueToUse(*Mob) bool { return g.tick > 0 }

func (g *offerFlowerGoal) Start(m *Mob) {
	g.tick = adjustedTickDelay(g, 400)
	g.golem.offerFlowerTick = 400
	world.BroadcastEntityAction(m.tx, m.Self, OfferFlowerAction{})
	m.updateState()
}

func (g *offerFlowerGoal) Stop(m *Mob) {
	g.golem.offerFlowerTick = 0
	m.updateState()
	if e, ok := g.entity.Entity(m.tx); ok && g.tick == 0 && entityTypeInTag(e, "minecraft:accepts_iron_golem_gift") {
		if copper, ok := e.(*CopperGolem); ok && copper.Antenna().Empty() && g.box(m).IntersectsWith(e.H().Type().BBox(e).Translate(e.Position())) {
			copper.SetAntenna(item.NewStack(block.Flower{Type: block.Poppy()}, 1))
		}
	}
	g.entity = nil
}

func (g *offerFlowerGoal) Tick(m *Mob) {
	if e, ok := g.entity.Entity(m.tx); ok {
		m.AI.look.SetLookAtEntityWith(e, 30, 30)
	}
	g.tick--
}

// defendVillageTargetGoal ports DefendVillageTargetGoal: an iron golem
// targets a player a villager within ten blocks hates.
type defendVillageTargetGoal struct {
	targetGoal
	potential *world.EntityHandle
}

func (g *defendVillageTargetGoal) CanUse(m *Mob) bool {
	box := m.BBox().GrowVec3(mgl64.Vec3{10, 8, 10})
	c := forCombat()
	c.rangeLimit = 64
	var villagers, players []world.Entity
	for e := range m.tx.EntitiesWithin(box) {
		if !c.test(m, e) {
			continue
		}
		if _, ok := e.(*Villager); ok {
			villagers = append(villagers, e)
		} else if isPlayerEntity(e) {
			players = append(players, e)
		}
	}
	for _, v := range villagers {
		for _, p := range players {
			if v.(*Villager).Reputation(p) <= -100 {
				g.potential = p.H()
			}
		}
	}
	if g.potential == nil {
		return false
	}
	p, ok := g.potential.Entity(m.tx)
	return ok && !creativeOrSpectator(p)
}

func (g *defendVillageTargetGoal) Start(m *Mob) {
	if p, ok := g.potential.Entity(m.tx); ok {
		m.SetTarget(p)
	}
	g.start()
}

func (g *defendVillageTargetGoal) CanContinueToUse(m *Mob) bool { return g.canContinue(m) }

func (g *defendVillageTargetGoal) Stop(m *Mob) { g.stop(m) }
