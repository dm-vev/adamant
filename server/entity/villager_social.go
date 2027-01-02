package entity

import (
	"slices"
	"strings"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/loot"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// newSocializeAtBell ports SocializeAtBell: a villager at the bell walks up
// to another one now and then.
func newSocializeAtBell() *oneShot {
	return newOneShot([]memoryCondition{{memWalkTarget, memRegistered}, {memLookTarget, memRegistered}, {memMeetingPoint, memPresent},
		{memNearestVisibleLivingEntities, memPresent}, {memInteractionTarget, memAbsent}}, func(m *Mob, br *brain, _ int64) bool {
		pos, here := villagerPoi(m, memMeetingPoint)
		v := visibleLiving(m)
		if m.tx.RegionRandom().NextInt(100) != 0 || !here || pos.Vec3Centre().Sub(m.data.Pos).LenSqr() >= 16 || v.findClosest(m, isVillagerMob) == nil {
			return false
		}
		if e := v.findClosest(m, func(e world.Entity) bool { return isVillagerMob(e) && m.DistanceToSqr(e) <= 32 }); e != nil {
			br.setEntity(memInteractionTarget, e)
			br.set(memLookTarget, newEntityTracker(e, true))
			br.set(memWalkTarget, walkTarget{target: newEntityTracker(e, false), speed: float64(float32(.3)), closeEnough: 1})
		}
		return true
	})
}

// villagerTargetValid ports BehaviorUtils.targetIsValid for villagers.
func villagerTargetValid(m *Mob, mem memoryType) *Villager {
	e := m.brain().entity(m, mem)
	v, ok := e.(*Villager)
	if !ok || !entityAlive(e) || !visibleLiving(m).contains(m, e) {
		return nil
	}
	return v
}

// The GossipType constants are shared by reputation events, daily decay
// and weighted transfers. A major positive entry never decays on its own.
var villagerGossipTypes = map[string]struct {
	maxValue, dailyDecay, transferDecay, weight int
}{
	"major_negative": {maxValue: 100, dailyDecay: 10, transferDecay: 10, weight: -5},
	"minor_negative": {maxValue: 200, dailyDecay: 20, transferDecay: 20, weight: -1},
	"minor_positive": {maxValue: 25, dailyDecay: 1, transferDecay: 5, weight: 1},
	"major_positive": {maxValue: 20, dailyDecay: 0, transferDecay: 20, weight: 5},
	"trading":        {maxValue: 25, dailyDecay: 2, transferDecay: 20, weight: 1},
}

func (b *villagerBehaviour) addGossip(target, kind string, amount int) {
	rule, ok := villagerGossipTypes[kind]
	if target == "" || !ok || amount == 0 {
		return
	}
	if b.gossips[target] == nil {
		b.gossips[target] = make(map[string]int)
	}
	value := b.gossips[target][kind] + amount
	if value < 2 {
		delete(b.gossips[target], kind)
	} else {
		b.gossips[target][kind] = min(value, rule.maxValue)
	}
	if len(b.gossips[target]) == 0 {
		delete(b.gossips, target)
	}
}
func (b *villagerBehaviour) tickGossip(current int64) {
	if b.lastGossipDecay == 0 {
		b.lastGossipDecay = current
		return
	}
	if current-b.lastGossipDecay < 24000 {
		return
	}
	for target, entries := range b.gossips {
		for kind, value := range entries {
			value -= villagerGossipTypes[kind].dailyDecay
			if value < 2 {
				delete(entries, kind)
			} else {
				entries[kind] = value
			}
		}
		if len(entries) == 0 {
			delete(b.gossips, target)
		}
	}
	b.lastGossipDecay = current
}

// gossip ports Villager.gossip: villagers that talk share gossip at most once
// a minute, and may agree to summon an iron golem.
func (b *villagerBehaviour) gossip(m *Mob, target *Villager, time int64) {
	tb := target.behaviour()
	if (time >= b.lastGossip && time < b.lastGossip+1200) || (time >= tb.lastGossip && time < tb.lastGossip+1200) {
		return
	}
	b.transferGossip(m, tb, 10)
	b.lastGossip, tb.lastGossip = time, time
	m.Self.(*Villager).spawnGolemIfNeeded(m.tx, time, 5)
}

// transferGossip ports GossipContainer.transferFrom: up to count gossips of
// the source, picked by weighted value, are learned decayed.
func (b *villagerBehaviour) transferGossip(m *Mob, source *villagerBehaviour, count int) {
	type entry struct {
		target, kind string
		value        int
	}
	var entries []entry
	for target, kinds := range source.gossips {
		for kind, value := range kinds {
			entries = append(entries, entry{target, kind, value})
		}
	}
	if len(entries) == 0 {
		return
	}
	// The random picks index the entries, so their order must not be that of
	// a map.
	slices.SortFunc(entries, func(a, b entry) int {
		if c := strings.Compare(a.target, b.target); c != 0 {
			return c
		}
		return strings.Compare(a.kind, b.kind)
	})
	ranges := make([]int, len(entries))
	end := 0
	for i, e := range entries {
		w := e.value * villagerGossipTypes[e.kind].weight
		if w < 0 {
			w = -w
		}
		end += w
		ranges[i] = end - 1
	}
	if end <= 0 {
		return
	}
	picked := map[int]bool{}
	for range count {
		choice := int(m.Random().NextInt(int32(end)))
		i, _ := slices.BinarySearch(ranges, choice)
		picked[i] = true
	}
	for i := range picked {
		e := entries[i]
		value := e.value - villagerGossipTypes[e.kind].transferDecay
		if value < 2 {
			continue
		}
		if b.gossips[e.target] == nil {
			b.gossips[e.target] = map[string]int{}
		}
		b.gossips[e.target][e.kind] = max(b.gossips[e.target][e.kind], value)
	}
}

func newGiveGiftToHeroAny(timeout int) *behavior { return newGiveGiftToHero(nil, timeout) }

// villagerGifts are the loot tables of the gifts of GiveGiftToHero.
var villagerGifts = map[string]string{
	"minecraft:armorer": "armorer_gift", "minecraft:butcher": "butcher_gift", "minecraft:cartographer": "cartographer_gift",
	"minecraft:cleric": "cleric_gift", "minecraft:farmer": "farmer_gift", "minecraft:fisherman": "fisherman_gift",
	"minecraft:fletcher": "fletcher_gift", "minecraft:leatherworker": "leatherworker_gift", "minecraft:librarian": "librarian_gift",
	"minecraft:mason": "mason_gift", "minecraft:shepherd": "shepherd_gift", "minecraft:toolsmith": "toolsmith_gift",
	"minecraft:weaponsmith": "weaponsmith_gift",
}

// newGiveGiftToHero ports GiveGiftToHero: now and then a villager walks up to
// a Hero of the Village it sees and throws them a gift of its profession.
func newGiveGiftToHero(_ *villagerBehaviour, timeout int) *behavior {
	untilNext := 600
	given := false
	var start int64
	hero := func(m *Mob) world.Entity {
		p := m.brain().entity(m, memNearestVisiblePlayer)
		if p == nil {
			return nil
		}
		if l, ok := p.(interface {
			Effect(t effect.Type) (effect.Effect, bool)
		}); ok {
			if _, has := l.Effect(effect.HeroOfTheVillage); has {
				return p
			}
		}
		return nil
	}
	return &behavior{
		entry: []memoryCondition{{memWalkTarget, memRegistered}, {memLookTarget, memRegistered}, {memInteractionTarget, memRegistered},
			{memNearestVisiblePlayer, memPresent}},
		minDuration: timeout, maxDuration: timeout,
		checkExtra: func(m *Mob) bool {
			if hero(m) == nil {
				return false
			}
			if untilNext > 0 {
				untilNext--
				return false
			}
			return true
		},
		canStillUse: func(m *Mob, _ int64) bool { return hero(m) != nil && !given },
		start: func(m *Mob, time int64) {
			given, start = false, time
			p := hero(m)
			m.brain().setEntity(memInteractionTarget, p)
			m.brain().set(memLookTarget, newEntityTracker(p, true))
		},
		tick: func(m *Mob, time int64) {
			p := hero(m)
			m.brain().set(memLookTarget, newEntityTracker(p, true))
			if p.Position().Sub(m.data.Pos).LenSqr() < 25 {
				if time-start > 20 {
					villagerOf(m).throwGift(m, p)
					given = true
				}
				return
			}
			setWalkAndLookTarget(m, newEntityTracker(p, false), villagerSpeed, 5)
		},
		stop: func(m *Mob, _ int64) {
			untilNext = 600 + int(m.tx.RegionRandom().NextInt(6001))
			br := m.brain()
			br.erase(memInteractionTarget)
			br.erase(memWalkTarget)
			br.erase(memLookTarget)
		},
	}
}

// throwGift ports Villager.dropFromGiftLootTable for GiveGiftToHero.
func (b *villagerBehaviour) throwGift(m *Mob, target world.Entity) {
	table := "minecraft:gameplay/hero_of_the_village/unemployed_gift"
	if b.age < 0 {
		table = "minecraft:gameplay/hero_of_the_village/baby_gift"
	} else if g, ok := villagerGifts[b.profession]; ok {
		table = "minecraft:gameplay/hero_of_the_village/" + g
	}
	stacks, err := villagerGenerateLoot(table, m)
	if err != nil {
		return
	}
	for _, s := range stacks {
		throwItemTowards(m, s, target.Position(), mgl64.Vec3{float64(float32(.3)), float64(float32(.3)), float64(float32(.3))}, float64(float32(.3)))
	}
}

// villagerGenerateLoot rolls a loot table for a villager.
func villagerGenerateLoot(table string, m *Mob) ([]item.Stack, error) {
	return loot.Generate(table, m.tx.RegionRandom().NextLong(), loot.Context{Entity: "minecraft:villager", Origin: m.data.Pos})
}

// newVillagerMakeLove ports VillagerMakeLove: two villagers able to breed
// court for fourteen to sixteen seconds and have a baby if there is a free
// bed for it.
func newVillagerMakeLove() *behavior {
	var birth int64
	possible := func(m *Mob) bool {
		target := villagerTargetValid(m, memBreedTarget)
		return target != nil && m.Self.(*Villager).CanBreed() && target.CanBreed()
	}
	return &behavior{
		entry:       []memoryCondition{{memBreedTarget, memPresent}, {memNearestVisibleLivingEntities, memPresent}},
		minDuration: 350, maxDuration: 350,
		checkExtra:  possible,
		canStillUse: func(m *Mob, time int64) bool { return time <= birth && possible(m) },
		start: func(m *Mob, time int64) {
			target := villagerTargetValid(m, memBreedTarget)
			lockGazeAndWalkToEachOther(m, target, villagerSpeed, 2)
			target.viewAction(LoveHeartsAction{})
			m.Self.(*Villager).viewAction(LoveHeartsAction{})
			birth = time + 275 + int64(m.Random().NextInt(50))
		},
		tick: func(m *Mob, time int64) {
			target := villagerTargetValid(m, memBreedTarget)
			if target == nil || m.DistanceToSqr(target) > 5 {
				return
			}
			self := m.Self.(*Villager)
			lockGazeAndWalkToEachOther(m, target, villagerSpeed, 2)
			if time >= birth {
				if villagerTryToGiveBirth(m, self, target) {
					self.EatAndDigestFood()
					target.EatAndDigestFood()
				}
			} else if m.Random().NextInt(35) == 0 {
				target.viewAction(LoveHeartsAction{})
				self.viewAction(LoveHeartsAction{})
			}
		},
		stop: func(m *Mob, _ int64) { m.brain().erase(memBreedTarget) },
	}
}

// villagerTryToGiveBirth ports VillagerMakeLove.tryToGiveBirth.
func villagerTryToGiveBirth(m *Mob, self, partner *Villager) bool {
	bed, ok := villagerTakeVacantBed(m)
	if !ok {
		return false
	}
	child := self.BreedWith(m.tx, partner, m.Random())
	if child == nil {
		m.tx.POIs().Release(bed, m.H().UUID())
		return false
	}
	added := m.tx.AddEntity(child)
	if kid, ok := added.(*Villager); ok {
		kid.viewAction(LoveHeartsAction{})
		// The bed moves to the baby.
		m.tx.POIs().Release(bed, m.H().UUID())
		m.tx.POIs().Claim(bed, kid.H().UUID())
		kid.behaviour().br.set(memHome, globalPos{dim: m.tx.World().Dimension(), pos: bed})
	}
	return true
}

// villagerTakeVacantBed ports VillagerMakeLove.takeVacantBed: the nearest
// free bed within 48 blocks the villager can reach.
func villagerTakeVacantBed(m *Mob) (cube.Pos, bool) {
	type candidate struct {
		pos  cube.Pos
		dist int
	}
	var all []candidate
	origin := m.BlockPos()
	for pos, poi := range m.tx.POIs().InRange(origin, 48) {
		if poi.Kind == world.Home && poi.Vacant() {
			d := pos.Sub(origin)
			all = append(all, candidate{pos, d[0]*d[0] + d[1]*d[1] + d[2]*d[2]})
		}
	}
	slices.SortStableFunc(all, func(a, b candidate) int { return a.dist - b.dist })
	for _, c := range all {
		path := m.AI.nav.CreatePath(m, c.pos, 1)
		if path != nil && path.CanReach() && m.tx.POIs().Claim(c.pos, m.H().UUID()) {
			return c.pos, true
		}
	}
	return cube.Pos{}, false
}

// newPlayTagWithOtherKids ports PlayTagWithOtherKids: baby villagers chase
// each other, and run off into the village when chased.
func newPlayTagWithOtherKids() *oneShot {
	return newOneShot([]memoryCondition{{memVisibleVillagerBabies, memPresent}, {memWalkTarget, memAbsent}, {memLookTarget, memRegistered},
		{memInteractionTarget, memRegistered}}, func(m *Mob, br *brain, _ int64) bool {
		if m.tx.RegionRandom().NextInt(10) != 0 {
			return false
		}
		v, _ := br.get(memVisibleVillagerBabies)
		var friends []world.Entity
		for _, h := range v.([]*world.EntityHandle) {
			if e, ok := h.Entity(m.tx); ok {
				friends = append(friends, e)
			}
		}
		chasing := func(friend world.Entity) world.Entity {
			if fv, ok := friend.(*Villager); ok {
				return fv.behaviour().br.entity(fv.behaviour().ai.Mob(fv.Ent, fv), memInteractionTarget)
			}
			return nil
		}
		chase := func(kid world.Entity) {
			br.setEntity(memInteractionTarget, kid)
			br.set(memLookTarget, newEntityTracker(kid, true))
			br.set(memWalkTarget, walkTarget{target: newEntityTracker(kid, false), speed: float64(float32(.6)), closeEnough: 1})
		}
		for _, f := range friends {
			if c := chasing(f); c != nil && c.H() == m.H() {
				for range 10 {
					if pos, ok := landRandomPos(m, 20, 8); ok && m.tx.POIs().IsVillage(cube.PosFromVec3(pos)) {
						br.set(memWalkTarget, walkTarget{target: newVecTracker(pos), speed: float64(float32(.6))})
						break
					}
				}
				return true
			}
		}
		chasers := map[*world.EntityHandle]int{}
		var order []world.Entity
		for _, f := range friends {
			if c := chasing(f); c != nil {
				if chasers[c.H()] == 0 {
					order = append(order, c)
				}
				chasers[c.H()]++
			}
		}
		slices.SortStableFunc(order, func(a, b world.Entity) int { return chasers[a.H()] - chasers[b.H()] })
		for _, kid := range order {
			if n := chasers[kid.H()]; n > 0 && n <= 5 {
				chase(kid)
				return true
			}
		}
		if len(friends) > 0 {
			chase(friends[0])
		}
		return true
	})
}

// newJumpOnBed ports JumpOnBed: a baby villager jumps on a bed three to six
// times.
func newJumpOnBed(speed float64) *behavior {
	var (
		bed                          *cube.Pos
		timeToReach, jumps, cooldown int
	)
	jumpable := func(tx *world.Tx, pos cube.Pos) bool { _, ok := tx.Block(pos).(block.Bed); return ok }
	onOrOver := func(m *Mob) bool {
		bp := m.BlockPos()
		return jumpable(m.tx, bp) || jumpable(m.tx, bp.Side(cube.FaceDown))
	}
	nearest := func(m *Mob) (cube.Pos, bool) {
		v, ok := m.brain().get(memNearestBed)
		if !ok {
			return cube.Pos{}, false
		}
		return v.(cube.Pos), true
	}
	return &behavior{
		entry:     []memoryCondition{{memNearestBed, memPresent}, {memWalkTarget, memAbsent}},
		noTimeout: true,
		checkExtra: func(m *Mob) bool {
			if villagerOf(m).age >= 0 {
				return false
			}
			_, ok := nearest(m)
			return onOrOver(m) || ok
		},
		start: func(m *Mob, _ int64) {
			if p, ok := nearest(m); ok {
				bed = &p
				timeToReach, jumps, cooldown = 100, 3+int(m.tx.RegionRandom().NextInt(4)), 0
				m.brain().set(memWalkTarget, walkTarget{target: newBlockPosTracker(p), speed: speed})
			}
		},
		stop: func(*Mob, int64) { bed, timeToReach, jumps, cooldown = nil, 0, 0, 0 },
		canStillUse: func(m *Mob, _ int64) bool {
			if villagerOf(m).age >= 0 || bed == nil || !jumpable(m.tx, *bed) {
				return false
			}
			over := onOrOver(m)
			return !(!over && timeToReach <= 0) && !(over && jumps <= 0)
		},
		tick: func(m *Mob, _ int64) {
			switch {
			case !onOrOver(m):
				timeToReach--
			case cooldown > 0:
				cooldown--
			case jumpable(m.tx, m.BlockPos()):
				m.AI.jump.Jump()
				jumps--
				cooldown = 5
			}
		},
	}
}

// villagerBedFree ports VillagerGoalPackages.validateBedPoi: a bed nobody
// sleeps in.
func villagerBedFree(tx *world.Tx, pos cube.Pos) bool {
	bed, ok := tx.Block(pos).(block.Bed)
	return ok && !bed.Occupied
}

// newSetClosestHomeAsWalkTarget ports SetClosestHomeAsWalkTarget: a villager
// without a home walks to a bed it can reach.
func newSetClosestHomeAsWalkTarget(speed float64) *oneShot {
	var lastUpdate int64
	cache := map[cube.Pos]int64{}
	return newOneShot([]memoryCondition{{memWalkTarget, memAbsent}, {memHome, memAbsent}}, func(m *Mob, br *brain, _ int64) bool {
		time := m.tx.CurrentTick()
		if time-lastUpdate < 20 {
			return false
		}
		closest, _, found := m.tx.POIs().Nearest(m.BlockPos(), world.Home, 48, nil)
		if !found || distSqrPos(closest, m.BlockPos()) <= 4 {
			return false
		}
		lastUpdate = time + int64(m.tx.RegionRandom().NextInt(20))
		tried := 0
		var targets []cube.Pos
		for pos, poi := range m.tx.POIs().InRange(m.BlockPos(), 48) {
			if poi.Kind != world.Home {
				continue
			}
			if _, cached := cache[pos]; cached {
				continue
			}
			if tried++; tried >= 5 {
				break
			}
			cache[pos] = lastUpdate + 40
			targets = append(targets, pos)
		}
		if path := m.AI.nav.CreatePathToAny(m, targets, 1); path != nil && path.CanReach() {
			if _, ok := m.tx.POIs().At(path.Target()); ok {
				br.set(memWalkTarget, walkTarget{target: newBlockPosTracker(path.Target()), speed: speed, closeEnough: 1})
			}
		} else if tried < 5 {
			for pos, until := range cache {
				if until < lastUpdate {
					delete(cache, pos)
				}
			}
		}
		return true
	})
}

// newSleepInBed ports SleepInBed: at rest, a villager at its free bed sleeps
// in it.
func newSleepInBed(b *villagerBehaviour) *behavior {
	var nextOK int64
	return &behavior{
		entry: []memoryCondition{{memHome, memPresent}, {memLastWoken, memRegistered}, {memLastSlept, memRegistered}, {memWalkTarget, memRegistered},
			{memCantReachWalkTargetSince, memRegistered}},
		noTimeout: true,
		checkExtra: func(m *Mob) bool {
			if m.data.Riding != nil {
				return false
			}
			pos, here := villagerPoi(m, memHome)
			if !here {
				return false
			}
			if v, ok := m.brain().get(memLastWoken); ok {
				if since := m.tx.CurrentTick() - v.(int64); since > 0 && since < 100 {
					return false
				}
			}
			bed, ok := m.tx.Block(pos).(block.Bed)
			return pos.Vec3Centre().Sub(m.data.Pos).LenSqr() < 4 && ok && !bed.Occupied
		},
		canStillUse: func(m *Mob, _ int64) bool {
			pos, ok := villagerPoi(m, memHome)
			return ok && m.brain().isActive(activityRest) && m.data.Pos[1] > float64(pos[1])+.4 && pos.Vec3Centre().Sub(m.data.Pos).LenSqr() < 1.14*1.14
		},
		start: func(m *Mob, time int64) {
			if time <= nextOK {
				return
			}
			br := m.brain()
			pos, _ := villagerPoi(m, memHome)
			if b.startSleeping(m, pos) {
				br.set(memLastSlept, time)
			}
			br.erase(memWalkTarget)
			br.erase(memCantReachWalkTargetSince)
		},
		stop: func(m *Mob, time int64) {
			if b.sleeping != nil {
				b.stopSleeping(m)
				nextOK = time + 40
			}
		},
	}
}

// newWakeUp ports WakeUp: a villager sleeping outside its rest wakes up.
func newWakeUp(b *villagerBehaviour) *oneShot {
	return newOneShot(nil, func(m *Mob, br *brain, _ int64) bool {
		if br.isActive(activityRest) || b.sleeping == nil {
			return false
		}
		b.stopSleeping(m)
		return true
	})
}

// startSleeping ports LivingEntity.startSleeping for a villager: it lies in
// the bed, which becomes occupied.
func (b *villagerBehaviour) startSleeping(m *Mob, pos cube.Pos) bool {
	bed, ok := m.tx.Block(pos).(block.Bed)
	if !ok {
		return false
	}
	bed.Occupied = true
	m.tx.SetBlock(pos, bed, nil)
	m.data.Pos = mgl64.Vec3{float64(pos[0]) + .5, float64(pos[1]) + .6875, float64(pos[2]) + .5}
	m.data.Vel = mgl64.Vec3{}
	m.AI.nav.Stop()
	b.sleeping, b.sleepFacing = &pos, bed.Facing
	m.updateState()
	return true
}

// stopSleeping ports LivingEntity.stopSleeping for a villager: it gets up
// beside the bed, which becomes free, and remembers when it woke.
func (b *villagerBehaviour) stopSleeping(m *Mob) {
	pos := *b.sleeping
	b.sleeping = nil
	if bed, ok := m.tx.Block(pos).(block.Bed); ok {
		bed.Occupied = false
		m.tx.SetBlock(pos, bed, nil)
		standUp := pos.Vec3Middle().Add(mgl64.Vec3{0, .5625})
		for _, face := range cube.HorizontalFaces() {
			p := pos.Side(face)
			if standable(m.tx, p.Side(cube.FaceDown)) && isPassable(m.tx, p) && isPassable(m.tx, p.Side(cube.FaceUp)) {
				standUp = p.Vec3Middle()
				break
			}
		}
		m.data.Pos = standUp
	}
	b.br.set(memLastWoken, m.tx.CurrentTick())
	m.updateState()
}

// spawnGolemIfNeeded ports Villager.spawnGolemIfNeeded: if enough villagers
// within ten blocks want a golem, one is summoned and they all notice it.
func (v *Villager) spawnGolemIfNeeded(tx *world.Tx, current int64, needed int) {
	if !v.WantsToSpawnGolem(current) {
		return
	}
	var nearby []*Villager
	wanting := 0
	for e := range tx.EntitiesWithin(entityVillagerType.BBox(v).Translate(v.Position()).Grow(10)) {
		other, ok := e.(*Villager)
		if !ok {
			continue
		}
		nearby = append(nearby, other)
		if wanting < 5 && other.WantsToSpawnGolem(current) {
			wanting++
		}
	}
	if wanting < needed || !summonIronGolem(tx, cube.PosFromVec3(v.Position())) {
		return
	}
	for _, other := range nearby {
		other.MarkGolemDetected(current)
	}
}
