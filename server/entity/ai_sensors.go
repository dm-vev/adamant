package entity

import (
	"cmp"
	"math"
	"slices"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// This file ports the sensors of net.minecraft.world.entity.ai.sensing that
// brains of many species share.

// sensing caches what a mob saw during a tick, ported from Java's Sensing.
type sensing struct {
	seen, unseen map[*world.EntityHandle]struct{}
}

func (s *sensing) tick() {
	clear(s.seen)
	clear(s.unseen)
}

// HasLineOfSight reports if the mob sees an entity, as
// Sensing.hasLineOfSight: once per entity per tick.
func (m *Mob) HasLineOfSight(e world.Entity) bool {
	// A stunned or roaring ravager sees nothing.
	if b, ok := m.Behaviour().(interface{ blind() bool }); ok && b.blind() {
		return false
	}
	s := &m.AI.sense
	h := e.H()
	if _, ok := s.seen[h]; ok {
		return true
	}
	if _, ok := s.unseen[h]; ok {
		return false
	}
	if s.seen == nil {
		s.seen, s.unseen = make(map[*world.EntityHandle]struct{}, 4), make(map[*world.EntityHandle]struct{}, 4)
	}
	visible := lineOfSight(m.tx, mgl64.Vec3{m.data.Pos[0], m.EyeY(), m.data.Pos[2]}, mgl64.Vec3{e.Position()[0], entityEyeY(e), e.Position()[2]})
	if visible {
		s.seen[h] = struct{}{}
	} else {
		s.unseen[h] = struct{}{}
	}
	return visible
}

// nearestLivingEntitySensor ports NearestLivingEntitySensor: the living
// entities within the follow range of a mob, nearest first, and which of
// them it sees.
type nearestLivingEntitySensor struct{}

func (nearestLivingEntitySensor) scanRate() int { return 0 }
func (nearestLivingEntitySensor) requires() []memoryType {
	return []memoryType{memNearestLivingEntities, memNearestVisibleLivingEntities}
}

func (nearestLivingEntitySensor) doTick(m *Mob, b *brain) {
	r := m.AI.FollowRange
	box := m.BBox().Grow(r)
	local := worldLocalFor(m.tx)
	var all []livingEntityDist
	if local != nil {
		all = local.livingFound[:0]
	}
	for e := range m.tx.EntitiesWithin(box.Grow(2)) {
		if e.H() == m.H() || !entityAlive(e) {
			continue
		}
		if _, living := e.(Living); !living || !e.H().Type().BBox(e).Translate(e.Position()).IntersectsWith(box) {
			continue
		}
		all = append(all, livingEntityDist{e.H(), m.DistanceToSqr(e)})
	}
	if len(all) > 1 {
		slices.SortStableFunc(all, func(a, b livingEntityDist) int {
			return cmp.Compare(a.dist, b.dist)
		})
	}
	handles := make([]*world.EntityHandle, len(all))
	for i, f := range all {
		handles[i] = f.h
	}
	if local != nil {
		clear(all)
		local.livingFound = all[:0]
	}
	b.set(memNearestLivingEntities, handles)
	b.set(memNearestVisibleLivingEntities, &nearestVisibleLiving{entities: handles, mob: m.H()})
}

// nearestLiving returns the living entities near the mob, nearest first.
func nearestLiving(m *Mob) []world.Entity {
	v, ok := m.brain().get(memNearestLivingEntities)
	if !ok {
		return nil
	}
	handles := v.([]*world.EntityHandle)
	var out []world.Entity
	for _, h := range handles {
		if e, ok := h.Entity(m.tx); ok {
			if out == nil {
				out = make([]world.Entity, 0, len(handles))
			}
			out = append(out, e)
		}
	}
	return out
}

// sensorAttackable ports Sensor.isEntityAttackable: the mob may attack the
// entity within its follow range, seeing it unless it is its attack target
// already.
func sensorAttackable(m *Mob, e world.Entity) bool {
	c := forCombat()
	c.rangeLimit = m.AI.FollowRange
	if v, ok := m.brain().get(memAttackTarget); ok && v == e.H() {
		c.ignoreInvis = true
	}
	return c.test(m, e)
}

// hurtBySensor ports HurtBySensor: what last hurt the mob and the living
// entity that dealt it.
type hurtBySensor struct{}

func (hurtBySensor) scanRate() int          { return 0 }
func (hurtBySensor) requires() []memoryType { return []memoryType{memHurtBy, memHurtByEntity} }

func (hurtBySensor) doTick(m *Mob, b *brain) {
	if src := m.LastDamage(); src != nil {
		b.set(memHurtBy, src)
		if attacker := mobKiller(src); attacker != nil {
			if _, living := attacker.(Living); living {
				b.setEntity(memHurtByEntity, attacker)
			}
		}
	} else {
		b.erase(memHurtBy)
	}
	if v, ok := b.get(memHurtByEntity); ok {
		if e, ok := v.(*world.EntityHandle).Entity(m.tx); !ok || !entityAlive(e) {
			b.erase(memHurtByEntity)
		}
	}
}

// temptingSensor ports TemptingSensor: the nearest player within the tempt
// range of the mob holding what tempts it.
type temptingSensor struct {
	items func(m *Mob, s item.Stack) bool
	// rangeLimit is the tempt range attribute, 10 if zero.
	rangeLimit float64
}

func (temptingSensor) scanRate() int          { return 0 }
func (temptingSensor) requires() []memoryType { return []memoryType{memTemptingPlayer} }

func (s temptingSensor) doTick(m *Mob, b *brain) {
	c := forNonCombat()
	c.ignoreSight, c.rangeLimit = true, 10
	if s.rangeLimit > 0 {
		c.rangeLimit = s.rangeLimit
	}
	var best world.Entity
	bestDist := 0.0
	for p := range m.tx.PlayersNear(m.data.Pos, max(c.rangeLimit, 2)) {
		d := m.DistanceToSqr(p)
		if best != nil && d >= bestDist {
			continue
		}
		if spectator(p) || !c.test(m, p) || ridingOn(m.tx, p, m.H()) {
			continue
		}
		u, ok := p.(item.User)
		if !ok {
			continue
		}
		main, off := u.HeldItems()
		if !s.items(m, main) && !s.items(m, off) {
			continue
		}
		best, bestDist = p, d
	}
	b.setEntity(memTemptingPlayer, best)
}

// animalTemptation is the temptation of TemptingSensor.forAnimal: the food
// of the animal.
func animalTemptation(m *Mob, s item.Stack) bool {
	a, ok := m.Self.(interface{ breedingFood(item.Stack) bool })
	return ok && a.breedingFood(s)
}

// adultSensor ports AdultSensor: the nearest adult of the kind of the mob it
// sees. With anyType it ports AdultSensorAnyType: the nearest adult of the
// friendly mobs babies follow.
type adultSensor struct{ anyType bool }

func (adultSensor) scanRate() int { return 0 }
func (adultSensor) requires() []memoryType {
	return []memoryType{memNearestVisibleAdult, memNearestVisibleLivingEntities}
}

func (s adultSensor) doTick(m *Mob, b *brain) {
	v := visibleLiving(m)
	if v == nil {
		return
	}
	b.setEntity(memNearestVisibleAdult, v.findClosest(m, func(e world.Entity) bool {
		if s.anyType {
			return entityTypeInTag(e, "followable_friendly_mobs") && !mobBaby(e)
		}
		return e.H().Type() == m.H().Type() && !mobBaby(e)
	}))
}

// mobSensor ports MobSensor: while ready, the brain remembers for ttl ticks
// that one of the entities near the mob is one test picks out.
type mobSensor struct {
	rate  int
	test  func(m *Mob, e world.Entity) bool
	ready func(m *Mob) bool
	mem   memoryType
	ttl   int64
}

func (s mobSensor) scanRate() int          { return s.rate }
func (s mobSensor) requires() []memoryType { return []memoryType{memNearestLivingEntities, s.mem} }

func (s mobSensor) doTick(m *Mob, b *brain) {
	if !s.ready(m) {
		b.erase(s.mem)
		return
	}
	if _, ok := b.get(memNearestLivingEntities); !ok {
		return
	}
	for _, e := range nearestLiving(m) {
		if s.test(m, e) {
			b.setWithExpiry(s.mem, true, s.ttl)
			return
		}
	}
}

// isInWaterSensor ports IsInWaterSensor.
type isInWaterSensor struct{}

func (isInWaterSensor) scanRate() int          { return 0 }
func (isInWaterSensor) requires() []memoryType { return []memoryType{memIsInWater} }
func (isInWaterSensor) doTick(m *Mob, b *brain) {
	if m.InWater() {
		b.set(memIsInWater, true)
	} else {
		b.erase(memIsInWater)
	}
}

// playerSensor ports PlayerSensor: the players within the follow range of
// the mob, nearest first, the nearest it sees and the nearest it sees and
// may attack.
type playerSensor struct{}

func (playerSensor) scanRate() int { return 0 }
func (playerSensor) requires() []memoryType {
	return []memoryType{memNearestPlayers, memNearestVisiblePlayer, memNearestVisibleAttackablePlayer, memNearestVisibleAttackablePlayers}
}

func (playerSensor) doTick(m *Mob, b *brain) {
	r := m.AI.FollowRange
	type found struct {
		e    world.Entity
		dist float64
	}
	var buf [16]found
	players := buf[:0]
	r2 := r * r
	for p := range m.tx.PlayersNear(m.data.Pos, r) {
		if spectator(p) || !entityAlive(p) {
			continue
		}
		if d := m.DistanceToSqr(p); d < r2 {
			players = append(players, found{p, d})
		}
	}
	if len(players) == 0 {
		b.erase(memNearestPlayers)
		b.erase(memNearestVisiblePlayer)
		b.erase(memNearestVisibleAttackablePlayer)
		b.erase(memNearestVisibleAttackablePlayers)
		return
	}
	// Keep the encounter order of equidistant players without passing the
	// local buffer through reflection.
	slices.SortStableFunc(players, func(a, b found) int {
		return cmp.Compare(a.dist, b.dist)
	})
	handles := make([]*world.EntityHandle, len(players))
	for i, p := range players {
		handles[i] = p.e.H()
	}
	b.set(memNearestPlayers, handles)
	targetable := forNonCombat()
	targetable.rangeLimit = r
	attackable := forCombat()
	attackable.rangeLimit = r
	var visible, attack world.Entity
	var attackables []*world.EntityHandle
	for _, p := range players {
		if visible == nil && targetable.test(m, p.e) {
			visible = p.e
		}
		if attackable.test(m, p.e) {
			if attack == nil {
				attack = p.e
				attackables = make([]*world.EntityHandle, 0, len(players))
			}
			attackables = append(attackables, p.e.H())
		}
	}
	b.setEntity(memNearestVisiblePlayer, visible)
	b.setEntity(memNearestVisibleAttackablePlayer, attack)
	b.set(memNearestVisibleAttackablePlayers, attackables)
}

// nearestItemSensor ports NearestItemSensor: the nearest item entity within
// 32 blocks the mob wants and sees.
type nearestItemSensor struct {
	wants func(m *Mob, s item.Stack) bool
}

func (nearestItemSensor) scanRate() int          { return 0 }
func (nearestItemSensor) requires() []memoryType { return []memoryType{memNearestVisibleWantedItem} }

func (s nearestItemSensor) doTick(m *Mob, b *brain) {
	box := m.BBox().GrowVec3(mgl64.Vec3{32, 16, 32})
	var best world.Entity
	bestDist := 0.0
	for e := range m.tx.EntitiesOfTypesWithin(box, itemEntityTypes) {
		stack, ok := pickableItem(e)
		if !ok || !s.wants(m, stack) || m.DistanceToSqr(e) >= 32*32 || !m.HasLineOfSight(e) {
			continue
		}
		if d := m.DistanceToSqr(e); best == nil || d < bestDist {
			best, bestDist = e, d
		}
	}
	b.setEntity(memNearestVisibleWantedItem, best)
}

// targeting are the conditions an entity must meet for a mob to target it,
// ported from Java's TargetingConditions.
type targeting struct {
	combat          bool
	rangeLimit      float64
	ignoreSight     bool
	ignoreInvis     bool
	excludeCreative bool
	pred            func(target world.Entity) bool
	selector        func(m *Mob, target world.Entity) bool
}

// forCombat returns conditions for a mob attacking a target.
func forCombat() targeting { return targeting{combat: true, rangeLimit: -1} }

// forNonCombat returns conditions for a mob merely noticing a target.
func forNonCombat() targeting { return targeting{rangeLimit: -1} }

// test ports TargetingConditions.test.
func (c targeting) test(m *Mob, target world.Entity) bool {
	if target == nil || target.H() == m.H() {
		return false
	}
	if !entityAlive(target) || spectator(target) {
		return false
	}
	if c.excludeCreative && creativeOrSpectator(target) {
		return false
	}
	if c.pred != nil && !c.pred(target) {
		return false
	}
	if c.selector != nil && !c.selector(m, target) {
		return false
	}
	if c.combat && (!m.CanAttack(target) || alliedTo(m, target)) {
		return false
	}
	if c.rangeLimit > 0 {
		modifier := 1.0
		if !c.ignoreInvis {
			modifier = visibilityPercent(target)
		}
		visibility := math.Max(c.rangeLimit*modifier, 2)
		if m.DistanceToSqr(target) > visibility*visibility {
			return false
		}
	}
	if !c.ignoreSight && !m.HasLineOfSight(target) {
		return false
	}
	return true
}

// alliedTo reports if two entities are on the same side, as
// Entity.isAlliedTo: raiders stick together.
func alliedTo(m *Mob, target world.Entity) bool {
	if a, ok := m.Behaviour().(interface{ alliedTo(*Mob, world.Entity) bool }); ok {
		return a.alliedTo(m, target)
	}
	return false
}

// nearestPlayer returns the nearest player that meets the conditions, as
// Level.getNearestPlayer.
func nearestPlayer(m *Mob, c targeting) world.Entity {
	eye := mgl64.Vec3{m.data.Pos[0], m.EyeY(), m.data.Pos[2]}
	var best world.Entity
	bestDist := -1.0
	if c.rangeLimit > 0 {
		// The range of the conditions is never more than max(rangeLimit, 2).
		for e := range m.tx.PlayersNear(m.data.Pos, max(c.rangeLimit, 2)) {
			if e == nil {
				continue
			}
			d := e.Position().Sub(eye).LenSqr()
			if (bestDist == -1 || d < bestDist) && c.test(m, e) {
				best, bestDist = e, d
			}
		}
		return best
	}
	for e := range m.tx.Players() {
		if e == nil {
			continue
		}
		d := e.Position().Sub(eye).LenSqr()
		if (bestDist == -1 || d < bestDist) && c.test(m, e) {
			best, bestDist = e, d
		}
	}
	return best
}

// nearestOfTypes returns the nearest entity within a box of an entity type
// for which isType returns true that meets the conditions.
func nearestOfTypes(m *Mob, c targeting, box cube.BBox, isType func(world.Entity) bool) world.Entity {
	eye := mgl64.Vec3{m.data.Pos[0], m.EyeY(), m.data.Pos[2]}
	var best world.Entity
	bestDist := -1.0
	for e := range m.tx.EntitiesWithin(box) {
		if e == nil || !isType(e) {
			continue
		}
		d := e.Position().Sub(eye).LenSqr()
		if (bestDist == -1 || d < bestDist) && c.test(m, e) {
			best, bestDist = e, d
		}
	}
	return best
}

// entityTypes is a set of entity type names. Its is method selects the
// entities of those types; goals given the set itself also let the world
// skip entities of other types before opening them, as Java's
// getEntitiesOfClass visits only the class asked for.
type entityTypes []string

// is reports whether e has one of the types of the set.
func (t entityTypes) is(e world.Entity) bool {
	return slices.Contains(t, e.H().Type().EncodeEntity())
}

var (
	playerTypes           = entityTypes{"minecraft:player"}
	itemEntityTypes       = entityTypes{"minecraft:item"}
	villagerTypes         = entityTypes{"minecraft:villager", "minecraft:villager_v2", "minecraft:wandering_trader"}
	raiderTypes           = entityTypes{"minecraft:evoker", "minecraft:vindicator", "minecraft:pillager", "minecraft:ravager", "minecraft:witch"}
	abstractSkeletonTypes = entityTypes{"minecraft:skeleton", "minecraft:stray", "minecraft:wither_skeleton", "minecraft:bogged", "minecraft:parched"}
)

// nearestOfEntityTypes is nearestOfTypes for the entities of a set of
// types, visiting only those.
func nearestOfEntityTypes(m *Mob, c targeting, box cube.BBox, types entityTypes, isType func(world.Entity) bool) world.Entity {
	eye := mgl64.Vec3{m.data.Pos[0], m.EyeY(), m.data.Pos[2]}
	var best world.Entity
	bestDist := -1.0
	for e := range m.tx.EntitiesOfTypesWithin(box, types) {
		if e == nil || !isType(e) {
			continue
		}
		d := e.Position().Sub(eye).LenSqr()
		if (bestDist == -1 || d < bestDist) && c.test(m, e) {
			best, bestDist = e, d
		}
	}
	return best
}

// entityIs returns a function that reports if an entity has one of the
// entity type names passed.
func entityIs(names ...string) func(world.Entity) bool {
	return func(e world.Entity) bool {
		id := e.H().Type().EncodeEntity()
		for _, name := range names {
			if id == name {
				return true
			}
		}
		return false
	}
}
