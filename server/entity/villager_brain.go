package entity

import (
	"math"
	"slices"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// villagerSpeed is Villager.SPEED_MODIFIER.
const villagerSpeed = .5

// newVillagerBrain ports the brain provider of Villager: babies play where
// adults work.
func newVillagerBrain(b *villagerBehaviour) *brain {
	br := newBrain(nearestLivingEntitySensor{}, playerSensor{}, nearestItemSensor{wants: func(m *Mob, s item.Stack) bool { return b.wantsToPickUp(m, s) }},
		&villagerNearestBedSensor{}, hurtBySensor{}, villagerHostilesSensor{}, villagerBabiesSensor{}, villagerSecondaryPoiSensor{b}, villagerGolemSensor{})
	for _, mem := range []memoryType{memHome, memJobSite, memPotentialJobSite, memMeetingPoint, memLastSlept, memLastWoken, memLastWorkedAtPoi,
		memHeardBellTime, memHidingPlace, memDoorsToClose, memBreedTarget, memInteractionTarget} {
		br.register(mem)
	}
	speed := float64(float32(villagerSpeed))
	if b.age < 0 {
		br.addActivityWith(activityPlay, villagerPlayPackage(speed), nil, nil)
	} else {
		br.addActivityWith(activityWork, villagerWorkPackage(b, speed), []memoryCondition{{memJobSite, memPresent}}, nil)
	}
	br.addActivityWith(activityCore, villagerCorePackage(b, speed), nil, nil)
	br.addActivityWith(activityMeet, villagerMeetPackage(speed), []memoryCondition{{memMeetingPoint, memPresent}}, nil)
	br.addActivityWith(activityRest, villagerRestPackage(b, speed), nil, nil)
	br.addActivityWith(activityIdle, villagerIdlePackage(speed), nil, nil)
	br.addActivityWith(activityPanic, villagerPanicPackage(b, speed), nil, nil)
	br.addActivityWith(activityPreRaid, villagerPreRaidPackage(speed), nil, nil)
	br.addActivityWith(activityRaid, villagerRaidPackage(b, speed), nil, nil)
	br.addActivityWith(activityHide, villagerHidePackage(speed), nil, nil)
	br.coreMask = uint64(1) << activityCore
	return br
}

// villagerScheduled ports the villager activity timelines of the overworld:
// babies play twice a day where adults work and meet, and all rest at night.
func villagerScheduled(m *Mob, baby bool) activity {
	if m.tx.World().Dimension() != world.Overworld {
		return activityIdle
	}
	t := int(m.tx.World().Time() % 24000)
	if t < 0 {
		t += 24000
	}
	type keyframe struct {
		at  int
		act activity
	}
	frames := []keyframe{{10, activityIdle}, {2000, activityWork}, {9000, activityMeet}, {11000, activityIdle}, {12000, activityRest}}
	if baby {
		frames = []keyframe{{10, activityIdle}, {3000, activityPlay}, {6000, activityIdle}, {10000, activityPlay}, {12000, activityRest}}
	}
	act := frames[len(frames)-1].act
	for _, f := range frames {
		if t >= f.at {
			act = f.act
		}
	}
	return act
}

// updateActivityFromSchedule ports Brain.updateActivityFromSchedule.
func (b *villagerBehaviour) updateActivityFromSchedule(m *Mob) {
	br := b.br
	time := m.tx.CurrentTick()
	if time-br.lastScheduleUpdate <= 20 {
		return
	}
	br.lastScheduleUpdate = time
	if act := villagerScheduled(m, b.age < 0); !br.isActive(act) {
		br.setActiveIfPossible(act)
	}
}

// newUpdateActivityFromSchedule ports UpdateActivityFromSchedule.
func newUpdateActivityFromSchedule(b *villagerBehaviour) *oneShot {
	return newOneShot(nil, func(m *Mob, _ *brain, _ int64) bool {
		b.updateActivityFromSchedule(m)
		return true
	})
}

func newUpdateActivityFromScheduleAny() *oneShot {
	return newOneShot(nil, func(m *Mob, _ *brain, _ int64) bool {
		villagerOf(m).updateActivityFromSchedule(m)
		return true
	})
}

// villagerOf returns the behaviour of the villager driving a mob.
func villagerOf(m *Mob) *villagerBehaviour { return m.Behaviour().(*villagerBehaviour) }

// refreshBrain ports Villager.refreshBrain: the brain is rebuilt for the
// profession and age of the villager, keeping what it remembers that Java
// saves.
func (b *villagerBehaviour) refreshBrain(m *Mob) {
	old := b.br
	old.stopAll(m)
	b.br = newVillagerBrain(b)
	for _, mem := range []memoryType{memHome, memJobSite, memPotentialJobSite, memMeetingPoint, memLastSlept, memLastWoken, memLastWorkedAtPoi,
		memGolemDetectedRecently, memHurtBy, memHurtByEntity} {
		b.br.copyMemoryFrom(old, mem)
	}
	b.br.start(m)
	b.br.lastScheduleUpdate = -9999
	b.updateActivityFromSchedule(m)
}

// villagerMinimalLook ports VillagerGoalPackages.getMinimalLookBehavior.
func villagerMinimalLook() prioritizedBehavior {
	return prioritizedBehavior{5, newRunOne(nil,
		weightedBehavior{newSetEntityLookTarget(isVillagerMob, 8), 2},
		weightedBehavior{newSetEntityLookTarget(isPlayerType, 8), 2},
		weightedBehavior{newDoNothing(30, 60), 8},
	)}
}

// villagerFullLook ports VillagerGoalPackages.getFullLookBehavior.
func villagerFullLook() prioritizedBehavior {
	category := func(c string) func(world.Entity) bool {
		return func(e world.Entity) bool { return entityMobCategory(e) == c }
	}
	return prioritizedBehavior{5, newRunOne(nil,
		weightedBehavior{newSetEntityLookTarget(func(e world.Entity) bool { return e.H().Type().EncodeEntity() == "minecraft:cat" }, 8), 8},
		weightedBehavior{newSetEntityLookTarget(isVillagerMob, 8), 2},
		weightedBehavior{newSetEntityLookTarget(isPlayerType, 8), 2},
		weightedBehavior{newSetEntityLookTarget(category("creature"), 8), 1},
		weightedBehavior{newSetEntityLookTarget(category("water_creature"), 8), 1},
		weightedBehavior{newSetEntityLookTarget(category("axolotls"), 8), 1},
		weightedBehavior{newSetEntityLookTarget(category("underground_water_creature"), 8), 1},
		weightedBehavior{newSetEntityLookTarget(category("water_ambient"), 8), 1},
		weightedBehavior{newSetEntityLookTarget(category("monster"), 8), 1},
		weightedBehavior{newDoNothing(30, 60), 2},
	)}
}

// entityMobCategory returns the MobCategory of the type of an entity.
func entityMobCategory(e world.Entity) string {
	c, ok := mobCategories[world.CanonicalEntityID(e)]
	if !ok {
		return "misc"
	}
	return spawnCategoryName(c)
}

func isVillagerMob(e world.Entity) bool { _, ok := e.(*Villager); return ok }

// villagerCorePackage ports VillagerGoalPackages.getCorePackage.
func villagerCorePackage(b *villagerBehaviour, speed float64) []prioritizedBehavior {
	return []prioritizedBehavior{
		{0, newSwim(.8)},
		{0, newInteractWithDoor()},
		{0, newLookAtTargetSink(45, 90)},
		{0, newVillagerPanicTrigger(b)},
		{0, newWakeUp(b)},
		{0, newReactToBell(b)},
		{0, newSetRaidStatus(b)},
		{0, newValidateNearbyPoi(b, func(p world.POI) bool { return villagerHeldJobSite(b.profession, p) }, memJobSite)},
		{0, newValidateNearbyPoi(b, func(p world.POI) bool { return villagerAcquirableJobSite(b.profession, p) }, memPotentialJobSite)},
		{1, newMoveToTargetSink(150, 250, nil)},
		{2, newPoiCompetitorScan(b)},
		{3, newLookAndFollowTradingPlayerSink(b, speed)},
		{5, newGoToWantedItem(nil, speed, false, 4, func() bool { return true })},
		{6, newAcquirePoi(b, func(p world.POI) bool { return villagerAcquirableJobSite(b.profession, p) }, memJobSite, memPotentialJobSite, true, nil)},
		{7, newGoToPotentialJobSite(b, speed)},
		{8, newYieldJobSite(b, speed)},
		{10, newAcquirePoi(b, func(p world.POI) bool { return p.Kind == world.Home }, memHome, memHome, false, villagerBedFree)},
		{10, newAcquirePoi(b, func(p world.POI) bool { return p.Kind == world.Meeting }, memMeetingPoint, memMeetingPoint, true, nil)},
		{10, newAssignProfessionFromJobSite(b)},
		{10, newResetProfession(b)},
	}
}

// villagerPlayPackage ports VillagerGoalPackages.getPlayPackage.
func villagerPlayPackage(speed float64) []prioritizedBehavior {
	return []prioritizedBehavior{
		{0, newMoveToTargetSink(80, 120, nil)},
		villagerFullLook(),
		{5, newPlayTagWithOtherKids()},
		{5, newRunOne([]memoryCondition{{memVisibleVillagerBabies, memAbsent}},
			weightedBehavior{newInteractWith(isVillagerMob, 8, speed, 2), 2},
			weightedBehavior{newInteractWith(func(e world.Entity) bool { return e.H().Type().EncodeEntity() == "minecraft:cat" }, 8, speed, 2), 1},
			weightedBehavior{newVillageBoundRandomStroll(speed, 10, 7), 1},
			weightedBehavior{newSetWalkTargetFromLookTarget(nil, constSpeed(speed), 2), 1},
			weightedBehavior{newJumpOnBed(speed), 2},
			weightedBehavior{newDoNothing(20, 40), 2},
		)},
		{99, newOneShot(nil, func(m *Mob, _ *brain, _ int64) bool {
			m.Behaviour().(*villagerBehaviour).updateActivityFromSchedule(m)
			return true
		})},
	}
}

// villagerRestPackage ports VillagerGoalPackages.getRestPackage.
func villagerRestPackage(b *villagerBehaviour, speed float64) []prioritizedBehavior {
	return []prioritizedBehavior{
		{2, newSetWalkTargetFromBlockMemory(b, memHome, speed, 1, 150, 1200)},
		{3, newValidateNearbyPoi(b, func(p world.POI) bool { return p.Kind == world.Home }, memHome)},
		{3, newSleepInBed(b)},
		{5, newRunOne([]memoryCondition{{memHome, memAbsent}},
			weightedBehavior{newSetClosestHomeAsWalkTarget(speed), 1},
			weightedBehavior{newInsideBrownianWalk(speed), 4},
			weightedBehavior{newGoToClosestVillage(speed, 4), 2},
			weightedBehavior{newDoNothing(20, 40), 2},
		)},
		villagerMinimalLook(),
		{99, newUpdateActivityFromSchedule(b)},
	}
}

// villagerMeetPackage ports VillagerGoalPackages.getMeetPackage.
func villagerMeetPackage(speed float64) []prioritizedBehavior {
	return []prioritizedBehavior{
		{2, newRunOne(nil,
			weightedBehavior{newStrollAroundPoi(memMeetingPoint, float64(float32(.4)), 40), 2},
			weightedBehavior{newSocializeAtBell(), 2},
		)},
		{10, newShowTradesToPlayerAny(400, 1600)},
		{10, newSetLookAndInteract(isPlayerType, 4)},
		{2, newSetWalkTargetFromBlockMemoryAny(memMeetingPoint, speed, 6, 100, 200)},
		{3, newGiveGiftToHeroAny(100)},
		{3, newValidateNearbyPoiAny(func(p world.POI) bool { return p.Kind == world.Meeting }, memMeetingPoint)},
		{3, &gateBehavior{erase: []memoryType{memInteractionTarget}, runOne: true, children: []weightedBehavior{{newTradeWithVillager(), 1}}}},
		villagerFullLook(),
		{99, newUpdateActivityFromScheduleAny()},
	}
}

// villagerIdlePackage ports VillagerGoalPackages.getIdlePackage.
func villagerIdlePackage(speed float64) []prioritizedBehavior {
	canBreed := func(e world.Entity) bool { v, ok := e.(*Villager); return ok && v.CanBreed() }
	return []prioritizedBehavior{
		{2, newRunOne(nil,
			weightedBehavior{newInteractWith(isVillagerMob, 8, speed, 2), 2},
			weightedBehavior{newInteractWithMem(isVillagerMob, 8, func(m *Mob) bool { return canBreed(m.Self) }, canBreed, memBreedTarget, speed, 2), 1},
			weightedBehavior{newInteractWith(func(e world.Entity) bool { return e.H().Type().EncodeEntity() == "minecraft:cat" }, 8, speed, 2), 1},
			weightedBehavior{newVillageBoundRandomStroll(speed, 10, 7), 1},
			weightedBehavior{newSetWalkTargetFromLookTarget(nil, constSpeed(speed), 2), 1},
			weightedBehavior{newJumpOnBed(speed), 1},
			weightedBehavior{newDoNothing(30, 60), 1},
		)},
		{3, newGiveGiftToHeroAny(100)},
		{3, newSetLookAndInteract(isPlayerType, 4)},
		{3, newShowTradesToPlayerAny(400, 1600)},
		{3, &gateBehavior{erase: []memoryType{memInteractionTarget}, runOne: true, children: []weightedBehavior{{newTradeWithVillager(), 1}}}},
		{3, &gateBehavior{erase: []memoryType{memBreedTarget}, runOne: true, children: []weightedBehavior{{newVillagerMakeLove(), 1}}}},
		villagerFullLook(),
		{99, newUpdateActivityFromScheduleAny()},
	}
}

// newInteractWithMem ports InteractWith with filters on both villagers and
// the memory it remembers the target in.
func newInteractWithMem(isType func(world.Entity) bool, r int, self func(*Mob) bool, target func(world.Entity) bool, mem memoryType, speed float64, stop int) *oneShot {
	valid := func(e world.Entity) bool { return isType(e) && target(e) }
	return newOneShot([]memoryCondition{{mem, memRegistered}, {memLookTarget, memRegistered}, {memWalkTarget, memAbsent}, {memNearestVisibleLivingEntities, memPresent}}, func(m *Mob, br *brain, _ int64) bool {
		v := visibleLiving(m)
		if !self(m) || v.findClosest(m, valid) == nil {
			return false
		}
		if e := v.findClosest(m, func(e world.Entity) bool { return m.DistanceToSqr(e) <= float64(r*r) && valid(e) }); e != nil {
			br.setEntity(mem, e)
			br.set(memLookTarget, newEntityTracker(e, true))
			br.set(memWalkTarget, walkTarget{target: newEntityTracker(e, false), speed: speed, closeEnough: stop})
		}
		return true
	})
}

// villagerPoi returns the POI a memory holds in the world of the mob.
func villagerPoi(m *Mob, mem memoryType) (cube.Pos, bool) {
	v, ok := m.brain().get(mem)
	if !ok {
		return cube.Pos{}, false
	}
	g := v.(globalPos)
	return g.pos, g.dim == m.tx.World().Dimension()
}

func newValidateNearbyPoiAny(match func(world.POI) bool, mem memoryType) *oneShot {
	return newValidateNearbyPoi(nil, match, mem)
}

// newValidateNearbyPoi ports ValidateNearbyPoi: a villager within sixteen
// blocks of a POI it remembers forgets it once it is gone, or a bed somebody
// else sleeps in.
func newValidateNearbyPoi(_ *villagerBehaviour, match func(world.POI) bool, mem memoryType) *oneShot {
	var nextCheck int64
	return newOneShot([]memoryCondition{{mem, memPresent}}, func(m *Mob, br *brain, time int64) bool {
		if time < nextCheck && nextCheck-time <= 20 {
			return false
		}
		nextCheck = time + 20
		pos, here := villagerPoi(m, mem)
		if !here || pos.Vec3Centre().Sub(m.data.Pos).LenSqr() >= 256 {
			return false
		}
		poi, ok := m.tx.POIs().At(pos)
		if !ok || !match(poi) {
			br.erase(mem)
			return true
		}
		b := villagerOf(m)
		if bed, isBed := m.tx.Block(pos).(block.Bed); isBed && bed.Occupied && b.sleeping == nil {
			br.erase(mem)
			if !villagerSleepsIn(m.tx, pos) {
				m.tx.POIs().Release(pos, m.H().UUID())
			}
		}
		return true
	})
}

// villagerSleepsIn reports if a villager sleeps in the bed at pos.
func villagerSleepsIn(tx *world.Tx, pos cube.Pos) bool {
	for e := range tx.EntitiesWithin(cube.Box(0, 0, 0, 1, 1, 1).Translate(pos.Vec3()).Grow(1)) {
		if v, ok := e.(*Villager); ok {
			if s := v.behaviour().sleeping; s != nil && *s == pos {
				return true
			}
		}
	}
	return false
}

// villagerPoiRange ports PoiType.validRange: a mob reaches a bell from six
// blocks, other POIs from one.
func villagerPoiRange(poi world.POI) int {
	if poi.Kind == world.Meeting {
		return 6
	}
	return 1
}

// poiRetry ports AcquirePoi.JitteredLinearRetry.
type poiRetry struct {
	previous, next int64
	delay          int
}

func (r *poiRetry) mark(m *Mob, time int64) {
	r.previous = time
	r.delay = min(r.delay+int(m.Random().NextInt(40))+40, 400)
	r.next = time + int64(r.delay)
}

// newAcquirePoi ports AcquirePoi: every second or so a villager without the
// POI tries to path to one of the five nearest free ones within 48 blocks,
// and takes the one it reaches. Those it cannot reach it retries later.
func newAcquirePoi(b *villagerBehaviour, match func(world.POI) bool, validate, acquire memoryType, onlyAdult bool, valid func(*world.Tx, cube.Pos) bool) *oneShot {
	var nextStart int64
	cache := map[cube.Pos]*poiRetry{}
	conds := []memoryCondition{{acquire, memAbsent}}
	if validate != acquire {
		conds = append(conds, memoryCondition{validate, memAbsent})
	}
	return newOneShot(conds, func(m *Mob, br *brain, time int64) bool {
		if onlyAdult && b.age < 0 {
			return false
		}
		if nextStart == 0 {
			nextStart = time + int64(m.Random().NextInt(20))
			return false
		}
		if time < nextStart {
			return false
		}
		nextStart = time + 20 + int64(m.Random().NextInt(20))
		for pos, r := range cache {
			if time-r.previous >= 400 {
				delete(cache, pos)
			}
		}
		type candidate struct {
			pos  cube.Pos
			poi  world.POI
			dist int
		}
		var all []candidate
		origin := m.BlockPos()
		for pos, poi := range m.tx.POIs().InRange(origin, 48) {
			if match(poi) && poi.Vacant() {
				d := pos.Sub(origin)
				all = append(all, candidate{pos, poi, d[0]*d[0] + d[1]*d[1] + d[2]*d[2]})
			}
		}
		slices.SortStableFunc(all, func(a, c candidate) int { return a.dist - c.dist })
		var targets []cube.Pos
		reach := 1
		for _, c := range all {
			if len(targets) == 5 {
				break
			}
			if r, ok := cache[c.pos]; ok {
				if time < r.next {
					continue
				}
				r.mark(m, time)
			}
			if valid != nil && !valid(m.tx, c.pos) {
				continue
			}
			targets = append(targets, c.pos)
			reach = max(reach, villagerPoiRange(c.poi))
		}
		if len(targets) == 0 {
			return true
		}
		path := m.AI.nav.CreatePathToAny(m, targets, reach)
		if path != nil && path.CanReach() {
			target := path.Target()
			if _, ok := m.tx.POIs().At(target); ok && m.tx.POIs().Claim(target, m.H().UUID()) {
				br.set(acquire, globalPos{dim: m.tx.World().Dimension(), pos: target})
				clear(cache)
			}
			return true
		}
		for _, pos := range targets {
			if _, ok := cache[pos]; !ok {
				r := &poiRetry{}
				r.mark(m, time)
				cache[pos] = r
			}
		}
		return true
	})
}

// releasePoi ports Villager.releasePoi.
func (b *villagerBehaviour) releasePoi(m *Mob, mem memoryType) {
	pos, ok := villagerPoi(m, mem)
	if !ok {
		return
	}
	poi, exists := m.tx.POIs().At(pos)
	if !exists {
		return
	}
	var match bool
	switch mem {
	case memHome:
		match = poi.Kind == world.Home
	case memJobSite:
		match = villagerHeldJobSite(b.profession, poi)
	case memPotentialJobSite:
		match = villagerJobSiteProfession(poi) != ""
	case memMeetingPoint:
		match = poi.Kind == world.Meeting
	}
	if match {
		m.tx.POIs().Release(pos, m.H().UUID())
	}
}

// villagerBabiesSensor ports VillagerBabiesSensor.
type villagerBabiesSensor struct{}

func (villagerBabiesSensor) scanRate() int          { return 0 }
func (villagerBabiesSensor) requires() []memoryType { return []memoryType{memVisibleVillagerBabies} }
func (villagerBabiesSensor) doTick(m *Mob, b *brain) {
	v := visibleLiving(m)
	if v == nil {
		b.erase(memVisibleVillagerBabies)
		return
	}
	// PlayTag reads the handles only during its tick. Refill the existing
	// list in nearest-first order and release any handles that left range.
	previous, _ := b.get(memVisibleVillagerBabies)
	old, _ := previous.([]*world.EntityHandle)
	babies := old[:0]
	for _, h := range v.entities {
		e, ok := h.Entity(m.tx)
		if ok && isVillagerMob(e) && mobBaby(e) && v.visible(m, e) {
			babies = append(babies, h)
		}
	}
	if len(babies) < len(old) {
		clear(old[len(babies):])
	}
	// At equal length the stored slice already describes the updated list.
	if len(babies) != len(old) {
		b.set(memVisibleVillagerBabies, babies)
	}
}

// villagerNearestBedSensor ports NearestBedSensor: the nearest bed a baby
// villager can reach.
type villagerNearestBedSensor struct {
	cache      map[cube.Pos]int64
	tried      int
	lastUpdate int64
}

func (*villagerNearestBedSensor) scanRate() int          { return 20 }
func (*villagerNearestBedSensor) requires() []memoryType { return []memoryType{memNearestBed} }
func (s *villagerNearestBedSensor) doTick(m *Mob, b *brain) {
	if !mobBaby(m.Self) {
		return
	}
	if s.cache == nil {
		s.cache = map[cube.Pos]int64{}
	}
	s.tried = 0
	s.lastUpdate = m.tx.CurrentTick() + int64(m.tx.RegionRandom().NextInt(20))
	var targets []cube.Pos
	for pos, poi := range m.tx.POIs().InRange(m.BlockPos(), 48) {
		if poi.Kind != world.Home {
			continue
		}
		if _, cached := s.cache[pos]; cached {
			continue
		}
		if s.tried++; s.tried >= 5 {
			break
		}
		s.cache[pos] = s.lastUpdate + 40
		targets = append(targets, pos)
	}
	if path := m.AI.nav.CreatePathToAny(m, targets, 1); path != nil && path.CanReach() {
		if _, ok := m.tx.POIs().At(path.Target()); ok {
			b.set(memNearestBed, path.Target())
		}
	} else if s.tried < 5 {
		for pos, until := range s.cache {
			if until < s.lastUpdate {
				delete(s.cache, pos)
			}
		}
	}
}

// newInsideBrownianWalk ports InsideBrownianWalk: a villager indoors without
// a bed shuffles about a block at a time, staying indoors.
func newInsideBrownianWalk(speed float64) *oneShot {
	return newOneShot([]memoryCondition{{memWalkTarget, memAbsent}}, func(m *Mob, br *brain, _ int64) bool {
		if canSeeSky(m.tx, m.BlockPos()) {
			return false
		}
		bp := m.BlockPos()
		var poses []cube.Pos
		for x := -1; x <= 1; x++ {
			for y := -1; y <= 1; y++ {
				for z := -1; z <= 1; z++ {
					poses = append(poses, bp.Add(cube.Pos{x, y, z}))
				}
			}
		}
		r := m.Random()
		for i := len(poses) - 1; i > 0; i-- {
			j := int(r.NextInt(int32(i + 1)))
			poses[i], poses[j] = poses[j], poses[i]
		}
		for _, p := range poses {
			if !canSeeSky(m.tx, p) && standable(m.tx, p) {
				br.set(memWalkTarget, walkTarget{target: newBlockPosTracker(p), speed: speed})
				break
			}
		}
		return true
	})
}

// standable reports if a mob can stand on the block at pos.
func standable(tx *world.Tx, pos cube.Pos) bool {
	return tx.Block(pos).Model().FaceSolid(pos, cube.FaceUp, tx)
}

// newGoToClosestVillage ports GoToClosestVillage: a villager outside a
// village heads for the nearest one.
func newGoToClosestVillage(speed float64, closeEnough int) *oneShot {
	return newOneShot([]memoryCondition{{memWalkTarget, memAbsent}}, func(m *Mob, br *brain, _ int64) bool {
		if m.tx.POIs().IsVillage(m.BlockPos()) {
			return false
		}
		here := m.tx.POIs().VillageDistance(m.BlockPos())
		var target mgl64.Vec3
		found := false
		for range 5 {
			pos, ok := landRandomPos(m, 15, 7)
			if !ok {
				continue
			}
			d := m.tx.POIs().VillageDistance(cube.PosFromVec3(pos))
			if d < here {
				target, found = pos, true
				break
			}
			if d == here {
				target, found = pos, true
			}
		}
		if found {
			br.set(memWalkTarget, walkTarget{target: newVecTracker(target), speed: speed, closeEnough: closeEnough})
		}
		return true
	})
}

// newVillageBoundRandomStroll ports VillageBoundRandomStroll: a villager
// strolls about the village, or towards it from outside.
func newVillageBoundRandomStroll(speed float64, horizontal, vertical int) *oneShot {
	return newOneShot([]memoryCondition{{memWalkTarget, memAbsent}}, func(m *Mob, br *brain, _ int64) bool {
		bp := m.BlockPos()
		var pos mgl64.Vec3
		var ok bool
		if m.tx.POIs().IsVillage(bp) {
			pos, ok = landRandomPos(m, horizontal, vertical)
		} else if section, closer := villageSectionTowards(m.tx, bp, 2); closer {
			pos, ok = defaultRandomPosTowards(m, horizontal, vertical, section, math.Pi/2)
		} else {
			pos, ok = landRandomPos(m, horizontal, vertical)
		}
		if ok {
			br.set(memWalkTarget, walkTarget{target: newVecTracker(pos), speed: speed})
		} else {
			br.erase(memWalkTarget)
		}
		return true
	})
}

// villageSectionTowards ports BehaviorUtils.findSectionClosestToVillage: the
// bottom centre of the section within radius sections closest to a village,
// if one is closer than the section of pos.
func villageSectionTowards(tx *world.Tx, pos cube.Pos, radius int) (mgl64.Vec3, bool) {
	centre := cube.Pos{pos[0] >> 4, pos[1] >> 4, pos[2] >> 4}
	sectionPos := func(s cube.Pos) cube.Pos { return cube.Pos{s[0]<<4 + 8, s[1]<<4 + 8, s[2]<<4 + 8} }
	best, bestDist := centre, tx.POIs().VillageDistance(sectionPos(centre))
	start := bestDist
	for x := -radius; x <= radius; x++ {
		for y := -radius; y <= radius; y++ {
			for z := -radius; z <= radius; z++ {
				s := centre.Add(cube.Pos{x, y, z})
				if d := tx.POIs().VillageDistance(sectionPos(s)); d < start && d < bestDist {
					best, bestDist = s, d
				}
			}
		}
	}
	if best == centre {
		return mgl64.Vec3{}, false
	}
	c := sectionPos(best)
	return mgl64.Vec3{float64(c[0]) + .5, float64(c[1]), float64(c[2]) + .5}, true
}
