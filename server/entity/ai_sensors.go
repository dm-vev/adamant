package entity

import (
	"cmp"
	"slices"

	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// This file ports the sensors of net.minecraft.world.entity.ai.sensing that
// brains of many species share.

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
